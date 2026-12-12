package ingest

import (
	"context"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"rydr/internal/store"
)

func gpxFile(start time.Time, n int) []byte {
	var b strings.Builder
	b.WriteString(`<gpx><trk><type>cycling</type><trkseg>`)
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, `<trkpt lat="%.6f" lon="8.8"><ele>100</ele><time>%s</time></trkpt>`,
			52+float64(i)*0.00006, start.Add(time.Duration(i)*time.Second).Format(time.RFC3339))
	}
	b.WriteString(`</trkseg></trk></gpx>`)
	return []byte(b.String())
}

func TestImportDuplicateReprocess(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	berlin, _ := time.LoadLocation("Europe/Berlin")
	in := &Ingester{Store: st, Zone: berlin}
	ctx := context.Background()
	start := time.Date(2026, 6, 1, 16, 30, 0, 0, time.UTC) // 18:30 in Berlin

	r, err := in.Import(ctx, gpxFile(start, 600), Options{FileName: "a.gpx", Lang: "de"})
	if err != nil || r.Duplicate {
		t.Fatal(r, err)
	}
	a, err := st.Activity(ctx, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if a.Name != "Radfahrt am Abend" || a.UTCOffset != 7200 || a.Sport != "Ride" || !a.HasMap() {
		t.Fatalf("%q offset %d sport %s map %v", a.Name, a.UTCOffset, a.Sport, a.HasMap())
	}
	if math.Abs(a.Distance-3996) > 10 {
		t.Errorf("distance %v", a.Distance)
	}

	// Same file again, and a different file of the same ride starting 30 s later.
	if r2, err := in.Import(ctx, gpxFile(start, 600), Options{}); err != nil || !r2.Duplicate || r2.ID != r.ID {
		t.Fatal("same file", r2, err)
	}
	if r3, err := in.Import(ctx, gpxFile(start.Add(30*time.Second), 500), Options{}); err != nil || !r3.Duplicate {
		t.Fatal("same ride", r3, err)
	}

	s, err := st.Streams(ctx, r.ID)
	if err != nil || s.N != 600 || s.Channels["time"][599] != 599 || math.Abs(s.Channels["lat"][1]-52.00006) > 1e-9 {
		t.Fatalf("streams %+v %v", s, err)
	}
	if _, ok := s.Channels["hr"]; ok {
		t.Error("empty heart rate channel stored")
	}

	if err := st.UpdateActivity(ctx, r.ID, store.ActivityEdit{Name: "Hausrunde", Sport: "Ride"}); err != nil {
		t.Fatal(err)
	}
	if err := in.Reprocess(ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	a, _ = st.Activity(ctx, r.ID)
	if a.Name != "Hausrunde" || math.Abs(a.Distance-3996) > 10 {
		t.Fatalf("after reprocess: %q %v", a.Name, a.Distance)
	}
	list, total, err := st.Activities(ctx, store.Filter{Query: "haus"})
	if err != nil || total != 1 || len(list) != 1 {
		t.Fatal(total, err)
	}
}
