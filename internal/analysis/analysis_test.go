package analysis

import (
	"math"
	"testing"
)

func seconds(n int) []float64 {
	t := make([]float64, n)
	for i := range t {
		t[i] = float64(i)
	}
	return t
}

func TestPowerCurve(t *testing.T) {
	// 10 min at 200 W with 1 min at 400 W in the middle, then 5 s at 800 W.
	n := 700
	tt, p := seconds(n), make([]float64, n)
	for i := range p {
		p[i] = 200
	}
	for i := 300; i < 360; i++ {
		p[i] = 400
	}
	for i := 650; i < 655; i++ {
		p[i] = 800
	}
	c := PowerCurve(tt, p)
	if c[5].Value != 800 || c[5].Start != 650 {
		t.Fatal("5 s", c[5])
	}
	if c[60].Value != 400 || c[60].Start != 300 {
		t.Fatal("1 min", c[60])
	}
	want600 := 200 + (60*200.0+5*600)/600 // a 600 s window holding both peaks
	if math.Abs(c[600].Value-want600) > 1e-9 {
		t.Fatal("10 min", c[600].Value, want600)
	}
	if _, ok := c[720]; ok {
		t.Fatal("12 min does not fit into 700 s")
	}
	if PowerCurve(tt, make([]float64, n)) != nil {
		t.Fatal("curve without power")
	}
}

func TestPowerCurvePause(t *testing.T) {
	// 60 s at 300 W, a 30 min stop (no samples), 60 s at 300 W: the 2 min best
	// must not bridge the stop.
	tt := append(seconds(60), make([]float64, 60)...)
	p := make([]float64, 120)
	for i := range 60 {
		tt[60+i] = 1860 + float64(i)
	}
	for i := range p {
		p[i] = 300
	}
	c := PowerCurve(tt, p)
	if c[60].Value != 300 || c[120].Value >= 300 {
		t.Fatal(c[60], c[120])
	}
}

func TestDistanceBests(t *testing.T) {
	// 10 m/s for 1000 s, but 20 m/s between 300 and 400 s.
	tt := seconds(1001)
	d := make([]float64, len(tt))
	for i := 1; i < len(d); i++ {
		v := 10.0
		if i > 300 && i <= 400 {
			v = 20
		}
		d[i] = d[i-1] + v
	}
	b := DistanceBests(tt, d, []int{1000, 2000, 5000, 20000})
	if b[1000].Value != 50 || b[2000].Value != 100 || b[2000].Start != 300 {
		t.Fatal(b)
	}
	if math.Abs(b[5000].Value-400) > 1e-9 {
		t.Fatal("5 km", b[5000])
	}
	if _, ok := b[20000]; ok {
		t.Fatal("20 km in an 11 km activity")
	}
}

func TestTimeInZones(t *testing.T) {
	tt := []float64{0, 1, 2, 3, 4, 30, 31}
	hr := []float64{100, 120, 140, 160, math.NaN(), 180, 180}
	z := TimeInZones(tt, hr, Scale(HRZones, 200)) // bounds 120 140 160 180
	want := []float64{1, 1, 1, 1, 1}              // the 26 s gap and the missing value count nowhere
	for i := range want {
		if z[i] != want[i] {
			t.Fatal(z)
		}
	}
}
