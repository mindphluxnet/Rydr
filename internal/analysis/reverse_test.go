package analysis

import (
	"testing"

	"rydr/internal/geo"
	"rydr/internal/store"
)

// track samples points every second, two per piece between points.
func trackOf(pts []geo.Point) *store.Streams {
	var lat, lon, tm []float64
	for i, p := range pts {
		if i > 0 {
			a := pts[i-1]
			for k := 1; k <= 2; k++ {
				f := float64(k) / 3
				lat, lon = append(lat, a.Lat+f*(p.Lat-a.Lat)), append(lon, a.Lon+f*(p.Lon-a.Lon))
				tm = append(tm, float64(len(tm)))
			}
		}
		lat, lon = append(lat, p.Lat), append(lon, p.Lon)
		tm = append(tm, float64(len(tm)))
	}
	return &store.Streams{N: len(tm), Channels: map[string][]float64{"lat": lat, "lon": lon, "time": tm}}
}

func TestFindPassesDirection(t *testing.T) {
	// a straight road of 1 km north, ridden up and back down
	var up []geo.Point
	for i := range 81 {
		up = append(up, geo.Point{Lat: 52 + float64(i)*12.5/111320, Lon: 8})
	}
	seg := []geo.Point{up[20], up[40], up[60]} // 500 m in the middle
	down := make([]geo.Point, len(up))
	for i := range up {
		down[i] = up[len(up)-1-i]
	}
	if p := FindPasses(seg, 500, trackOf(up)); len(p) != 1 {
		t.Errorf("up: %d passes", len(p))
	}
	if p := FindPasses(seg, 500, trackOf(down)); len(p) != 0 {
		t.Errorf("down: %d passes, want none", len(p))
	}
	if p := FindPasses(seg, 500, trackOf(append(append([]geo.Point{}, up...), down[1:]...))); len(p) != 1 {
		t.Errorf("up and down: %d passes, want one", len(p))
	}
}
