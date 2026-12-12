package store

import (
	"context"

	"errors"
	"sort"
	"time"
)

// Effort is a best effort of an activity: Key is the duration in seconds
// (power) or the distance in meters; Value is watts or seconds; Start is the
// offset from the activity start in seconds.
type Effort struct {
	Key          int
	Value, Start float64
}

// ReplaceBests stores the best efforts of an activity and the analysis version.
func (s *Store) ReplaceBests(ctx context.Context, id int64, power, distance []Effort, version int) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{"DELETE FROM power_bests WHERE activity_id = ?", "DELETE FROM distance_bests WHERE activity_id = ?"} {
		if _, err := tx.ExecContext(ctx, q, id); err != nil {
			return err
		}
	}
	for _, e := range power {
		if _, err := tx.ExecContext(ctx, "INSERT INTO power_bests(activity_id, secs, watts, start_offset) VALUES(?, ?, ?, ?)", id, e.Key, e.Value, e.Start); err != nil {
			return err
		}
	}
	for _, e := range distance {
		if _, err := tx.ExecContext(ctx, "INSERT INTO distance_bests(activity_id, meters, secs, start_offset) VALUES(?, ?, ?, ?)", id, e.Key, e.Value, e.Start); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, "UPDATE activities SET analyzed = ? WHERE id = ?", version, id); err != nil {
		return err
	}
	return tx.Commit()
}

// ToAnalyze lists activities analyzed with an older version (or never).
func (s *Store) ToAnalyze(ctx context.Context, version int) ([]int64, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT id FROM activities WHERE analyzed < ? ORDER BY start_time", version)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// ActivityBests returns an activity's power curve and distance bests.
func (s *Store) ActivityBests(ctx context.Context, id int64) (power, distance []Effort, err error) {
	read := func(q string) ([]Effort, error) {
		rows, err := s.DB.QueryContext(ctx, q, id)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var out []Effort
		for rows.Next() {
			var e Effort
			if err := rows.Scan(&e.Key, &e.Value, &e.Start); err != nil {
				return nil, err
			}
			out = append(out, e)
		}
		return out, rows.Err()
	}
	if power, err = read("SELECT secs, watts, start_offset FROM power_bests WHERE activity_id = ? ORDER BY secs"); err != nil {
		return
	}
	distance, err = read("SELECT meters, secs, start_offset FROM distance_bests WHERE activity_id = ? ORDER BY meters")
	return
}

// Record is the best effort for one key within some set of activities.
type Record struct {
	Key        int
	Value      float64
	ActivityID int64
	Name       string
	Start      time.Time
	UTCOffset  int
}

// Local returns the start time in the activity's own time zone.
func (r *Record) Local() time.Time { return r.Start.In(time.FixedZone("", r.UTCOffset)) }

// Span limits records to activities starting in [From, To); zero values mean
// no limit. Family limits the sports ("ride", "run", or "" for all); Outdoor
// leaves out trainer and virtual activities, Indoor keeps only them.
type Span struct {
	From, To time.Time
	Family   string
	Outdoor  bool
	Indoor   bool
}

func (sp Span) where() (string, []any) {
	cond, args := "", []any{}
	if !sp.From.IsZero() {
		cond += " AND a.start_time >= ?"
		args = append(args, sp.From.Unix())
	}
	if !sp.To.IsZero() {
		cond += " AND a.start_time < ?"
		args = append(args, sp.To.Unix())
	}
	if c := familyCond(sp.Family); c != "" {
		cond += " AND a." + c
	}
	if sp.Outdoor {
		cond += " AND a.trainer = 0 AND a.sport NOT LIKE 'Virtual%'"
	}
	if sp.Indoor {
		cond += " AND (a.trainer = 1 OR a.sport LIKE 'Virtual%')"
	}
	return cond, args
}

// PowerRecords returns the best power for each duration within the span.
func (s *Store) PowerRecords(ctx context.Context, sp Span) (map[int]Record, error) {
	cond, args := sp.where()
	// SQLite: with MAX(), the other columns come from the row holding the maximum.
	return s.records(ctx, `SELECT b.secs, MAX(b.watts), a.id, a.name, a.start_time, a.utc_offset
		FROM power_bests b JOIN activities a ON a.id = b.activity_id WHERE 1=1`+cond+` GROUP BY b.secs`, args)
}

// DistanceRecords returns the best time for each distance within the span.
func (s *Store) DistanceRecords(ctx context.Context, sp Span) (map[int]Record, error) {
	cond, args := sp.where()
	return s.records(ctx, `SELECT b.meters, MIN(b.secs), a.id, a.name, a.start_time, a.utc_offset
		FROM distance_bests b JOIN activities a ON a.id = b.activity_id WHERE 1=1`+cond+` GROUP BY b.meters`, args)
}

func (s *Store) records(ctx context.Context, q string, args []any) (map[int]Record, error) {
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int]Record{}
	for rows.Next() {
		var r Record
		var start int64
		if err := rows.Scan(&r.Key, &r.Value, &r.ActivityID, &r.Name, &start, &r.UTCOffset); err != nil {
			return nil, err
		}
		r.Start = time.Unix(start, 0).UTC()
		out[r.Key] = r
	}
	return out, rows.Err()
}

