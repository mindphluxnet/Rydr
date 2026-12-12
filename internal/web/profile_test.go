package web

import (
	"math"
	"testing"
	"time"

	"rydr/internal/store"
)

func TestProfileValuesOfTheDay(t *testing.T) {
	day := func(m time.Month) time.Time { return time.Date(2026, m, 1, 0, 0, 0, 0, time.UTC) }
	p := profile{
		Weight: 78, MaxHR: 182,
		weights:       []store.ProfileValue{{At: day(3), Value: 82}, {At: day(6), Value: 78}},
		maxHRs:        []store.ProfileValue{{At: day(3), Value: 185}, {At: day(6), Value: math.NaN()}, {At: day(9), Value: 182}},
		maxHREstimate: 180,
	}
	for _, c := range []struct {
		at     time.Time
		weight float64
		maxHR  float64
		est    bool
	}{
		{day(1), 82, 185, false}, // before the first entry: the first entry
		{day(4), 82, 185, false},
		{day(7), 78, 180, true}, // max HR cleared: estimated
		{day(10), 78, 182, false},
	} {
		if w := p.WeightAt(c.at); w != c.weight {
			t.Errorf("%s: weight %v, want %v", c.at.Format("Jan"), w, c.weight)
		}
		if hr, est := p.MaxHRAt(c.at); hr != c.maxHR || est != c.est {
			t.Errorf("%s: max HR %v (estimated %v), want %v (%v)", c.at.Format("Jan"), hr, est, c.maxHR, c.est)
		}
	}
	// nothing entered: the current values (an estimate for the max HR)
	q := profile{MaxHR: 180, MaxHREstimated: true}
	if hr, est := q.MaxHRAt(day(5)); hr != 180 || !est {
		t.Errorf("no history: max HR %v (estimated %v)", hr, est)
	}
	if q.WeightAt(day(5)) != 0 || q.hasWeight() {
		t.Error("no history: a weight appeared")
	}
}
