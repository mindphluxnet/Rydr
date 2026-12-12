package web

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"rydr/internal/analysis"
	"rydr/internal/formats"
	"rydr/internal/i18n"
	"rydr/internal/ingest"
	"rydr/internal/photos"
	"rydr/internal/stats"
	"rydr/internal/store"
	"rydr/internal/track"
)

type dashData struct {
	Week, LastWeek, Month, Year store.Totals
	YearNum                     int
	Streak                      stats.Streak
	Recent                      []*store.Activity
	Avg12                       store.Totals // weekly average of the 12 weeks before this one
	Fresh                       []badge
	Goal                        float64 // yearly goal in metres
	GoalPct                     float64
	GoalPlan                    float64 // metres the goal asks for by today
	Today                       analysis.Day
	HasForm                     bool
	FormState                   string
	FormChart                   string // fitness of the last 90 days
}

func (s *Server) dashboard(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	now := time.Now().In(s.cfg.Zone)
	week := stats.WeekStart(now)
	month := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, s.cfg.Zone)
	year := time.Date(now.Year(), 1, 1, 0, 0, 0, 0, s.cfg.Zone)
	d := dashData{YearNum: now.Year()}
	var err error
	get := func(from, to time.Time) store.Totals {
		var t store.Totals
		if err == nil {
			t, err = s.store.TotalsBetween(ctx, from, to)
		}
		return t
	}
	end := now.Add(24 * time.Hour)
	d.Week, d.LastWeek = get(week, end), get(week.AddDate(0, 0, -7), week)
	d.Month, d.Year = get(month, end), get(year, end)
	avg := get(week.AddDate(0, 0, -84), week)
	d.Avg12 = store.Totals{Count: avg.Count, Distance: avg.Distance / 12, MovingTime: avg.MovingTime / 12, Ascent: avg.Ascent / 12}
	if g := s.profile(ctx).GoalKm; g > 0 {
		days := float64(time.Date(now.Year(), 12, 31, 0, 0, 0, 0, time.UTC).YearDay())
		d.Goal = g * 1000
		d.GoalPct = min(100, 100*d.Year.Distance/d.Goal)
		d.GoalPlan = d.Goal * float64(now.YearDay()) / days
	}
	if err == nil {
		var days []string
		days, err = s.store.StartDays(ctx, time.Time{})
		d.Streak = stats.Streaks(days, now)
	}
	if err == nil {
		d.Recent, _, err = s.store.Activities(ctx, store.Filter{Limit: 6})
	}
	if err == nil {
		lang := i18n.FromRequest(r)
		d.Fresh = s.freshBests(ctx, lang)
		if tr, terr := s.training(ctx, s.profile(ctx)); terr == nil && len(tr.Days) > 0 {
			d.Today, d.HasForm = tr.Days[len(tr.Days)-1], true
			d.FormState = i18n.T(lang, formState(d.Today.Form()))
			days := tr.Days[max(0, len(tr.Days)-90):]
			var c lineChart
			c.Kind, c.Label, c.Height = "line", i18n.T(lang, "Fitness"), 130
			c.X.Min, c.X.Max = dayNum(days[0].Date), dayNum(days[len(days)-1].Date)
			c.X.Ticks = dateTicks(lang, days[0].Date, days[len(days)-1].Date)
			ser := lineSeries{Name: i18n.T(lang, "Fitness"), Cls: "s1"}
			for _, x := range days {
				n := dayNum(x.Date)
				ser.Pts = append(ser.Pts, [2]float64{n, round1(x.Fitness)})
				ser.Labels = append(ser.Labels, i18n.Number(lang, x.Fitness, 0))
				c.Hover = append(c.Hover, [2]any{n, i18n.ShortDate(lang, x.Date)})
			}
			c.Series = []lineSeries{ser}
			d.FormChart = toJSON(c)
		}
	}
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	s.render(w, r, http.StatusOK, "dashboard", page{Title: "Overview", Nav: "dashboard", Data: d})
}

