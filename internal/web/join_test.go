package web

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestJoinActivities(t *testing.T) {
	ts, c := newTestServer(t)
	post(t, c, ts, "/setup", url.Values{"username": {"me"}, "password": {"correct horse"}, "password2": {"correct horse"}}, ts.URL)
	upload := func(name string, start time.Time, lat0 float64, n int) int64 {
		var gpx strings.Builder
		gpx.WriteString(`<gpx><trk><trkseg>`)
		for i := range n {
			fmt.Fprintf(&gpx, `<trkpt lat="%.6f" lon="8.8"><time>%s</time></trkpt>`, lat0+float64(i)*0.00006, start.Add(time.Duration(i)*time.Second).Format(time.RFC3339))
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
	start := time.Date(2026, 9, 21, 7, 0, 0, 0, time.UTC)
	id1 := upload("a.gpx", start, 52, 600)
	id2 := upload("b.gpx", start.Add(time.Hour), 52.056, 300)
	upload("c.gpx", start.Add(30*time.Hour), 52, 300) // the next day: not offered

	_, page := get(t, c, fmt.Sprint(ts.URL, "/activities/", id2, "?edit"))
	if strings.Count(page, `action="/activities/`+fmt.Sprint(id2)+`/join"`) != 1 || !strings.Contains(page, fmt.Sprintf(`name="with" value="%d"`, id1)) {
		t.Fatal("join not offered with the previous activity only")
	}
	if res := post(t, c, ts, fmt.Sprint("/activities/", id2, "/join"), url.Values{"with": {"999"}}, ts.URL); res.StatusCode != 400 {
		t.Fatal("joined with a missing activity", res.StatusCode)
	}
	res := post(t, c, ts, fmt.Sprint("/activities/", id2, "/join"), url.Values{"with": {fmt.Sprint(id1)}}, ts.URL)
	if res.StatusCode != 303 || res.Header.Get("Location") != fmt.Sprint("/activities/", id1) {
		t.Fatal("join", res.StatusCode, res.Header.Get("Location"))
	}
	if res, _ := get(t, c, fmt.Sprint(ts.URL, "/activities/", id2)); res.StatusCode != 404 {
		t.Fatal("second part still shown", res.StatusCode)
	}
	_, page = get(t, c, fmt.Sprint(ts.URL, "/activities/", id1))
	if !strings.Contains(page, fmt.Sprintf(`/activities/%d/original?part=1"`, id1)) {
		t.Fatal("no link to the second original")
	}
	if res, body := get(t, c, fmt.Sprintf("%s/activities/%d/original?part=1", ts.URL, id1)); res.StatusCode != 200 || !strings.Contains(body, "52.056000") {
		t.Fatal("second original", res.StatusCode)
	}
}
