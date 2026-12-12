package stravaimport

import (
	"archive/zip"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"
	"path"
	"strings"
	"time"

	"rydr/internal/formats"
	"rydr/internal/ingest"
	"rydr/internal/photos"
	"rydr/internal/store"
	"rydr/internal/track"
)

// Progress reports a running or finished import.
type Progress struct {
	Total    int      `json:"total"`
	Done     int      `json:"done"`
	Added    int      `json:"added"`   // new activities
	Linked   int      `json:"linked"`  // already in Rydr (e.g. via an app), now linked and named like on Strava
	Skipped  int      `json:"skipped"` // imported before
	Failed   int      `json:"failed"`
	Photos   int      `json:"photos"`  // photos added
	NoPhoto  int      `json:"nophoto"` // photos listed in the CSV but not contained in the export
	Bikes    int      `json:"bikes"`   // rides given the bike named on Strava
	Current  string   `json:"current"`
	Errors   []string `json:"errors"`
	Running  bool     `json:"running"`
	Finished bool     `json:"finished"`
	Fatal    string   `json:"fatal,omitempty"`
}

// Importer imports Strava exports.
type Importer struct {
	Store  *store.Store
	Ingest *ingest.Ingester
	Photos *photos.Service
	Lang   string // language of generated names
}

const maxEntry = formats.MaxFileSize

// Run imports the archive at zipPath. report is called after every activity.
// Running it again only adds what is missing.
func (im *Importer) Run(ctx context.Context, zipPath string, report func(Progress)) (Progress, error) {
	p := Progress{Running: true}
	finish := func(err error) (Progress, error) {
		p.Running, p.Finished, p.Current = false, true, ""
		if err != nil {
			p.Fatal = err.Error()
		}
		report(p)
		return p, err
	}
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return finish(fmt.Errorf("open archive: %w", err))
	}
	defer zr.Close()
	files := map[string]*zip.File{}
	for _, f := range zr.File {
		files[strings.TrimPrefix(f.Name, "./")] = f
	}
	csvFile := files["activities.csv"]
	if csvFile == nil {
		return finish(errors.New("activities.csv missing: is this a Strava account export?"))
	}
	rc, err := csvFile.Open()
	if err != nil {
		return finish(err)
	}
	rows, err := ParseCSV(rc)
	rc.Close()
	if err != nil {
		return finish(err)
	}
	captions := readCaptions(files["media.csv"])
	bk, err := im.loadBikes(ctx, files)
	if err != nil {
		return finish(err)
	}
	p.Total = len(rows)
	report(p)

	for _, row := range rows {
		if err := ctx.Err(); err != nil {
			return finish(err)
		}
		p.Current = row.Name
		report(p)
		a, err := im.one(ctx, row, files, &p)
		if err != nil {
			p.Failed++
			p.addError(row, errors.New(ingest.ErrorText(im.Lang, err)))
		} else if a != nil {
			im.addPhotos(ctx, a, row, files, captions, &p)
			if ok, err := bk.assign(ctx, a, row.Gear); err != nil {
				p.addError(row, fmt.Errorf("bike: %w", err))
			} else if ok {
				p.Bikes++
			}
		}
		p.Done++
		report(p)
	}
	return finish(nil)
}

func (p *Progress) addError(row Row, err error) {
	if len(p.Errors) < 100 {
		p.Errors = append(p.Errors, fmt.Sprintf("%s (%s): %v", row.Name, row.Start.Format("2006-01-02"), err))
	}
}

// one imports a single row and returns the activity its photos belong to
// (nil if the row was skipped as a duplicate).
func (im *Importer) one(ctx context.Context, row Row, files map[string]*zip.File, p *Progress) (*store.Activity, error) {
	if a, err := im.Store.ActivityByStravaID(ctx, row.ID); err == nil {
		p.Skipped++
		return a, nil
	} else if !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	sport, trainer, sportKnown := row.Sport()
	var id int64
	if row.File == "" {
		var err error
		id, err = im.manual(ctx, row, sport)
		if err != nil {
			return nil, err
		}
		if id == 0 {
			p.Skipped++ // duplicate of an existing manual activity
			return nil, nil
		}
		p.Added++
	} else {
		data, err := readEntry(files, row.File)
		if err != nil {
			return nil, err
		}
		o := ingest.Options{FileName: path.Base(row.File), Source: "strava", StravaID: row.ID, Name: row.Name,
			Description: row.Description, Lang: im.Lang}
		if sportKnown {
			o.Sport, o.Trainer = im.refine(data, row, sport), &trainer
		}
		res, err := im.Ingest.Import(ctx, data, o)
		if err != nil {
			return nil, err
		}
		id = res.ID
		if res.Duplicate {
			existing, err := im.Store.Activity(ctx, id)
			if err != nil {
				return nil, err
			}
			if existing.StravaID != 0 && existing.StravaID != row.ID {
				p.Skipped++ // Strava has the same ride twice; keep the first link
				return nil, nil
			}
			e := store.ActivityEdit{Name: row.Name, Description: row.Description, Sport: existing.Sport, Trainer: existing.Trainer}
			if sportKnown {
				e.Sport, e.Trainer = o.Sport, trainer
			}
			if e.Name == "" {
				e.Name = existing.Name
			}
			if err := im.Store.LinkStrava(ctx, id, row.ID, e); err != nil {
				return nil, err
			}
			p.Linked++
		} else {
			p.Added++
		}
	}
	return im.Store.Activity(ctx, id)
}

