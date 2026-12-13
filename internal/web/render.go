package web

import (
	"bytes"
	"embed"
	"fmt"
	"html/template"
	"io/fs"
	"log"
	"math"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"rydr/internal/i18n"
	"rydr/internal/store"
	"rydr/internal/track"
)

//go:embed templates static
var assets embed.FS

// pages are parsed together with layout.html, once per language.
var pages = []string{"setup", "login", "dashboard", "activities", "activity", "progress", "routes", "route", "segments", "segment", "heatmap", "upload", "share", "import", "settings", "authorize", "error"}

type templates map[string]map[string]*template.Template // lang → page → template

func loadTemplates() (templates, error) {
	out := templates{}
	for _, lang := range i18n.Languages {
		out[lang] = map[string]*template.Template{}
		for _, p := range pages {
			t, err := template.New("layout.html").Funcs(funcs(lang)).ParseFS(assets, "templates/layout.html", "templates/partials.html", "templates/"+p+".html")
			if err != nil {
				return nil, fmt.Errorf("template %s: %w", p, err)
			}
			out[lang][p] = t
		}
	}
	return out, nil
}

// page is the data every template gets.
type page struct {
	Lang    string
	Title   string
	Nav     string // active navigation entry
	User    *store.User
	Flash   string
	Data    any
	Version string
}

func (s *Server) render(w http.ResponseWriter, r *http.Request, status int, name string, p page) {
	p.Lang = i18n.FromRequest(r)
	p.User = userFrom(r)
	p.Version = s.version
	var buf bytes.Buffer
	if err := s.tmpl[p.Lang][name].Execute(&buf, p); err != nil {
		log.Printf("render %s: %v", name, err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	w.Write(buf.Bytes())
}

func (s *Server) fail(w http.ResponseWriter, r *http.Request, status int, msg string) {
	s.render(w, r, status, "error", page{Title: http.StatusText(status), Data: msg})
}

func staticFS() http.Handler {
	sub, _ := fs.Sub(assets, "static")
	return http.StripPrefix("/static/", http.FileServerFS(sub))
}

// staticURL is the address of a static file, versioned for caching.
func staticURL(p string) string { return "/static/" + path.Clean(p) + "?v=" + assetVersion }

func funcs(lang string) template.FuncMap {
	return template.FuncMap{
		"t":   func(s string) string { return i18n.T(lang, s) },
		"tf":  func(f string, a ...any) string { return i18n.Tf(lang, f, a...) },
		"inc": func(i int) int { return i + 1 },
		"num": func(v float64, dec int) string {
			return i18n.Number(lang, v, dec)
		},
		"km": func(m float64) string {
			if math.IsNaN(m) {
				return "–"
			}
			dec := 1
			if m >= 100000 {
				dec = 0
			}
			return i18n.Number(lang, m/1000, dec) + " km"
		},
		"kmInput": func(m float64) string { // km for a form field: no thousands separator
			v := strconv.FormatFloat(math.Round(m)/1000, 'f', -1, 64)
			if lang == "de" {
				v = strings.ReplaceAll(v, ".", ",")
			}
			return v
		},
		"kmh": func(v float64) string {
			if math.IsNaN(v) {
				return "–"
			}
			return i18n.Number(lang, v*3.6, 1) + " km/h"
		},
		"pace": func(v float64) string { // min/km
			if math.IsNaN(v) || v <= 0 {
				return "–"
			}
			return i18n.Duration(1000/v) + " /km"
		},
		"meters": func(m float64) string {
			if math.IsNaN(m) {
				return "–"
			}
			return i18n.Number(lang, m, 0) + " m"
		},
		"dur":      i18n.Duration,
		"durShort": func(s float64) string { return i18n.DurationShort(lang, s) },
		"date":     func(t time.Time) string { return i18n.Date(lang, t) },
		"shortDate": func(t time.Time) string {
			return i18n.ShortDate(lang, t)
		},
		"clock":     func(t time.Time) string { return i18n.Clock(lang, t) },
		"sport":     func(s string) string { return i18n.Sport(lang, s) },
		"sports":    func() []string { return i18n.Sports },
		"bikeKinds": func() []store.BikeKind { return store.BikeKinds },
		"has":       func(v float64) bool { return !math.IsNaN(v) && v != 0 },
		"isRun":     func(sport string) bool { return track.Family(sport) == "run" || track.Family(sport) == "walk" },
		"routeSVG": func(poly string, w, h int) template.HTML {
			return routeSVG(poly, w, h)
		},
		"add": func(a, b int) int { return a + b },
		"sub": func(a, b float64) float64 { return a - b },
		"loadShort": func(src string) string {
			return i18n.T(lang, map[string]string{"power": "from power", "hr": "from heart rate", "estimate": "estimated"}[src])
		},
		"loadSource": func(src string) string {
			return i18n.T(lang, map[string]string{"power": "Computed from normalized power and the FTP of the day",
				"hr": "Computed from heart rate against 90 % of the maximum heart rate", "estimate": "Estimated from duration and sport"}[src])
		},
		"zoneArgs": func(title string, rows []zoneRow, ref string, note string) map[string]any {
			return map[string]any{"Title": title, "Rows": rows, "Ref": ref, "Note": note}
		},
		"mb": func(b int64) float64 { return float64(b) / (1 << 20) },
		// thumbnail size, for layout before the image loads
		"thumbW": func(p *store.Photo) int { w, _ := fit(p.Width, p.Height, 480); return w },
		"thumbH": func(p *store.Photo) int { _, h := fit(p.Width, p.Height, 480); return h },
		"lapSpeed": func(l store.Lap) float64 {
			if l.Timer <= 0 || math.IsNaN(l.Dist) {
				return math.NaN()
			}
			return l.Dist / l.Timer
		},
		"pct": func(a, b float64) float64 {
			if b == 0 {
				return 0
			}
			return math.Min(100, 100*a/b)
		},
		"lower":  strings.ToLower,
		"static": staticURL,
	}
}

func fit(w, h, max int) (int, int) {
	if w <= 0 || h <= 0 {
		return max, max
	}
	if w <= max && h <= max {
		return w, h
	}
	if w >= h {
		return max, h * max / w
	}
	return w * max / h, max
}
