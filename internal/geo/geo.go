// Package geo has small geographic helpers: distances, line simplification and
// the encoded polyline format (the one Google and Strava use).
package geo

import (
	"math"
	"strings"
)

const earthRadius = 6371008.8 // metres, mean radius

// Point is a position in degrees.
type Point struct{ Lat, Lon float64 }

// Distance returns the great-circle distance in metres.
func Distance(a, b Point) float64 {
	la1, la2 := a.Lat*math.Pi/180, b.Lat*math.Pi/180
	dLat := la2 - la1
	dLon := (b.Lon - a.Lon) * math.Pi / 180
	h := math.Sin(dLat/2)*math.Sin(dLat/2) + math.Cos(la1)*math.Cos(la2)*math.Sin(dLon/2)*math.Sin(dLon/2)
	return 2 * earthRadius * math.Asin(math.Min(1, math.Sqrt(h)))
}

// Simplify reduces a line with the Douglas-Peucker algorithm; tolerance in metres.
func Simplify(pts []Point, tolerance float64) []Point {
	if len(pts) < 3 {
		return append([]Point(nil), pts...)
	}
	// Work in a local metric projection around the first point.
	lat0 := pts[0].Lat * math.Pi / 180
	kx := math.Cos(lat0) * earthRadius * math.Pi / 180
	ky := earthRadius * math.Pi / 180
	xy := make([][2]float64, len(pts))
	for i, p := range pts {
		xy[i] = [2]float64{(p.Lon - pts[0].Lon) * kx, (p.Lat - pts[0].Lat) * ky}
	}
	keep := make([]bool, len(pts))
	keep[0], keep[len(pts)-1] = true, true
	type span struct{ a, b int }
	stack := []span{{0, len(pts) - 1}}
	t2 := tolerance * tolerance
	for len(stack) > 0 {
		s := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		best, bestD := -1, t2
		for i := s.a + 1; i < s.b; i++ {
			if d := segDist2(xy[i], xy[s.a], xy[s.b]); d > bestD {
				best, bestD = i, d
			}
		}
		if best >= 0 {
			keep[best] = true
			stack = append(stack, span{s.a, best}, span{best, s.b})
		}
	}
	out := make([]Point, 0, 64)
	for i, k := range keep {
		if k {
			out = append(out, pts[i])
		}
	}
	return out
}

// SimplifyTo raises the tolerance until at most max points remain.
func SimplifyTo(pts []Point, max int) []Point {
	tol := 2.0
	out := Simplify(pts, tol)
	for len(out) > max && tol < 1e6 {
		tol *= 1.6
		out = Simplify(pts, tol)
	}
	return out
}

func segDist2(p, a, b [2]float64) float64 {
	dx, dy := b[0]-a[0], b[1]-a[1]
	l2 := dx*dx + dy*dy
	t := 0.0
	if l2 > 0 {
		t = math.Max(0, math.Min(1, ((p[0]-a[0])*dx+(p[1]-a[1])*dy)/l2))
	}
	ex, ey := a[0]+t*dx-p[0], a[1]+t*dy-p[1]
	return ex*ex + ey*ey
}

// EncodePolyline encodes points with 5 decimal places.
func EncodePolyline(pts []Point) string {
	var sb strings.Builder
	var pLat, pLon int64
	for _, p := range pts {
		lat, lon := int64(math.Round(p.Lat*1e5)), int64(math.Round(p.Lon*1e5))
		encodeValue(&sb, lat-pLat)
		encodeValue(&sb, lon-pLon)
		pLat, pLon = lat, lon
	}
	return sb.String()
}

func encodeValue(sb *strings.Builder, v int64) {
	u := uint64(v) << 1
	if v < 0 {
		u = ^u
	}
	for u >= 0x20 {
		sb.WriteByte(byte((0x20 | (u & 0x1f)) + 63))
		u >>= 5
	}
	sb.WriteByte(byte(u + 63))
}

// DecodePolyline is the inverse of EncodePolyline. Broken input ends the line early.
func DecodePolyline(s string) []Point {
	var out []Point
	var lat, lon int64
	i := 0
	next := func() (int64, bool) {
		var result uint64
		shift := uint(0)
		for i < len(s) {
			b := uint64(s[i]) - 63
			i++
			result |= (b & 0x1f) << shift
			shift += 5
			if b < 0x20 {
				v := int64(result >> 1)
				if result&1 != 0 {
					v = ^v
				}
				return v, true
			}
		}
		return 0, false
	}
	for i < len(s) {
		dLat, ok1 := next()
		dLon, ok2 := next()
		if !ok1 || !ok2 {
			break
		}
		lat += dLat
		lon += dLon
		out = append(out, Point{float64(lat) / 1e5, float64(lon) / 1e5})
	}
	return out
}
