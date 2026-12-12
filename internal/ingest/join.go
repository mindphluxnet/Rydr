package ingest

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sort"
	"time"

	"rydr/internal/analysis"
	"rydr/internal/store"
	"rydr/internal/track"
)

// JoinWindow is how long after the end of one recording the next one may start
// to be joined with it.
const JoinWindow = 12 * time.Hour

// ErrNoJoin: the activities are not two parts of one outing.
var ErrNoJoin = errors.New("these activities cannot be joined")

// Joinable reports whether b can be joined with a: two recordings of the same
// kind of sport, one after the other, the later starting within JoinWindow of
// the end of the earlier.
func Joinable(a, b *store.Activity) bool {
	if a.ID == b.ID || a.FilePath == "" || b.FilePath == "" || track.Family(a.Sport) != track.Family(b.Sport) {
		return false
	}
	if b.Start.Before(a.Start) {
		a, b = b, a
	}
	end := a.Start.Add(time.Duration(elapsed(a)) * time.Second)
	return !b.Start.Before(end.Add(-time.Minute)) && b.Start.Sub(end) <= JoinWindow
}

func elapsed(a *store.Activity) float64 {
	if a.ElapsedTime > 0 {
		return a.ElapsedTime
	}
	return 0
}

// Join puts two activities together into the earlier one, which keeps its
// name, sport and other edits; the later one is deleted, its recordings,
// photos and Strava link move over. It returns the id of the joined activity.
func (in *Ingester) Join(ctx context.Context, id1, id2 int64) (int64, error) {
	a, err := in.Store.Activity(ctx, id1)
	if err != nil {
		return 0, err
	}
	b, err := in.Store.Activity(ctx, id2)
	if err != nil {
		return 0, err
	}
	if !Joinable(a, b) {
		return 0, ErrNoJoin
	}
	if b.Start.Before(a.Start) {
		a, b = b, a
	}
	partsA, err := in.Store.Parts(ctx, a.ID)
	if err != nil {
		return 0, err
	}
	partsB, err := in.Store.Parts(ctx, b.ID)
	if err != nil {
		return 0, err
	}
	parts := append(append(partsA, b.AsPart()), partsB...)
	sort.SliceStable(parts, func(i, j int) bool { return parts[i].Start.Before(parts[j].Start) })

	first, hash, err := in.decode(a.FilePath, a.FileFormat)
	if err != nil {
		return 0, fmt.Errorf("activity %d: %w", a.ID, err)
	}
	all := []*track.Activity{first}
	for _, p := range parts {
		pa, _, err := in.decode(p.FilePath, p.FileFormat)
		if err != nil {
			return 0, fmt.Errorf("part of %s: %w", p.Start.Format(time.DateTime), err)
		}
		all = append(all, pa)
	}
	joined := track.Join(all...)
	sa := in.build(joined)
	sa.ID, sa.FileHash = a.ID, hash
	if err := in.Store.JoinActivities(ctx, sa, b, parts, joined.Samples, joined.Laps); err != nil {
		return 0, err
	}
	sa.Sport, sa.Trainer, sa.Name, sa.FTPTest = a.Sport, a.Trainer, a.Name, a.FTPTest
	sa.RouteID = a.RouteID
	if err := analysis.Update(ctx, in.Store, sa); err != nil {
		log.Printf("analysis of activity %d: %v", a.ID, err) // the next start retries
	}
	log.Printf("activity %d joined into %d", b.ID, a.ID)
	return a.ID, nil
}