// refine keeps a more specific ride type from the file (mountain bike, gravel)
// when Strava only says "Ride".
func (im *Importer) refine(data []byte, row Row, sport string) string {
	if sport != "Ride" {
		return sport
	}
	a, _, _, err := formats.Decode(data, row.File)
	if err == nil && track.Family(a.Sport) == "ride" && a.Sport != "VirtualRide" && !a.Trainer {
		return a.Sport
	}
	return sport
}

// manual creates an activity without a recording from the CSV values.
// It returns 0 if the same activity exists already.
func (im *Importer) manual(ctx context.Context, row Row, sport string) (int64, error) {
	if sport == "" {
		sport = "Workout"
	}
	if _, dup, err := im.Store.FindDuplicate(ctx, "", row.Start, sport); err != nil || dup {
		return 0, err
	}
	a := &store.Activity{Start: row.Start, Sport: sport, Name: row.Name, Description: row.Description, Source: "strava", StravaID: row.ID}
	_, a.UTCOffset = row.Start.In(zoneOr(im.Ingest.Zone)).Zone()
	a.Summary = track.Summary{Distance: row.Distance, MovingTime: row.Moving, ElapsedTime: row.Elapsed, Ascent: row.Ascent,
		Descent: math.NaN(), AvgSpeed: math.NaN(), MaxSpeed: math.NaN(), AvgHR: math.NaN(), MaxHR: math.NaN(), AvgCadence: math.NaN(),
		AvgPower: math.NaN(), MaxPower: math.NaN(), NP: math.NaN(), WorkKJ: math.NaN(), Calories: math.NaN(), AvgTemp: math.NaN()}
	if math.IsNaN(a.MovingTime) {
		a.MovingTime = a.ElapsedTime
	}
	if a.MovingTime > 0 && a.Distance > 0 {
		a.AvgSpeed = a.Distance / a.MovingTime
	}
	a.MinLat, a.MinLon, a.MaxLat, a.MaxLon = math.NaN(), math.NaN(), math.NaN(), math.NaN()
	if a.Name == "" {
		a.Name = ingest.DefaultName(im.Lang, sport, false, a.Local())
	}
	return im.Store.InsertActivity(ctx, a, nil, nil)
}

func zoneOr(z *time.Location) *time.Location {
	if z == nil {
		return time.UTC
	}
	return z
}

// addPhotos attaches the row's photos. Strava lists some media (e.g. screenshots
// from Zwift) that are not part of the export; those are only counted.
func (im *Importer) addPhotos(ctx context.Context, a *store.Activity, row Row, files map[string]*zip.File, captions map[string]string, p *Progress) {
	for _, m := range row.Media {
		if files[m] == nil {
			p.NoPhoto++
			continue
		}
		data, err := readEntry(files, m)
		if err == nil {
			var dup bool
			_, dup, err = im.Photos.Add(ctx, a, data, captions[m])
			if err == nil && !dup {
				p.Photos++
			}
		}
		if err != nil {
			p.addError(row, fmt.Errorf("photo %s: %w", path.Base(m), err))
		}
	}
}

func readEntry(files map[string]*zip.File, name string) ([]byte, error) {
	f := files[name]
	if f == nil {
		return nil, fmt.Errorf("%s missing in the archive", name)
	}
	if f.UncompressedSize64 > maxEntry {
		return nil, fmt.Errorf("%s is too large", name)
	}
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return io.ReadAll(io.LimitReader(rc, maxEntry))
}

// readCaptions maps media paths to captions from media.csv (two columns: file, caption).
func readCaptions(f *zip.File) map[string]string {
	out := map[string]string{}
	if f == nil {
		return out
	}
	rc, err := f.Open()
	if err != nil {
		return out
	}
	defer rc.Close()
	cr := csv.NewReader(rc)
	cr.FieldsPerRecord = -1
	cr.LazyQuotes = true
	recs, _ := cr.ReadAll()
	for i, r := range recs {
		if i == 0 || len(r) < 2 {
			continue
		}
		if c := strings.TrimSpace(r[1]); c != "" {
			out[strings.TrimSpace(r[0])] = c
		}
	}
	return out
}
