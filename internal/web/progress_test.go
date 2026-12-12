package web

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
)

// powerRide is a TCX ride of n seconds at a constant power.
func powerRide(start time.Time, n int, watts int) []byte {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0"?><TrainingCenterDatabase xmlns="http://www.garmin.com/xmlschemas/TrainingCenterDatabase/v2"><Activities><Activity Sport="Biking"><Id>` +
		start.Format(time.RFC3339) + `</Id><Lap StartTime="` + start.Format(time.RFC3339) + `"><Track>`)
	for i := range n {
		fmt.Fprintf(&b, `<Trackpoint><Time>%s</Time><Position><LatitudeDegrees>%.6f</LatitudeDegrees><LongitudeDegrees>8.8</LongitudeDegrees></Position><DistanceMeters>%d</DistanceMeters><HeartRateBpm><Value>%d</Value></HeartRateBpm><Extensions><TPX><Watts>%d</Watts></TPX></Extensions></Trackpoint>`,
			start.Add(time.Duration(i)*time.Second).Format(time.RFC3339), 52+float64(i)*0.00008, i*8, 130+i%30, watts)
	}
	b.WriteString(`</Track></Lap></Activity></Activities></TrainingCenterDatabase>`)
	return []byte(b.String())
}

func TestProgressAndBests(t *testing.T) {
	ts, c := newTestServer(t)
	post(t, c, ts, "/setup", url.Values{"username": {"me"}, "password": {"correct horse"}, "password2": {"correct horse"}}, ts.URL)

	// empty: the page still renders
	if res, body := get(t, c, ts.URL+"/progress"); res.StatusCode != 200 || !strings.Contains(body, "No activities of this kind yet.") {
		t.Fatalf("empty progress: %d", res.StatusCode)
	}

	upload := func(name string, data []byte) int64 {
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		fw, _ := mw.CreateFormFile("file", name)
		fw.Write(data)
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
	// six rides of rising power, a week apart: the last one is a personal best
	start := time.Now().UTC().AddDate(0, 0, -42).Truncate(time.Hour)
	var last int64
	for i := range 6 {
		last = upload(fmt.Sprintf("r%d.tcx", i), powerRide(start.AddDate(0, 0, 7*i), 900, 150+10*i))
	}

	res, body := get(t, c, fmt.Sprintf("%s/activities/%d", ts.URL, last))
	if res.StatusCode != 200 {
		t.Fatalf("activity: %d", res.StatusCode)
	}
	for _, want := range []string{`class="badges"`, "5 min</strong> 200 W", "Personal best", "Heart rate zones", "data-chart="} {
		if !strings.Contains(body, want) {
			t.Errorf("activity page lacks %q", want)
		}
	}

	if res := post(t, c, ts, "/settings/profile", url.Values{"ftp": {"250"}, "weight": {"80,5"}, "goal_km": {"5000"}}, ts.URL); res.StatusCode != 303 {
		t.Fatalf("profile: %d", res.StatusCode)
	}
	if res := post(t, c, ts, "/settings/profile", url.Values{"ftp": {"lots"}}, ts.URL); res.StatusCode != 400 {
		t.Fatalf("bad profile: %d", res.StatusCode)
	}
	// with an FTP, power zones appear (no estimate without 20 minutes of power)
	if _, body := get(t, c, fmt.Sprintf("%s/activities/%d", ts.URL, last)); !strings.Contains(body, "FTP 250 W") {
		t.Error("no power zones with FTP")
	}
	res, body = get(t, c, ts.URL+"/settings")
	if !strings.Contains(body, `value="80.5"`) || !strings.Contains(body, `value="250"`) {
		t.Fatal("profile values not shown")
	}

	for _, u := range []string{"/progress", "/progress?sport=ride&m=time&p=month", "/progress?sport=run", "/progress?p=year&m=count", "/"} {
		res, body := get(t, c, ts.URL+u)
		if res.StatusCode != 200 {
			t.Fatalf("%s: %d", u, res.StatusCode)
		}
		if u == "/progress" {
			for _, want := range []string{"Power curve", "200 W", "2,48 W/kg", "Best times: cycling", "Year comparison", "Streaks"} {
				if !strings.Contains(body, want) && !strings.Contains(body, strings.ReplaceAll(want, ",", ".")) {
					t.Errorf("progress lacks %q", want)
				}
			}
		}
		if u == "/" && !strings.Contains(body, "New bests") {
			t.Error("dashboard lacks new bests")
		}
	}
	// the rides were outdoors: the indoor filter finds none of them
	if _, body := get(t, c, ts.URL+"/progress?place=outdoor"); !strings.Contains(body, "Power curve") || !strings.Contains(body, "Best times: cycling") {
		t.Error("outdoor progress lacks the rides")
	}
	if _, body := get(t, c, ts.URL+"/progress?place=indoor"); !strings.Contains(body, "No activities of this kind yet.") {
		t.Error("indoor progress shows outdoor rides")
	}

	// the six rides share one track: a route
	_, body = get(t, c, ts.URL+"/routes")
	m := regexp.MustCompile(`href="/routes/(\d+)"`).FindStringSubmatch(body)
	if m == nil {
		t.Fatal("no route found")
	}
	if res, body := get(t, c, ts.URL+"/routes/"+m[1]); res.StatusCode != 200 || strings.Count(body, `<tr`) < 7 {
		t.Fatalf("route page: %d", res.StatusCode)
	}
	// a segment from minute 2 to 7 of the last ride is passed by all six
	res = post(t, c, ts, fmt.Sprintf("/activities/%d/segments", last), url.Values{"from": {"120"}, "to": {"420"}, "name": {"Der Anstieg"}}, ts.URL)
	loc := res.Header.Get("Location")
	if res.StatusCode != 303 || !strings.HasPrefix(loc, "/segments/") {
		t.Fatalf("create segment: %d %s", res.StatusCode, loc)
	}
	if _, body := get(t, c, ts.URL+loc); strings.Count(body, "Der Anstieg") < 1 || strings.Count(body, `href="/activities/`) < 6 {
		t.Fatal("segment page lacks the passes")
	}
	_, body = get(t, c, fmt.Sprintf("%s/activities/%d", ts.URL, last))
	for _, want := range []string{"Der Anstieg", "/routes/" + m[1], "Training load"} {
		if !strings.Contains(body, want) {
			t.Errorf("activity page lacks %q", want)
		}
	}
	// a new ride on the same track joins route and segment
	newID := upload("r6.tcx", powerRide(start.AddDate(0, 0, 41), 900, 300))
	if _, body := get(t, c, fmt.Sprintf("%s/activities/%d", ts.URL, newID)); !strings.Contains(body, "Der Anstieg") || !strings.Contains(body, "/routes/"+m[1]) {
		t.Error("new activity not matched to route and segment")
	}
	res, body = get(t, c, ts.URL+"/heatmap.json")
	var heat struct{ Lines []string }
	if res.StatusCode != 200 || json.Unmarshal([]byte(body), &heat) != nil || len(heat.Lines) != 7 {
		t.Fatalf("heatmap: %d %d", res.StatusCode, len(heat.Lines))
	}
	for _, u := range []string{"/segments", "/heatmap", "/progress?f=all"} {
		if res, _ := get(t, c, ts.URL+u); res.StatusCode != 200 {
			t.Fatalf("%s: %d", u, res.StatusCode)
		}
	}
	if _, body := get(t, c, ts.URL+"/progress"); !strings.Contains(body, "Fitness and form") || !strings.Contains(body, "FTP history") {
		t.Error("progress lacks fitness or FTP history")
	}
}
