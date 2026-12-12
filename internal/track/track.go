// Package track holds the format-independent representation of a recorded
// activity and computes its summary metrics.
package track

import (
	"math"
	"time"
)

// NaN marks a missing value in a Sample.
var NaN = math.NaN()

// Sample is one recorded point. Missing values are NaN.
type Sample struct {
	Time  time.Time
	Lat   float64 // degrees
	Lon   float64 // degrees
	Alt   float64 // metres
	Dist  float64 // cumulative metres, as recorded by the device
	Speed float64 // m/s
	HR    float64 // bpm
	Cad   float64 // rpm
	Power float64 // W
	Temp  float64 // °C
}

// NewSample returns a sample with every value missing.
func NewSample(t time.Time) Sample {
	return Sample{Time: t, Lat: NaN, Lon: NaN, Alt: NaN, Dist: NaN, Speed: NaN, HR: NaN, Cad: NaN, Power: NaN, Temp: NaN}
}

// HasPos reports whether the sample has a usable position.
func (s Sample) HasPos() bool {
	return !math.IsNaN(s.Lat) && !math.IsNaN(s.Lon) && !(s.Lat == 0 && s.Lon == 0)
}

// Lap is a lap as written by the recording device. Missing values are NaN.
type Lap struct {
	Start    time.Time
	Elapsed  float64 // s
	Timer    float64 // s
	Distance float64 // m
}

// Totals are summary values the device wrote itself (FIT session, TCX lap sums).
// They are preferred over computed values where devices know better, e.g. a
// barometric ascent. Missing values are NaN.
type Totals struct {
	Elapsed  float64
	Timer    float64
	Distance float64
	Ascent   float64
	Descent  float64
	Calories float64
}

// EmptyTotals returns totals with every value missing.
func EmptyTotals() Totals {
	return Totals{NaN, NaN, NaN, NaN, NaN, NaN}
}

// Activity is a parsed recording.
type Activity struct {
	Start     time.Time
	UTCOffset *int   // seconds east of UTC if the file says so (FIT local_timestamp)
	Sport     string // Strava sport_type name, e.g. "Ride", "VirtualRide", "Run"
	Trainer   bool   // indoor / on a trainer
	Name      string // name from the file, often generic; may be empty
	Device    string
	Samples   []Sample
	Laps      []Lap
	Totals    Totals
}

// HasGPS reports whether enough samples carry a position to draw a map.
func (a *Activity) HasGPS() bool {
	n := 0
	for _, s := range a.Samples {
		if s.HasPos() {
			n++
			if n >= 2 {
				return true
			}
		}
	}
	return false
}

// Sport families: activities of the same family can be duplicates of each other.
func Family(sport string) string {
	switch sport {
	case "Ride", "VirtualRide", "MountainBikeRide", "GravelRide", "EBikeRide", "EMountainBikeRide", "Velomobile", "Handcycle":
		return "ride"
	case "Run", "VirtualRun", "TrailRun":
		return "run"
	case "Walk", "Hike":
		return "walk"
	}
	return sport
}
