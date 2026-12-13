package web

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestInstallableAndShare(t *testing.T) {
	ts, c := newTestServer(t)
	post(t, c, ts, "/setup", url.Values{"username": {"me"}, "password": {"correct horse"}, "password2": {"correct horse"}}, ts.URL)

	// Manifest and service worker are public: browsers fetch them without cookies.
	jar := &http.Client{CheckRedirect: c.CheckRedirect}
	res, body := get(t, jar, ts.URL+"/manifest.webmanifest")
	var m struct {
		StartURL string `json:"start_url"`
		Icons    []struct{ Src, Sizes string }
		Share    struct {
			Action, Method string
			Params         struct {
				Files []struct{ Name string }
			}
		} `json:"share_target"`
	}
	if err := json.Unmarshal([]byte(body), &m); err != nil || res.StatusCode != 200 {
		t.Fatalf("manifest: %d %v", res.StatusCode, err)
	}
	if m.Share.Action != "/share" || m.Share.Method != "POST" || len(m.Share.Params.Files) != 1 || m.Share.Params.Files[0].Name != "files" {
		t.Fatalf("share target: %+v", m.Share)
	}
	for _, ic := range m.Icons {
		if r, _ := get(t, jar, ts.URL+ic.Src); r.StatusCode != 200 {
			t.Errorf("icon %s: %d", ic.Src, r.StatusCode)
		}
	}
	if r, js := get(t, jar, ts.URL+"/sw.js"); r.StatusCode != 200 || !strings.Contains(js, "rydr-share") {
		t.Fatalf("sw.js: %d", r.StatusCode)
	}
	if r, _ := get(t, jar, ts.URL+"/share"); r.StatusCode != 303 || !strings.HasPrefix(r.Header.Get("Location"), "/login") {
		t.Fatalf("share page without login: %d", r.StatusCode)
	}

	var gpx strings.Builder
	gpx.WriteString(`<gpx><trk><name>Kaffeerunde</name><trkseg>`)
	for i := 0; i < 120; i++ {
		fmt.Fprintf(&gpx, `<trkpt lat="%.6f" lon="8.8"><time>%s</time></trkpt>`, 52+float64(i)*0.0001,
			time.Date(2026, 6, 1, 6, 0, i*10, 0, time.UTC).Format(time.RFC3339))
	}
	gpx.WriteString(`</trkseg></trk></gpx>`)
	send := func(path, name string, data []byte, fields map[string]string) (int, uploadResult) {
		var b bytes.Buffer
		mw := multipart.NewWriter(&b)
		for k, v := range fields {
			mw.WriteField(k, v)
		}
		fw, _ := mw.CreateFormFile("file", name)
		fw.Write(data)
		mw.Close()
		req, _ := http.NewRequest("POST", ts.URL+path, &b)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req.Header.Set("Origin", ts.URL)
		res, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var r uploadResult
		json.NewDecoder(res.Body).Decode(&r)
		return res.StatusCode, r
	}
	_, ride := send("/upload", "ride.gpx", []byte(gpx.String()), nil)
	if ride.ID == 0 {
		t.Fatalf("upload: %+v", ride)
	}
	if r, page := get(t, c, ts.URL+"/share"); r.StatusCode != 200 || !strings.Contains(page, "Kaffeerunde") {
		t.Fatalf("share page: %d", r.StatusCode)
	}

	var img bytes.Buffer
	jpeg.Encode(&img, image.NewRGBA(image.Rect(0, 0, 20, 30)), nil)
	// No capture time: no activity to guess, the page asks to choose one.
	if code, r := send("/photos", "a.jpg", img.Bytes(), map[string]string{"activity": ""}); code != 422 || r.Error == "" {
		t.Fatalf("photo without time: %d %+v", code, r)
	}
	if code, r := send("/photos", "a.jpg", img.Bytes(), map[string]string{"activity": fmt.Sprint(ride.ID)}); code != 201 || r.ID != ride.ID || r.Name != "Kaffeerunde" {
		t.Fatalf("photo to chosen activity: %d %+v", code, r)
	}
	if code, _ := send("/photos", "a.jpg", img.Bytes(), map[string]string{"activity": "999"}); code != 404 {
		t.Fatalf("unknown activity: %d", code)
	}
}