type listData struct {
	Activities []*store.Activity
	Total      int
	Page       int
	Pages      int
	Query      string
	Family     string
	Bike       *store.Bike // only the activities on this bike
	PrevURL    string
	NextURL    string
}

func (s *Server) activityList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	const per = 30
	pg, _ := strconv.Atoi(q.Get("page"))
	pg = max(pg, 1)
	f := store.Filter{Family: q.Get("sport"), Query: q.Get("q"), Offset: (pg - 1) * per, Limit: per}
	var bike *store.Bike
	if id, err := strconv.ParseInt(q.Get("bike"), 10, 64); err == nil {
		if bike, err = s.store.Bike(r.Context(), id); err == nil {
			f.BikeID = id
		}
	}
	list, total, err := s.store.Activities(r.Context(), f)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	d := listData{Activities: list, Total: total, Page: pg, Pages: max(1, (total+per-1)/per), Query: f.Query, Family: f.Family, Bike: bike}
	link := func(p int) string {
		v := r.URL.Query()
		v.Set("page", strconv.Itoa(p))
		return "/activities?" + v.Encode()
	}
	if pg > 1 {
		d.PrevURL = link(pg - 1)
	}
	if pg < d.Pages {
		d.NextURL = link(pg + 1)
	}
	s.render(w, r, http.StatusOK, "activities", page{Title: "Activities", Nav: "activities", Data: d})
}

func (s *Server) activityFromPath(w http.ResponseWriter, r *http.Request) (*store.Activity, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.fail(w, r, http.StatusNotFound, "Activity not found.")
		return nil, false
	}
	a, err := s.store.Activity(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		s.fail(w, r, http.StatusNotFound, "Activity not found.")
		return nil, false
	}
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, err.Error())
		return nil, false
	}
	return a, true
}

type activityData struct {
	A        *store.Activity
	Laps     []store.Lap
	Photos   []*store.Photo
	Streams  map[string]bool // which channels exist
	Map      bool            // a track in the real world, not on a trainer or in a virtual world
	Tiles    string
	Attrib   string
	Edit     bool
	Parts    []store.Part      // recordings joined in after the activity's own file
	Bike     *store.Bike       // the bike it was ridden on
	Bikes    []*store.Bike     // to choose from when editing: those in use and the activity's own
	JoinWith []*store.Activity // the activities just before and after that it can be joined with

	Badges     []badge
	PowerZones []zoneRow
	HRZones    []zoneRow
	CurveChart string // power curve of the activity against the 90 days before
	Profile    profile

	FTP            float64 // in force at the start
	MaxHR          float64 // in force at the start
	MaxHREstimated bool
	FTPNote        string // where it comes from, if not entered
	Load           activityLoad
	HasLoad        bool
	Route          *store.Route
	RouteRank      int // by moving time, among all rides of the route
	Efforts        []effortRow
	CanMark        bool // a segment can be marked on the chart
}

type effortRow struct {
	SegmentID   int64
	Name        string
	Time, Speed string
	Power, HR   string
	Rank, Of    int
}

func (s *Server) activityPage(w http.ResponseWriter, r *http.Request) {
	a, ok := s.activityFromPath(w, r)
	if !ok {
		return
	}
	laps, err := s.store.Laps(r.Context(), a.ID)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	ps, err := s.store.Photos(r.Context(), a.ID)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	d := activityData{A: a, Photos: ps, Map: a.HasMap() && analysis.Outdoor(a), Tiles: s.cfg.TileURL, Attrib: s.cfg.TileAttribution, Edit: r.URL.Query().Has("edit")}
	if len(laps) > 1 {
		d.Laps = laps
	}
	if d.Parts, err = s.store.Parts(r.Context(), a.ID); err != nil {
		s.fail(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	if a.BikeID != 0 {
		d.Bike, _ = s.store.Bike(r.Context(), a.BikeID)
	}
	if d.Edit {
		d.JoinWith = s.joinCandidates(r.Context(), a)
		bikes, err := s.store.Bikes(r.Context())
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, err.Error())
			return
		}
		for _, b := range bikes {
			if !b.Retired || b.ID == a.BikeID {
				d.Bikes = append(d.Bikes, b)
			}
		}
	}
	s.addInsights(r.Context(), i18n.FromRequest(r), &d)
	s.render(w, r, http.StatusOK, "activity", page{Title: a.Name, Nav: "activities", Data: d})
}

