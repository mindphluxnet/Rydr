// Package gpx reads GPX tracks, including the Garmin TrackPointExtension
// (heart rate, cadence, temperature) and the power element Strava writes.
package gpx

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"strconv"
	"strings"
	"time"

	"rydr/internal/track"
)

// Errors a GPX file can fail with.
var (
	ErrNoPoints = errors.New("gpx: no track points")
	ErrNoTimes  = errors.New("gpx: track has no timestamps (a planned route, not an activity)")
)

// Decode parses a GPX file. Track points are used; without any, route points.
func Decode(data []byte) (*track.Activity, error) {
	dec := xml.NewDecoder(bytes.NewReader(bytes.TrimLeft(data, " \t\r\n\ufeff")))
	dec.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
	a := &track.Activity{Totals: track.EmptyTotals()}
	var trk, rte []track.Sample
	var cur *track.Sample
	var path []string
	var text strings.Builder
	typ := ""
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			if len(trk)+len(rte) > 0 {
				break // keep the points of a truncated file
			}
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			name := t.Name.Local
			path = append(path, name)
			text.Reset()
			if name == "trkpt" || name == "rtept" {
				s := track.NewSample(time.Time{})
				for _, at := range t.Attr {
					v, _ := strconv.ParseFloat(strings.TrimSpace(at.Value), 64)
					switch at.Name.Local {
					case "lat":
						s.Lat = v
					case "lon":
						s.Lon = v
					}
				}
				cur = &s
			}
		case xml.CharData:
			text.Write(t)
		case xml.EndElement:
			name := t.Name.Local
			v := strings.TrimSpace(text.String())
			parent := ""
			if len(path) >= 2 {
				parent = path[len(path)-2]
			}
			switch {
			case cur != nil && (name == "trkpt" || name == "rtept"):
				if name == "trkpt" {
					trk = append(trk, *cur)
				} else {
					rte = append(rte, *cur)
				}
				cur = nil
			case cur != nil:
				setPointValue(cur, name, v)
			case name == "name" && (parent == "trk" || parent == "rte") && a.Name == "":
				a.Name = v
			case name == "type" && parent == "trk":
				typ = v
			}
			path = path[:len(path)-1]
			text.Reset()
		}
	}
	pts := trk
	if len(pts) == 0 {
		pts = rte
	}
	if len(pts) == 0 {
		return nil, ErrNoPoints
	}
	// Drop points without a time if others have one (routes may have none at all).
	timed := 0
	for _, p := range pts {
		if !p.Time.IsZero() {
			timed++
		}
	}
	if timed == 0 {
		return nil, ErrNoTimes
	}
	for _, p := range pts {
		if !p.Time.IsZero() {
			a.Samples = append(a.Samples, p)
		}
	}
	a.Sport = sportType(typ)
	a.Normalize()
	return a, nil
}

func setPointValue(s *track.Sample, name, v string) {
	if name == "time" {
		if t, err := time.Parse(time.RFC3339Nano, v); err == nil {
			s.Time = t.UTC()
		}
		return
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return
	}
	switch name {
	case "ele":
		s.Alt = f
	case "hr", "heartrate":
		s.HR = f
	case "cad", "cadence":
		s.Cad = f
	case "atemp", "temp", "wtemp":
		s.Temp = f
	case "power", "PowerInWatts":
		s.Power = f
	case "speed":
		s.Speed = f
	}
}

// sportType maps the GPX <type> (free text; Strava writes e.g. "cycling" or a number) to a sport_type.
func sportType(t string) string {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case "cycling", "biking", "ride", "road_biking", "1":
		return "Ride"
	case "mountain_biking", "mountainbikeride":
		return "MountainBikeRide"
	case "gravel_cycling", "gravelride":
		return "GravelRide"
	case "virtualride", "virtual_ride", "indoor_cycling":
		return "VirtualRide"
	case "running", "run", "9":
		return "Run"
	case "trail_running", "trailrun":
		return "TrailRun"
	case "walking", "walk", "10":
		return "Walk"
	case "hiking", "hike", "4":
		return "Hike"
	case "":
		return "Ride"
	}
	return "Workout"
}
