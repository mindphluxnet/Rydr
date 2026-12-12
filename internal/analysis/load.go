package analysis

import (
	"math"
	"sort"
	"time"

	"rydr/internal/store"
	"rydr/internal/track"
)

// ---- FTP over time ---------------------------------------------------------------

// FTP sources.
const (
	FTPNone     = ""
	FTPManual   = "manual"   // entered in the profile
	FTPTest     = "test"     // from a ramp or 20-minute test
	FTPEstimate = "estimate" // 95 % of the best 20 minutes of the year before
)

// FTPPoint is the FTP in force from At on.
type FTPPoint struct {
	At         time.Time
	Watts      float64
	Source     string
	ActivityID int64 // the test or the 20 minutes it comes from
}

// FTPTimeline answers which FTP applied at a given time. Values entered in
// the profile and FTP tests apply until the next one; before the first, and
// after a profile value was cleared, the FTP is estimated from the best 20
// minutes of the 365 days before. Without anything to estimate from, the
// first value also applies to the time before it.
type FTPTimeline struct {
	set   []FTPPoint // manual values and tests, by time; Watts NaN = estimate again
	bests []store.Best20
}

// NewFTPTimeline builds the timeline from the profile history, the tests and
// the best 20 minutes of every activity (all sorted by time).
func NewFTPTimeline(manual []store.ProfileValue, tests []store.FTPTestResult, bests []store.Best20) *FTPTimeline {
	t := &FTPTimeline{bests: bests}
	for _, m := range manual {
		t.set = append(t.set, FTPPoint{At: m.At, Watts: m.Value, Source: FTPManual})
	}
	for _, x := range tests {
		t.set = append(t.set, FTPPoint{At: x.Start, Watts: math.Round(x.FTP), Source: FTPTest, ActivityID: x.ActivityID})
	}
	sort.SliceStable(t.set, func(i, j int) bool { return t.set[i].At.Before(t.set[j].At) })
	return t
}

// At returns the FTP in force at time at (0 if unknown) and where it comes from.
func (t *FTPTimeline) At(at time.Time) (float64, string) {
	i := sort.Search(len(t.set), func(i int) bool { return t.set[i].At.After(at) })
	if i > 0 && !math.IsNaN(t.set[i-1].Watts) {
		return t.set[i-1].Watts, t.set[i-1].Source
	}
	if w := t.estimate(at); w > 0 {
		return w, FTPEstimate
	}
	if i == 0 {
		// before the first known value and nothing to estimate from: the first one
		for _, p := range t.set {
			if !math.IsNaN(p.Watts) {
				return p.Watts, p.Source
			}
		}
	}
	return 0, FTPNone
}

// estimate is 95 % of the best 20 minutes in the year up to (not including) at.
func (t *FTPTimeline) estimate(at time.Time) float64 {
	from := at.AddDate(-1, 0, 0)
	i := sort.Search(len(t.bests), func(i int) bool { return !t.bests[i].Start.Before(from) })
	best := 0.0
	for ; i < len(t.bests) && t.bests[i].Start.Before(at); i++ {
		best = math.Max(best, t.bests[i].Watts)
	}
	return math.Round(best * 0.95)
}

// Changes returns the FTP each time it changed between from and to, sampled
// daily for the estimate.
func (t *FTPTimeline) Changes(from, to time.Time) []FTPPoint {
	var out []FTPPoint
	last := -1.0
	for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
		// the end of the day, so a test that day counts
		w, src := t.At(d.Add(24*time.Hour - time.Second))
		if w != last {
			p := FTPPoint{At: d, Watts: w, Source: src}
			if src == FTPTest || src == FTPManual {
				i := sort.Search(len(t.set), func(i int) bool { return t.set[i].At.After(d.Add(24*time.Hour - time.Second)) })
				if i > 0 {
					p.At, p.ActivityID = t.set[i-1].At, t.set[i-1].ActivityID
				} else { // the first value, applied backwards
					for _, x := range t.set {
						if !math.IsNaN(x.Watts) {
							p.ActivityID = x.ActivityID
							break
						}
					}
				}
				if p.At.Before(from) {
					p.At = from
				}
			}
			out = append(out, p)
			last = w
		}
	}
	return out
}

