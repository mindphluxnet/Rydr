package analysis

import (
	"context"
	"math"

	"rydr/internal/geo"
	"rydr/internal/store"
)

// A pass over a segment starts and ends within segNear of the segment's ends,
// keeps every point of the segment within segOff of the track, and is at most
// half again as long as the segment.
const (
	segNear = 30.0 // m
	segOff  = 35.0 // m
	segStep = 20.0 // m between the checked points of the segment
)

// plane projects coordinates to metres around a reference point.
type plane struct{ lat0, lon0, kx float64 }

func newPlane(p geo.Point) plane {
	return plane{p.Lat, p.Lon, math.Cos(p.Lat*math.Pi/180) * 111320}
}

func (pl plane) xy(lat, lon float64) [2]float64 {
	return [2]float64{(lon - pl.lon0) * pl.kx, (lat - pl.lat0) * 111320}
}

func dist(a, b [2]float64) float64 { return math.Hypot(a[0]-b[0], a[1]-b[1]) }

// segDist is the distance of p from the piece a–b.
func segDist(p, a, b [2]float64) float64 {
	dx, dy := b[0]-a[0], b[1]-a[1]
	l := dx*dx + dy*dy
	t := 0.0
	if l > 0 {
		t = math.Max(0, math.Min(1, ((p[0]-a[0])*dx+(p[1]-a[1])*dy)/l))
	}
	return dist(p, [2]float64{a[0] + t*dx, a[1] + t*dy})
}

// Pass is one pass over a segment within an activity.
type Pass struct {
	From, To        int // sample indices
	Start, Secs     float64
	AvgPower, AvgHR float64 // NaN if not recorded
}

// FindPasses finds every pass over the segment line seg (length metres) in
// the streams of an activity.
func FindPasses(seg []geo.Point, length float64, s *store.Streams) []Pass {
	if s == nil || len(seg) < 2 {
		return nil
	}
	lat, lon, t := s.Channels["lat"], s.Channels["lon"], s.Channels["time"]
	if lat == nil || lon == nil || t == nil {
		return nil
	}
	pl := newPlane(seg[0])
	// the segment, a point every segStep metres
	var q [][2]float64
	for i := range seg {
		p := pl.xy(seg[i].Lat, seg[i].Lon)
		if i > 0 {
			prev := q[len(q)-1]
			n := int(dist(prev, p) / segStep)
			for k := 1; k <= n; k++ {
				r := float64(k) / float64(n+1)
				q = append(q, [2]float64{prev[0] + r*(p[0]-prev[0]), prev[1] + r*(p[1]-prev[1])})
			}
		}
		q = append(q, p)
	}
	first, last := q[0], q[len(q)-1]

	// the track, without points lacking a position, with its running distance
	type pt struct {
		i   int
		p   [2]float64
		run float64
	}
	var tr []pt
	for i := range lat {
		if math.IsNaN(lat[i]) || math.IsNaN(lon[i]) || math.IsNaN(t[i]) {
			continue
		}
		p := pl.xy(lat[i], lon[i])
		run := 0.0
		if len(tr) > 0 {
			run = tr[len(tr)-1].run + dist(tr[len(tr)-1].p, p)
		}
		tr = append(tr, pt{i, p, run})
	}
	// closest point of the first run of points near target, from k on, as long
	// as the running distance stays below limit
	closest := func(k int, target [2]float64, limit float64) int {
		best, bd := -1, segNear
		for ; k < len(tr) && tr[k].run <= limit; k++ {
			d := dist(tr[k].p, target)
			if d <= bd {
				best, bd = k, d
			} else if best >= 0 && d > segNear {
				break // left the neighbourhood after being close
			}
		}
		return best
	}

	var out []Pass
	for k := 0; k < len(tr); {
		a := closest(k, first, math.Inf(1))
		if a < 0 {
			break
		}
		// the end: after at least 80 % of the length, before 150 % (+100 m)
		minRun := tr[a].run + 0.8*length
		e := -1
		for m := a + 1; m < len(tr) && tr[m].run <= tr[a].run+1.5*length+100; m++ {
			if tr[m].run >= minRun && dist(tr[m].p, last) <= segNear {
				e = closest(m, last, tr[a].run+1.5*length+100)
				break
			}
		}
		if e < 0 || !follows(q, tr[a:e+1], func(x pt) [2]float64 { return x.p }) ||
			!forward(q, tr[a:e+1], func(x pt) [2]float64 { return x.p }) {
			k = a + 1
			// skip the rest of this approach to the start
			for k < len(tr) && dist(tr[k].p, first) <= segNear {
				k++
			}
			continue
		}
		from, to := tr[a].i, tr[e].i
		p := Pass{From: from, To: to, Start: t[from], Secs: t[to] - t[from]}
		p.AvgPower = timeMean(t, s.Channels["power"], from, to)
		p.AvgHR = timeMean(t, s.Channels["hr"], from, to)
		if p.Secs > 0 {
			out = append(out, p)
		}
		k = e + 1
	}
	return out
}