// PowerRecordsByYear returns the power curve of each year (local time) for the
// activities of the span (its time bounds included).
func (s *Store) PowerRecordsByYear(ctx context.Context, sp Span) (map[int]map[int]Record, error) {
	cond, args := sp.where()
	rows, err := s.DB.QueryContext(ctx, `SELECT DISTINCT CAST(strftime('%Y', a.start_time + a.utc_offset, 'unixepoch') AS INTEGER)
		FROM power_bests b JOIN activities a ON a.id = b.activity_id WHERE 1=1`+cond, args...)
	if err != nil {
		return nil, err
	}
	var years []int
	for rows.Next() {
		var y int
		if err := rows.Scan(&y); err != nil {
			rows.Close()
			return nil, err
		}
		years = append(years, y)
	}
	rows.Close()
	out := map[int]map[int]Record{}
	for _, y := range years {
		// local years: the offset differs per activity, so compare on local time
		recs, err := s.records(ctx, `SELECT b.secs, MAX(b.watts), a.id, a.name, a.start_time, a.utc_offset
			FROM power_bests b JOIN activities a ON a.id = b.activity_id
			WHERE CAST(strftime('%Y', a.start_time + a.utc_offset, 'unixepoch') AS INTEGER) = ?`+cond+` GROUP BY b.secs`, append([]any{y}, args...))
		if err != nil {
			return nil, err
		}
		out[y] = recs
	}
	return out, nil
}

// PowerRank is the place of watts for a duration among the activities of the
// span: 1 + the number of activities with more.
func (s *Store) PowerRank(ctx context.Context, secs int, watts float64, sp Span) (int, error) {
	cond, args := sp.where()
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM power_bests b JOIN activities a ON a.id = b.activity_id
		WHERE b.secs = ? AND b.watts > ?`+cond, append([]any{secs, watts}, args...)...).Scan(&n)
	return n + 1, err
}

// DistanceRank is the place of a time over a distance within the span.
func (s *Store) DistanceRank(ctx context.Context, meters int, secs float64, sp Span) (int, error) {
	cond, args := sp.where()
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM distance_bests b JOIN activities a ON a.id = b.activity_id
		WHERE b.meters = ? AND b.secs < ?`+cond, append([]any{meters, secs}, args...)...).Scan(&n)
	return n + 1, err
}

// Rank is the place of an activity's value of a column (distance, ascent,
// moving_time) among the activities of the span, larger is better.
func (s *Store) Rank(ctx context.Context, column string, value float64, sp Span) (int, error) {
	switch column {
	case "distance", "ascent", "moving_time":
	default:
		return 0, errors.New("rank: unknown column " + column)
	}
	cond, args := sp.where()
	var n int
	err := s.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM activities a WHERE a."+column+" > ?"+cond,
		append([]any{value}, args...)...).Scan(&n)
	return n + 1, err
}

// EstimatedMaxHR is the median of the five highest activity maxima since
// from – robust against single glitches of a chest strap. 0 without data.
func (s *Store) EstimatedMaxHR(ctx context.Context, from time.Time) (float64, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT max_hr FROM activities WHERE max_hr IS NOT NULL AND start_time >= ? ORDER BY max_hr DESC LIMIT 5", from.Unix())
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var v []float64
	for rows.Next() {
		var x float64
		if err := rows.Scan(&x); err != nil {
			return 0, err
		}
		v = append(v, x)
	}
	if len(v) == 0 {
		return 0, rows.Err()
	}
	sort.Float64s(v)
	return v[len(v)/2], rows.Err()
}

// Summary is what the volume charts need of an activity.
type Summary struct {
	Start                        time.Time // local time of the activity
	Sport                        string
	Distance, MovingTime, Ascent float64
}

// Summaries lists the activities of the span, oldest first.
func (s *Store) Summaries(ctx context.Context, sp Span) ([]Summary, error) {
	cond, args := sp.where()
	rows, err := s.DB.QueryContext(ctx, `SELECT a.start_time, a.utc_offset, a.sport, COALESCE(a.distance,0),
		COALESCE(a.moving_time, a.elapsed_time, 0), COALESCE(a.ascent,0) FROM activities a WHERE 1=1`+cond+` ORDER BY a.start_time`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Summary
	for rows.Next() {
		var x Summary
		var start int64
		var off int
		if err := rows.Scan(&start, &off, &x.Sport, &x.Distance, &x.MovingTime, &x.Ascent); err != nil {
			return nil, err
		}
		x.Start = time.Unix(start, 0).In(time.FixedZone("", off))
		out = append(out, x)
	}
	return out, rows.Err()
}
