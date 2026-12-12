package web

import (
	"fmt"
	"math"
	"net/http"
	"net/url"
	"sort"
	"time"

	"rydr/internal/analysis"
	"rydr/internal/i18n"
	"rydr/internal/stats"
	"rydr/internal/store"
)

// The progress page: power curve and best times, volume, year comparison and
// the streak calendar. One sport filter above scopes everything.

type recordCell struct {
	Value string
	Sub   string // watts per kilogram (with a weight in the profile), or the speed
	ID    int64
	Title string // activity name and date
}

type curveRow struct {
	Label           string
	All, Year, Last recordCell
}

type distRow struct {
	Label     string
	All, Year recordCell
}

type volumeRow struct {
	Label, Value string
}

type yearRow struct {
	Year            int
	Total, SoFar    string
	Change          string // so far against the year before, "+12 %"
	ChangeUp, Equal bool
}

type option struct {
	Value, Label string
	On           bool
	URL          string
}

type progressData struct {
	Families, Metrics, Periods []option
	Family                     string

	CurveChart string
	CurveRows  []curveRow
	ThisYear   int
	HasWeight  bool

	DistRows   []distRow
	DistFamily string

	VolumeChart string
	VolumeRows  []volumeRow
	MetricName  string

	YearChart string
	YearRows  []yearRow
	Goal      string // the yearly goal and where the year stands against it
	GoalAhead bool

	CalendarChart  string
	Streak         stats.Streak
	LongestWeeks   int
	LongestDays    int
	ActiveDaysYear int

	Empty bool
}

