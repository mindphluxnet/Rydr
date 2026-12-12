// Package analysis derives what makes progress visible from an activity's
// streams: the power curve (best average power for fixed durations), best
// times over fixed distances, and time in heart rate and power zones.
package analysis

import (
	"math"
	"slices"
)

// maxGap is the longest pause between samples that still counts as moving on;
// a longer gap counts as stopped (zero power, no time in a zone).
const maxGap = 10.0

// Durations of the power curve in seconds.
var Durations = []int{1, 2, 3, 5, 10, 15, 20, 30, 45, 60, 90, 120, 180, 240, 300, 360, 480, 600, 720, 900, 1200,
	1500, 1800, 2400, 2700, 3600, 4500, 5400, 7200, 9000, 10800, 14400, 18000}

// KeyDurations are the ones shown as records and badges.
var KeyDurations = []int{5, 60, 300, 1200, 3600}

// RideDistances and RunDistances are the distances of best times, in meters.
var (
	RideDistances = []int{5000, 10000, 20000, 30000, 40000, 50000, 80000, 100000, 160000}
	RunDistances  = []int{400, 1000, 1609, 5000, 10000, 15000, 21097, 30000, 42195}
)

// Best is the best effort over a duration or distance: the value (watts, or
// seconds for a distance) and where it starts, in seconds from the start.
type Best struct {
	Value float64
	Start float64
}

// perSecond resamples v (sampled at times t, seconds from the start) to one
// value per second, holding each value until the next sample. Gaps longer than
// maxGap and missing values count as zero.
func perSecond(t, v []float64) []float64 {
	if len(t) == 0 || len(t) != len(v) {
		return nil
	}
	n := int(t[len(t)-1]) + 1
	if n <= 0 || n > 7*24*3600 {
		return nil
	}
	out := make([]float64, n)
	j := 0
	for sec := range n {
		for j+1 < len(t) && t[j+1] <= float64(sec) {
			j++
		}
		x := v[j]
		if math.IsNaN(x) || (j+1 < len(t) && t[j+1]-t[j] > maxGap) {
			x = 0
		}
		out[sec] = x
	}
	return out
}

// PowerCurve returns the best average power for each of Durations that fits
// into the activity. Nil without power data.
func PowerCurve(t, power []float64) map[int]Best {
	if !slices.ContainsFunc(power, func(p float64) bool { return p > 0 }) {
		return nil
	}
	p := perSecond(t, power)
	if p == nil {
		return nil
	}
	// prefix sums: the mean over [i, i+d) is (sum[i+d]-sum[i])/d
	sum := make([]float64, len(p)+1)
	for i, x := range p {
		sum[i+1] = sum[i] + x
	}
	out := map[int]Best{}
	for _, d := range Durations {
		if d > len(p) {
			break
		}
		best, at := -1.0, 0
		for i := 0; i+d <= len(p); i++ {
			if m := sum[i+d] - sum[i]; m > best {
				best, at = m, i
			}
		}
		if best > 0 {
			out[d] = Best{Value: best / float64(d), Start: float64(at)}
		}
	}
	return out
}

// DistanceBests returns the shortest time for each target distance (meters)
// that the activity covers, from cumulative distance dist at times t. The time
// includes stops, as on a stopwatch.
func DistanceBests(t, dist []float64, targets []int) map[int]Best {
	// valid, non-decreasing samples only
	var ts, ds []float64
	for i := range t {
		if i >= len(dist) || math.IsNaN(dist[i]) || math.IsNaN(t[i]) {
			continue
		}
		if len(ds) > 0 && dist[i] < ds[len(ds)-1] {
			continue
		}
		ts, ds = append(ts, t[i]), append(ds, dist[i])
	}
	out := map[int]Best{}
	if len(ds) < 2 {
		return out
	}
	total := ds[len(ds)-1] - ds[0]
	for _, target := range targets {
		D := float64(target)
		if D > total {
			continue
		}
		best, start := math.Inf(1), 0.0
		j := 0
		for i := 1; i < len(ds); i++ {
			want := ds[i] - D // the effort starts where the distance was want
			if want < ds[0] {
				continue
			}
			for j+1 < i && ds[j+1] <= want {
				j++
			}
			// interpolate the start time between samples j and j+1
			st := ts[j]
			if ds[j+1] > ds[j] {
				st += (want - ds[j]) / (ds[j+1] - ds[j]) * (ts[j+1] - ts[j])
			}
			if d := ts[i] - st; d > 0 && d < best {
				best, start = d, st
			}
		}
		if !math.IsInf(best, 1) {
			out[target] = Best{Value: best, Start: start}
		}
	}
	return out
}

// Zone bounds as fractions: power of FTP (Coggan, 7 zones), heart rate of the
// maximum heart rate (5 zones).
var (
	PowerZones = []float64{0.55, 0.75, 0.90, 1.05, 1.20, 1.50}
	HRZones    = []float64{0.60, 0.70, 0.80, 0.90}
)

// TimeInZones returns the seconds spent in each zone. bounds are the upper
// limits of all zones but the last, already scaled (watts or bpm). Each sample
// counts until the next one, at most maxGap; samples without a value count nowhere.
func TimeInZones(t, v []float64, bounds []float64) []float64 {
	out := make([]float64, len(bounds)+1)
	for i := 0; i+1 < len(t) && i < len(v); i++ {
		x := v[i]
		dt := t[i+1] - t[i]
		if math.IsNaN(x) || x <= 0 || dt <= 0 || dt > maxGap {
			continue
		}
		z, _ := slices.BinarySearch(bounds, x)
		if z < len(bounds) && bounds[z] == x {
			z++ // a value on a bound belongs to the upper zone
		}
		out[z] += dt
	}
	return out
}

// Scale multiplies zone fractions by a reference (FTP or maximum heart rate).
func Scale(fractions []float64, ref float64) []float64 {
	out := make([]float64, len(fractions))
	for i, f := range fractions {
		out[i] = f * ref
	}
	return out
}
