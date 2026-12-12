package track

import "math"

// PerSecond resamples a channel to one value per second from the first sample.
// Each second takes the value of the latest sample at or before it; gaps longer
// than maxGap count as zero (stopped), missing values as zero.
func PerSecond(s []Sample, f func(Sample) float64) []float64 {
	if len(s) == 0 {
		return nil
	}
	t0 := s[0].Time
	n := int(s[len(s)-1].Time.Sub(t0).Seconds()) + 1
	if n <= 0 || n > 7*24*3600 {
		return nil
	}
	out := make([]float64, n)
	j := 0
	for sec := 0; sec < n; sec++ {
		for j+1 < len(s) && s[j+1].Time.Sub(t0).Seconds() <= float64(sec) {
			j++
		}
		v := f(s[j])
		if math.IsNaN(v) {
			v = 0
		}
		if j+1 < len(s) && s[j+1].Time.Sub(s[j].Time).Seconds() > maxGap {
			v = 0
		}
		out[sec] = v
	}
	return out
}

// normalizedPower: 30 s rolling mean of power, fourth power averaged, fourth root.
func normalizedPower(s []Sample) float64 {
	p := PerSecond(s, func(x Sample) float64 { return x.Power })
	const w = 30
	if len(p) < w*2 {
		return NaN
	}
	var roll, acc float64
	n := 0
	for i, v := range p {
		roll += v
		if i >= w {
			roll -= p[i-w]
		}
		if i >= w-1 {
			m := roll / w
			acc += m * m * m * m
			n++
		}
	}
	return math.Pow(acc/float64(n), 0.25)
}