func (s *Server) progressPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	lang := i18n.FromRequest(r)
	q := r.URL.Query()
	now := time.Now().In(s.cfg.Zone)
	d := progressData{Family: q.Get("sport"), ThisYear: now.Year()}
	switch d.Family {
	case "", "ride", "run", "walk":
	default:
		d.Family = ""
	}
	metric, period := q.Get("m"), q.Get("p")
	if metric != "time" && metric != "ascent" && metric != "count" {
		metric = "distance"
	}
	if period != "month" && period != "year" {
		period = "week"
	}
	link := func(k, v string) string {
		u := url.Values{}
		for _, kv := range [][2]string{{"sport", d.Family}, {"m", metric}, {"p", period}} {
			if kv[1] != "" {
				u.Set(kv[0], kv[1])
			}
		}
		if v == "" {
			u.Del(k)
		} else {
			u.Set(k, v)
		}
		if len(u) == 0 {
			return "/progress"
		}
		return "/progress?" + u.Encode()
	}
	for _, o := range [][2]string{{"", "All sports"}, {"ride", "Cycling"}, {"run", "Running"}, {"walk", "Walking & hiking"}} {
		d.Families = append(d.Families, option{o[0], i18n.T(lang, o[1]), o[0] == d.Family, link("sport", o[0])})
	}
	for _, o := range [][2]string{{"distance", "Distance"}, {"time", "Time"}, {"ascent", "Elevation"}, {"count", "Activities"}} {
		d.Metrics = append(d.Metrics, option{o[0], i18n.T(lang, o[1]), o[0] == metric, link("m", o[0])})
		if o[0] == metric {
			d.MetricName = i18n.T(lang, o[1])
		}
	}
	for _, o := range [][2]string{{"week", "Weeks"}, {"month", "Months"}, {"year", "Years"}} {
		d.Periods = append(d.Periods, option{o[0], i18n.T(lang, o[1]), o[0] == period, link("p", o[0])})
	}

	sums, err := s.store.Summaries(ctx, d.Family)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	if len(sums) == 0 {
		d.Empty = true
		s.render(w, r, http.StatusOK, "progress", page{Title: "Progress", Nav: "progress", Data: d})
		return
	}
	prof := s.profile(ctx)
	d.HasWeight = prof.Weight > 0
	if err := s.progressBests(r, lang, now, prof, &d); err != nil {
		s.fail(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	s.progressVolume(lang, now, sums, metric, period, &d)
	s.progressYears(lang, now, sums, metric, prof, &d)
	s.progressCalendar(lang, now, sums, &d)
	s.render(w, r, http.StatusOK, "progress", page{Title: "Progress", Nav: "progress", Data: d})
}

// ---- power curve and best times -------------------------------------------------------

func (s *Server) progressBests(r *http.Request, lang string, now time.Time, prof profile, d *progressData) error {
	ctx := r.Context()
	yearStart := time.Date(now.Year(), 1, 1, 0, 0, 0, 0, now.Location())
	all, err := s.store.PowerRecords(ctx, store.Span{Family: d.Family})
	if err != nil {
		return err
	}
	if len(all) > 0 {
		year, _ := s.store.PowerRecords(ctx, store.Span{Family: d.Family, From: yearStart})
		last, _ := s.store.PowerRecords(ctx, store.Span{Family: d.Family, From: now.AddDate(0, 0, -90)})
		byYear, err := s.store.PowerRecordsByYear(ctx, d.Family)
		if err != nil {
			return err
		}
		var years []int
		for y := range byYear {
			years = append(years, y)
		}
		sort.Ints(years)
		var series []lineSeries
		for _, y := range years {
			series = append(series, curveSeries(lang, fmt.Sprint(y), yearClass(years, y), byYear[y]))
		}
		if len(series) > 8 { // eight colors; older years stay in the table
			series = series[len(series)-8:]
		}
		series = append(series, curveSeries(lang, i18n.T(lang, "Last 90 days"), "ref", last))
		d.CurveChart = powerCurveChart(lang, i18n.T(lang, "Power curve"), series)
		cell := func(recs map[int]store.Record, k int) recordCell {
			rec, ok := recs[k]
			if !ok {
				return recordCell{Value: "–"}
			}
			c := recordCell{Value: watts(lang, rec.Value), ID: rec.ActivityID, Title: rec.Name + " · " + i18n.ShortDate(lang, rec.Local())}
			if prof.Weight > 0 {
				c.Sub = i18n.Number(lang, rec.Value/prof.Weight, 2) + " W/kg"
			}
			return c
		}
		for _, k := range []int{5, 15, 30, 60, 120, 300, 600, 1200, 1800, 3600, 7200} {
			if _, ok := all[k]; ok {
				d.CurveRows = append(d.CurveRows, curveRow{Label: durationLabel(k), All: cell(all, k), Year: cell(year, k), Last: cell(last, k)})
			}
		}
	}

	// best times over distances: rides, or runs when filtered for them
	d.DistFamily = "ride"
	targets := analysis.RideDistances
	if d.Family == "run" {
		d.DistFamily, targets = "run", analysis.RunDistances
	}
	if d.Family == "" || d.Family == d.DistFamily {
		sp := store.Span{Family: d.DistFamily, Outdoor: true}
		allD, err := s.store.DistanceRecords(ctx, sp)
		if err != nil {
			return err
		}
		sp.From = yearStart
		yearD, _ := s.store.DistanceRecords(ctx, sp)
		cell := func(recs map[int]store.Record, k int) recordCell {
			rec, ok := recs[k]
			if !ok {
				return recordCell{Value: "–"}
			}
			t, v := effortParts(lang, d.DistFamily, k, rec.Value)
			return recordCell{Value: t, Sub: v, ID: rec.ActivityID, Title: rec.Name + " · " + i18n.ShortDate(lang, rec.Local())}
		}
		for _, k := range targets {
			if _, ok := allD[k]; ok {
				d.DistRows = append(d.DistRows, distRow{Label: distanceLabel(lang, k), All: cell(allD, k), Year: cell(yearD, k)})
			}
		}
	}
	return nil
}

// yearClass gives each year a fixed color: the order of years since the
// first, so a year keeps its color in every chart.
func yearClass(years []int, y int) string {
	return fmt.Sprintf("s%d", (y-years[0])%8+1)
}

// ---- volume --------------------------------------------------------------------------

func metricValue(metric string, x store.Summary) float64 {
	switch metric {
	case "time":
		return x.MovingTime / 3600
	case "ascent":
		return x.Ascent
	case "count":
		return 1
	}
	return x.Distance / 1000
}

func metricText(lang, metric string, v float64) string {
	switch metric {
	case "time":
		return i18n.DurationShort(lang, v*3600)
	case "ascent":
		return i18n.Number(lang, v, 0) + " m"
	case "count":
		return i18n.Number(lang, v, 0)
	}
	dec := 1
	if v >= 1000 {
		dec = 0
	}
	return i18n.Number(lang, v, dec) + " km"
}

func metricUnit(metric string) string {
	return map[string]string{"distance": "km", "time": "h", "ascent": "m", "count": ""}[metric]
}

type bar struct {
	L     string  `json:"l"`
	V     float64 `json:"v"`
	T     string  `json:"t"`
	Title string  `json:"title"`
	Cur   bool    `json:"cur,omitempty"` // the running period
}

func (s *Server) progressVolume(lang string, now time.Time, sums []store.Summary, metric, period string, d *progressData) {
	type bucket struct {
		start time.Time
		label string
		title string
	}
	var buckets []bucket
	key := func(t time.Time) time.Time { return t }
	switch period {
	case "week":
		first := stats.WeekStart(now).AddDate(0, 0, -7*51)
		for i := range 52 {
			w := first.AddDate(0, 0, 7*i)
			_, kw := w.ISOWeek()
			buckets = append(buckets, bucket{w, fmt.Sprintf("%s %d", i18n.T(lang, "W"), kw),
				i18n.DayMonth(lang, w) + " – " + i18n.DayMonth(lang, w.AddDate(0, 0, 6))})
		}
		key = stats.WeekStart
	case "month":
		first := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location()).AddDate(0, -23, 0)
		for i := range 24 {
			m := first.AddDate(0, i, 0)
			l := i18n.MonthShort(lang, m.Month())
			if m.Month() == time.January {
				l += fmt.Sprintf(" %02d", m.Year()%100)
			}
			buckets = append(buckets, bucket{m, l, i18n.MonthShort(lang, m.Month()) + " " + fmt.Sprint(m.Year())})
		}
		key = func(t time.Time) time.Time { return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, now.Location()) }
	case "year":
		for y := sums[0].Start.Year(); y <= now.Year(); y++ {
			buckets = append(buckets, bucket{time.Date(y, 1, 1, 0, 0, 0, 0, now.Location()), fmt.Sprint(y), fmt.Sprint(y)})
		}
		key = func(t time.Time) time.Time { return time.Date(t.Year(), 1, 1, 0, 0, 0, 0, now.Location()) }
	}
	idx := map[string]int{}
	for i, b := range buckets {
		idx[b.start.Format("2006-01-02")] = i
	}
	vals := make([]float64, len(buckets))
	for _, x := range sums {
		// the activity's own local date, placed in the server's zone
		local := time.Date(x.Start.Year(), x.Start.Month(), x.Start.Day(), 0, 0, 0, 0, now.Location())
		if i, ok := idx[key(local).Format("2006-01-02")]; ok {
			vals[i] += metricValue(metric, x)
		}
	}
	spec := struct {
		Kind  string `json:"kind"`
		Label string `json:"label"`
		Unit  string `json:"unit"`
		Bars  []bar  `json:"bars"`
	}{Kind: "bars", Label: d.MetricName, Unit: metricUnit(metric)}
	for i, b := range buckets {
		spec.Bars = append(spec.Bars, bar{L: b.label, V: vals[i], T: metricText(lang, metric, vals[i]), Title: b.title, Cur: i == len(buckets)-1})
	}
	d.VolumeChart = toJSON(spec)
	for i := len(buckets) - 1; i >= 0; i-- {
		d.VolumeRows = append(d.VolumeRows, volumeRow{buckets[i].title, metricText(lang, metric, vals[i])})
	}
}

