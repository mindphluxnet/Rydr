// Package stravaimport takes over a Strava account export (the ZIP from
// "Download your account"): activities with their files, names, descriptions
// and photos.
package stravaimport

import (
	"encoding/csv"
	"fmt"
	"io"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Row is one activity from activities.csv.
type Row struct {
	ID          int64
	Start       time.Time // UTC
	Name        string
	Type        string // localized activity type as written by Strava
	Description string
	File        string   // path inside the archive, e.g. activities/123.fit.gz; may be empty
	Media       []string // paths inside the archive
	Tags        []string // language-independent tags such as "riding", "virtual"
	Gear        string   // name of the bike (or shoes) used
	// Values for activities without a file (manual entries).
	Elapsed, Moving, Distance, Ascent float64
}

// The CSV is localized (column names, activity types, date format) depending
// on the account language. The first columns have a fixed order; the others
// are found by their content.
const (
	colID = iota
	colDate
	colName
	colType
	colDescription
)

var (
	reFile  = regexp.MustCompile(`^activities/[^/]+$`)
	reMedia = regexp.MustCompile(`^media/[^/|]+(\|media/[^/|]+)*\|?$`)
	reTags  = regexp.MustCompile(`^[a-z_]+(\|[a-z_]+)*$`)
)

// privateNoteHeaders are known names of the private note column.
var privateNoteHeaders = []string{"Activity Private Note", "Hinweis zur Privatsphäre für Aktivitäten"}

// gearHeaders are known names of the column with the bike or shoes used.
var gearHeaders = []string{"Activity Gear", "Aktivitätsausrüstung"}

// numeric columns with raw values (seconds, metres), by header in several languages.
var numericHeaders = map[string][]string{
	"moving":   {"Moving Time", "Bewegungszeit"},
	"distance": {"Distance", "Distanz"},
	"elapsed":  {"Elapsed Time", "Verstrichene Zeit"},
	"ascent":   {"Elevation Gain", "Höhenzunahme"},
}

// ParseCSV reads activities.csv.
func ParseCSV(r io.Reader) ([]Row, error) {
	cr := csv.NewReader(r)
	cr.FieldsPerRecord = -1
	cr.LazyQuotes = true
	records, err := cr.ReadAll()
	if err != nil {
		return nil, err
	}
	if len(records) < 1 || len(records[0]) < 5 {
		return nil, fmt.Errorf("activities.csv: unexpected layout")
	}
	head := records[0]
	body := records[1:]
	fileCol := findCol(body, func(v string) bool { return reFile.MatchString(v) })
	mediaCol := findCol(body, func(v string) bool { return reMedia.MatchString(v) })
	tagCol := -1
	if last := len(head) - 1; last > colDescription && allMatch(body, last, reTags) {
		tagCol = last
	}
	noteCol := headerCol(head, privateNoteHeaders)
	gearCol := headerCol(head, gearHeaders)
	// Numbers: Strava has a localized summary column first and a raw one later
	// with the same name; take the last one.
	num := map[string]int{}
	for k, names := range numericHeaders {
		num[k] = lastHeaderCol(head, names)
	}

	var rows []Row
	for i, rec := range body {
		get := func(c int) string {
			if c < 0 || c >= len(rec) {
				return ""
			}
			return strings.TrimSpace(rec[c])
		}
		id, err := strconv.ParseInt(get(colID), 10, 64)
		if err != nil {
			return nil, fmt.Errorf("activities.csv line %d: bad activity id %q", i+2, get(colID))
		}
		start, err := parseDate(get(colDate))
		if err != nil {
			return nil, fmt.Errorf("activities.csv line %d: %w", i+2, err)
		}
		row := Row{ID: id, Start: start, Name: get(colName), Type: get(colType), Description: get(colDescription), File: get(fileCol),
			Gear: get(gearCol)}
		if note := get(noteCol); note != "" {
			if row.Description != "" {
				row.Description += "\n\n"
			}
			row.Description += note
		}
		for _, m := range strings.Split(get(mediaCol), "|") {
			if m = strings.TrimSpace(m); m != "" {
				row.Media = append(row.Media, m)
			}
		}
		if t := get(tagCol); t != "" {
			row.Tags = strings.Split(t, "|")
		}
		f := func(k string) float64 {
			v, err := strconv.ParseFloat(get(num[k]), 64)
			if err != nil {
				return math.NaN()
			}
			return v
		}
		row.Elapsed, row.Moving, row.Distance, row.Ascent = f("elapsed"), f("moving"), f("distance"), f("ascent")
		rows = append(rows, row)
	}
	return rows, nil
}

func findCol(body [][]string, match func(string) bool) int {
	if len(body) == 0 {
		return -1
	}
	best, bestN := -1, 0
	for c := range body[0] {
		n := 0
		for _, rec := range body {
			if c < len(rec) && match(strings.TrimSpace(rec[c])) {
				n++
			}
		}
		if n > bestN {
			best, bestN = c, n
		}
	}
	return best
}

func allMatch(body [][]string, c int, re *regexp.Regexp) bool {
	n := 0
	for _, rec := range body {
		if c >= len(rec) {
			continue
		}
		v := strings.TrimSpace(rec[c])
		if v == "" {
			continue
		}
		if !re.MatchString(v) {
			return false
		}
		n++
	}
	return n > 0
}

func headerCol(head []string, names []string) int {
	for i, h := range head {
		for _, n := range names {
			if strings.EqualFold(strings.TrimSpace(h), n) {
				return i
			}
		}
	}
	return -1
}

func lastHeaderCol(head []string, names []string) int {
	c := -1
	for i, h := range head {
		for _, n := range names {
			if strings.EqualFold(strings.TrimSpace(h), n) {
				c = i
			}
		}
	}
	return c
}

// Date formats Strava uses in different account languages; times are UTC.
var dateLayouts = []string{
	"02.01.2006, 15:04:05",    // de
	"Jan 2, 2006, 3:04:05 PM", // en
	"2 Jan 2006, 15:04:05",    // en-GB
	"2006-01-02 15:04:05",
	"02/01/2006, 15:04:05",
	"01/02/2006, 15:04:05",
	time.RFC3339,
}

func parseDate(s string) (time.Time, error) {
	s = strings.ReplaceAll(s, " ", " ") // narrow no-break space before AM/PM
	for _, l := range dateLayouts {
		if t, err := time.Parse(l, s); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("unknown date format %q", s)
}

// Sport derives the sport_type and trainer flag from the tags and the
// localized type. ok is false if neither says anything clear; the file's
// sport is used then.
func (r Row) Sport() (sport string, trainer bool, ok bool) {
	tags := map[string]bool{}
	for _, t := range r.Tags {
		tags[t] = true
	}
	switch {
	case tags["virtual"] && tags["running"]:
		return "VirtualRun", true, true
	case tags["virtual"]:
		return "VirtualRide", true, true
	case tags["e_riding"]:
		return "EBikeRide", false, true
	case tags["running"]:
		return "Run", false, true
	case tags["walking"]:
		return "Walk", false, true
	case tags["hiking"]:
		return "Hike", false, true
	}
	if s, ok := typeNames[strings.ToLower(r.Type)]; ok {
		return s, s == "VirtualRide" || s == "VirtualRun", true
	}
	return "", false, false
}

var typeNames = map[string]string{
	"ride": "Ride", "radfahrt": "Ride",
	"virtual ride": "VirtualRide", "virtuelle radfahrt": "VirtualRide",
	"e-bike ride": "EBikeRide", "e-bike-radfahrt": "EBikeRide",
	"mountain bike ride": "MountainBikeRide", "mountainbike-fahrt": "MountainBikeRide",
	"gravel ride": "GravelRide", "gravel-fahrt": "GravelRide",
	"run": "Run", "lauf": "Run",
	"virtual run": "VirtualRun", "virtueller lauf": "VirtualRun",
	"trail run": "TrailRun", "traillauf": "TrailRun",
	"walk": "Walk", "spaziergang": "Walk", "gehen": "Walk",
	"hike": "Hike", "wanderung": "Hike", "wandern": "Hike",
	"swim": "Swim", "schwimmen": "Swim",
	"workout": "Workout", "training": "Workout",
}