// activityStreams sends the streams for map and chart, thinned to at most ~2500 points.
func (s *Server) activityStreams(w http.ResponseWriter, r *http.Request) {
	a, ok := s.activityFromPath(w, r)
	if !ok {
		return
	}
	st, err := s.store.Streams(r.Context(), a.ID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	var b bytes.Buffer
	b.WriteString("{")
	if st != nil {
		step := max(1, (st.N+2499)/2500)
		idx := make([]int, 0, st.N/step+2)
		for i := 0; i < st.N; i += step {
			idx = append(idx, i)
		}
		if st.N > 0 && idx[len(idx)-1] != st.N-1 {
			idx = append(idx, st.N-1)
		}
		first := true
		for _, name := range []string{"time", "lat", "lon", "alt", "dist", "speed", "hr", "cad", "power", "temp"} {
			vals, ok := st.Channels[name]
			if !ok {
				continue
			}
			dec := 1
			switch name {
			case "lat", "lon":
				dec = 6
			case "speed":
				dec = 2
			case "time", "hr", "cad", "power":
				dec = 0
			}
			if !first {
				b.WriteString(",")
			}
			first = false
			fmt.Fprintf(&b, "%q:[", name)
			for j, i := range idx {
				if j > 0 {
					b.WriteByte(',')
				}
				v := vals[i]
				if math.IsNaN(v) || math.IsInf(v, 0) {
					b.WriteString("null")
				} else {
					b.WriteString(strconv.FormatFloat(v, 'f', dec, 64))
				}
			}
			b.WriteString("]")
		}
	}
	b.WriteString("}")
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "private, max-age=300")
	w.Write(b.Bytes())
}

var unsafeChars = regexp.MustCompile(`[^\p{L}\p{N}._-]+`)

// joinCandidates returns the activities right before and after a that it can
// be joined with.
func (s *Server) joinCandidates(ctx context.Context, a *store.Activity) []*store.Activity {
	family := track.Family(a.Sport)
	var out []*store.Activity
	for _, f := range []store.Filter{{Family: family, Before: a.Start, Limit: 1}, {Family: family, After: a.Start, Ascending: true, Limit: 1}} {
		as, _, err := s.store.Activities(ctx, f)
		if err != nil {
			log.Printf("activity %d: %v", a.ID, err)
			return nil
		}
		for _, b := range as {
			if ingest.Joinable(a, b) {
				out = append(out, b)
			}
		}
	}
	return out
}

func (s *Server) activityJoin(w http.ResponseWriter, r *http.Request) {
	a, ok := s.activityFromPath(w, r)
	if !ok {
		return
	}
	other, err := strconv.ParseInt(r.FormValue("with"), 10, 64)
	if err != nil {
		s.fail(w, r, http.StatusBadRequest, "These activities cannot be joined.")
		return
	}
	id, err := s.ingest.Join(r.Context(), a.ID, other)
	switch {
	case errors.Is(err, ingest.ErrNoJoin) || errors.Is(err, store.ErrNotFound):
		s.fail(w, r, http.StatusBadRequest, "These activities cannot be joined.")
		return
	case err != nil:
		s.fail(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/activities/%d", id), http.StatusSeeOther)
}

func (s *Server) activityOriginal(w http.ResponseWriter, r *http.Request) {
	a, ok := s.activityFromPath(w, r)
	if !ok {
		return
	}
	file, format := a.FilePath, a.FileFormat
	if n, err := strconv.Atoi(r.URL.Query().Get("part")); err == nil && n > 0 {
		parts, err := s.store.Parts(r.Context(), a.ID)
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, err.Error())
			return
		}
		file = ""
		for _, p := range parts {
			if p.Index == n {
				file, format = p.FilePath, p.FileFormat
			}
		}
	}
	if file == "" {
		s.fail(w, r, http.StatusNotFound, "This activity has no file.")
		return
	}
	data, err := os.ReadFile(s.store.Path(file))
	if err == nil {
		data, err = formats.Unpack(data)
	}
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	name := a.Local().Format("2006-01-02") + "_" + strings.Trim(unsafeChars.ReplaceAllString(a.Name, "_"), "_")
	if q := r.URL.Query().Get("part"); file != a.FilePath {
		name += "_" + q
	}
	name += "." + format
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
	w.Write(data)
}

