// Package stats computes evaluations across activities.
package stats

import (
	"fmt"
	"time"
)

// Streak is a run of consecutive weeks or days with at least one activity.
type Streak struct {
	Weeks int
	// WeekDone: this week already has an activity. If false, Weeks counts up to
	// last week and the streak continues as long as something happens this week.
	WeekDone bool
	Days     int
	DayDone  bool
}

// Streaks computes the current streaks from local activity dates ("YYYY-MM-DD")
// as seen on the local day today.
func Streaks(days []string, today time.Time) Streak {
	dates := map[string]bool{}
	weeks := map[string]bool{}
	for _, d := range days {
		t, err := time.Parse("2006-01-02", d)
		if err != nil {
			continue
		}
		dates[d] = true
		weeks[weekKey(t)] = true
	}
	var s Streak
	day := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, time.UTC)

	s.DayDone = dates[day.Format("2006-01-02")]
	d := day
	if !s.DayDone {
		d = d.AddDate(0, 0, -1)
	}
	for dates[d.Format("2006-01-02")] {
		s.Days++
		d = d.AddDate(0, 0, -1)
	}

	s.WeekDone = weeks[weekKey(day)]
	w := day
	if !s.WeekDone {
		w = w.AddDate(0, 0, -7)
	}
	for weeks[weekKey(w)] {
		s.Weeks++
		w = w.AddDate(0, 0, -7)
	}
	return s
}

func weekKey(t time.Time) string {
	y, w := t.ISOWeek()
	return fmt.Sprintf("%d-%02d", y, w)
}

// WeekStart returns Monday 00:00 of the week containing t, in t's location.
func WeekStart(t time.Time) time.Time {
	d := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
	off := (int(d.Weekday()) + 6) % 7
	return d.AddDate(0, 0, -off)
}

// Longest returns the longest streaks ever, in weeks and in days, from local
// activity dates ("YYYY-MM-DD").
func Longest(days []string) (weeks, daysInRow int) {
	dates := map[string]bool{}
	weekSet := map[string]bool{}
	for _, d := range days {
		t, err := time.Parse("2006-01-02", d)
		if err != nil {
			continue
		}
		dates[d] = true
		weekSet[weekKey(t)] = true
	}
	for d := range dates {
		t, _ := time.Parse("2006-01-02", d)
		if dates[t.AddDate(0, 0, -1).Format("2006-01-02")] {
			continue // not the first day of a run
		}
		n := 0
		for dates[t.AddDate(0, 0, n).Format("2006-01-02")] {
			n++
		}
		daysInRow = max(daysInRow, n)
		w := WeekStart(t)
		if weekSet[weekKey(w.AddDate(0, 0, -7))] {
			continue
		}
		n = 0
		for weekSet[weekKey(w.AddDate(0, 0, 7*n))] {
			n++
		}
		weeks = max(weeks, n)
	}
	return
}
