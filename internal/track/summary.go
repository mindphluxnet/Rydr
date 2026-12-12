package track

import (
	"math"
	"sort"
)

// Summary holds the metrics shown for an activity. Missing values are NaN.
type Summary struct {
	Distance    float64 // m
	MovingTime  float64 // s
	ElapsedTime float64 // s
	Ascent      float64 // m
	Descent     float64 // m
	AvgSpeed    float64 // m/s, over moving time
	MaxSpeed    float64
	AvgHR       float64
	MaxHR       float64
	AvgCadence  float64 // without zeros (coasting)
	AvgPower    float64 // with zeros, over moving time
	MaxPower    float64
	NP          float64 // normalized power
	WorkKJ      float64
	Calories    float64
	AvgTemp     float64
}

// MovingThreshold is the speed (m/s) above which an activity counts as moving.
func MovingThreshold(sport string) float64 {
	if Family(sport) == "ride" {
		return 1.0
	}
	return 0.4
}

// maxGap is the longest interval (s) between samples that still counts towards
// averages; longer gaps are pauses or recording dropouts.
const maxGap = 10.0

// Summarize computes the metrics. Device totals win where they are more
// reliable (distance, barometric ascent, calories).
func (a *Activity) Summarize() Summary {
	s := a.Samples
	sum := Summary{
		Distance: NaN, MovingTime: NaN, ElapsedTime: NaN, Ascent: NaN, Descent: NaN, AvgSpeed: NaN, MaxSpeed: NaN,
		AvgHR: NaN, MaxHR: NaN, AvgCadence: NaN, AvgPower: NaN, MaxPower: NaN, NP: NaN, WorkKJ: NaN, Calories: NaN, AvgTemp: NaN,
	}
	t := a.Totals
	if len(s) < 2 {
		sum.Distance, sum.ElapsedTime, sum.MovingTime = t.Distance, t.Elapsed, t.Timer
		sum.Ascent, sum.Descent, sum.Calories = t.Ascent, t.Descent, t.Calories
		if sum.MovingTime > 0 && sum.Distance > 0 {
			sum.AvgSpeed = sum.Distance / sum.MovingTime
		}
		return sum
	}

	sum.ElapsedTime = s[len(s)-1].Time.Sub(s[0].Time).Seconds()
	sum.Distance = s[len(s)-1].Dist - s[0].Dist
	if !math.IsNaN(t.Distance) && t.Distance > 0 {
		sum.Distance = t.Distance
	}

	moving := movingMask(s, MovingThreshold(a.Sport))
	var mt, hrSum, hrT, cadSum, cadT, pSum, pT, work, tempSum, tempN float64
	for i := 1; i < len(s); i++ {
		dt := s[i].Time.Sub(s[i-1].Time).Seconds()
		if !moving[i] || dt <= 0 {
			continue
		}
		mt += dt
		if dt > maxGap {
			continue
		}
		x := s[i]
		if !math.IsNaN(x.HR) && x.HR > 0 {
			hrSum += x.HR * dt
			hrT += dt
		}
		if !math.IsNaN(x.Cad) && x.Cad > 0 {
			cadSum += x.Cad * dt
			cadT += dt
		}
		if !math.IsNaN(x.Power) {
			pSum += x.Power * dt
			pT += dt
			work += x.Power * dt
		}
	}
	for _, x := range s {
		if !math.IsNaN(x.Temp) {
			tempSum += x.Temp
			tempN++
		}
	}
	sum.MovingTime = mt
	if mt == 0 && !math.IsNaN(t.Timer) {
		sum.MovingTime = t.Timer
	}
	if sum.MovingTime > 0 && sum.Distance > 0 {
		sum.AvgSpeed = sum.Distance / sum.MovingTime
	}
	if hrT > 0 {
		sum.AvgHR = hrSum / hrT
	}
	if cadT > 0 {
		sum.AvgCadence = cadSum / cadT
	}
	if pT > 0 {
		sum.AvgPower = pSum / pT
		sum.WorkKJ = work / 1000
		sum.NP = normalizedPower(s)
	}
	if tempN > 0 {
		sum.AvgTemp = tempSum / tempN
	}
	sum.MaxHR = maxOf(s, func(x Sample) float64 { return x.HR }, 250)
	sum.MaxPower = maxOf(s, func(x Sample) float64 { return x.Power }, 3000)
	sum.MaxSpeed = maxSpeed(s)

	if !math.IsNaN(t.Ascent) {
		sum.Ascent, sum.Descent = t.Ascent, t.Descent
	} else {
		sum.Ascent, sum.Descent = climb(s)
	}
	sum.Calories = t.Calories
	if math.IsNaN(sum.Calories) && !math.IsNaN(sum.WorkKJ) {
		// Mechanical work in kJ is roughly the burned kcal at ~24 % efficiency.
		sum.Calories = sum.WorkKJ
	}
	return sum
}

