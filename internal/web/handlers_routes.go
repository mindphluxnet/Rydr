package web

import (
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"rydr/internal/analysis"
	"rydr/internal/geo"
	"rydr/internal/i18n"
	"rydr/internal/store"
	"rydr/internal/track"
)

// Routes (recognised by themselves), segments (marked by the user) and the
// heatmap share one page with three tabs.

type tab struct {
	URL, Label string
	On         bool
}

func routeTabs(lang, on string) []tab {
	var out []tab
	for _, t := range [][2]string{{"/routes", "Routes"}, {"/segments", "Segments"}, {"/heatmap", "Heatmap"}} {
		out = append(out, tab{t[0], i18n.T(lang, t[1]), t[0] == on})
	}
	return out
}

type mapData struct {
	Tiles, Attrib string
	Lines         string // JSON list of encoded polylines
}

func (s *Server) mapData(polylines ...string) mapData {
	return mapData{Tiles: s.cfg.TileURL, Attrib: s.cfg.TileAttribution, Lines: toJSON(polylines)}
}

// ---- routes ------------------------------------------------------------------------------

type routesData struct {
	Tabs   []tab
	Routes []*store.Route
}

func (s *Server) routesPage(w http.ResponseWriter, r *http.Request) {
	routes, err := s.store.Routes(r.Context())
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	s.render(w, r, http.StatusOK, "routes", page{Title: "Routes", Nav: "routes",
		Data: routesData{Tabs: routeTabs(i18n.FromRequest(r), "/routes"), Routes: routes}})
}

type passRow struct {
	ID                      int64
	Name, Date, Time, Speed string
	Power, HR               string
	Rank                    int
	Best, Latest            bool
}

type routeData struct {
	Tabs  []tab
	R     *store.Route
	Map   *mapData // nil in a virtual world, where a map of the real one shows nothing
	Chart string
	Rows  []passRow
	Run   bool
	Power bool // any pass with power
}

func pathID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id, err == nil && id > 0
}

func (s *Server) routePage(w http.ResponseWriter, r *http.Request) {
	ctx, lang := r.Context(), i18n.FromRequest(r)
	id, ok := pathID(r)
	rt, err := s.store.Route(ctx, id)
	if !ok || err != nil {
		s.fail(w, r, http.StatusNotFound, "Not found.")
		return
	}
	acts, err := s.store.RouteActivities(ctx, id)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	family := track.Family(rt.Sport)
	d := routeData{Tabs: routeTabs(lang, "/routes"), R: rt, Run: family == "run" || family == "walk"}
	if analysis.Outdoor(&store.Activity{Sport: rt.Sport, Trainer: rt.Trainer}) {
		m := s.mapData(rt.Polyline)
		d.Map = &m
	}
	// ranked by moving time
	rank := map[int64]int{}
	for _, a := range acts {
		rank[a.ID] = 1
		for _, o := range acts {
			if o.MovingTime < a.MovingTime {
				rank[a.ID]++
			}
		}
	}
	ser := lineSeries{Name: i18n.T(lang, "Moving time"), Cls: "s1"}
	var c lineChart
	c.Kind, c.Label, c.Dots = "line", i18n.T(lang, "Moving time"), true
	c.Y.Unit, c.Y.NoZero = "min", true
	for i := len(acts) - 1; i >= 0; i-- {
		a := acts[i]
		d.Rows = append(d.Rows, passRow{ID: a.ID, Name: a.Name, Date: i18n.ShortDate(lang, a.Local()), Time: i18n.Duration(a.MovingTime),
			Speed: speedText(lang, family, a.AvgSpeed), Power: optNum(lang, a.AvgPower, " W"), HR: optNum(lang, a.AvgHR, " bpm"),
			Rank: rank[a.ID], Best: rank[a.ID] == 1, Latest: i == len(acts)-1})
	}
	for _, a := range acts {
		if math.IsNaN(a.MovingTime) {
			continue
		}
		n := dayNum(a.Start)
		ser.Pts = append(ser.Pts, [2]float64{n, math.Round(a.MovingTime/6) / 10})
		ser.Labels = append(ser.Labels, i18n.Duration(a.MovingTime))
		c.Hover = append(c.Hover, [2]any{n, i18n.ShortDate(lang, a.Local()) + " · " + a.Name})
	}
	if len(ser.Pts) >= 2 {
		first, last := acts[0].Start, acts[len(acts)-1].Start
		pad := max(last.Sub(first)/20, 3*epochDay)
		c.X.Min, c.X.Max = dayNum(first.Add(-pad)), dayNum(last.Add(pad))
		c.X.Ticks = dateTicks(lang, first.Add(-pad), last.Add(pad))
		c.Series = []lineSeries{ser}
		d.Chart = toJSON(c)
	}
	for _, p := range d.Rows {
		d.Power = d.Power || p.Power != ""
	}
	s.render(w, r, http.StatusOK, "route", page{Title: rt.Name, Nav: "routes", Data: d})
}

