package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"rydr/internal/analysis"
	"rydr/internal/auth"
	"rydr/internal/formats"
	"rydr/internal/geo"
	"rydr/internal/i18n"
	"rydr/internal/ingest"
	"rydr/internal/store"
)

// The part of Strava's API v3 that apps use to upload and to look up
// activities. Field names, status codes and error shapes follow Strava, so an
// app only needs another base address.

const tokenKey ctxKey = 2

func tokenFrom(r *http.Request) *store.Token {
	t, _ := r.Context().Value(tokenKey).(*store.Token)
	return t
}

// apiError answers like Strava's API.
func apiError(w http.ResponseWriter, status int, message, resource, field, code string) {
	replyJSON(w, status, map[string]any{
		"message": message,
		"errors":  []map[string]string{{"resource": resource, "field": field, "code": code}},
	})
}

// api requires a valid access token with one of the given scopes (none: any).
// Session cookies do not count here.
func (s *Server) api(scopes []string, h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tok := bearer(r)
		if tok == "" {
			tok = r.URL.Query().Get("access_token")
		}
		t, err := s.store.TokenByAccess(r.Context(), auth.HashToken(tok))
		if err != nil {
			apiError(w, http.StatusUnauthorized, "Authorization Error", "Athlete", "access_token", "invalid")
			return
		}
		if len(scopes) > 0 && !hasScope(t.Scope, scopes...) {
			apiError(w, http.StatusUnauthorized, "Authorization Error", "AccessToken", strings.ReplaceAll(scopes[0], ":", "_")+"_permission", "missing")
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		h(w, r.WithContext(context.WithValue(r.Context(), tokenKey, t)))
	})
}

var (
	readScopes  = []string{"activity:read", "activity:read_all", "activity:write"}
	writeScopes = []string{"activity:write"}
)

func (s *Server) apiRoutes() {
	m := s.mux
	m.Handle("GET /api/v3/athlete", s.api(nil, s.apiAthlete))
	m.Handle("GET /api/v3/athlete/activities", s.api(readScopes, s.apiActivities))
	m.Handle("GET /api/v3/activities/{id}", s.api(readScopes, s.apiActivity))
	m.Handle("PUT /api/v3/activities/{id}", s.api(writeScopes, s.apiUpdateActivity))
	m.Handle("GET /api/v3/activities/{id}/streams", s.api(readScopes, s.apiStreams))
	m.Handle("POST /api/v3/uploads", s.api(writeScopes, s.apiUpload))
	m.Handle("GET /api/v3/uploads/{id}", s.api(nil, s.apiUploadStatus))
	// Routes come with a later milestone; until then the lists are empty.
	m.Handle("GET /api/v3/athlete/routes", s.api(nil, s.apiNoRoutes))
	m.Handle("GET /api/v3/athletes/{id}/routes", s.api(nil, s.apiNoRoutes))
	m.Handle("/api/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		apiError(w, http.StatusNotFound, "Resource Not Found", "", "path", "not supported by Rydr")
	}))
}

func (s *Server) apiAthlete(w http.ResponseWriter, r *http.Request) {
	u, err := s.store.FirstUser(r.Context())
	if err != nil {
		apiError(w, http.StatusInternalServerError, "Error", "Athlete", "", "error")
		return
	}
	replyJSON(w, http.StatusOK, athleteJSON(u))
}

func (s *Server) apiNoRoutes(w http.ResponseWriter, r *http.Request) {
	replyJSON(w, http.StatusOK, []any{})
}

// apiActivities lists activities like GET /athlete/activities: newest first,
// or oldest first when only "after" is given.
func (s *Server) apiActivities(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	num := func(k string, def int64) int64 {
		if v, err := strconv.ParseInt(q.Get(k), 10, 64); err == nil {
			return v
		}
		return def
	}
	page := max(1, int(num("page", 1)))
	perPage := min(200, max(1, int(num("per_page", 30))))
	f := store.Filter{Limit: perPage, Offset: (page - 1) * perPage}
	if v := num("before", 0); v > 0 {
		f.Before = time.Unix(v, 0)
	}
	if v := num("after", 0); v > 0 {
		f.After = time.Unix(v, 0)
		f.Ascending = f.Before.IsZero()
	}
	list, _, err := s.store.Activities(r.Context(), f)
	if err != nil {
		apiError(w, http.StatusInternalServerError, "Error", "Activity", "", "error")
		return
	}
	out := make([]map[string]any, 0, len(list))
	for _, a := range list {
		out = append(out, activityJSON(a, false))
	}
	replyJSON(w, http.StatusOK, out)
}

