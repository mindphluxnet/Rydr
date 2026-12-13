package web

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"rydr/internal/analysis"
	"rydr/internal/i18n"
	"rydr/internal/store"
	"rydr/internal/track"
)

// ---- profile -------------------------------------------------------------------

// profile holds the values that zones and W/kg need. Without an entry, FTP
// and maximum heart rate are estimated from the activities.
type profile struct {
	FTP, Weight, MaxHR, GoalKm   float64
	FTPEstimated, MaxHREstimated bool
	FTPSource                    string // analysis.FTPManual, FTPTest, FTPEstimate
	FTPTest                      *store.FTPTestResult
	ftp                          *analysis.FTPTimeline
	weights, maxHRs              []store.ProfileValue // as entered over time
	maxHREstimate                float64
	// as entered, for the form
	FTPText, WeightText, MaxHRText, GoalText string
}

var profileKeys = []struct {
	key      string
	min, max float64
}{{"ftp", 30, 700}, {"weight", 25, 250}, {"max_hr", 100, 240}, {"goal_km", 1, 200000}}

func parseNum(s string) (float64, error) {
	s = strings.TrimSpace(strings.ReplaceAll(s, ",", "."))
	return strconv.ParseFloat(s, 64)
}

func (s *Server) profile(ctx context.Context) profile {
	get := func(k string) (float64, string) {
		raw := s.store.Setting(ctx, k, "")
		v, _ := parseNum(raw)
		return v, raw
	}
	var p profile
	p.FTP, p.FTPText = get("ftp")
	p.Weight, p.WeightText = get("weight")
	p.MaxHR, p.MaxHRText = get("max_hr")
	p.GoalKm, p.GoalText = get("goal_km")
	// the FTP in force now: entered, from the latest test, or estimated
	if tl, tests, err := s.ftpTimeline(ctx); err == nil {
		p.ftp = tl
		p.FTP, p.FTPSource = tl.At(time.Now())
		p.FTPEstimated = p.FTPSource != analysis.FTPManual
		if p.FTPSource == analysis.FTPTest {
			p.FTPTest = &tests[len(tests)-1]
			for i := range tests {
				if !tests[i].Start.After(time.Now()) {
					p.FTPTest = &tests[i]
				}
			}
		}
	}
	p.weights, _ = s.store.ProfileHistory(ctx, "weight")
	p.maxHRs, _ = s.store.ProfileHistory(ctx, "max_hr")
	if v, err := s.store.EstimatedMaxHR(ctx, time.Now().AddDate(-2, 0, 0)); err == nil && v > 0 {
		p.maxHREstimate = math.Round(v)
	}
	if p.MaxHR <= 0 && p.maxHREstimate > 0 {
		p.MaxHR, p.MaxHREstimated = p.maxHREstimate, true
	}
	return p
}

// historyAt is the value entered for time t: the one in force then, or the
// first one entered for times before it. False if none applies (nothing
// entered, or cleared at that time).
func historyAt(h []store.ProfileValue, t time.Time) (float64, bool) {
	if len(h) == 0 {
		return 0, false
	}
	v := store.ValueAt(h, t)
	if !t.After(h[0].At) {
		v = h[0].Value
	}
	return v, v > 0
}

// WeightAt is the weight on the day of t, 0 if unknown.
func (p *profile) WeightAt(t time.Time) float64 {
	if v, ok := historyAt(p.weights, t); ok {
		return v
	}
	if len(p.weights) == 0 {
		return p.Weight
	}
	return 0
}

// hasWeight reports whether a weight was ever entered.
func (p *profile) hasWeight() bool {
	for _, w := range p.weights {
		if w.Value > 0 {
			return true
		}
	}
	return p.Weight > 0
}

// MaxHRAt is the maximum heart rate on the day of t: as entered then, else
// estimated (estimated true).
func (p *profile) MaxHRAt(t time.Time) (v float64, estimated bool) {
	if v, ok := historyAt(p.maxHRs, t); ok {
		return v, false
	}
	if len(p.maxHRs) == 0 && p.MaxHR > 0 {
		return p.MaxHR, p.MaxHREstimated
	}
	return p.maxHREstimate, p.maxHREstimate > 0
}

