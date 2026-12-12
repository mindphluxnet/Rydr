package analysis

import (
	"context"
	"log"
	"math"
	"regexp"
	"sort"
	"strings"
	"time"

	"rydr/internal/store"
	"rydr/internal/track"
)

// Version of the stored analysis; raising it recomputes it for all
// activities at the next start.
// 2: heart rate sums, routes and segments.
const Version = 2

// Outdoor reports whether an activity counts for best times over distances:
// rides and runs outside, not on a trainer or in a virtual world.
func Outdoor(a *store.Activity) bool {
	return !a.Trainer && !strings.HasPrefix(a.Sport, "Virtual")
}

// Update computes and stores what is derived from an activity's streams: best
// efforts, the heart rate sums for the training load, its route and its
// passes over segments.
func Update(ctx context.Context, st *store.Store, a *store.Activity) error {
	var power, dist []store.Effort
	s, err := st.Streams(ctx, a.ID)
	if err != nil {
		return err
	}
	var hr store.HRSums
	if s != nil {
		if h, ok := s.Channels["hr"]; ok {
			hr = HRSums(s.Channels["time"], h, s.Channels["speed"], track.MovingThreshold(a.Sport))
		}
		t := s.Channels["time"]
		if p, ok := s.Channels["power"]; ok {
			power = efforts(PowerCurve(t, p))
		}
		if d, ok := s.Channels["dist"]; ok && Outdoor(a) {
			switch track.Family(a.Sport) {
			case "ride":
				dist = efforts(DistanceBests(t, d, RideDistances))
			case "run":
				dist = efforts(DistanceBests(t, d, RunDistances))
			}
		}
	}
	if err := st.SetHRSums(ctx, a.ID, hr); err != nil {
		return err
	}
	if err := AssignRoute(ctx, st, a); err != nil {
		return err
	}
	if err := st.ClearActivityEfforts(ctx, a.ID); err != nil {
		return err
	}
	if s != nil && a.HasMap() {
		segs, err := st.SegmentsInBox(ctx, Outdoor(a), a.MinLat, a.MinLon, a.MaxLat, a.MaxLon)
		if err != nil {
			return err
		}
		for _, g := range segs {
			if err := MatchSegment(ctx, st, g, a.ID, s); err != nil {
				return err
			}
		}
	}
	// last: marks the activity as analyzed with this version
	return st.ReplaceBests(ctx, a.ID, power, dist, Version)
}

// rampTest recognises FTP tests by their name.
var rampTest = regexp.MustCompile(`(?i)ramp.*test`)

// DetectFTPTest marks a new activity with power as a ramp test if its name says so.
func DetectFTPTest(ctx context.Context, st *store.Store, a *store.Activity) error {
	if a.FTPTest == 0 && rampTest.MatchString(a.Name) && !math.IsNaN(a.AvgPower) && a.AvgPower > 0 {
		a.FTPTest = store.FTPRamp
		return st.SetFTPTest(ctx, a.ID, store.FTPRamp)
	}
	return nil
}

func efforts(m map[int]Best) []store.Effort {
	out := make([]store.Effort, 0, len(m))
	for k, b := range m {
		out = append(out, store.Effort{Key: k, Value: b.Value, Start: b.Start})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

// Backfill analyzes all activities not yet analyzed with this version.
func Backfill(ctx context.Context, st *store.Store) {
	ids, err := st.ToAnalyze(ctx, Version)
	if err != nil || len(ids) == 0 {
		if err != nil {
			log.Printf("analysis: %v", err)
		}
		return
	}
	t0 := time.Now()
	failed := 0
	for _, id := range ids {
		if ctx.Err() != nil {
			return
		}
		a, err := st.Activity(ctx, id)
		if err == nil {
			err = Update(ctx, st, a)
		}
		if err != nil {
			failed++
			log.Printf("analysis of activity %d: %v", id, err)
		}
	}
	log.Printf("analysis: %d activities in %s, %d failed", len(ids), time.Since(t0).Round(time.Millisecond), failed)
}
