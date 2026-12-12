package analysis

import (
	"context"
	"math"

	"rydr/internal/geo"
	"rydr/internal/store"
	"rydr/internal/track"
)

// Two activities are on the same route when they start and end close
// together, differ in length by at most a tenth and each covers at least 90 %
// of the other's 50-metre grid cells (a neighbouring cell counts, for GPS
// noise). Both go the same way: the points at a quarter, half and three
// quarters of the way lie close together.
const (
	routeCell     = 50.0  // m
	routeEnds     = 300.0 // m between starts and between ends
	routeLength   = 0.1   // relative difference in distance
	routeCoverage = 0.9
)

type cell struct{ y, x int32 }

// fingerprint is what route matching compares.
type fingerprint struct {
	start, end geo.Point
	pts        []geo.Point
	grid       map[cell]bool // built when first needed
}

func newFingerprint(poly string) *fingerprint {
	pts := geo.DecodePolyline(poly)
	if len(pts) < 2 {
		return nil
	}
	return &fingerprint{start: pts[0], end: pts[len(pts)-1], pts: pts}
}

func (f *fingerprint) cells() map[cell]bool {
	if f.grid != nil {
		return f.grid
	}
	pts := f.pts
	f.grid = map[cell]bool{}
	// one grid for the whole area: the scale of longitude from the whole degree
	kx := math.Cos(math.Floor(pts[0].Lat) * math.Pi / 180)
	put := func(p geo.Point) {
		f.grid[cell{int32(math.Floor(p.Lat * 111320 / routeCell)), int32(math.Floor(p.Lon * 111320 * kx / routeCell))}] = true
	}
	put(pts[0])
	for i := 1; i < len(pts); i++ {
		// the simplified line has long straight pieces: fill them in
		n := int(geo.Distance(pts[i-1], pts[i]) / (routeCell / 2))
		for k := 1; k <= n; k++ {
			r := float64(k) / float64(n+1)
			put(geo.Point{Lat: pts[i-1].Lat + r*(pts[i].Lat-pts[i-1].Lat), Lon: pts[i-1].Lon + r*(pts[i].Lon-pts[i-1].Lon)})
		}
		put(pts[i])
	}
	return f.grid
}

// covers returns the share of a's cells that b has, or has next to them.
func covers(a, b *fingerprint) float64 {
	hit := 0
	ac, bc := a.cells(), b.cells()
	for c := range ac {
	near:
		for dy := int32(-1); dy <= 1; dy++ {
			for dx := int32(-1); dx <= 1; dx++ {
				if bc[cell{c.y + dy, c.x + dx}] {
					hit++
					break near
				}
			}
		}
	}
	return float64(hit) / float64(len(ac))
}

func sameRoute(a, b *fingerprint) bool {
	if geo.Distance(a.start, b.start) > routeEnds || geo.Distance(a.end, b.end) > routeEnds {
		return false
	}
	la, lb := a.length(), b.length()
	tol := math.Max(routeEnds, 0.05*math.Max(la, lb))
	for _, f := range []float64{0.25, 0.5, 0.75} {
		if geo.Distance(a.along(f*la), b.along(f*lb)) > tol {
			return false
		}
	}
	return covers(a, b) >= routeCoverage && covers(b, a) >= routeCoverage
}

func (f *fingerprint) length() float64 {
	l := 0.0
	for i := 1; i < len(f.pts); i++ {
		l += geo.Distance(f.pts[i-1], f.pts[i])
	}
	return l
}

// along returns the point d metres along the line.
func (f *fingerprint) along(d float64) geo.Point {
	for i := 1; i < len(f.pts); i++ {
		s := geo.Distance(f.pts[i-1], f.pts[i])
		if d <= s && s > 0 {
			r := d / s
			return geo.Point{Lat: f.pts[i-1].Lat + r*(f.pts[i].Lat-f.pts[i-1].Lat), Lon: f.pts[i-1].Lon + r*(f.pts[i].Lon-f.pts[i-1].Lon)}
		}
		d -= s
	}
	return f.end
}

// minRouteDistance: shorter activities (a walk round the block) form no route.
const minRouteDistance = 1000.0

// AssignRoute puts an activity on the route it shares with earlier or later
// activities, creating the route when it is the second one there.
func AssignRoute(ctx context.Context, st *store.Store, a *store.Activity) error {
	if a.RouteID != 0 {
		if err := st.LeaveRoute(ctx, a.ID); err != nil {
			return err
		}
		a.RouteID = 0
	}
	if a.Polyline == "" || math.IsNaN(a.Distance) || a.Distance < minRouteDistance {
		return nil
	}
	me := newFingerprint(a.Polyline)
	if me == nil {
		return nil
	}
	cands, err := st.RouteCandidates(ctx, a.ID, a.Distance*(1-routeLength), a.Distance*(1+routeLength))
	if err != nil {
		return err
	}
	family, outdoor := track.Family(a.Sport), Outdoor(a)
	route := int64(0)
	var loose []int64 // matching activities on no route yet
	for _, c := range cands {
		if track.Family(c.Sport) != family || Outdoor(&store.Activity{Sport: c.Sport, Trainer: c.Trainer}) != outdoor {
			continue
		}
		if c.RouteID != 0 && route != 0 {
			continue // already found one
		}
		f := newFingerprint(c.Polyline)
		if f == nil || !sameRoute(me, f) {
			continue
		}
		if c.RouteID != 0 {
			route = c.RouteID
		} else {
			loose = append(loose, c.ID)
		}
	}
	if route == 0 && len(loose) == 0 {
		return nil
	}
	id, err := st.SetRoute(ctx, route, append(loose, a.ID)...)
	a.RouteID = id
	return err
}