func (s *Server) renameRoute(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	name := strings.TrimSpace(r.FormValue("name"))
	if !ok || len(name) > 100 {
		s.fail(w, r, http.StatusBadRequest, "Bad name.")
		return
	}
	if err := s.store.RenameRoute(r.Context(), id, name); err != nil {
		s.fail(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	if _, err := s.store.Route(r.Context(), id); err != nil {
		http.Redirect(w, r, "/routes", http.StatusSeeOther) // pruned
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/routes/%d", id), http.StatusSeeOther)
}

// ---- segments ----------------------------------------------------------------------------

type segmentRow struct {
	*store.Segment
	Grade string
	Best  string
}

type segmentsData struct {
	Tabs     []tab
	Segments []segmentRow
}

func grade(lang string, g *store.Segment) string {
	if g.Distance <= 0 {
		return ""
	}
	return i18n.Number(lang, 100*g.Ascent/g.Distance, 1) + " %"
}

func (s *Server) segmentsPage(w http.ResponseWriter, r *http.Request) {
	lang := i18n.FromRequest(r)
	segs, err := s.store.Segments(r.Context())
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	d := segmentsData{Tabs: routeTabs(lang, "/segments")}
	for _, g := range segs {
		row := segmentRow{Segment: g, Grade: grade(lang, g)}
		if g.Count > 0 {
			row.Best = i18n.Duration(g.Best)
		}
		d.Segments = append(d.Segments, row)
	}
	s.render(w, r, http.StatusOK, "segments", page{Title: "Segments", Nav: "routes", Data: d})
}

type segmentData struct {
	Tabs  []tab
	G     *store.Segment
	Grade string
	Map   *mapData // nil for segments indoors and in virtual worlds
	Chart string
	Rows  []passRow
	Run   bool
	Power bool // any pass with power
}

func (s *Server) segmentPage(w http.ResponseWriter, r *http.Request) {
	ctx, lang := r.Context(), i18n.FromRequest(r)
	id, ok := pathID(r)
	g, err := s.store.Segment(ctx, id)
	if !ok || err != nil {
		s.fail(w, r, http.StatusNotFound, "Not found.")
		return
	}
	efs, err := s.store.SegmentEfforts(ctx, id) // fastest first
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	d := segmentData{Tabs: routeTabs(lang, "/segments"), G: g, Grade: grade(lang, g),
		Run: g.Family == "run" || g.Family == "walk"}
	if g.Outdoor {
		m := s.mapData(g.Polyline)
		d.Map = &m
	}
	var latest time.Time
	for _, e := range efs {
		if e.When.After(latest) {
			latest = e.When
		}
	}
	for _, e := range efs {
		d.Rows = append(d.Rows, passRow{ID: e.ActivityID, Name: e.Name, Date: i18n.ShortDate(lang, e.Local()), Time: i18n.Duration(e.Secs),
			Speed: speedText(lang, g.Family, g.Distance/e.Secs), Power: optNum(lang, e.AvgPower, " W"), HR: optNum(lang, e.AvgHR, " bpm"),
			Rank: e.Rank, Best: e.Rank == 1, Latest: e.When.Equal(latest)})
	}
	// over time: the fastest pass of each activity
	if len(efs) >= 2 {
		best := map[int64]store.SegmentEffort{}
		for _, e := range efs {
			if b, ok := best[e.ActivityID]; !ok || e.Secs < b.Secs {
				best[e.ActivityID] = e
			}
		}
		byTime := make([]store.SegmentEffort, 0, len(best))
		for _, e := range best {
			byTime = append(byTime, e)
		}
		sortEfforts(byTime)
		unit, div := "min", 60.0
		if byTime[0].Secs < 600 {
			unit, div = "s", 1
		}
		var c lineChart
		c.Kind, c.Label, c.Dots = "line", i18n.T(lang, "Time"), true
		c.Y.Unit, c.Y.NoZero = unit, true
		ser := lineSeries{Name: i18n.T(lang, "Time"), Cls: "s1"}
		for _, e := range byTime {
			n := dayNum(e.When)
			ser.Pts = append(ser.Pts, [2]float64{n, math.Round(e.Secs/div*10) / 10})
			ser.Labels = append(ser.Labels, i18n.Duration(e.Secs))
			c.Hover = append(c.Hover, [2]any{n, i18n.ShortDate(lang, e.Local()) + " · " + e.Name})
		}
		if len(ser.Pts) >= 2 {
			first, last := byTime[0].When, byTime[len(byTime)-1].When
			pad := max(last.Sub(first)/20, 3*epochDay)
			c.X.Min, c.X.Max = dayNum(first.Add(-pad)), dayNum(last.Add(pad))
			c.X.Ticks = dateTicks(lang, first.Add(-pad), last.Add(pad))
			c.Series = []lineSeries{ser}
			d.Chart = toJSON(c)
		}
	}
	for _, p := range d.Rows {
		d.Power = d.Power || p.Power != ""
	}
	s.render(w, r, http.StatusOK, "segment", page{Title: g.Name, Nav: "routes", Data: d})
}

func sortEfforts(e []store.SegmentEffort) {
	for i := 1; i < len(e); i++ {
		for j := i; j > 0 && e[j].When.Before(e[j-1].When); j-- {
			e[j], e[j-1] = e[j-1], e[j]
		}
	}
}

// createSegment turns a stretch of an activity, given by two times, into a segment.
func (s *Server) createSegment(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	a, ok := s.activityFromPath(w, r)
	if !ok {
		return
	}
	name := strings.TrimSpace(r.FormValue("name"))
	from, err1 := strconv.ParseFloat(r.FormValue("from"), 64)
	to, err2 := strconv.ParseFloat(r.FormValue("to"), 64)
	if name == "" || len(name) > 100 || err1 != nil || err2 != nil || to <= from {
		s.fail(w, r, http.StatusBadRequest, "Please select a stretch and give it a name.")
		return
	}
	st, err := s.store.Streams(ctx, a.ID)
	if err != nil || st == nil || st.Channels["lat"] == nil {
		s.fail(w, r, http.StatusBadRequest, "This activity has no track.")
		return
	}
	t, lat, lon, alt := st.Channels["time"], st.Channels["lat"], st.Channels["lon"], st.Channels["alt"]
	var pts []geo.Point
	length, ascent, lastAlt := 0.0, 0.0, math.NaN()
	g := &store.Segment{Name: name, Family: track.Family(a.Sport), ActivityID: a.ID, Outdoor: analysis.Outdoor(a),
		MinLat: 90, MinLon: 180, MaxLat: -90, MaxLon: -180}
	for i := range t {
		if t[i] < from || t[i] > to || math.IsNaN(lat[i]) || math.IsNaN(lon[i]) {
			continue
		}
		p := geo.Point{Lat: lat[i], Lon: lon[i]}
		if len(pts) > 0 {
			length += geo.Distance(pts[len(pts)-1], p)
		}
		pts = append(pts, p)
		g.MinLat, g.MinLon = math.Min(g.MinLat, p.Lat), math.Min(g.MinLon, p.Lon)
		g.MaxLat, g.MaxLon = math.Max(g.MaxLat, p.Lat), math.Max(g.MaxLon, p.Lon)
		if alt != nil && !math.IsNaN(alt[i]) {
			// climbing counted in steps of at least 2 m against GPS and barometer noise
			if math.IsNaN(lastAlt) || alt[i] < lastAlt {
				lastAlt = alt[i]
			} else if alt[i]-lastAlt >= 2 {
				ascent += alt[i] - lastAlt
				lastAlt = alt[i]
			}
		}
	}
	if len(pts) < 2 || length < 100 {
		s.fail(w, r, http.StatusBadRequest, "A segment must be at least 100 m long.")
		return
	}
	g.Polyline = geo.EncodePolyline(geo.SimplifyTo(geo.Simplify(pts, 2), 500))
	g.Distance, g.Ascent = length, ascent
	if _, err := s.store.AddSegment(ctx, g); err != nil {
		s.fail(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	if err := analysis.MatchAll(ctx, s.store, g); err != nil {
		s.fail(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/segments/%d", g.ID), http.StatusSeeOther)
}

func (s *Server) renameSegment(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	name := strings.TrimSpace(r.FormValue("name"))
	if !ok || name == "" || len(name) > 100 {
		s.fail(w, r, http.StatusBadRequest, "Bad name.")
		return
	}
	if err := s.store.RenameSegment(r.Context(), id, name); err != nil {
		s.fail(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/segments/%d", id), http.StatusSeeOther)
}

func (s *Server) deleteSegment(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.fail(w, r, http.StatusNotFound, "Not found.")
		return
	}
	if err := s.store.DeleteSegment(r.Context(), id); err != nil {
		s.fail(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	http.Redirect(w, r, "/segments", http.StatusSeeOther)
}

// ---- heatmap -----------------------------------------------------------------------------

type heatmapData struct {
	Tabs     []tab
	Families []option
	Years    []option
	Map      mapData
	Src      string
	Count    int
}

func (s *Server) heatmapPage(w http.ResponseWriter, r *http.Request) {
	ctx, lang := r.Context(), i18n.FromRequest(r)
	family, year := heatFilter(r)
	years, err := s.store.Years(ctx)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	link := func(f string, y int) string {
		q := []string{}
		if f != "" {
			q = append(q, "sport="+f)
		}
		if y > 0 {
			q = append(q, fmt.Sprintf("year=%d", y))
		}
		if len(q) == 0 {
			return "/heatmap"
		}
		return "/heatmap?" + strings.Join(q, "&")
	}
	d := heatmapData{Tabs: routeTabs(lang, "/heatmap"), Map: s.mapData()}
	for _, o := range [][2]string{{"", "All sports"}, {"ride", "Cycling"}, {"run", "Running"}, {"walk", "Walking & hiking"}} {
		d.Families = append(d.Families, option{o[0], i18n.T(lang, o[1]), o[0] == family, link(o[0], year)})
	}
	d.Years = append(d.Years, option{"", i18n.T(lang, "All years"), year == 0, link(family, 0)})
	for _, y := range years {
		d.Years = append(d.Years, option{fmt.Sprint(y), fmt.Sprint(y), y == year, link(family, y)})
	}
	d.Src = strings.Replace(link(family, year), "/heatmap", "/heatmap.json", 1)
	s.render(w, r, http.StatusOK, "heatmap", page{Title: "Heatmap", Nav: "routes", Data: d})
}

func heatFilter(r *http.Request) (string, int) {
	family := r.URL.Query().Get("sport")
	switch family {
	case "ride", "run", "walk":
	default:
		family = ""
	}
	year, _ := strconv.Atoi(r.URL.Query().Get("year"))
	return family, year
}

func (s *Server) heatmapJSON(w http.ResponseWriter, r *http.Request) {
	family, year := heatFilter(r)
	tracks, err := s.store.HeatTracks(r.Context(), family, year)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	lines := make([]string, len(tracks))
	for i, t := range tracks {
		lines[i] = t.Polyline
	}
	w.Header().Set("Cache-Control", "private, max-age=60")
	replyJSON(w, http.StatusOK, map[string]any{"lines": lines})
}