func (s *Server) saveProfile(w http.ResponseWriter, r *http.Request) {
	vals := make([]string, len(profileKeys)) // all checked before any is saved
	for i, k := range profileKeys {
		raw := strings.TrimSpace(r.FormValue(k.key))
		if raw != "" {
			v, err := parseNum(raw)
			if err != nil || v < k.min || v > k.max {
				s.renderSettings(w, r, http.StatusBadRequest, "", &settingsData{ProfileErr: "Please check the profile values."})
				return
			}
			vals[i] = strconv.FormatFloat(v, 'f', -1, 64)
		}
	}
	now := time.Now()
	for i, k := range profileKeys {
		err := s.store.SetSetting(r.Context(), k.key, vals[i])
		if err == nil && k.key != "goal_km" {
			// kept with the date, so older activities keep the values of their time
			v, perr := parseNum(vals[i])
			if perr != nil {
				v = math.NaN()
			}
			err = s.store.SetProfileValue(r.Context(), k.key, v, now)
		}
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, err.Error())
			return
		}
	}
	http.Redirect(w, r, "/settings?done=profile", http.StatusSeeOther)
}

// ---- labels --------------------------------------------------------------------

// durationLabel names a duration of the power curve: "5 s", "20 min", "1:30 h".
func durationLabel(secs int) string {
	switch {
	case secs < 60:
		return fmt.Sprintf("%d s", secs)
	case secs < 3600:
		if secs%60 == 0 {
			return fmt.Sprintf("%d min", secs/60)
		}
		return fmt.Sprintf("%d:%02d min", secs/60, secs%60)
	case secs%3600 == 0:
		return fmt.Sprintf("%d h", secs/3600)
	}
	return fmt.Sprintf("%d:%02d h", secs/3600, secs%3600/60)
}

// distanceLabel names a distance of the best times.
func distanceLabel(lang string, m int) string {
	switch m {
	case 1609:
		return i18n.T(lang, "1 mile")
	case 21097:
		return i18n.T(lang, "Half marathon")
	case 42195:
		return i18n.T(lang, "Marathon")
	}
	if m < 1000 {
		return fmt.Sprintf("%d m", m)
	}
	return i18n.Number(lang, float64(m)/1000, 0) + " km"
}

// effortText is the time over a distance with speed (rides) or pace (runs).
func effortText(lang, family string, meters int, secs float64) string {
	t, v := effortParts(lang, family, meters, secs)
	return t + " · " + v
}

func effortParts(lang, family string, meters int, secs float64) (time, speed string) {
	v := float64(meters) / secs
	if family == "run" {
		return i18n.Duration(secs), i18n.Duration(1000/v) + " /km"
	}
	return i18n.Duration(secs), i18n.Number(lang, v*3.6, 1) + " km/h"
}

func watts(lang string, v float64) string { return i18n.Number(lang, v, 0) + " W" }

// ---- badges ------------------------------------------------------------------

// badge marks a place among the user's own activities at the time of the
// activity: all time, or within its year.
type badge struct {
	Rank     int
	What     string // "5 min", "20 km", "Longest ride"
	Value    string
	Year     int    // 0: all time
	Kind     string // "", "route" or "segment": a place among all rides there
	Now      int    // the place today; differs from Rank once later activities beat it
	Activity *store.Activity
}

// minEfforts: below this many efforts in a span, a place says nothing.
const minEfforts = 5

