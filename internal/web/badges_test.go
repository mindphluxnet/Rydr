package web

import (
	"context"
	"strings"
	"testing"
	"time"

	"rydr/internal/config"
	"rydr/internal/ingest"
	"rydr/internal/store"
)

// A longest ride of the year that a later ride beat says so: it was the
// longest at the time, not today.
func TestBadgeBeatenLater(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	s, err := New(&config.Config{Zone: time.UTC}, st, &ingest.Ingester{Store: st, Zone: time.UTC}, "test")
	if err != nil {
		t.Fatal(err)
	}
	ride := func(month, day int, km float64) *store.Activity {
		a := &store.Activity{Start: time.Date(2026, time.Month(month), day, 8, 0, 0, 0, time.UTC), Sport: "Ride", Name: "r"}
		a.Distance = km * 1000
		if _, err := st.InsertActivity(ctx, a, nil, nil); err != nil {
			t.Fatal(err)
		}
		return a
	}
	for d := 1; d <= 5; d++ {
		ride(4, d, 30)
	}
	may1 := ride(5, 1, 90)
	ride(5, 26, 127)
	jun1 := ride(6, 1, 108)
	aug12 := ride(8, 12, 173)

	longest := func(a *store.Activity) *badge {
		for _, b := range s.badges(ctx, "en", a) {
			if b.What == "Longest ride" {
				return &b
			}
		}
		return nil
	}
	if b := longest(may1); b == nil || b.Rank != 1 || b.Now != 4 {
		t.Errorf("1 May: %+v, want first then, fourth now", b)
	}
	var html strings.Builder
	if err := s.tmpl["de"]["activity"].ExecuteTemplate(&html, "badges", []badge{*longest(may1)}); err != nil {
		t.Fatal(err)
	}
	if h := html.String(); !strings.Contains(h, "Damals: Bestwert 2026") || !strings.Contains(h, "Heute Platz 4") {
		t.Errorf("badge: %s", h)
	}
	if b := longest(jun1); b != nil {
		t.Errorf("1 June was never the longest: %+v", b)
	}
	if b := longest(aug12); b == nil || b.Now != 1 {
		t.Errorf("12 August: %+v, want still first", b)
	}
}
