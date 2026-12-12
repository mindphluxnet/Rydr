package track

import (
	"math"
	"sort"
)

// Join puts recordings of one outing together, such as a ride recorded in two
// parts after a breakdown. Between the parts nothing was recorded: the
// distance carries on where the previous part ended, so a stretch walked or
// driven in between counts neither as distance nor as moving time. Start,
// sport, device and time zone come from the earliest part.
func Join(parts ...*Activity) *Activity {
	parts = append([]*Activity(nil), parts...)
	sort.SliceStable(parts, func(i, j int) bool { return parts[i].Start.Before(parts[j].Start) })
	first := parts[0]
	out := &Activity{Start: first.Start, UTCOffset: first.UTCOffset, Sport: first.Sport, Trainer: first.Trainer,
		Name: first.Name, Device: first.Device, Totals: EmptyTotals()}
	sumOf := func(f func(Totals) float64) float64 {
		t := 0.0
		for _, p := range parts {
			v := f(p.Totals)
			if math.IsNaN(v) {
				return NaN
			}
			t += v
		}
		return t
	}
	out.Totals.Timer = sumOf(func(t Totals) float64 { return t.Timer })
	out.Totals.Distance = sumOf(func(t Totals) float64 { return t.Distance })
	out.Totals.Ascent = sumOf(func(t Totals) float64 { return t.Ascent })
	out.Totals.Descent = sumOf(func(t Totals) float64 { return t.Descent })
	out.Totals.Calories = sumOf(func(t Totals) float64 { return t.Calories })

	dist := math.NaN() // where the previous part ended
	for _, p := range parts {
		s := p.Samples
		if len(s) > 0 {
			off := 0.0
			if !math.IsNaN(dist) && !math.IsNaN(s[0].Dist) {
				off = dist - s[0].Dist
			}
			for _, x := range s {
				if len(out.Samples) > 0 && !x.Time.After(out.Samples[len(out.Samples)-1].Time) {
					continue // overlapping parts: the earlier one wins
				}
				x.Dist += off
				out.Samples = append(out.Samples, x)
			}
			if n := len(out.Samples); n > 0 && !math.IsNaN(out.Samples[n-1].Dist) {
				dist = out.Samples[n-1].Dist
			}
		}
		out.Laps = append(out.Laps, p.Laps...)
	}
	return out
}
