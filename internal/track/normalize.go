package track

import (
	"math"
	"sort"

	"rydr/internal/geo"
)

// Normalize sorts the samples, merges samples with the same timestamp and
// fills in derived channels: cumulative distance where the device recorded
// none, and speed where it is missing. Parsers call it before returning.
func (a *Activity) Normalize() {
	s := a.Samples
	sort.SliceStable(s, func(i, j int) bool { return s[i].Time.Before(s[j].Time) })

	// Merge samples with identical timestamps: later values win, missing ones don't overwrite.
	out := s[:0]
	for _, x := range s {
		if n := len(out); n > 0 && out[n-1].Time.Equal(x.Time) {
			merge(&out[n-1], x)
			continue
		}
		out = append(out, x)
	}
	a.Samples = out
	if len(out) == 0 {
		return
	}
	if a.Sport == "VirtualRide" || a.Sport == "VirtualRun" || (!a.HasGPS() && (Family(a.Sport) == "ride" || Family(a.Sport) == "run")) {
		a.Trainer = true
	}
	fillDistance(out)
	fillSpeed(out)
	if a.Start.IsZero() {
		a.Start = out[0].Time
	}
}

func merge(dst *Sample, src Sample) {
	set := func(d *float64, v float64) {
		if !math.IsNaN(v) {
			*d = v
		}
	}
	set(&dst.Lat, src.Lat)
	set(&dst.Lon, src.Lon)
	set(&dst.Alt, src.Alt)
	set(&dst.Dist, src.Dist)
	set(&dst.Speed, src.Speed)
	set(&dst.HR, src.HR)
	set(&dst.Cad, src.Cad)
	set(&dst.Power, src.Power)
	set(&dst.Temp, src.Temp)
}

// fillDistance makes Dist a complete, non-decreasing series starting at the
// first recorded value. Without device distances it is computed from positions.
func fillDistance(s []Sample) {
	withDist := 0
	for _, x := range s {
		if !math.IsNaN(x.Dist) {
			withDist++
		}
	}
	if withDist < len(s)/2 {
		// Compute from positions; samples without a position keep the last distance.
		d := 0.0
		var last *geo.Point
		for i := range s {
			if s[i].HasPos() {
				p := geo.Point{Lat: s[i].Lat, Lon: s[i].Lon}
				if last != nil {
					d += geo.Distance(*last, p)
				}
				last = &p
			}
			s[i].Dist = d
		}
		if last == nil {
			// No positions either: integrate the speed channel (indoor rides).
			d = 0
			for i := range s {
				if i > 0 && !math.IsNaN(s[i].Speed) {
					dt := s[i].Time.Sub(s[i-1].Time).Seconds()
					if dt > 0 && dt <= 10 {
						d += s[i].Speed * dt
					}
				}
				s[i].Dist = d
			}
		}
		return
	}
	// Device distances: carry the last value over gaps and never go backwards.
	prev := math.NaN()
	for i := range s {
		if math.IsNaN(s[i].Dist) || (!math.IsNaN(prev) && s[i].Dist < prev) {
			s[i].Dist = prev
		}
		prev = s[i].Dist
	}
	first := 0.0
	for _, x := range s {
		if !math.IsNaN(x.Dist) {
			first = x.Dist
			break
		}
	}
	for i := range s {
		if math.IsNaN(s[i].Dist) {
			s[i].Dist = first
		}
	}
}

// fillSpeed derives speed from distance over a few samples where the device recorded none.
func fillSpeed(s []Sample) {
	missing := 0
	for _, x := range s {
		if math.IsNaN(x.Speed) {
			missing++
		}
	}
	if missing < len(s)/2 {
		return
	}
	const k = 2
	for i := range s {
		a, b := max(0, i-k), min(len(s)-1, i+k)
		dt := s[b].Time.Sub(s[a].Time).Seconds()
		if dt > 0 && dt <= 30 {
			s[i].Speed = (s[b].Dist - s[a].Dist) / dt
		} else {
			s[i].Speed = 0
		}
	}
}
