package stats

import (
	"testing"
	"time"
)

func TestStreaks(t *testing.T) {
	// Thursday 10 Dec 2026. Activities: this Tuesday, last week Sunday, two weeks ago, none three weeks ago.
	today := time.Date(2026, 12, 10, 20, 0, 0, 0, time.UTC)
	s := Streaks([]string{"2026-11-23", "2026-11-30", "2026-12-06", "2026-12-08", "2026-12-09"}, today)
	if s.Weeks != 3 || !s.WeekDone {
		t.Errorf("weeks %d done %v", s.Weeks, s.WeekDone)
	}
	if s.Days != 2 || s.DayDone {
		t.Errorf("days %d done %v", s.Days, s.DayDone)
	}
	// Nothing yet this week: the streak counts up to last week and is still alive.
	s = Streaks([]string{"2026-11-26", "2026-12-06"}, today)
	if s.Weeks != 2 || s.WeekDone || s.Days != 0 {
		t.Errorf("%+v", s)
	}
	// Across the new year (ISO week 53 of 2026 → week 1 of 2027).
	s = Streaks([]string{"2026-12-30", "2027-01-05"}, time.Date(2027, 1, 6, 0, 0, 0, 0, time.UTC))
	if s.Weeks != 2 {
		t.Errorf("new year: %+v", s)
	}
}

func TestWeekStart(t *testing.T) {
	got := WeekStart(time.Date(2026, 12, 13, 15, 0, 0, 0, time.UTC)) // Sunday
	if !got.Equal(time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)) {
		t.Error(got)
	}
}

func TestLongest(t *testing.T) {
	// three days in a row in week 1, one day in week 2, gap, a day in week 5
	days := []string{"2026-01-05", "2026-01-06", "2026-01-07", "2026-01-14", "2026-02-02"}
	w, d := Longest(days)
	if w != 2 || d != 3 {
		t.Fatal(w, d)
	}
}