// ---- year comparison -------------------------------------------------------------------

func (s *Server) progressYears(lang string, now time.Time, sums []store.Summary, metric string, prof profile, d *progressData) {
	perDay := map[int][]float64{} // year → value per day of year (index 0 = 1 Jan)
	for _, x := range sums {
		y := x.Start.Year()
		if perDay[y] == nil {
			perDay[y] = make([]float64, 367)
		}
		perDay[y][x.Start.YearDay()] += metricValue(metric, x)
	}
	var years []int
	for y := range perDay {
		years = append(years, y)
	}
	sort.Ints(years)
	today := now.YearDay()
	var c lineChart
	c.Kind, c.Label, c.EndDots = "line", i18n.T(lang, "Year comparison"), true
	c.X.Min, c.X.Max = 1, 366
	c.Y.Unit = metricUnit(metric)
	ref := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC) // a leap year names all 366 days
	for m := time.January; m <= time.December; m++ {
		c.X.Ticks = append(c.X.Ticks, [2]any{time.Date(2024, m, 1, 0, 0, 0, 0, time.UTC).YearDay(), i18n.MonthShort(lang, m)})
	}
	for doy := 1; doy <= 366; doy++ {
		c.Hover = append(c.Hover, [2]any{doy, i18n.DayMonth(lang, ref.AddDate(0, 0, doy-1))})
	}
	shown := years
	if len(shown) > 8 {
		shown = shown[len(shown)-8:]
	}
	soFar := map[int]float64{}
	for _, y := range years {
		last := 365
		if time.Date(y, 12, 31, 0, 0, 0, 0, time.UTC).YearDay() == 366 {
			last = 366
		}
		if y == now.Year() {
			last = today
		}
		ser := lineSeries{Name: fmt.Sprint(y), Cls: yearClass(years, y)}
		var cum float64
		for doy := 1; doy <= last; doy++ {
			cum += perDay[y][doy]
			if doy <= today {
				soFar[y] = cum
			}
			ser.Pts = append(ser.Pts, [2]float64{float64(doy), math.Round(cum*10) / 10})
			ser.Labels = append(ser.Labels, metricText(lang, metric, cum))
		}
		if contains(shown, y) {
			c.Series = append(c.Series, ser)
		}
		row := yearRow{Year: y, Total: metricText(lang, metric, cum), SoFar: metricText(lang, metric, soFar[y])}
		if prev, ok := soFar[y-1]; ok && prev > 0 {
			ch := 100 * (soFar[y] - prev) / prev
			row.Change = fmt.Sprintf("%+.0f %%", ch)
			row.ChangeUp, row.Equal = ch > 0, math.Round(ch) == 0
		}
		d.YearRows = append([]yearRow{row}, d.YearRows...)
	}
	if metric == "distance" && prof.GoalKm > 0 {
		days := float64(time.Date(now.Year(), 12, 31, 0, 0, 0, 0, time.UTC).YearDay())
		goal := lineSeries{Name: i18n.Tf(lang, "Goal %s", metricText(lang, metric, prof.GoalKm)), Cls: "ref"}
		for doy := 1; doy <= int(days); doy++ {
			v := prof.GoalKm * float64(doy) / days
			goal.Pts = append(goal.Pts, [2]float64{float64(doy), math.Round(v*10) / 10})
			goal.Labels = append(goal.Labels, metricText(lang, metric, v))
		}
		c.Series = append(c.Series, goal)
		target := prof.GoalKm * float64(today) / days
		diff := soFar[now.Year()] - target
		d.GoalAhead = diff >= 0
		if d.GoalAhead {
			d.Goal = i18n.Tf(lang, "Goal %s: %s ahead of plan", metricText(lang, metric, prof.GoalKm), metricText(lang, metric, diff))
		} else {
			d.Goal = i18n.Tf(lang, "Goal %s: %s behind plan", metricText(lang, metric, prof.GoalKm), metricText(lang, metric, -diff))
		}
	}
	d.YearChart = toJSON(c)
}

