package web

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"rydr/internal/config"
	"rydr/internal/ingest"
	"rydr/internal/store"
)

func TestBikes(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	srv, err := New(&config.Config{Zone: time.UTC}, st, &ingest.Ingester{Store: st, Zone: time.UTC}, "test")
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv)
	defer ts.Close()
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	post(t, c, ts, "/setup", url.Values{"username": {"me"}, "password": {"correct horse"}, "password2": {"correct horse"}}, ts.URL)
	ctx := context.Background()

	uploadAs := func(kind, name string, start time.Time) int64 {
		var gpx strings.Builder
		fmt.Fprintf(&gpx, `<gpx><trk><type>%s</type><trkseg>`, kind)
		for i := range 300 {
			fmt.Fprintf(&gpx, `<trkpt lat="%.6f" lon="8.8"><time>%s</time></trkpt>`, 52+float64(i)*0.00006, start.Add(time.Duration(i)*time.Second).Format(time.RFC3339))
		}
		gpx.WriteString(`</trkseg></trk></gpx>`)
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		fw, _ := mw.CreateFormFile("file", name)
		fw.Write([]byte(gpx.String()))
		mw.Close()
		req, _ := http.NewRequest("POST", ts.URL+"/upload", &body)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req.Header.Set("Origin", ts.URL)
		res, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var r uploadResult
		json.NewDecoder(res.Body).Decode(&r)
		if r.ID == 0 {
			t.Fatalf("upload %s: %+v", name, r)
		}
		return r.ID
	}
	upload := func(name string, start time.Time) int64 { return uploadAs("cycling", name, start) }
	bikeOf := func(id int64) int64 {
		a, err := st.Activity(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return a.BikeID
	}

	old := upload("old.gpx", time.Date(2026, 5, 1, 7, 0, 0, 0, time.UTC))
	indoor := uploadAs("VirtualRide", "indoor.gpx", time.Date(2026, 5, 2, 7, 0, 0, 0, time.UTC))
	if bikeOf(old) != 0 {
		t.Fatal("bike without any bike")
	}
	if res := post(t, c, ts, "/settings/bikes", url.Values{"name": {" "}}, ts.URL); res.StatusCode != 400 {
		t.Fatal("bike without a name", res.StatusCode)
	}
	// the first bike becomes the default; earlier rides get it when asked
	if res := post(t, c, ts, "/settings/bikes", url.Values{"name": {"Rennrad"}, "start_km": {"1234,5"}, "assign": {"1"}}, ts.URL); res.StatusCode != 303 {
		t.Fatal("create bike", res.StatusCode)
	}
	post(t, c, ts, "/settings/bikes", url.Values{"name": {"Gravel"}}, ts.URL)
	bikes, _ := st.Bikes(ctx)
	if len(bikes) != 2 || bikes[1].Name != "Rennrad" || !bikes[1].Default || bikes[1].StartDistance != 1234500 {
		t.Fatalf("bikes: %+v", bikes)
	}
	road, gravel := bikes[1].ID, bikes[0].ID
	if bikeOf(old) != road {
		t.Fatal("earlier ride not given the bike")
	}
	if bikeOf(indoor) != 0 {
		t.Fatal("earlier trainer ride given the bike")
	}
	id := upload("new.gpx", time.Date(2026, 6, 1, 7, 0, 0, 0, time.UTC))
	if bikeOf(id) != road {
		t.Fatal("new ride without the default bike")
	}
	if id := uploadAs("VirtualRide", "trainer.gpx", time.Date(2026, 6, 2, 7, 0, 0, 0, time.UTC)); bikeOf(id) != 0 {
		t.Fatal("new trainer ride given the default bike")
	}

	// change it under Edit
	edit := url.Values{"name": {"Runde"}, "sport": {"Ride"}, "bike": {fmt.Sprint(gravel)}}
	if res := post(t, c, ts, fmt.Sprint("/activities/", id), edit, ts.URL); res.StatusCode != 303 || bikeOf(id) != gravel {
		t.Fatal("bike not changed")
	}
	if _, page := get(t, c, fmt.Sprint(ts.URL, "/activities/", id)); !strings.Contains(page, "🚲 Gravel") {
		t.Fatal("bike not shown")
	}
	if _, page := get(t, c, fmt.Sprint(ts.URL, "/activities/", id, "?edit")); !strings.Contains(page, fmt.Sprintf(`<option value="%d" selected>Gravel`, gravel)) {
		t.Fatal("bike not offered")
	}
	if _, page := get(t, c, fmt.Sprint(ts.URL, "/activities?bike=", gravel)); !strings.Contains(page, "Runde") || strings.Contains(page, "/activities/"+fmt.Sprint(old)+`"`) {
		t.Fatal("bike filter")
	}
	bikes, _ = st.Bikes(ctx)
	if bikes[0].Count != 1 || bikes[1].Count != 1 || bikes[1].Distance() <= 1234500 {
		t.Fatalf("totals: %+v %+v", bikes[0], bikes[1])
	}
	_, page := get(t, c, ts.URL+"/settings")
	if !strings.Contains(page, "Rennrad") || !strings.Contains(page, "1.236 km") && !strings.Contains(page, "1,236 km") {
		t.Fatal("settings: bikes or kilometres missing")
	}
	// a run has no bike
	edit["sport"] = []string{"Run"}
	if post(t, c, ts, fmt.Sprint("/activities/", id), edit, ts.URL); bikeOf(id) != 0 {
		t.Fatal("run kept its bike")
	}

	// retiring takes the default away; deleting keeps the activities
	post(t, c, ts, fmt.Sprint("/settings/bikes/", road), url.Values{"name": {"Rennrad"}, "retired": {"1"}}, ts.URL)
	if st.DefaultBike(ctx) != 0 {
		t.Fatal("retired bike still default")
	}
	if id := upload("later.gpx", time.Date(2026, 7, 1, 7, 0, 0, 0, time.UTC)); bikeOf(id) != 0 {
		t.Fatal("bike without a default")
	}
	post(t, c, ts, fmt.Sprint("/settings/bikes/", road, "/delete"), nil, ts.URL)
	if bikeOf(old) != 0 {
		t.Fatal("activity kept a deleted bike")
	}

	// the kind of bike sets the sport of rides outdoors
	sportOf := func(id int64) string {
		a, _ := st.Activity(ctx, id)
		return a.Sport
	}
	post(t, c, ts, "/settings/bikes", url.Values{"name": {"MTB"}, "sport": {"MountainBikeRide"}, "default": {"1"}}, ts.URL)
	mtb := st.DefaultBike(ctx)
	ride := upload("trail.gpx", time.Date(2026, 8, 1, 7, 0, 0, 0, time.UTC))
	if bikeOf(ride) != mtb || sportOf(ride) != "MountainBikeRide" {
		t.Fatal("new ride not a mountain bike ride:", sportOf(ride))
	}
	post(t, c, ts, fmt.Sprint("/settings/bikes/", mtb), url.Values{"name": {"MTB"}, "sport": {"GravelRide"}}, ts.URL)
	if sportOf(ride) != "GravelRide" {
		t.Fatal("new kind not applied to the bike's rides")
	}
	edit = url.Values{"name": {"Runde"}, "sport": {"Ride"}, "bike": {fmt.Sprint(gravel)}}
	post(t, c, ts, fmt.Sprint("/activities/", id), edit, ts.URL) // the run is a ride again, on the gravel bike without a kind
	if sportOf(id) != "Ride" {
		t.Fatal(sportOf(id))
	}
	edit["bike"] = []string{fmt.Sprint(mtb)}
	if post(t, c, ts, fmt.Sprint("/activities/", id), edit, ts.URL); sportOf(id) != "GravelRide" {
		t.Fatal("choosing the bike did not set the sport:", sportOf(id))
	}
	edit["bike"], edit["sport"] = []string{fmt.Sprint(gravel)}, []string{"EBikeRide"}
	if post(t, c, ts, fmt.Sprint("/activities/", id), edit, ts.URL); sportOf(id) != "EBikeRide" {
		t.Fatal("the sport chosen with the bike was overridden:", sportOf(id))
	}
	// on a trainer the kind of bike does not apply
	edit["bike"], edit["sport"], edit["trainer"] = []string{fmt.Sprint(mtb)}, []string{"Ride"}, []string{"1"}
	if post(t, c, ts, fmt.Sprint("/activities/", id), edit, ts.URL); sportOf(id) != "Ride" || bikeOf(id) != mtb {
		t.Fatal("trainer ride classified by the bike:", sportOf(id))
	}
}
