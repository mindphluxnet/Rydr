package store

import (
	"context"
	"database/sql"
	"math"
	"sort"
	"time"
)

// FTP tests: the activity sets the FTP from its best minute (ramp test, 75 %)
// or its best 20 minutes (95 %).
const (
	FTPRamp = 1
	FTP20   = 2
)

// ProfileValue is a profile value (ftp, weight, max_hr) from a point in time
// on. NaN means "not set from here on".
type ProfileValue struct {
	At    time.Time
	Value float64
}

// ProfileHistory returns the values of a key, oldest first.
func (s *Store) ProfileHistory(ctx context.Context, key string) ([]ProfileValue, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT at, value FROM profile_history WHERE key = ? ORDER BY at", key)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ProfileValue
	for rows.Next() {
		var at int64
		var v sql.NullFloat64
		if err := rows.Scan(&at, &v); err != nil {
			return nil, err
		}
		pv := ProfileValue{At: time.Unix(at, 0).UTC(), Value: math.NaN()}
		if v.Valid {
			pv.Value = v.Float64
		}
		out = append(out, pv)
	}
	return out, rows.Err()
}

// SetProfileValue records a value from now on; NaN clears it. Nothing is
// written if the value does not change.
func (s *Store) SetProfileValue(ctx context.Context, key string, v float64, now time.Time) error {
	h, err := s.ProfileHistory(ctx, key)
	if err != nil {
		return err
	}
	if len(h) > 0 {
		last := h[len(h)-1].Value
		if last == v || (math.IsNaN(last) && math.IsNaN(v)) {
			return nil
		}
	} else if math.IsNaN(v) {
		return nil
	}
	_, err = s.DB.ExecContext(ctx, `INSERT INTO profile_history (key, at, value) VALUES (?, ?, ?)
		ON CONFLICT (key, at) DO UPDATE SET value = excluded.value`, key, now.Unix(), null(v))
	return err
}

// ValueAt returns the value in force at t, NaN if none.
func ValueAt(h []ProfileValue, t time.Time) float64 {
	i := sort.Search(len(h), func(i int) bool { return h[i].At.After(t) })
	if i == 0 {
		return math.NaN()
	}
	return h[i-1].Value
}

// FTPTestResult is an FTP from a test activity.
type FTPTestResult struct {
	ActivityID int64
	Name       string
	Start      time.Time
	UTCOffset  int
	Kind       int
	FTP        float64
}

// FTPTests returns the FTP of all test activities with power, oldest first.
func (s *Store) FTPTests(ctx context.Context) ([]FTPTestResult, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT a.id, a.name, a.start_time, a.utc_offset, a.ftp_test,
			CASE a.ftp_test WHEN 1 THEN 0.75 * b.watts ELSE 0.95 * b.watts END
		FROM activities a JOIN power_bests b ON b.activity_id = a.id
			AND b.secs = CASE a.ftp_test WHEN 1 THEN 60 ELSE 1200 END
		WHERE a.ftp_test > 0 ORDER BY a.start_time`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FTPTestResult
	for rows.Next() {
		var r FTPTestResult
		var start int64
		if err := rows.Scan(&r.ActivityID, &r.Name, &start, &r.UTCOffset, &r.Kind, &r.FTP); err != nil {
			return nil, err
		}
		r.Start = time.Unix(start, 0).UTC()
		out = append(out, r)
	}
	return out, rows.Err()
}

// SetFTPTest marks an activity as an FTP test (0 for none).
func (s *Store) SetFTPTest(ctx context.Context, id int64, kind int) error {
	_, err := s.DB.ExecContext(ctx, "UPDATE activities SET ftp_test = ? WHERE id = ?", kind, id)
	return err
}

// Best20 is the best 20 minutes of power of an activity.
type Best20 struct {
	Start time.Time
	Watts float64
}

// Best20s returns the best 20 minutes of every activity with power, oldest first.
func (s *Store) Best20s(ctx context.Context) ([]Best20, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT a.start_time, b.watts FROM power_bests b
		JOIN activities a ON a.id = b.activity_id WHERE b.secs = 1200 ORDER BY a.start_time`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Best20
	for rows.Next() {
		var start int64
		var b Best20
		if err := rows.Scan(&start, &b.Watts); err != nil {
			return nil, err
		}
		b.Start = time.Unix(start, 0).UTC()
		out = append(out, b)
	}
	return out, rows.Err()
}

// HRSums are the heart rate sums over the moving samples of an activity.
type HRSums struct{ Secs, Sum, Sq float64 }

// SetHRSums stores the heart rate sums of an activity (zero Secs: none).
func (s *Store) SetHRSums(ctx context.Context, id int64, h HRSums) error {
	var secs, sum, sq any
	if h.Secs > 0 {
		secs, sum, sq = h.Secs, h.Sum, h.Sq
	}
	_, err := s.DB.ExecContext(ctx, "UPDATE activities SET hr_secs = ?, hr_sum = ?, hr_sq = ? WHERE id = ?", secs, sum, sq, id)
	return err
}

// LoadInput is what the training load of an activity is computed from.
type LoadInput struct {
	ID         int64
	Start      time.Time
	Local      time.Time // wall time where it happened, as UTC (like Summary)
	Sport      string
	Name       string
	MovingTime float64
	NP         float64 // NaN without power
	AvgPower   float64
	HR         HRSums
}

// LoadInputs returns every activity, oldest first.
func (s *Store) LoadInputs(ctx context.Context) ([]LoadInput, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, start_time, utc_offset, sport, name, moving_time, np, avg_power,
		COALESCE(hr_secs, 0), COALESCE(hr_sum, 0), COALESCE(hr_sq, 0) FROM activities ORDER BY start_time`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LoadInput
	for rows.Next() {
		var l LoadInput
		var start, off int64
		if err := rows.Scan(&l.ID, &start, &off, &l.Sport, &l.Name, nan{&l.MovingTime}, nan{&l.NP}, nan{&l.AvgPower},
			&l.HR.Secs, &l.HR.Sum, &l.HR.Sq); err != nil {
			return nil, err
		}
		l.Start, l.Local = time.Unix(start, 0).UTC(), time.Unix(start+off, 0).UTC()
		out = append(out, l)
	}
	return out, rows.Err()
}
