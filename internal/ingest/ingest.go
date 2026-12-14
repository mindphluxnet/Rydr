// Package ingest turns uploaded activity files into stored activities: parse,
// detect duplicates, keep the original file, compute metrics.
package ingest

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log"
	"math"
	"os"
	"path"
	"strings"
	"time"

	"rydr/internal/analysis"
	"rydr/internal/formats"
	"rydr/internal/geo"
	"rydr/internal/store"
	"rydr/internal/track"
)

// Ingester imports files into a store.
type Ingester struct {
	Store *store.Store
	// Zone is used for the local time of files that don't record their time zone.
	Zone *time.Location
}

// Options describe an upload. Empty fields fall back to what the file says.
type Options struct {
	FileName    string // original file name, also a format hint
	DataType    string // Strava data_type ("fit", "gpx.gz", …), format hint
	Source      string // "upload", "strava", "api", …
	ExternalID  string
	StravaID    int64 // Strava activity id when importing a Strava export
	Name        string
	Description string
	Sport       string
	Trainer     *bool
	Device      string // used when the file names no device, e.g. the uploading app
	Lang        string // language of the generated default name
}

// Result tells what happened to an upload.
type Result struct {
	ID        int64
	Duplicate bool
}

// Import parses and stores a file. A duplicate is not an error: Result.Duplicate
// is set and ID names the existing activity.
func (in *Ingester) Import(ctx context.Context, data []byte, o Options) (Result, error) {
	a, format, raw, err := formats.Decode(data, o.FileName+" "+o.DataType)
	if err != nil {
		return Result{}, err
	}
	sum := sha256.Sum256(raw)
	hash := hex.EncodeToString(sum[:])
	sport := a.Sport
	if o.Sport != "" {
		sport = o.Sport
	}
	if id, dup, err := in.Store.FindDuplicate(ctx, hash, a.Start, sport); err != nil {
		return Result{}, err
	} else if dup {
		return Result{ID: id, Duplicate: true}, nil
	}

	sa := in.build(a)
	sa.Sport = sport
	if o.Trainer != nil {
		sa.Trainer = *o.Trainer
	}
	sa.Source = o.Source
	if sa.Source == "" {
		sa.Source = "upload"
	}
	if sa.Device == "" {
		sa.Device = o.Device
	}
	sa.ExternalID = o.ExternalID
	sa.StravaID = o.StravaID
	sa.Description = o.Description
	sa.Name = strings.TrimSpace(o.Name)
	if sa.Name == "" {
		sa.Name = strings.TrimSpace(a.Name)
	}
	if sa.Name == "" {
		sa.Name = DefaultName(o.Lang, sa.Sport, sa.Trainer, sa.Local())
	}
	sa.FileFormat = format
	sa.FileHash = hash
	// The default bike is for rides outdoors: on a trainer it is not ridden,
	// and rides from the past (Strava import) keep none.
	if track.Family(sa.Sport) == "ride" && sa.Source != "strava" && analysis.Outdoor(sa) {
		sa.BikeID = in.Store.DefaultBike(ctx)
		if b, err := in.Store.Bike(ctx, sa.BikeID); err == nil && b.Sport != "" {
			sa.Sport = b.Sport // outdoors, the kind of bike says what kind of ride it was
		}
	}

	rel, err := in.saveOriginal(raw, sa.Start, hash, format)
	if err != nil {
		return Result{}, err
	}
	sa.FilePath = rel
	id, err := in.Store.InsertActivity(ctx, sa, a.Samples, a.Laps)
	if err != nil {
		os.Remove(in.Store.Path(rel))
		return Result{}, err
	}
	sa.ID = id
	if err := analysis.DetectFTPTest(ctx, in.Store, sa); err != nil {
		log.Printf("activity %d: %v", id, err)
	}
	if err := analysis.Update(ctx, in.Store, sa); err != nil {
		log.Printf("analysis of activity %d: %v", id, err) // the next start retries
	}
	return Result{ID: id}, nil
}