func (s *Server) apiActivityFromPath(w http.ResponseWriter, r *http.Request) (*store.Activity, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var a *store.Activity
	if err == nil {
		a, err = s.store.Activity(r.Context(), id)
	}
	if err != nil {
		apiError(w, http.StatusNotFound, "Record Not Found", "Activity", "id", "invalid")
		return nil, false
	}
	return a, true
}

func (s *Server) apiActivity(w http.ResponseWriter, r *http.Request) {
	if a, ok := s.apiActivityFromPath(w, r); ok {
		replyJSON(w, http.StatusOK, activityJSON(a, true))
	}
}

// apiUpdateActivity changes name, description, sport and the trainer flag.
// The body is JSON or a form, as with Strava; other fields (gear_id, commute, …)
// are accepted and ignored.
func (s *Server) apiUpdateActivity(w http.ResponseWriter, r *http.Request) {
	a, ok := s.apiActivityFromPath(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
	fields := map[string]any{}
	if ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); ct == "application/json" {
		if err := json.NewDecoder(r.Body).Decode(&fields); err != nil {
			apiError(w, http.StatusBadRequest, "Bad Request", "Activity", "body", "invalid")
			return
		}
	} else if err := r.ParseForm(); err == nil {
		for k := range r.PostForm {
			fields[k] = r.PostForm.Get(k)
		}
	}
	e := store.ActivityEdit{Name: a.Name, Description: a.Description, Sport: a.Sport, Trainer: a.Trainer}
	if v, ok := fields["name"].(string); ok && strings.TrimSpace(v) != "" {
		e.Name = strings.TrimSpace(v)
	}
	if v, ok := fields["description"].(string); ok {
		e.Description = v
	}
	for _, k := range []string{"type", "sport_type"} { // sport_type wins
		if v, ok := fields[k].(string); ok && v != "" {
			if !slices.Contains(i18n.Sports, v) {
				apiError(w, http.StatusBadRequest, "Bad Request", "Activity", k, "invalid")
				return
			}
			e.Sport = v
		}
	}
	if v, ok := fields["trainer"]; ok {
		e.Trainer = truthy(v)
	}
	if err := s.store.UpdateActivityByApp(r.Context(), a.ID, e); err != nil {
		apiError(w, http.StatusInternalServerError, "Error", "Activity", "", "error")
		return
	}
	s.reanalyze(r.Context(), a.ID)
	a, _ = s.store.Activity(r.Context(), a.ID)
	replyJSON(w, http.StatusOK, activityJSON(a, true))
}

// reanalyze recomputes an activity's best efforts after a change of sport.
func (s *Server) reanalyze(ctx context.Context, id int64) {
	a, err := s.store.Activity(ctx, id)
	if err == nil {
		err = analysis.Update(ctx, s.store, a)
	}
	if err != nil {
		log.Printf("analysis of activity %d: %v", id, err)
	}
}

func truthy(v any) bool {
	switch v := v.(type) {
	case bool:
		return v
	case float64:
		return v != 0
	case string:
		b, err := strconv.ParseBool(v)
		return err == nil && b || v == "1"
	}
	return false
}