// follows reports whether every point of q lies within segOff of the track part.
func follows[T any](q [][2]float64, part []T, xy func(T) [2]float64) bool {
	j := 0 // the track piece near the previous point: the segment is ridden in order
	for _, p := range q {
		found := false
		for k := j; k+1 < len(part); k++ {
			if segDist(p, xy(part[k]), xy(part[k+1])) <= segOff {
				j, found = k, true
				break
			}
		}
		if !found && len(part) == 1 && dist(p, xy(part[0])) <= segOff {
			found = true
		}
		if !found {
			return false
		}
	}
	return true
}

// forward reports whether the track part runs the segment's way: the points
// of its first third lie, on average, before those of its last third. A
// segment counts in the direction it was marked only (a climb is no descent).
func forward[T any](q [][2]float64, part []T, xy func(T) [2]float64) bool {
	n := len(part)
	if n < 3 || len(q) < 2 {
		return true
	}
	nearest := func(p [2]float64) int {
		best, bd := 0, math.Inf(1)
		for k := range q {
			if d := dist(p, q[k]); d < bd {
				best, bd = k, d
			}
		}
		return best
	}
	third := n / 3
	var early, late float64
	for i := 0; i < third; i++ {
		early += float64(nearest(xy(part[i])))
		late += float64(nearest(xy(part[n-1-i])))
	}
	return late > early
}

// timeMean is the time-weighted mean of v between samples from and to.
func timeMean(t, v []float64, from, to int) float64 {
	if v == nil {
		return math.NaN()
	}
	var sum, w float64
	for i := from + 1; i <= to; i++ {
		dt := t[i] - t[i-1]
		if dt <= 0 || dt > maxGap || math.IsNaN(v[i]) {
			continue
		}
		sum += v[i] * dt
		w += dt
	}
	if w == 0 {
		return math.NaN()
	}
	return sum / w
}

// MatchSegment finds the passes of one segment in one activity and stores them.
func MatchSegment(ctx context.Context, st *store.Store, g *store.Segment, activity int64, s *store.Streams) error {
	var efforts []store.SegmentEffort
	for _, p := range FindPasses(geo.DecodePolyline(g.Polyline), g.Distance, s) {
		efforts = append(efforts, store.SegmentEffort{Start: p.Start, Secs: p.Secs, AvgPower: p.AvgPower, AvgHR: p.AvgHR})
	}
	return st.ReplaceSegmentEfforts(ctx, g.ID, activity, efforts)
}

// MatchAll finds a new segment in every activity that passes its area.
func MatchAll(ctx context.Context, st *store.Store, g *store.Segment) error {
	ids, err := st.ActivitiesAround(ctx, g.Outdoor, g.MinLat, g.MinLon, g.MaxLat, g.MaxLon)
	if err != nil {
		return err
	}
	for _, id := range ids {
		s, err := st.Streams(ctx, id)
		if err != nil {
			return err
		}
		if err := MatchSegment(ctx, st, g, id, s); err != nil {
			return err
		}
	}
	return nil
}
