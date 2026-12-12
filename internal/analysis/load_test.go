package analysis

import (
	"math"
	"testing"
	"time"

	"rydr/internal/geo"
	"rydr/internal/store"
)

func day(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, time.UTC) }

func TestFTPTimeline(t *testing.T) {
	bests := []store.Best20{{Start: day(2025, 3, 1), Watts: 200}, {Start: day(2025, 6, 1), Watts: 220}}
	tests := []store.FTPTestResult{{ActivityID: 7, Start: day(2025, 9, 1), FTP: 250.2}}
	manual := []store.ProfileValue{{At: day(2025, 12, 1), Value: 240}, {At: day(2026, 2, 1), Value: math.NaN()}}
	tl := NewFTPTimeline(manual, tests, bests)
	for _, c := range []struct {
		at   time.Time
		want float64
		src  string
	}{
		{day(2025, 1, 1), 250, FTPTest},     // nothing before: the first value
		{day(2025, 3, 2), 190, FTPEstimate}, // 95 % of 200
		{day(2025, 7, 1), 209, FTPEstimate}, // 95 % of 220
		{day(2025, 9, 2), 250, FTPTest},
		{day(2025, 12, 2), 240, FTPManual},
		{day(2026, 3, 1), 209, FTPEstimate}, // cleared: the June ride is within the year
		{day(2026, 6, 2), 0, FTPNone},       // and later not
	} {
		w, src := tl.At(c.at)
		if w != c.want || src != c.src {
			t.Errorf("At(%s) = %v %s, want %v %s", c.at.Format("2006-01-02"), w, src, c.want, c.src)
		}
	}
	if ch := tl.Changes(day(2024, 12, 1), day(2024, 12, 3)); len(ch) != 1 || ch[0].Watts != 250 || ch[0].ActivityID != 7 {
		t.Fatalf("changes before the first value: %+v", ch)
	}
	ch := tl.Changes(day(2025, 8, 30), day(2025, 9, 3))
	if len(ch) != 2 || ch[1].Watts != 250 || ch[1].ActivityID != 7 {
		t.Fatalf("changes: %+v", ch)
	}
}

func TestLoad(t *testing.T) {
	hour := store.LoadInput{Sport: "Ride", MovingTime: 3600, NP: 200, AvgPower: 180}
	if l, src := Load(hour, 200, 0); math.Abs(l-100) > 1e-9 || src != LoadPower {
		t.Fatalf("one hour at FTP: %v %s", l, src)
	}
	// threshold heart rate for an hour, without power: also 100
	noPower := store.LoadInput{Sport: "Run", MovingTime: 3600, NP: math.NaN(), AvgPower: math.NaN()}
	lthr := 0.9 * 200.0
	noPower.HR = store.HRSums{Secs: 3600, Sum: lthr * 3600, Sq: lthr * lthr * 3600}
	if l, src := Load(noPower, 250, 200); math.Abs(l-100) > 1e-6 || src != LoadHR {
		t.Fatalf("one hour at threshold heart rate: %v %s", l, src)
	}
	noPower.HR = store.HRSums{}
	if l, src := Load(noPower, 250, 200); l != 60 || src != LoadEstimate {
		t.Fatalf("estimate: %v %s", l, src)
	}
}

func TestFitness(t *testing.T) {
	loads := map[time.Time]float64{}
	start := day(2026, 1, 1)
	for i := range 200 {
		loads[start.AddDate(0, 0, i)] = 50
	}
	days := Fitness(loads, start.AddDate(0, 0, 209))
	steady := days[199]
	if math.Abs(steady.Fitness-50) > 0.5 || math.Abs(steady.Fatigue-50) > 0.01 {
		t.Fatalf("steady state: %+v", steady)
	}
	rest := days[len(days)-1] // ten days off: fatigue falls faster than fitness
	if rest.Form() <= 0 || rest.Fitness >= steady.Fitness {
		t.Fatalf("after rest: %+v form %v", rest, rest.Form())
	}
}

// loop is a square of side metres around (lat, lon), started at a corner.
func loop(lat, lon, side float64, reverse bool, jitter float64) []geo.Point {
	dLat := side / 111320
	dLon := side / (111320 * math.Cos(lat*math.Pi/180))
	corners := [][2]float64{{0, 0}, {1, 0}, {1, 1}, {0, 1}, {0, 0}}
	if reverse {
		corners = [][2]float64{{0, 0}, {0, 1}, {1, 1}, {1, 0}, {0, 0}}
	}
	var pts []geo.Point
	for i := 0; i+1 < len(corners); i++ {
		for k := range 20 {
			f := float64(k) / 20
			j := jitter * math.Sin(float64(i*20+k)) / 111320
			pts = append(pts, geo.Point{
				Lat: lat + dLat*(corners[i][0]+f*(corners[i+1][0]-corners[i][0])) + j,
				Lon: lon + dLon*(corners[i][1]+f*(corners[i+1][1]-corners[i][1])),
			})
		}
	}
	return append(pts, pts[0])
}

func TestSameRoute(t *testing.T) {
	a := newFingerprint(geo.EncodePolyline(loop(52, 8, 2000, false, 0)))
	b := newFingerprint(geo.EncodePolyline(loop(52, 8, 2000, false, 8))) // GPS noise
	c := newFingerprint(geo.EncodePolyline(loop(52, 8, 2000, true, 0)))  // the other way round
	d := newFingerprint(geo.EncodePolyline(loop(52.004, 8, 2000, false, 0)))
	if !sameRoute(a, b) {
		t.Fatal("same loop not recognised")
	}
	if sameRoute(a, c) {
		t.Fatal("the loop the other way round taken for the same")
	}
	if sameRoute(a, d) {
		t.Fatal("a loop 450 m away taken for the same")
	}
}

func TestFindPasses(t *testing.T) {
	// two laps of a 1 km square at 5 m/s, one sample per second
	sq := loop(52, 8, 250, false, 0)
	var lat, lon, tm, hr []float64
	sec := 0.0
	for lap := range 2 {
		for i := range sq {
			if lap > 0 && i == 0 {
				continue
			}
			if i > 0 {
				// fill the 12.5 m between the points with 2.5 samples
				a, b := sq[i-1], sq[i]
				for k := 1; k <= 2; k++ {
					f := float64(k) / 3
					lat, lon = append(lat, a.Lat+f*(b.Lat-a.Lat)), append(lon, a.Lon+f*(b.Lon-a.Lon))
					sec++
					tm, hr = append(tm, sec), append(hr, 140)
				}
			}
			lat, lon = append(lat, sq[i].Lat), append(lon, sq[i].Lon)
			sec++
			tm, hr = append(tm, sec), append(hr, 140)
		}
	}
	s := &store.Streams{N: len(tm), Channels: map[string][]float64{"lat": lat, "lon": lon, "time": tm, "hr": hr}}
	// the segment: the second side of the square
	seg := []geo.Point{sq[20], sq[30], sq[40]}
	passes := FindPasses(seg, 250, s)
	if len(passes) != 2 {
		t.Fatalf("passes: %+v", passes)
	}
	for _, p := range passes {
		if p.Secs < 55 || p.Secs > 65 || p.AvgHR != 140 {
			t.Errorf("pass: %+v", p)
		}
	}
	// a segment the track does not follow
	off := []geo.Point{sq[20], {Lat: sq[30].Lat + 0.001, Lon: sq[30].Lon}, sq[40]}
	if p := FindPasses(off, 250, s); len(p) != 0 {
		t.Fatalf("passes over a segment off the track: %+v", p)
	}
}