func (s *Server) badges(ctx context.Context, lang string, a *store.Activity) []badge {
	var out []badge
	until := a.Start.Add(time.Second)
	local := a.Local()
	year := time.Date(local.Year(), 1, 1, 0, 0, 0, 0, local.Location())
	spans := []struct {
		sp   store.Span
		year int
	}{{store.Span{To: until}, 0}, {store.Span{From: year, To: until}, local.Year()}}

	// today widens a span of the time to the activities after it: all of them,
	// or the rest of the year.
	today := func(sp store.Span) store.Span {
		sp.To = time.Time{}
		if !sp.From.IsZero() {
			sp.To = sp.From.AddDate(1, 0, 0)
		}
		return sp
	}
	// place returns the first span (all time before the year) with a place on
	// the podium, and the place in that span today.
	place := func(rank func(store.Span) (int, int)) (int, int, int) {
		for _, x := range spans {
			r, n := rank(x.sp)
			if n >= minEfforts && r <= 3 {
				now, _ := rank(today(x.sp))
				return r, x.year, now
			}
		}
		return 0, 0, 0
	}

	power, dist, err := s.store.ActivityBests(ctx, a.ID)
	if err != nil {
		return nil
	}
	for _, e := range power {
		if !contains(analysis.KeyDurations, e.Key) {
			continue
		}
		r, y, now := place(func(sp store.Span) (int, int) {
			r, _ := s.store.PowerRank(ctx, e.Key, e.Value, sp)
			n, _ := s.store.PowerRank(ctx, e.Key, -1, sp)
			return r, n - 1
		})
		if r > 0 {
			out = append(out, badge{Rank: r, What: durationLabel(e.Key), Value: watts(lang, e.Value), Year: y, Now: now})
		}
	}
	family := track.Family(a.Sport)
	if analysis.Outdoor(a) {
		for _, e := range dist {
			r, y, now := place(func(sp store.Span) (int, int) {
				sp.Family, sp.Outdoor = family, true
				r, _ := s.store.DistanceRank(ctx, e.Key, e.Value, sp)
				n, _ := s.store.DistanceRank(ctx, e.Key, math.Inf(1), sp)
				return r, n - 1
			})
			if r > 0 {
				out = append(out, badge{Rank: r, What: distanceLabel(lang, e.Key), Value: effortText(lang, family, e.Key, e.Value), Year: y, Now: now})
			}
		}
	}
	// The longest and the hilliest of the year (first place only).
	if family == "ride" || family == "run" || family == "walk" {
		sp := store.Span{From: year, To: until, Family: family}
		for _, c := range []struct {
			col, what string
			v         float64
			text      string
		}{
			{"distance", map[string]string{"ride": "Longest ride", "run": "Longest run", "walk": "Longest walk"}[family], a.Distance, ""},
			{"ascent", "Most climbing", a.Ascent, ""},
		} {
			if math.IsNaN(c.v) || c.v <= 0 {
				continue
			}
			r, _ := s.store.Rank(ctx, c.col, c.v, sp)
			n, _ := s.store.Rank(ctx, c.col, -1, sp)
			if r == 1 && n-1 >= minEfforts {
				v := i18n.Number(lang, c.v, 0) + " m"
				if c.col == "distance" {
					v = i18n.Number(lang, c.v/1000, 1) + " km"
				}
				now, _ := s.store.Rank(ctx, c.col, c.v, today(sp))
				out = append(out, badge{Rank: 1, What: i18n.T(lang, c.what), Value: v, Year: local.Year(), Now: now})
			}
		}
	}
	// the route and segments: places at the time among at least three
	if a.RouteID != 0 {
		if rt, err := s.store.Route(ctx, a.RouteID); err == nil {
			if acts, err := s.store.RouteActivities(ctx, a.RouteID); err == nil {
				rank, now, n := 1, 1, 0
				for _, o := range acts {
					if math.IsNaN(o.MovingTime) {
						continue
					}
					faster := o.ID != a.ID && o.MovingTime < a.MovingTime
					if faster {
						now++
					}
					if o.Start.After(a.Start) {
						continue
					}
					n++
					if faster {
						rank++
					}
				}
				if n >= 3 && rank <= 3 {
					out = append(out, badge{Rank: rank, What: rt.Name, Value: i18n.Duration(a.MovingTime), Kind: "route", Now: now})
				}
			}
		}
	}
	if efs, err := s.store.ActivityEfforts(ctx, a.ID); err == nil {
		seen := map[int64]bool{}
		for _, e := range efs {
			if seen[e.SegmentID] {
				continue // the fastest pass of this activity is enough
			}
			all, err := s.store.SegmentEfforts(ctx, e.SegmentID) // fastest first
			if err != nil {
				continue
			}
			rank, n, mine, now := 0, 0, 0, 0
			for i, o := range all {
				if o.ActivityID == a.ID && now == 0 {
					now = i + 1
				}
				if o.When.After(a.Start) {
					continue
				}
				n++
				if o.ActivityID == a.ID && mine == 0 {
					mine = n
				}
			}
			rank = mine
			seen[e.SegmentID] = true
			if n >= 3 && rank > 0 && rank <= 3 {
				best := e.Secs
				for _, o := range all {
					if o.ActivityID == a.ID {
						best = o.Secs
						break
					}
				}
				out = append(out, badge{Rank: rank, What: e.Name, Value: i18n.Duration(best), Kind: "segment", Now: now})
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Rank != out[j].Rank {
			return out[i].Rank < out[j].Rank
		}
		return out[i].Year < out[j].Year // all time (0) first
	})
	for i := range out {
		out[i].Activity = a
	}
	return out
}

func contains(s []int, v int) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

// freshBests are the first places of the last 30 days that still stand, newest first.
func (s *Server) freshBests(ctx context.Context, lang string) []badge {
	list, _, err := s.store.Activities(ctx, store.Filter{After: time.Now().AddDate(0, 0, -30), Limit: 40})
	if err != nil {
		return nil
	}
	var out []badge
	for _, a := range list {
		for _, b := range s.badges(ctx, lang, a) {
			if b.Rank == 1 && b.Now == 1 {
				out = append(out, b)
			}
		}
	}
	if len(out) > 6 {
		out = out[:6]
	}
	return out
}

// ---- zones -------------------------------------------------------------------

type zoneRow struct {
	Name  string
	Range string
	Secs  float64
	Pct   float64 // of the time in all zones, 0…100
	Bar   float64 // bar length, 0…100, the longest zone full
}

var (
	powerZoneNames = []string{"Active recovery", "Endurance", "Tempo", "Threshold", "VO2max", "Anaerobic", "Neuromuscular"}
	hrZoneNames    = []string{"Recovery", "Endurance", "Tempo", "Threshold", "Maximum"}
)

func zones(lang string, t, v []float64, fractions []float64, ref float64, unit string, names []string) []zoneRow {
	if t == nil || v == nil || ref <= 0 {
		return nil
	}
	bounds := analysis.Scale(fractions, ref)
	secs := analysis.TimeInZones(t, v, bounds)
	var total float64
	for _, x := range secs {
		total += x
	}
	if total < 60 {
		return nil
	}
	out := make([]zoneRow, len(secs))
	var top float64
	for i, x := range secs {
		var rng string
		switch {
		case i == 0:
			rng = "< " + i18n.Number(lang, bounds[0], 0)
		case i == len(bounds):
			rng = "> " + i18n.Number(lang, bounds[i-1], 0)
		default:
			rng = i18n.Number(lang, bounds[i-1], 0) + "–" + i18n.Number(lang, bounds[i], 0)
		}
		out[i] = zoneRow{Name: fmt.Sprintf("Z%d %s", i+1, i18n.T(lang, names[i])), Range: rng + " " + unit, Secs: x, Pct: 100 * x / total}
		top = max(top, x)
	}
	for i := range out {
		out[i].Bar = 100 * out[i].Secs / top
	}
	return out
}

// ---- charts ------------------------------------------------------------------

// chart specs for charts.js; every text is formatted here.
type lineSeries struct {
	Name   string       `json:"name"`
	Cls    string       `json:"cls"` // s1…s8, or ref for a reference line
	Pts    [][2]float64 `json:"pts"`
	Labels []string     `json:"labels"`
	Step   bool         `json:"step,omitempty"` // holds each value until the next
}

type lineChart struct {
	Kind   string `json:"kind"`
	Label  string `json:"label"`
	Height int    `json:"height,omitempty"`
	X      struct {
		Log   bool     `json:"log"`
		Min   float64  `json:"min"`
		Max   float64  `json:"max"`
		Ticks [][2]any `json:"ticks"`
	} `json:"x"`
	Y struct {
		Unit   string `json:"unit"`
		NoZero bool   `json:"nozero,omitempty"` // the axis starts near the smallest value
	} `json:"y"`
	Series  []lineSeries `json:"series"`
	Hover   [][2]any     `json:"hover"` // x, title
	EndDots bool         `json:"endDots"`
	Dots    bool         `json:"dots,omitempty"`  // a marker on every point
	Bands   [][4]any     `json:"bands,omitempty"` // from, to, class, label
}

func toJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	return string(b)
}