// ---- training load -----------------------------------------------------------------

// Load sources.
const (
	LoadPower    = "power"
	LoadHR       = "hr"
	LoadEstimate = "estimate"
)

// restHR is the resting heart rate assumed for the heart rate load.
const restHR = 60

// estimatedPerHour is the load of one hour without power or heart rate, by family.
var estimatedPerHour = map[string]float64{"ride": 45, "run": 60, "walk": 25, "swim": 50}

// Load is the training load of an activity in TSS-like points: one hour at
// the threshold is 100. From power if an FTP is known, else from heart rate
// against the threshold heart rate (90 % of the maximum), else estimated from
// the duration.
func Load(in store.LoadInput, ftp, maxHR float64) (float64, string) {
	secs := in.MovingTime
	if math.IsNaN(secs) || secs <= 0 {
		return 0, ""
	}
	np := in.NP
	if math.IsNaN(np) || np <= 0 {
		np = in.AvgPower
	}
	if ftp > 0 && !math.IsNaN(np) && np > 0 {
		f := np / ftp
		return secs / 36 * f * f, LoadPower
	}
	if maxHR > 0 && in.HR.Secs >= secs/2 {
		// Σ dt·((hr − rest)/(lthr − rest))², from the stored sums of hr and hr²
		lthr := 0.9 * maxHR
		d := lthr - restHR
		sq := in.HR.Sq - 2*restHR*in.HR.Sum + restHR*restHR*in.HR.Secs
		// heart rate samples cover part of the moving time: scale up
		return math.Max(0, sq/(d*d)) / 36 * secs / in.HR.Secs, LoadHR
	}
	per, ok := estimatedPerHour[track.Family(in.Sport)]
	if !ok {
		per = 40
	}
	if in.Sport == "EBikeRide" || in.Sport == "EMountainBikeRide" {
		per = 30
	}
	return secs / 3600 * per, LoadEstimate
}

// HRSums adds up heart rate over the moving samples, the input of the heart
// rate load.
func HRSums(t, hr, speed []float64, moving float64) store.HRSums {
	var s store.HRSums
	for i := 1; i < len(t); i++ {
		dt := t[i] - t[i-1]
		h := hr[i]
		if dt <= 0 || dt > maxGap || math.IsNaN(h) || h <= 0 {
			continue
		}
		if speed != nil && !math.IsNaN(speed[i]) && speed[i] < moving {
			continue // standing
		}
		s.Secs += dt
		s.Sum += h * dt
		s.Sq += h * h * dt
	}
	return s
}

// ---- fitness and form --------------------------------------------------------------

// Day is the state of one day.
type Day struct {
	Date    time.Time // local midnight, as UTC
	Load    float64
	Fitness float64 // 42-day average load (chronic)
	Fatigue float64 // 7-day average load (acute)
}

// Form is fitness minus fatigue: negative while training hard, positive when rested.
func (d Day) Form() float64 { return d.Fitness - d.Fatigue }

// Fitness turns daily loads into fitness and fatigue, from the first day with
// load up to and including today.
func Fitness(loads map[time.Time]float64, today time.Time) []Day {
	if len(loads) == 0 {
		return nil
	}
	first := today
	for d := range loads {
		if d.Before(first) {
			first = d
		}
	}
	var out []Day
	var ctl, atl float64
	kc, ka := 1-math.Exp(-1.0/42), 1-math.Exp(-1.0/7)
	for d := first; !d.After(today); d = d.AddDate(0, 0, 1) {
		l := loads[d]
		ctl += (l - ctl) * kc
		atl += (l - atl) * ka
		out = append(out, Day{Date: d, Load: l, Fitness: ctl, Fatigue: atl})
	}
	return out
}

// DayOf is the local calendar day of a wall time given as UTC.
func DayOf(local time.Time) time.Time {
	return time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.UTC)
}
