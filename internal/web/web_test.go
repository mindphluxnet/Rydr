package web

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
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

func newTestServer(t *testing.T) (*httptest.Server, *http.Client) {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	cfg := &config.Config{TileURL: "https://tile.openstreetmap.org/{z}/{x}/{y}.png", Zone: time.UTC}
	srv, err := New(cfg, st, &ingest.Ingester{Store: st, Zone: time.UTC}, "test")
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return ts, c
}

func post(t *testing.T, c *http.Client, ts *httptest.Server, path string, form url.Values, origin string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest("POST", ts.URL+path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	res, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	return res
}

func get(t *testing.T, c *http.Client, url string) (*http.Response, string) {
	t.Helper()
	res, err := c.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res, string(b)
}

func TestSetupLoginAndProtection(t *testing.T) {
	ts, c := newTestServer(t)

	if res, _ := get(t, c, ts.URL+"/activities"); res.StatusCode != 303 || res.Header.Get("Location") != "/setup" {
		t.Fatalf("before setup: %d %s", res.StatusCode, res.Header.Get("Location"))
	}
	short := url.Values{"username": {"me"}, "password": {"short"}, "password2": {"short"}}
	if res := post(t, c, ts, "/setup", short, ts.URL); res.StatusCode != 400 {
		t.Fatalf("short password accepted: %d", res.StatusCode)
	}
	ok := url.Values{"username": {"me"}, "password": {"correct horse"}, "password2": {"correct horse"}}
	if res := post(t, c, ts, "/setup", ok, ts.URL); res.StatusCode != 303 {
		t.Fatalf("setup: %d", res.StatusCode)
	}
	if res := post(t, c, ts, "/setup", ok, ts.URL); res.Header.Get("Location") != "/login" {
		t.Fatal("second account possible")
	}
	if res, body := get(t, c, ts.URL+"/"); res.StatusCode != 200 || !strings.Contains(body, "Welcome to Rydr") {
		t.Fatalf("dashboard: %d", res.StatusCode)
	}

	// Cross-site form posts are refused even with a valid session.
	if res := post(t, c, ts, "/logout", nil, "https://evil.example"); res.StatusCode != 403 {
		t.Fatalf("cross-origin post: %d", res.StatusCode)
	}

	// A fresh client: wrong passwords get throttled.
	jar, _ := cookiejar.New(nil)
	anon := &http.Client{Jar: jar, CheckRedirect: c.CheckRedirect}
	bad := url.Values{"username": {"me"}, "password": {"wrong password"}}
	for i := 0; i < 5; i++ {
		if res := post(t, anon, ts, "/login", bad, ts.URL); res.StatusCode != 401 {
			t.Fatalf("attempt %d: %d", i, res.StatusCode)
		}
	}
	good := url.Values{"username": {"me"}, "password": {"correct horse"}, "next": {"//evil.example"}}
	if res := post(t, anon, ts, "/login", good, ts.URL); res.StatusCode != 429 {
		t.Fatalf("throttle: %d", res.StatusCode)
	}
}

func TestUploadAndActivityPages(t *testing.T) {
	ts, c := newTestServer(t)
	post(t, c, ts, "/setup", url.Values{"username": {"me"}, "password": {"correct horse"}, "password2": {"correct horse"}}, ts.URL)

	var gpx strings.Builder
	gpx.WriteString(`<gpx><trk><name>Hausrunde</name><trkseg>`)
	for i := 0; i < 300; i++ {
		fmt.Fprintf(&gpx, `<trkpt lat="%.6f" lon="8.8"><ele>%d</ele><time>%s</time></trkpt>`, 52+float64(i)*0.00006, 100+i%20,
			time.Date(2026, 6, 1, 6, 0, i, 0, time.UTC).Format(time.RFC3339))
	}
	gpx.WriteString(`</trkseg></trk></gpx>`)

	upload := func() uploadResult {
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		fw, _ := mw.CreateFormFile("file", "ride.gpx")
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
		return r
	}
	r := upload()
	if r.ID == 0 || r.Duplicate || r.Name != "Hausrunde" {
		t.Fatalf("upload: %+v", r)
	}
	if r2 := upload(); !r2.Duplicate || r2.ID != r.ID {
		t.Fatalf("duplicate: %+v", r2)
	}
	base := fmt.Sprintf("%s/activities/%d", ts.URL, r.ID)
	if res, body := get(t, c, base); res.StatusCode != 200 || !strings.Contains(body, `id="map"`) {
		t.Fatalf("activity page: %d", res.StatusCode)
	}
	res, body := get(t, c, base+"/streams.json")
	var streams map[string][]*float64
	if res.StatusCode != 200 || json.Unmarshal([]byte(body), &streams) != nil || len(streams["lat"]) != 300 {
		t.Fatalf("streams: %d %d", res.StatusCode, len(streams["lat"]))
	}
	if res, body := get(t, c, base+"/original"); res.StatusCode != 200 || body != gpx.String() {
		t.Fatalf("original: %d", res.StatusCode)
	}
	if res := post(t, c, ts, fmt.Sprintf("/activities/%d/delete", r.ID), nil, ts.URL); res.StatusCode != 303 {
		t.Fatalf("delete: %d", res.StatusCode)
	}
	if res, _ := get(t, c, base); res.StatusCode != 404 {
		t.Fatalf("after delete: %d", res.StatusCode)
	}
}
