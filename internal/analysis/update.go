package analysis

import (
	"context"
	"log"
	"sort"
	"strings"
	"time"

	"rydr/internal/store"
	"rydr/internal/track"
)

// Version of the stored best efforts; raising it recomputes them for all
// activities at the next start.
const Version = 1

// Outdoor reports whether an activity counts for best times over distances:
// rides and runs outside, not on a trainer or in a virtual world.
func Outdoor(a *store.Activity) bool {
	return !a.Trainer && !strings.HasPrefix(a.Sport, "Virtual")
}

// Update computes and stores the best efforts of an activity from its streams.
func Update(ctx context.Context, st *store.Store, a *store.Activity) error {
	var power, dist []store.Effort
	s, err := st.Streams(ctx, a.ID)
	if err != nil {
		return err
	}
	if s != nil {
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
	return st.ReplaceBests(ctx, a.ID, power, dist, Version)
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
