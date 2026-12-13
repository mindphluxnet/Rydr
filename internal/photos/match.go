package photos

import (
	"bytes"
	"context"
	"errors"
	"math"
	"time"

	"github.com/gen2brain/h265/heic"

	"rydr/internal/store"
)

// ErrNoMatch: the photo has no capture time, or no activity was under way then.
var ErrNoMatch = errors.New("no activity at the photo's capture time")

// matchSlack is how long before the start or after the end of an activity a
// photo still counts as taken on it (the coffee stop after the ride).
const matchSlack = 30 * time.Minute

// Match finds the activity a photo was taken on, by its capture time.
func (s *Service) Match(ctx context.Context, data []byte) (*store.Activity, error) {
	ext, err := kind(data)
	if err != nil {
		return nil, err
	}
	ex := Exif{Lat: math.NaN(), Lon: math.NaN()}
	switch ext {
	case ".jpg":
		ex = ReadExif(data)
	case ".heic":
		if tiff, err := heic.RawExif(bytes.NewReader(data)); err == nil {
			ex = readTIFF(tiff)
		}
	}
	if ex.Taken.IsZero() {
		return nil, ErrNoMatch
	}
	// Without a recorded zone the clock time is local; time zones span ±14 h.
	from, to := ex.Taken.Add(-15*time.Hour), ex.Taken.Add(15*time.Hour)
	cands, _, err := s.Store.Activities(ctx, store.Filter{After: from.Add(-48 * time.Hour), Before: to, Limit: 100})
	if err != nil {
		return nil, err
	}
	var best *store.Activity
	bestD := time.Duration(math.MaxInt64)
	for _, a := range cands {
		t := ex.Taken
		if !ex.HasOffset {
			t = time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), 0, time.FixedZone("", a.UTCOffset))
		}
		elapsed := time.Duration(0)
		if !math.IsNaN(a.ElapsedTime) {
			elapsed = time.Duration(a.ElapsedTime * float64(time.Second))
		}
		end := a.Start.Add(elapsed)
		var d time.Duration // distance from the activity's time span
		switch {
		case t.Before(a.Start):
			d = a.Start.Sub(t)
		case t.After(end):
			d = t.Sub(end)
		}
		if d <= matchSlack && d < bestD {
			best, bestD = a, d
		}
	}
	if best == nil {
		return nil, ErrNoMatch
	}
	return best, nil
}