// apiUpload imports a file. Rydr processes it at once, so the answer already
// carries the activity id (or the error); GET /uploads/{id} repeats it.
func (s *Server) apiUpload(w http.ResponseWriter, r *http.Request) {
	t := tokenFrom(r)
	r.Body = http.MaxBytesReader(w, r.Body, maxUpload)
	f, hdr, err := r.FormFile("file")
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			apiError(w, http.StatusRequestEntityTooLarge, "Bad Request", "Upload", "file", "too large")
			return
		}
		apiError(w, http.StatusBadRequest, "Bad Request", "Upload", "file", "empty")
		return
	}
	defer f.Close()
	data, err := io.ReadAll(f)
	if err != nil {
		apiError(w, http.StatusBadRequest, "Bad Request", "Upload", "file", "invalid")
		return
	}
	o := ingest.Options{
		FileName: hdr.Filename, DataType: r.FormValue("data_type"), Source: "api",
		ExternalID: r.FormValue("external_id"), Name: r.FormValue("name"), Description: r.FormValue("description"),
		Lang: s.store.Setting(r.Context(), "lang", i18n.FromRequest(r)),
	}
	if v := r.FormValue("trainer"); v != "" {
		b := truthy(v)
		o.Trainer = &b
	}
	if v := r.FormValue("sport_type"); slices.Contains(i18n.Sports, v) {
		o.Sport = v
	}
	// A file without a device name, such as Hausrunde's, is credited to the app.
	if app, err := s.store.AppByID(r.Context(), t.AppID); err == nil {
		o.Device = app.Name
	}
	u := store.Upload{AppID: t.AppID, ExternalID: o.ExternalID}
	res, err := s.ingest.Import(r.Context(), data, o)
	switch {
	case errors.Is(err, formats.ErrUnknownFormat):
		u.Error = "Unknown file format. Rydr reads FIT, GPX and TCX (also gzip-compressed)."
	case err != nil:
		u.Error = err.Error()
	case res.Duplicate:
		// Apps find the id of the existing activity in this text, as with Strava.
		u.Error = fmt.Sprintf("%s duplicate of /activities/%d", hdr.Filename, res.ID)
	default:
		u.ActivityID = res.ID
	}
	if u.ID, err = s.store.AddUpload(r.Context(), &u); err != nil {
		apiError(w, http.StatusInternalServerError, "Error", "Upload", "", "error")
		return
	}
	log.Printf("api upload %q: activity %d %s", hdr.Filename, u.ActivityID, u.Error)
	replyJSON(w, http.StatusCreated, uploadJSON(&u))
}

func (s *Server) apiUploadStatus(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var u *store.Upload
	if err == nil {
		u, err = s.store.UploadByID(r.Context(), id, tokenFrom(r).AppID)
	}
	if err != nil {
		apiError(w, http.StatusNotFound, "Record Not Found", "Upload", "id", "invalid")
		return
	}
	if u.ActivityID > 0 {
		if _, err := s.store.Activity(r.Context(), u.ActivityID); err != nil {
			u.ActivityID = 0
		}
	}
	replyJSON(w, http.StatusOK, uploadJSON(u))
}

func uploadJSON(u *store.Upload) map[string]any {
	m := map[string]any{"id": u.ID, "id_str": strconv.FormatInt(u.ID, 10), "external_id": u.ExternalID, "error": nil, "activity_id": nil}
	switch {
	case u.Error != "":
		m["error"] = u.Error
		m["status"] = "There was an error processing your activity."
	case u.ActivityID > 0:
		m["activity_id"] = u.ActivityID
		m["status"] = "Your activity is ready."
	default:
		m["status"] = "The created activity has been deleted."
	}
	return m
}