// movingMask marks samples whose preceding interval counts as moving.
func movingMask(s []Sample, threshold float64) []bool {
	m := make([]bool, len(s))
	for i := 1; i < len(s); i++ {
		dt := s[i].Time.Sub(s[i-1].Time).Seconds()
		if dt <= 0 {
			continue
		}
		v := (s[i].Dist - s[i-1].Dist) / dt
		switch {
		case !math.IsNaN(v) && (v > 0 || dt > maxGap):
			m[i] = v >= threshold
		case !math.IsNaN(s[i].Speed):
			m[i] = s[i].Speed >= threshold
		default:
			// No distance and no speed: pedalling or power means moving.
			m[i] = (s[i].Power > 0 || s[i].Cad > 0) && dt <= maxGap
		}
		if !m[i] && dt <= maxGap && (s[i].Power > 0 || s[i].Cad > 0) && math.IsNaN(s[i].Lat) {
			m[i] = true // indoor: the wheel may not report speed
		}
	}
	return m
}

func maxOf(s []Sample, f func(Sample) float64, limit float64) float64 {
	m := NaN
	for _, x := range s {
		v := f(x)
		if !math.IsNaN(v) && v <= limit && (math.IsNaN(m) || v > m) {
			m = v
		}
	}
	return m
}

// maxSpeed takes the maximum of a 3-sample median to ignore single GPS spikes.
func maxSpeed(s []Sample) float64 {
	m := NaN
	for i := 1; i+1 < len(s); i++ {
		v := []float64{s[i-1].Speed, s[i].Speed, s[i+1].Speed}
		if math.IsNaN(v[0]) || math.IsNaN(v[1]) || math.IsNaN(v[2]) {
			continue
		}
		sort.Float64s(v)
		if v[1] < 50 && (math.IsNaN(m) || v[1] > m) {
			m = v[1]
		}
	}
	return m
}

// climb sums ascent and descent of the smoothed altitude with a small hysteresis,
// so GPS noise does not add up to phantom metres.
func climb(s []Sample) (up, down float64) {
	alt := make([]float64, 0, len(s))
	for _, x := range s {
		if !math.IsNaN(x.Alt) {
			alt = append(alt, x.Alt)
		}
	}
	if len(alt) < 2 {
		return NaN, NaN
	}
	sm := make([]float64, len(alt))
	const w = 5
	for i := range alt {
		a, b := max(0, i-w), min(len(alt)-1, i+w)
		t := 0.0
		for j := a; j <= b; j++ {
			t += alt[j]
		}
		sm[i] = t / float64(b-a+1)
	}
	// Tuned against Strava on GPX and TCX recordings: 0.5 m after a ±5-sample
	// moving average matches within a few percent (2 m lost 13 %).
	const hyst = 0.5
	ref := sm[0]
	for _, v := range sm[1:] {
		if d := v - ref; d >= hyst {
			up += d
			ref = v
		} else if d <= -hyst {
			down -= d
			ref = v
		}
	}
	return up, down
}
