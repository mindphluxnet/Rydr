package web

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
)

// tcx builds a ride as Hausrunde writes it (Biking, positions on a virtual route).
func tcx(start time.Time, n int) []byte {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0"?><TrainingCenterDatabase xmlns="http://www.garmin.com/xmlschemas/TrainingCenterDatabase/v2"><Activities><Activity Sport="Biking"><Id>` +
		start.Format(time.RFC3339) + `</Id><Lap StartTime="` + start.Format(time.RFC3339) + `"><Track>`)
	for i := range n {
		fmt.Fprintf(&b, `<Trackpoint><Time>%s</Time><Position><LatitudeDegrees>%.6f</LatitudeDegrees><LongitudeDegrees>8.8</LongitudeDegrees></Position><AltitudeMeters>%d</AltitudeMeters><DistanceMeters>%d</DistanceMeters><HeartRateBpm><Value>%d</Value></HeartRateBpm></Trackpoint>`,
			start.Add(time.Duration(i)*time.Second).Format(time.RFC3339), 52+float64(i)*0.00005, 40+i%7, i*6, 120+i%20)
	}
	b.WriteString(`</Track></Lap></Activity></Activities></TrainingCenterDatabase>`)
	return []byte(b.String())
}

// app is an API client without cookies, like the Android apps.
type app struct {
	t     *testing.T
	base  string
	token string
}