// activityJSON is Strava's SummaryActivity, or DetailedActivity with detail.
func activityJSON(a *store.Activity, detail bool) map[string]any {
	zero := func(v float64) float64 {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return 0
		}
		return v
	}
	_, offset := a.Local().Zone()
	m := map[string]any{
		"id": a.ID, "resource_state": 2, "external_id": a.ExternalID,
		"athlete":              map[string]any{"id": 1, "resource_state": 1},
		"name":                 a.Name,
		"distance":             zero(a.Distance),
		"moving_time":          int(zero(a.MovingTime)),
		"elapsed_time":         int(zero(a.ElapsedTime)),
		"total_elevation_gain": zero(a.Ascent),
		"type":                 a.Sport,
		"sport_type":           a.Sport,
		"start_date":           a.Start.UTC().Format(time.RFC3339),
		// Strava writes local time with a Z.
		"start_date_local": a.Local().Format("2006-01-02T15:04:05") + "Z",
		"timezone":         fmt.Sprintf("(GMT%+03d:%02d)", offset/3600, abs(offset%3600)/60),
		"utc_offset":       offset,
		"trainer":          a.Trainer,
		"commute":          false,
		"manual":           a.FilePath == "",
		"private":          true,
		"visibility":       "only_me",
		"gear_id":          nil,
		"average_speed":    zero(a.AvgSpeed),
		"max_speed":        zero(a.MaxSpeed),
		"has_heartrate":    !math.IsNaN(a.AvgHR),
		"device_watts":     !math.IsNaN(a.AvgPower),
		"start_latlng":     []float64{},
		"end_latlng":       []float64{},
		"map":              map[string]any{"id": fmt.Sprintf("a%d", a.ID), "summary_polyline": a.Polyline, "resource_state": 2},
	}
	if a.Polyline != "" {
		if pts := geo.DecodePolyline(a.Polyline); len(pts) > 0 {
			first, last := pts[0], pts[len(pts)-1]
			m["start_latlng"] = []float64{first.Lat, first.Lon}
			m["end_latlng"] = []float64{last.Lat, last.Lon}
		}
	}
	opt := func(k string, v float64) {
		if !math.IsNaN(v) && !math.IsInf(v, 0) {
			m[k] = v
		}
	}
	opt("average_heartrate", a.AvgHR)
	opt("max_heartrate", a.MaxHR)
	opt("average_cadence", a.AvgCadence)
	opt("average_watts", a.AvgPower)
	opt("max_watts", a.MaxPower)
	opt("weighted_average_watts", a.NP)
	opt("kilojoules", a.WorkKJ)
	opt("average_temp", a.AvgTemp)
	if detail {
		m["resource_state"] = 3
		m["description"] = a.Description
		m["device_name"] = a.Device
		m["calories"] = zero(a.Calories)
		m["map"].(map[string]any)["polyline"] = a.Polyline
	}
	return m
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// streamTypes maps Strava's stream types to Rydr's channels and their decimals.
var streamTypes = map[string]struct {
	channel string
	dec     float64
}{
	"time": {"time", 1}, "distance": {"dist", 10}, "altitude": {"alt", 10}, "velocity_smooth": {"speed", 1000},
	"heartrate": {"hr", 1}, "cadence": {"cad", 1}, "watts": {"power", 1}, "temp": {"temp", 1},
}

// apiStreams returns the requested streams in full resolution. Gaps (a sample
// without that value) are filled with the neighbouring value, so all streams
// keep the same length as with Strava.
func (s *Server) apiStreams(w http.ResponseWriter, r *http.Request) {
	a, ok := s.apiActivityFromPath(w, r)
	if !ok {
		return
	}
	st, err := s.store.Streams(r.Context(), a.ID)
	if err != nil {
		apiError(w, http.StatusInternalServerError, "Error", "Stream", "", "error")
		return
	}
	keys := strings.Split(r.URL.Query().Get("keys"), ",")
	if !slices.Contains(keys, "distance") {
		keys = append(keys, "distance") // Strava always adds the series type
	}
	var list []map[string]any
	byType := map[string]any{}
	add := func(typ string, data any, n int) {
		e := map[string]any{"type": typ, "data": data, "series_type": "distance", "original_size": n, "resolution": "high"}
		list = append(list, e)
		byType[typ] = e
	}
	if st != nil {
		var done []string
		for _, k := range keys {
			k = strings.TrimSpace(k)
			if slices.Contains(done, k) {
				continue
			}
			done = append(done, k)
			if k == "latlng" {
				lat, lon := filled(st.Channels["lat"]), filled(st.Channels["lon"])
				if lat == nil || lon == nil {
					continue
				}
				pts := make([][2]float64, len(lat))
				for i := range lat {
					pts[i] = [2]float64{round(lat[i], 1e6), round(lon[i], 1e6)}
				}
				add(k, pts, st.N)
				continue
			}
			t, ok := streamTypes[k]
			if !ok {
				continue
			}
			vals := filled(st.Channels[t.channel])
			if vals == nil {
				continue
			}
			for i := range vals {
				vals[i] = round(vals[i], t.dec)
			}
			add(k, vals, st.N)
		}
	}
	if b, _ := strconv.ParseBool(r.URL.Query().Get("key_by_type")); b {
		replyJSON(w, http.StatusOK, byType)
		return
	}
	if list == nil {
		list = []map[string]any{}
	}
	replyJSON(w, http.StatusOK, list)
}

// filled copies a channel with gaps filled from the previous value (leading
// gaps from the first value); nil if the channel has no value at all.
func filled(c []float64) []float64 {
	first := slices.IndexFunc(c, func(v float64) bool { return !math.IsNaN(v) })
	if first < 0 {
		return nil
	}
	out := make([]float64, len(c))
	last := c[first]
	for i, v := range c {
		if !math.IsNaN(v) {
			last = v
		}
		out[i] = last
	}
	return out
}

func round(v, f float64) float64 { return math.Round(v*f) / f }