func (s *Server) activityEdit(w http.ResponseWriter, r *http.Request) {
	a, ok := s.activityFromPath(w, r)
	if !ok {
		return
	}
	e := store.ActivityEdit{
		Name:        strings.TrimSpace(r.FormValue("name")),
		Description: strings.TrimSpace(strings.ReplaceAll(r.FormValue("description"), "\r\n", "\n")),
		Sport:       r.FormValue("sport"),
		Trainer:     r.FormValue("trainer") != "",
	}
	if e.Name == "" {
		e.Name = a.Name
	}
	if len(e.Name) > 200 || len(e.Description) > 20000 {
		s.fail(w, r, http.StatusBadRequest, "Name or description too long.")
		return
	}
	if !slices.Contains(i18n.Sports, e.Sport) {
		e.Sport = a.Sport // unknown sport type
	}
	if err := s.store.UpdateActivity(r.Context(), a.ID, e); err != nil {
		s.fail(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	if _, sent := r.PostForm["bike"]; sent || track.Family(e.Sport) != "ride" {
		bike, _ := strconv.ParseInt(r.FormValue("bike"), 10, 64)
		if track.Family(e.Sport) != "ride" {
			bike = 0 // only rides have a bike
		} else if _, err := s.store.Bike(r.Context(), bike); err != nil {
			bike = 0
		}
		if bike != a.BikeID {
			// the bike's kind sets the sport, unless the sport was changed here too
			if err := s.store.SetActivityBike(r.Context(), a.ID, bike, e.Sport == a.Sport); err != nil {
				s.fail(w, r, http.StatusInternalServerError, err.Error())
				return
			}
		}
	}
	if k, err := strconv.Atoi(r.FormValue("ftp_test")); err == nil && k >= 0 && k <= store.FTP20 && k != a.FTPTest {
		if err := s.store.SetFTPTest(r.Context(), a.ID, k); err != nil {
			s.fail(w, r, http.StatusInternalServerError, err.Error())
			return
		}
	}
	s.reanalyze(r.Context(), a.ID) // the sport decides what counts outdoors
	http.Redirect(w, r, fmt.Sprintf("/activities/%d", a.ID), http.StatusSeeOther)
}

func (s *Server) activityDelete(w http.ResponseWriter, r *http.Request) {
	a, ok := s.activityFromPath(w, r)
	if !ok {
		return
	}
	photoFiles, err := s.store.PhotoFilesOf(r.Context(), a.ID)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	parts, err := s.store.Parts(r.Context(), a.ID)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.store.DeleteActivity(r.Context(), a.ID); err != nil {
		s.fail(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	if a.FilePath != "" {
		if err := os.Remove(s.store.Path(a.FilePath)); err != nil {
			log.Printf("delete activity %d: %v", a.ID, err)
		}
	}
	for _, p := range parts {
		if err := os.Remove(s.store.Path(p.FilePath)); err != nil {
			log.Printf("delete activity %d: %v", a.ID, err)
		}
	}
	photos.RemoveFiles(s.store, photoFiles)
	log.Printf("activity %d deleted", a.ID)
	http.Redirect(w, r, "/activities", http.StatusSeeOther)
}