func (a *app) do(method, path string, body io.Reader, ctype string) (int, map[string]any, []byte) {
	a.t.Helper()
	req, _ := http.NewRequest(method, a.base+path, body)
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	if a.token != "" {
		req.Header.Set("Authorization", "Bearer "+a.token)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		a.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	var m map[string]any
	json.Unmarshal(raw, &m)
	return res.StatusCode, m, raw
}

func (a *app) form(path string, v url.Values) (int, map[string]any) {
	code, m, _ := a.do("POST", path, strings.NewReader(v.Encode()), "application/x-www-form-urlencoded")
	return code, m
}

func (a *app) upload(name string, data []byte, fields map[string]string) (int, map[string]any) {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for k, v := range fields {
		mw.WriteField(k, v)
	}
	fw, _ := mw.CreateFormFile("file", name)
	fw.Write(data)
	mw.Close()
	code, m, _ := a.do("POST", "/api/v3/uploads", &body, mw.FormDataContentType())
	return code, m
}

func TestStravaCompatibleAPI(t *testing.T) {
	ts, c := newTestServer(t)
	post(t, c, ts, "/setup", url.Values{"username": {"me"}, "password": {"correct horse"}, "password2": {"correct horse"}}, ts.URL)

	// Register the app in the settings; the secret is shown once.
	req, _ := http.NewRequest("POST", ts.URL+"/settings/apps", strings.NewReader(url.Values{"name": {"Hausrunde"}, "callback_domain": {"localhost"}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", ts.URL)
	res, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(res.Body)
	res.Body.Close()
	m := regexp.MustCompile(`Client ID</span> <code>(\d+)</code>[\s\S]*Client Secret</span> <code>([0-9a-f]{40})</code>`).FindSubmatch(page)
	if res.StatusCode != 200 || m == nil {
		t.Fatalf("register: %d %s", res.StatusCode, page)
	}
	clientID, secret := string(m[1]), string(m[2])

	// Consent page: unknown redirect domains are refused, the form may redirect to the app.
	authURL := "/oauth/mobile/authorize?client_id=" + clientID + "&response_type=code&approval_prompt=auto&scope=activity:write,activity:read_all,read,read_all,bogus&redirect_uri="
	if res, _ := get(t, c, ts.URL+authURL+url.QueryEscape("hausrunde://evil.example/strava")); res.StatusCode != 400 {
		t.Fatal("foreign redirect accepted", res.StatusCode)
	}
	res, body := get(t, c, ts.URL+authURL+url.QueryEscape("hausrunde://localhost/rydr"))
	if res.StatusCode != 200 || !strings.Contains(body, "Hausrunde") || !strings.Contains(res.Header.Get("Content-Security-Policy"), "form-action 'self' hausrunde:") {
		t.Fatal("consent page", res.StatusCode, res.Header.Get("Content-Security-Policy"))
	}
	res = post(t, c, ts, "/oauth/authorize", url.Values{"client_id": {clientID}, "redirect_uri": {"hausrunde://localhost/rydr"},
		"scope": {"activity:write,activity:read_all,read,read_all,bogus"}, "state": {"xyz"}, "decision": {"allow"}}, ts.URL)
	loc, _ := url.Parse(res.Header.Get("Location"))
	if res.StatusCode != 303 || loc.Scheme != "hausrunde" || loc.Query().Get("state") != "xyz" || loc.Query().Get("scope") != "activity:write,activity:read_all,read,read_all" {
		t.Fatal("redirect", res.StatusCode, loc)
	}
	code := loc.Query().Get("code")

	a := &app{t: t, base: ts.URL}
	if st, _ := a.form("/oauth/token", url.Values{"client_id": {clientID}, "client_secret": {"wrong"}, "code": {code}, "grant_type": {"authorization_code"}}); st != 401 {
		t.Fatal("wrong secret accepted", st)
	}
	st, tok := a.form("/oauth/token", url.Values{"client_id": {clientID}, "client_secret": {secret}, "code": {code}, "grant_type": {"authorization_code"}})
	if st != 200 || tok["access_token"] == nil || tok["refresh_token"] == nil || tok["athlete"].(map[string]any)["firstname"] != "me" {
		t.Fatal("token", st, tok)
	}
	if st, _ := a.form("/oauth/token", url.Values{"client_id": {clientID}, "client_secret": {secret}, "code": {code}, "grant_type": {"authorization_code"}}); st != 400 {
		t.Fatal("code used twice", st)
	}
	a.token = tok["access_token"].(string)

	// Cookies are no API access.
	if res, _ := get(t, c, ts.URL+"/api/v3/athlete"); res.StatusCode != 401 {
		t.Fatal("session cookie opened the API", res.StatusCode)
	}

	// Upload as Hausrunde does, then mark it as a virtual ride.
	start := time.Date(2026, 12, 1, 17, 0, 0, 0, time.UTC)
	st, up := a.upload("ride.tcx", tcx(start, 600), map[string]string{"data_type": "tcx", "name": "Training 28km", "external_id": "ride.tcx"})
	if st != 201 || up["error"] != nil || up["activity_id"] == nil {
		t.Fatal("upload", st, up)
	}
	id := int64(up["activity_id"].(float64))
	_, polled, _ := a.do("GET", fmt.Sprintf("/api/v3/uploads/%.0f", up["id"]), nil, "")
	if polled["activity_id"].(float64) != float64(id) {
		t.Fatal("upload status", polled)
	}
	st, act, _ := a.do("PUT", fmt.Sprint("/api/v3/activities/", id), strings.NewReader(`{"sport_type":"VirtualRide","trainer":true,"gear_id":"none"}`), "application/json")
	if st != 200 || act["sport_type"] != "VirtualRide" || act["trainer"] != true || act["gear_id"] != nil || act["name"] != "Training 28km" ||
		act["device_name"] != "Hausrunde" { // the file names no device: credited to the app
		t.Fatal("put", st, act)
	}
	// A virtual world has no place on a map of the real one.
	if _, body := get(t, c, fmt.Sprint(ts.URL, "/activities/", id)); strings.Contains(body, `id="map"`) || !strings.Contains(body, `id="chart"`) {
		t.Fatal("map shown for a virtual ride")
	}
	if st, _, _ := a.do("PUT", fmt.Sprint("/api/v3/activities/", id), strings.NewReader(`{"sport_type":"Teleport"}`), "application/json"); st != 400 {
		t.Fatal("bad sport accepted", st)
	}

	// The same file again: duplicate, with the id where the apps look for it.
	_, dup := a.upload("ride.tcx", tcx(start, 600), map[string]string{"data_type": "tcx"})
	if e, _ := dup["error"].(string); !strings.Contains(e, "duplicate") || !strings.Contains(e, fmt.Sprint("activities/", id)) {
		t.Fatal("duplicate", dup)
	}
	_, bad := a.upload("x.fit", []byte("nonsense"), nil)
	if bad["error"] == nil || bad["activity_id"] != nil {
		t.Fatal("bad file", bad)
	}

	// Browsing as Hausrunde does.
	_, _, raw := a.do("GET", "/api/v3/athlete/activities?page=1&per_page=50", nil, "")
	var list []map[string]any
	json.Unmarshal(raw, &list)
	if len(list) != 1 || list[0]["start_date"] != "2026-12-01T17:00:00Z" || len(list[0]["start_latlng"].([]any)) != 2 {
		t.Fatalf("list %s", raw)
	}
	_, _, raw = a.do("GET", "/api/v3/athlete/activities?page=2&per_page=50", nil, "")
	if string(bytes.TrimSpace(raw)) != "[]" {
		t.Fatalf("page 2 %s", raw)
	}
	_, streams, _ := a.do("GET", fmt.Sprintf("/api/v3/activities/%d/streams?keys=latlng,altitude&key_by_type=true", id), nil, "")
	ll := streams["latlng"].(map[string]any)["data"].([]any)
	alt := streams["altitude"].(map[string]any)["data"].([]any)
	if len(ll) != 600 || len(alt) != 600 || streams["distance"] == nil || ll[0].([]any)[0].(float64) != 52 {
		t.Fatal("streams", len(ll), len(alt))
	}
	if _, _, raw := a.do("GET", "/api/v3/athlete/routes?page=1&per_page=50", nil, ""); string(bytes.TrimSpace(raw)) != "[]" {
		t.Fatal("routes", string(raw))
	}

	// Refresh: new access token, old one invalid, refresh token unchanged.
	st, ref := a.form("/oauth/token", url.Values{"client_id": {clientID}, "client_secret": {secret}, "refresh_token": {tok["refresh_token"].(string)}, "grant_type": {"refresh_token"}})
	if st != 200 || ref["access_token"] == a.token || ref["refresh_token"] != tok["refresh_token"] {
		t.Fatal("refresh", st, ref)
	}
	if st, _, _ := a.do("GET", "/api/v3/athlete", nil, ""); st != 401 {
		t.Fatal("old access token still valid", st)
	}
	a.token = ref["access_token"].(string)
	if st, ath, _ := a.do("GET", "/api/v3/athlete", nil, ""); st != 200 || ath["username"] != "me" {
		t.Fatal("athlete", st, ath)
	}

	// A token without activity:write cannot upload.
	res = post(t, c, ts, "/oauth/authorize", url.Values{"client_id": {clientID}, "redirect_uri": {"hausrunde://localhost/rydr"}, "scope": {"read"}, "decision": {"allow"}}, ts.URL)
	loc, _ = url.Parse(res.Header.Get("Location"))
	_, rt := a.form("/oauth/token", url.Values{"client_id": {clientID}, "client_secret": {secret}, "code": {loc.Query().Get("code")}, "grant_type": {"authorization_code"}})
	ro := &app{t: t, base: ts.URL, token: rt["access_token"].(string)}
	if st, _ := ro.upload("ride.tcx", tcx(start.Add(time.Hour), 60), nil); st != 401 {
		t.Fatal("upload without scope", st)
	}

	// Deny sends the error back to the app.
	res = post(t, c, ts, "/oauth/authorize", url.Values{"client_id": {clientID}, "redirect_uri": {"hausrunde://localhost/rydr"}, "decision": {"deny"}}, ts.URL)
	if loc, _ := url.Parse(res.Header.Get("Location")); loc.Query().Get("error") != "access_denied" || loc.Query().Get("code") != "" {
		t.Fatal("deny", loc)
	}

	// Deauthorize ends the connection.
	if st, _ := a.form("/oauth/deauthorize", url.Values{"access_token": {a.token}}); st != 200 {
		t.Fatal("deauthorize", st)
	}
	if st, _, _ := a.do("GET", "/api/v3/athlete", nil, ""); st != 401 {
		t.Fatal("token valid after deauthorize", st)
	}
	// Deleting the app ends all its connections.
	post(t, c, ts, "/settings/apps/1/delete", nil, ts.URL)
	if st, _, _ := ro.do("GET", "/api/v3/athlete", nil, ""); st != 401 {
		t.Fatal("token valid after app deletion", st)
	}
}