// ---- calendar and streaks --------------------------------------------------------------

func (s *Server) progressCalendar(lang string, now time.Time, sums []store.Summary, d *progressData) {
	type day struct {
		n    int
		secs float64
	}
	days := map[string]*day{}
	var dates []string
	for _, x := range sums {
		k := x.Start.Format("2006-01-02")
		if days[k] == nil {
			days[k] = &day{}
			dates = append(dates, k)
		}
		days[k].n++
		days[k].secs += x.MovingTime
	}
	d.Streak = stats.Streaks(dates, now)
	d.LongestWeeks, d.LongestDays = stats.Longest(dates)
	for k := range days {
		if k >= fmt.Sprintf("%d-01-01", now.Year()) {
			d.ActiveDaysYear++
		}
	}
	type cell struct {
		Lvl   int    `json:"lvl"`
		Title string `json:"title"`
		T     string `json:"t"`
	}
	spec := struct {
		Kind   string    `json:"kind"`
		Label  string    `json:"label"`
		Weeks  [][]*cell `json:"weeks"`
		Months [][2]any  `json:"months"`
		Days   []string  `json:"days"`
	}{Kind: "calendar", Label: i18n.T(lang, "Activity calendar")}
	for i := range 7 {
		l := ""
		if i%2 == 0 {
			l = i18n.WeekdayShort(lang, time.Weekday((i+1)%7))
		}
		spec.Days = append(spec.Days, l)
	}
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	first := stats.WeekStart(today).AddDate(0, 0, -7*52)
	for w := range 53 {
		week := make([]*cell, 7)
		for i := range 7 {
			t := first.AddDate(0, 0, 7*w+i)
			if t.After(today) {
				break
			}
			if t.Day() == 1 {
				spec.Months = append(spec.Months, [2]any{w, i18n.MonthShort(lang, t.Month())})
			}
			c := &cell{Title: i18n.Date(lang, t), T: i18n.T(lang, "No activity")}
			if x := days[t.Format("2006-01-02")]; x != nil {
				c.Lvl = 1
				switch {
				case x.secs >= 2*3600:
					c.Lvl = 4
				case x.secs >= 3600:
					c.Lvl = 3
				case x.secs >= 1800:
					c.Lvl = 2
				}
				n := i18n.T(lang, "1 activity")
				if x.n > 1 {
					n = i18n.Tf(lang, "%d activities", x.n)
				}
				c.T = n + " · " + i18n.DurationShort(lang, x.secs)
			}
			week[i] = c
		}
		spec.Weeks = append(spec.Weeks, week)
	}
	d.CalendarChart = toJSON(spec)
}
