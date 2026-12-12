// Package i18n translates the interface (English and German) and formats
// numbers, durations and dates for a language.
package i18n

import (
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"
)

// Languages are the supported languages; the first is the default.
var Languages = []string{"en", "de"}

// FromRequest picks the language: the "lang" cookie, else the browser's preference.
func FromRequest(r *http.Request) string {
	if c, err := r.Cookie("lang"); err == nil && Supported(c.Value) {
		return c.Value
	}
	for _, part := range strings.Split(r.Header.Get("Accept-Language"), ",") {
		tag := strings.ToLower(strings.TrimSpace(strings.SplitN(part, ";", 2)[0]))
		if base := strings.SplitN(tag, "-", 2)[0]; Supported(base) {
			return base
		}
	}
	return Languages[0]
}

// Supported reports whether lang is a supported language.
func Supported(lang string) bool {
	for _, l := range Languages {
		if l == lang {
			return true
		}
	}
	return false
}

// T translates an English text. Unknown texts are returned unchanged.
func T(lang, s string) string {
	if lang == "de" {
		if v, ok := de[s]; ok {
			return v
		}
	}
	return s
}

// Tf translates a format string and applies the arguments.
func Tf(lang, format string, args ...any) string {
	return fmt.Sprintf(T(lang, format), args...)
}

// Number formats a float with the given decimals and the language's separators.
func Number(lang string, v float64, decimals int) string {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return "–"
	}
	s := fmt.Sprintf("%.*f", decimals, v)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	intPart, frac, _ := strings.Cut(s, ".")
	thousands, dec := ",", "."
	if lang == "de" {
		thousands, dec = ".", ","
	}
	var b strings.Builder
	for i, c := range intPart {
		if i > 0 && (len(intPart)-i)%3 == 0 {
			b.WriteString(thousands)
		}
		b.WriteRune(c)
	}
	out := b.String()
	if frac != "" {
		out += dec + frac
	}
	if neg {
		out = "-" + out
	}
	return out
}

// Duration formats seconds as h:mm:ss, or m:ss below an hour.
func Duration(sec float64) string {
	if math.IsNaN(sec) {
		return "–"
	}
	s := int(math.Round(sec))
	if s >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
	}
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

// DurationShort formats seconds as "3 h 12 min" or "45 min".
func DurationShort(lang string, sec float64) string {
	if math.IsNaN(sec) {
		return "–"
	}
	m := int(math.Round(sec / 60))
	if m >= 100*60 {
		return fmt.Sprintf("%d h", m/60)
	}
	if m >= 60 {
		return fmt.Sprintf("%d h %d min", m/60, m%60)
	}
	return fmt.Sprintf("%d min", m)
}

var (
	deWeekdays = []string{"Sonntag", "Montag", "Dienstag", "Mittwoch", "Donnerstag", "Freitag", "Samstag"}
	deMonths   = []string{"Januar", "Februar", "März", "April", "Mai", "Juni", "Juli", "August", "September", "Oktober", "November", "Dezember"}
)

// Date formats a date like "Monday, 4 May 2026" / "Montag, 4. Mai 2026".
func Date(lang string, t time.Time) string {
	if lang == "de" {
		return fmt.Sprintf("%s, %d. %s %d", deWeekdays[t.Weekday()], t.Day(), deMonths[t.Month()-1], t.Year())
	}
	return t.Format("Monday, 2 January 2006")
}

// ShortDate formats a date like "4 May 2026" / "4. Mai 2026".
func ShortDate(lang string, t time.Time) string {
	if lang == "de" {
		return fmt.Sprintf("%d. %s %d", t.Day(), deMonths[t.Month()-1], t.Year())
	}
	return t.Format("2 Jan 2006")
}

var deMonthsShort = []string{"Jan", "Feb", "Mär", "Apr", "Mai", "Jun", "Jul", "Aug", "Sep", "Okt", "Nov", "Dez"}

// MonthShort is an abbreviated month name ("Mär" / "Mar").
func MonthShort(lang string, m time.Month) string {
	if lang == "de" {
		return deMonthsShort[m-1]
	}
	return m.String()[:3]
}

// DayMonth formats a day without the year: "4. Mai" / "4 May".
func DayMonth(lang string, t time.Time) string {
	if lang == "de" {
		return fmt.Sprintf("%d. %s", t.Day(), deMonths[t.Month()-1])
	}
	return t.Format("2 January")
}

// WeekdayShort is a two-letter weekday ("Mo" / "Mo").
func WeekdayShort(lang string, d time.Weekday) string {
	if lang == "de" {
		return deWeekdays[d][:2]
	}
	return d.String()[:2]
}

// Clock formats a time of day.
func Clock(lang string, t time.Time) string {
	if lang == "de" {
		return t.Format("15:04") + " Uhr"
	}
	return t.Format("15:04")
}

// Sport names a Strava sport_type.
func Sport(lang, sport string) string {
	if n, ok := sportNames[sport]; ok {
		if lang == "de" {
			return n[1]
		}
		return n[0]
	}
	return sport
}

var sportNames = map[string][2]string{
	"Ride":              {"Ride", "Radfahrt"},
	"VirtualRide":       {"Virtual ride", "Virtuelle Radfahrt"},
	"MountainBikeRide":  {"Mountain bike ride", "Mountainbike-Fahrt"},
	"GravelRide":        {"Gravel ride", "Gravel-Fahrt"},
	"EBikeRide":         {"E-bike ride", "E-Bike-Fahrt"},
	"EMountainBikeRide": {"E-mountain bike ride", "E-Mountainbike-Fahrt"},
	"Run":               {"Run", "Lauf"},
	"VirtualRun":        {"Virtual run", "Virtueller Lauf"},
	"TrailRun":          {"Trail run", "Traillauf"},
	"Walk":              {"Walk", "Spaziergang"},
	"Hike":              {"Hike", "Wanderung"},
	"Swim":              {"Swim", "Schwimmen"},
	"Rowing":            {"Rowing", "Rudern"},
	"NordicSki":         {"Cross-country skiing", "Skilanglauf"},
	"AlpineSki":         {"Alpine skiing", "Ski alpin"},
	"Elliptical":        {"Elliptical", "Crosstrainer"},
	"Workout":           {"Workout", "Training"},
}

// Sports lists the selectable sport types in display order.
var Sports = []string{"Ride", "VirtualRide", "MountainBikeRide", "GravelRide", "EBikeRide", "EMountainBikeRide", "Run", "TrailRun", "VirtualRun", "Walk", "Hike", "Swim", "Rowing", "NordicSki", "AlpineSki", "Elliptical", "Workout"}

// Has reports whether lang has an entry for s (English always has).
func Has(lang, s string) bool {
	if lang != "de" {
		return true
	}
	_, ok := de[s]
	return ok
}