// curveTicks are the labelled durations on a power curve axis.
var curveTicks = []int{1, 5, 15, 60, 300, 1200, 3600, 3 * 3600}

// powerCurveChart draws power curves over durations (log axis).
func powerCurveChart(lang, label string, series []lineSeries) string {
	var c lineChart
	c.Kind, c.Label = "line", label
	c.X.Log, c.X.Min = true, 1
	c.Y.Unit = "W"
	durs := map[float64]bool{}
	for _, s := range series {
		for _, p := range s.Pts {
			durs[p[0]] = true
			c.X.Max = math.Max(c.X.Max, p[0])
		}
	}
	if c.X.Max <= 1 {
		return ""
	}
	for _, t := range curveTicks {
		if float64(t) <= c.X.Max {
			c.X.Ticks = append(c.X.Ticks, [2]any{t, durationLabel(t)})
		}
	}
	for _, d := range analysis.Durations {
		if durs[float64(d)] {
			c.Hover = append(c.Hover, [2]any{d, durationLabel(d)})
		}
	}
	c.Series = series
	return toJSON(c)
}

// curveSeries turns records into a series of the power curve.
func curveSeries(lang, name, cls string, recs map[int]store.Record) lineSeries {
	s := lineSeries{Name: name, Cls: cls}
	for _, d := range analysis.Durations {
		if r, ok := recs[d]; ok {
			s.Pts = append(s.Pts, [2]float64{float64(d), math.Round(r.Value)})
			s.Labels = append(s.Labels, watts(lang, r.Value))
		}
	}
	return s
}