// build computes everything derived from the parsed file.
func (in *Ingester) build(a *track.Activity) *store.Activity {
	sa := &store.Activity{Start: a.Start, Sport: a.Sport, Trainer: a.Trainer, Device: a.Device}
	sa.Summary = a.Summarize()
	if a.UTCOffset != nil {
		sa.UTCOffset = *a.UTCOffset
	} else {
		zone := in.Zone
		if zone == nil {
			zone = time.UTC
		}
		_, sa.UTCOffset = a.Start.In(zone).Zone()
	}
	sa.MinLat, sa.MinLon, sa.MaxLat, sa.MaxLon = math.NaN(), math.NaN(), math.NaN(), math.NaN()
	var pts []geo.Point
	for _, s := range a.Samples {
		if !s.HasPos() {
			continue
		}
		pts = append(pts, geo.Point{Lat: s.Lat, Lon: s.Lon})
		if len(pts) == 1 {
			sa.MinLat, sa.MaxLat, sa.MinLon, sa.MaxLon = s.Lat, s.Lat, s.Lon, s.Lon
		}
		sa.MinLat, sa.MaxLat = math.Min(sa.MinLat, s.Lat), math.Max(sa.MaxLat, s.Lat)
		sa.MinLon, sa.MaxLon = math.Min(sa.MinLon, s.Lon), math.Max(sa.MaxLon, s.Lon)
	}
	if len(pts) >= 2 {
		sa.Polyline = geo.EncodePolyline(geo.SimplifyTo(pts, 800))
	}
	return sa
}

// saveOriginal stores the decompressed file gzipped under originals/<year>/.
func (in *Ingester) saveOriginal(raw []byte, start time.Time, hash, format string) (string, error) {
	rel := path.Join("originals", start.Format("2006"), hash[:20]+"."+format+".gz")
	full := in.Store.Path(rel)
	if err := os.MkdirAll(path.Dir(full), 0o750); err != nil {
		return "", err
	}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	zw.Write(raw)
	if err := zw.Close(); err != nil {
		return "", err
	}
	if err := os.WriteFile(full, buf.Bytes(), 0o640); err != nil {
		return "", err
	}
	return rel, nil
}

// Reprocess parses the stored original again and replaces all computed values,
// keeping the user's edits. Used after parser or metric improvements.
func (in *Ingester) Reprocess(ctx context.Context, id int64) error {
	old, err := in.Store.Activity(ctx, id)
	if err != nil {
		return err
	}
	if old.FilePath == "" {
		return nil
	}
	parts, err := in.Store.Parts(ctx, id)
	if err != nil {
		return err
	}
	a, hash, err := in.decode(old.FilePath, old.FileFormat)
	if err != nil {
		return fmt.Errorf("activity %d: %w", id, err)
	}
	if len(parts) > 0 {
		all := []*track.Activity{a}
		for _, p := range parts {
			pa, _, err := in.decode(p.FilePath, p.FileFormat)
			if err != nil {
				return fmt.Errorf("activity %d, part %d: %w", id, p.Index, err)
			}
			all = append(all, pa)
		}
		a = track.Join(all...)
	}
	sa := in.build(a)
	sa.ID = id
	sa.FileHash = hash
	if sa.Device == "" {
		sa.Device = old.Device // e.g. the name of the app that uploaded it
	}
	if err := in.Store.ReplaceComputed(ctx, sa, a.Samples, a.Laps); err != nil {
		return err
	}
	sa.Sport, sa.Trainer, sa.Name, sa.FTPTest, sa.RouteID = old.Sport, old.Trainer, old.Name, old.FTPTest, old.RouteID
	return analysis.Update(ctx, in.Store, sa)
}

// decode parses a stored original and returns it with the hash of its content.
func (in *Ingester) decode(rel, format string) (*track.Activity, string, error) {
	data, err := os.ReadFile(in.Store.Path(rel))
	if err != nil {
		return nil, "", err
	}
	a, _, raw, err := formats.Decode(data, format)
	if err != nil {
		return nil, "", err
	}
	sum := sha256.Sum256(raw)
	return a, hex.EncodeToString(sum[:]), nil
}
