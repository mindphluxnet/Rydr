package web

import (
	"archive/zip"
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

func TestChunkedImportAndPhotos(t *testing.T) {
	ts, c := newTestServer(t)
	post(t, c, ts, "/setup", url.Values{"username": {"me"}, "password": {"correct horse"}, "password2": {"correct horse"}}, ts.URL)

	// A minimal Strava export with one GPX activity and one photo.
	var g strings.Builder
	g.WriteString(`<gpx><trk><trkseg>`)
	for i := 0; i < 60; i++ {
		fmt.Fprintf(&g, `<trkpt lat="%.6f" lon="8.8"><time>%s</time></trkpt>`, 52+float64(i)*0.0001, time.Date(2026, 5, 1, 8, 0, i, 0, time.UTC).Format(time.RFC3339))
	}
	g.WriteString(`</trkseg></trk></gpx>`)
	var img bytes.Buffer
	jpeg.Encode(&img, image.NewRGBA(image.Rect(0, 0, 64, 48)), nil)
	var zbuf bytes.Buffer
	zw := zip.NewWriter(&zbuf)
	for name, data := range map[string][]byte{
		"activities.csv": []byte("Activity ID,Activity Date,Activity Name,Activity Type,Activity Description,Filename,Media,Tags\n" +
			"5,\"May 1, 2026, 8:00:00 AM\",Testrunde,Ride,,activities/5.gpx,media/p.jpg,riding\n"),
		"activities/5.gpx": []byte(g.String()),
		"media/p.jpg":      img.Bytes(),
	} {
		w, _ := zw.Create(name)
		w.Write(data)
	}
	zw.Close()
	data := zbuf.Bytes()

	send := func(off, n int) (int, map[string]any) {
		req, _ := http.NewRequest("POST", fmt.Sprintf("%s/import/chunk?name=export_1.zip&offset=%d&total=%d", ts.URL, off, len(data)), bytes.NewReader(data[off:off+n]))
		req.Header.Set("Origin", ts.URL)
		res, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var m map[string]any
		json.NewDecoder(res.Body).Decode(&m)
		return res.StatusCode, m
	}
	third := len(data) / 3
	if code, _ := send(0, third); code != 200 {
		t.Fatal("first chunk", code)
	}
	// Skipping ahead is refused with the size to continue from (resume).
	if code, m := send(2*third, len(data)-2*third); code != 409 || int(m["size"].(float64)) != third {
		t.Fatal("out of order", code, m)
	}
	send(third, third)
	if code, m := send(2*third, len(data)-2*third); code != 200 || m["done"] != true {
		t.Fatal("last chunk", code, m)
	}
	if res := post(t, c, ts, "/import/start", url.Values{"name": {"export_1.zip"}}, ts.URL); res.StatusCode != 303 {
		t.Fatal("start", res.StatusCode)
	}
	var p struct {
		Running, Finished bool
		Added, Photos     int
	}
	for i := 0; i < 100; i++ {
		_, body := get(t, c, ts.URL+"/import/status.json")
		json.Unmarshal([]byte(body), &p)
		if p.Finished {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !p.Finished || p.Added != 1 || p.Photos != 1 {
		t.Fatalf("import: %+v", p)
	}
	if _, body := get(t, c, ts.URL+"/activities/1"); !strings.Contains(body, "Testrunde") || !strings.Contains(body, `/photos/1/480`) {
		t.Fatal("activity page without photo")
	}
	if res, _ := get(t, c, ts.URL+"/photos/1/1600"); res.StatusCode != 200 || res.Header.Get("Content-Type") != "image/jpeg" {
		t.Fatal("photo", res.StatusCode, res.Header.Get("Content-Type"))
	}

	// Photo upload on the activity page; HEIC is refused with a message.
	up := func(name string, b []byte) (int, uploadResult) {
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		fw, _ := mw.CreateFormFile("file", name)
		fw.Write(b)
		mw.Close()
		req, _ := http.NewRequest("POST", ts.URL+"/activities/1/photos", &body)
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
	var img2 bytes.Buffer
	jpeg.Encode(&img2, image.NewRGBA(image.Rect(0, 0, 20, 30)), nil)
	if code, r := up("b.jpg", img2.Bytes()); code != 201 || r.ID == 0 {
		t.Fatal("photo upload", code, r)
	}
	if code, r := up("c.heic", []byte("\x00\x00\x00\x18ftypheic\x00\x00\x00\x00")); code != 422 || !strings.Contains(r.Error, "HEIC") {
		t.Fatal("heic", code, r)
	}
	if res := post(t, c, ts, "/photos/1/delete", nil, ts.URL); res.StatusCode != 303 {
		t.Fatal("delete photo", res.StatusCode)
	}
	if res, _ := get(t, c, ts.URL+"/photos/1/480"); res.StatusCode != 404 {
		t.Fatal("deleted photo still served", res.StatusCode)
	}
}