// addInsights adds badges, zones and the power curve to an activity page.
func (s *Server) addInsights(ctx context.Context, lang string, d *activityData) {
	a := d.A
	d.Profile = s.profile(ctx)
	d.Badges = s.badges(ctx, lang, a)
	// the FTP of the day: zones and load as they were then
	if d.Profile.ftp != nil {
		var src string
		d.FTP, src = d.Profile.ftp.At(a.Start.Add(-time.Second)) // a test sets the FTP for what follows
		switch src {
		case analysis.FTPEstimate:
			d.FTPNote = i18n.T(lang, "estimated")
		case analysis.FTPTest:
			d.FTPNote = i18n.T(lang, "from FTP test")
		}
	}
	if tr, err := s.training(ctx, d.Profile); err == nil {
		d.Load, d.HasLoad = tr.Loads[a.ID]
	}
	d.CanMark = a.HasMap()
	if a.RouteID != 0 {
		if rt, err := s.store.Route(ctx, a.RouteID); err == nil {
			d.Route = rt
			if acts, err := s.store.RouteActivities(ctx, a.RouteID); err == nil {
				d.RouteRank = 1
				for _, o := range acts {
					if o.ID != a.ID && o.MovingTime < a.MovingTime {
						d.RouteRank++
					}
				}
			}
		}
	}
	if efs, err := s.store.ActivityEfforts(ctx, a.ID); err == nil {
		for _, e := range efs {
			g, err := s.store.Segment(ctx, e.SegmentID)
			if err != nil {
				continue
			}
			d.Efforts = append(d.Efforts, effortRow{
				SegmentID: e.SegmentID, Name: e.Name, Time: i18n.Duration(e.Secs),
				Speed: speedText(lang, track.Family(a.Sport), g.Distance/e.Secs),
				Power: optNum(lang, e.AvgPower, " W"), HR: optNum(lang, e.AvgHR, " bpm"), Rank: e.Rank, Of: e.Of,
			})
		}
	}
	if st, err := s.store.Streams(ctx, a.ID); err == nil && st != nil {
		t := st.Channels["time"]
		if p, ok := st.Channels["power"]; ok {
			d.PowerZones = zones(lang, t, p, analysis.PowerZones, d.FTP, "W", powerZoneNames)
		}
		if hr, ok := st.Channels["hr"]; ok {
			d.MaxHR, d.MaxHREstimated = d.Profile.MaxHRAt(a.Start)
			d.HRZones = zones(lang, t, hr, analysis.HRZones, d.MaxHR, "bpm", hrZoneNames)
		}
	}
	power, _, err := s.store.ActivityBests(ctx, a.ID)
	if err != nil || len(power) == 0 {
		return
	}
	mine := map[int]store.Record{}
	for _, e := range power {
		mine[e.Key] = store.Record{Key: e.Key, Value: e.Value}
	}
	before, err := s.store.PowerRecords(ctx, store.Span{From: a.Start.AddDate(0, 0, -90), To: a.Start.Add(time.Second)})
	if err != nil {
		return
	}
	// only durations this activity has, so both lines span the same axis
	for k := range before {
		if _, ok := mine[k]; !ok {
			delete(before, k)
		}
	}
	d.CurveChart = powerCurveChart(lang, i18n.T(lang, "Power curve"), []lineSeries{
		curveSeries(lang, i18n.T(lang, "This activity"), "s1", mine),
		curveSeries(lang, i18n.T(lang, "Best of the 90 days before"), "ref", before),
	})
}

// speedText is a speed in km/h, or a pace for runs and walks.
func speedText(lang, family string, v float64) string {
	if math.IsNaN(v) || v <= 0 {
		return "–"
	}
	if family == "run" || family == "walk" {
		return i18n.Duration(1000/v) + " /km"
	}
	return i18n.Number(lang, v*3.6, 1) + " km/h"
}

// optNum formats a value that may be missing.
func optNum(lang string, v float64, unit string) string {
	if math.IsNaN(v) || v <= 0 {
		return ""
	}
	return i18n.Number(lang, v, 0) + unit
}
