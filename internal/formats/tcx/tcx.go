// Package tcx reads Garmin Training Center files (Hausrunde writes these).
package tcx

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"math"
	"strconv"
	"strings"
	"time"

	"rydr/internal/track"
)

// ErrNoPoints: the file has no track points.
var ErrNoPoints = errors.New("tcx: no track points")

// Decode parses the first activity of a TCX file.
func Decode(data []byte) (*track.Activity, error) {
	dec := xml.NewDecoder(bytes.NewReader(bytes.TrimLeft(data, " \t\r\n\ufeff")))
	dec.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
	a := &track.Activity{Totals: track.EmptyTotals()}
	var cur *track.Sample
	var lap *track.Lap
	var lapCal float64
	var text strings.Builder
	var path []string
	activities := 0
	sport := ""
	calories := math.NaN()
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			if len(a.Samples) > 0 {
				break
			}
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			name := t.Name.Local
			path = append(path, name)
			text.Reset()
			switch name {
			case "Activity":
				activities++
				for _, at := range t.Attr {
					if at.Name.Local == "Sport" {
						sport = at.Value
					}
				}
			case "Lap":
				if activities == 1 {
					lap = &track.Lap{Elapsed: math.NaN(), Timer: math.NaN(), Distance: math.NaN()}
					lapCal = math.NaN()
					for _, at := range t.Attr {
						if at.Name.Local == "StartTime" {
							lap.Start, _ = time.Parse(time.RFC3339Nano, at.Value)
						}
					}
				}
			case "Trackpoint":
				if activities == 1 {
					s := track.NewSample(time.Time{})
					cur = &s
				}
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
			case name == "Trackpoint" && cur != nil:
				if !cur.Time.IsZero() {
					a.Samples = append(a.Samples, *cur)
				}
				cur = nil
			case cur != nil:
				setPointValue(cur, name, parent, v)
			case lap != nil && name == "Lap":
				a.Laps = append(a.Laps, *lap)
				if !math.IsNaN(lapCal) {
					if math.IsNaN(calories) {
						calories = 0
					}
					calories += lapCal
				}
				lap = nil
			case lap != nil && parent == "Lap":
				f, err := strconv.ParseFloat(v, 64)
				if err == nil {
					switch name {
					case "TotalTimeSeconds":
						lap.Timer = f
					case "DistanceMeters":
						lap.Distance = f
					case "Calories":
						lapCal = f
					}
				}
			case name == "Name" && parent == "Creator" && a.Device == "":
				a.Device = v
			}
			path = path[:len(path)-1]
			text.Reset()
		}
	}
	if len(a.Samples) == 0 {
		return nil, ErrNoPoints
	}
	switch sport {
	case "Running":
		a.Sport = "Run"
	case "Biking":
		a.Sport = "Ride"
	default:
		a.Sport = "Workout"
	}
	a.Totals.Calories = calories
	a.Normalize()
	return a, nil
}

func setPointValue(s *track.Sample, name, parent, v string) {
	if name == "Time" {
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
	case "LatitudeDegrees":
		s.Lat = f
	case "LongitudeDegrees":
		s.Lon = f
	case "AltitudeMeters":
		s.Alt = f
	case "DistanceMeters":
		s.Dist = f
	case "Value":
		if parent == "HeartRateBpm" {
			s.HR = f
		}
	case "Cadence", "RunCadence":
		s.Cad = f
	case "Speed":
		s.Speed = f
	case "Watts":
		s.Power = f
	}
}
