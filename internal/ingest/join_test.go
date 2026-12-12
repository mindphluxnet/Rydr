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

// gpxFrom is a ride northwards at 6.7 m/s from latitude lat0.
func gpxFrom(start time.Time, lat0 float64, n int) []byte {
	var b strings.Builder
	b.WriteString(`<gpx><trk><type>cycling</type><trkseg>`)
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, `<trkpt lat="%.6f" lon="8.8"><ele>100</ele><time>%s</time></trkpt>`,
			lat0+float64(i)*0.00006, start.Add(time.Duration(i)*time.Second).Format(time.RFC3339))
	}
	b.WriteString(`</trkseg></trk></gpx>`)
	return []byte(b.String())
}

func TestJoin(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	in := &Ingester{Store: st}
	ctx := context.Background()
	start := time.Date(2026, 9, 21, 7, 0, 0, 0, time.UTC)
	// 4 km, a breakdown, 2.2 km walked, then 2 km more an hour later
	p1, p2 := gpxFrom(start, 52, 600), gpxFrom(start.Add(time.Hour), 52+600*0.00006+0.02, 300)
	r1, err := in.Import(ctx, p1, Options{FileName: "a.gpx", Name: "Nach Hannover", StravaID: 11})
	if err != nil {
		t.Fatal(err)
	}
	r2, err := in.Import(ctx, p2, Options{FileName: "b.gpx", Description: "Weiter nach der Reparatur", StravaID: 12})
	if err != nil {
		t.Fatal(err)
	}
	a1, _ := st.Activity(ctx, r1.ID)
	a2, _ := st.Activity(ctx, r2.ID)
	if !Joinable(a1, a2) || !Joinable(a2, a1) {
		t.Fatal("parts not joinable")
	}
	late := *a2
	late.Start = a1.Start.Add(JoinWindow + time.Hour)
	overlap := *a2
	overlap.Start = a1.Start.Add(5 * time.Minute)
	if Joinable(a1, &late) || Joinable(a1, &overlap) {
		t.Fatal("joinable: too late or overlapping")
	}

	// joined into the earlier one, whichever is given first
	id, err := in.Join(ctx, r2.ID, r1.ID)
	if err != nil || id != r1.ID {
		t.Fatal(id, err)
	}
	if _, err := st.Activity(ctx, r2.ID); err != store.ErrNotFound {
		t.Fatal("second part still there", err)
	}
	check := func(when string) {
		a, err := st.Activity(ctx, r1.ID)
		if err != nil {
			t.Fatal(err)
		}
		if a.Name != "Nach Hannover" || a.Description != "Weiter nach der Reparatur" {
			t.Errorf("%s: %q %q", when, a.Name, a.Description)
		}
		if math.Abs(a.Distance-5990) > 20 { // the walk does not count
			t.Errorf("%s: distance %.0f", when, a.Distance)
		}
		if math.Abs(a.MovingTime-898) > 3 || math.Abs(a.ElapsedTime-3899) > 1 {
			t.Errorf("%s: moving %.0f elapsed %.0f", when, a.MovingTime, a.ElapsedTime)
		}
		s, err := st.Streams(ctx, r1.ID)
		if err != nil || s.N != 900 || s.Channels["dist"][600]-s.Channels["dist"][599] > 0.1 {
			t.Errorf("%s: streams %v", when, err)
		}
	}
	check("joined")
	parts, err := st.Parts(ctx, r1.ID)
	if err != nil || len(parts) != 1 || parts[0].StravaID != 12 || parts[0].Index != 1 {
		t.Fatalf("parts %+v %v", parts, err)
	}

	// The second file again, from Strava or an app: known as part of the first.
	if r, err := in.Import(ctx, p2, Options{FileName: "b.gpx"}); err != nil || !r.Duplicate || r.ID != r1.ID {
		t.Fatal("file of the part", r, err)
	}
	if a, err := st.ActivityByStravaID(ctx, 12); err != nil || a.ID != r1.ID {
		t.Fatal("Strava id of the part", err)
	}
	if err := in.Reprocess(ctx, r1.ID); err != nil {
		t.Fatal(err)
	}
	check("reprocessed")
}
