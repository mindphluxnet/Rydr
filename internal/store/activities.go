package store

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"strings"
	"time"

	"rydr/internal/track"
)

// Activity is a stored activity without its streams.
type Activity struct {
	ID          int64
	Start       time.Time
	UTCOffset   int // seconds east of UTC at the start
	Sport       string
	Trainer     bool
	Name        string
	Description string
	Source      string
	ExternalID  string
	Device      string
	track.Summary
	Polyline                       string
	MinLat, MinLon, MaxLat, MaxLon float64
	FilePath                       string
	FileFormat                     string
	FileHash                       string
	StravaID                       int64 // 0: not from Strava
	Edited                         bool  // the user changed name, description or sport
	FTPTest                        int   // FTPRamp or FTP20, 0 for none
	RouteID                        int64 // 0: on no known route
	BikeID                         int64 // 0: no bike
	CreatedAt, UpdatedAt           time.Time
}

// Local returns the start time in the activity's own time zone.
func (a *Activity) Local() time.Time { return a.Start.In(time.FixedZone("", a.UTCOffset)) }

// HasMap reports whether the activity has a route to draw.
func (a *Activity) HasMap() bool { return a.Polyline != "" }

// nan scans a nullable REAL into a float64, NULL becoming NaN.
type nan struct{ p *float64 }

func (n nan) Scan(v any) error {
	switch x := v.(type) {
	case nil:
		*n.p = math.NaN()
	case float64:
		*n.p = x
	case int64:
		*n.p = float64(x)
	default:
		return errors.New("store: unexpected type for REAL column")
	}
	return nil
}

// null turns NaN into SQL NULL.
func null(f float64) any {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return nil
	}
	return f
}

const activityCols = `id, start_time, utc_offset, sport, trainer, name, description, source, COALESCE(external_id, ''), device,
	distance, moving_time, elapsed_time, ascent, descent, avg_speed, max_speed, avg_hr, max_hr, avg_cadence,
	avg_power, max_power, np, work_kj, calories, avg_temp, polyline, min_lat, min_lon, max_lat, max_lon,
	file_path, file_format, file_hash, COALESCE(strava_id, 0), edited, created_at, updated_at, ftp_test, COALESCE(route_id, 0), COALESCE(bike_id, 0)`

type scanner interface{ Scan(...any) error }

func scanActivity(r scanner) (*Activity, error) {
	a := &Activity{}
	var start, created, updated int64
	var trainer int
	s := &a.Summary
	err := r.Scan(&a.ID, &start, &a.UTCOffset, &a.Sport, &trainer, &a.Name, &a.Description, &a.Source, &a.ExternalID, &a.Device,
		nan{&s.Distance}, nan{&s.MovingTime}, nan{&s.ElapsedTime}, nan{&s.Ascent}, nan{&s.Descent}, nan{&s.AvgSpeed}, nan{&s.MaxSpeed},
		nan{&s.AvgHR}, nan{&s.MaxHR}, nan{&s.AvgCadence}, nan{&s.AvgPower}, nan{&s.MaxPower}, nan{&s.NP}, nan{&s.WorkKJ},
		nan{&s.Calories}, nan{&s.AvgTemp}, &a.Polyline, nan{&a.MinLat}, nan{&a.MinLon}, nan{&a.MaxLat}, nan{&a.MaxLon},
		&a.FilePath, &a.FileFormat, &a.FileHash, &a.StravaID, &a.Edited, &created, &updated, &a.FTPTest, &a.RouteID, &a.BikeID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	a.Start, a.CreatedAt, a.UpdatedAt = time.Unix(start, 0).UTC(), time.Unix(created, 0).UTC(), time.Unix(updated, 0).UTC()
	a.Trainer = trainer != 0
	return a, nil
}

// InsertActivity stores an activity with its samples and laps.
func (s *Store) InsertActivity(ctx context.Context, a *Activity, samples []track.Sample, laps []track.Lap) (int64, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	now := time.Now().Unix()
	var ext any
	if a.ExternalID != "" {
		ext = a.ExternalID
	}
	m := &a.Summary
	res, err := tx.ExecContext(ctx, `INSERT INTO activities (start_time, utc_offset, sport, trainer, name, description, source, external_id, device,
		distance, moving_time, elapsed_time, ascent, descent, avg_speed, max_speed, avg_hr, max_hr, avg_cadence,
		avg_power, max_power, np, work_kj, calories, avg_temp, polyline, min_lat, min_lon, max_lat, max_lon,
		file_path, file_format, file_hash, strava_id, bike_id, created_at, updated_at)
		VALUES (?,?,?,?,?,?,?,?,?, ?,?,?,?,?,?,?,?,?,?, ?,?,?,?,?,?,?,?,?,?,?, ?,?,?,?,?,?,?)`,
		a.Start.Unix(), a.UTCOffset, a.Sport, a.Trainer, a.Name, a.Description, a.Source, ext, a.Device,
		null(m.Distance), null(m.MovingTime), null(m.ElapsedTime), null(m.Ascent), null(m.Descent), null(m.AvgSpeed), null(m.MaxSpeed),
		null(m.AvgHR), null(m.MaxHR), null(m.AvgCadence), null(m.AvgPower), null(m.MaxPower), null(m.NP), null(m.WorkKJ),
		null(m.Calories), null(m.AvgTemp), a.Polyline, null(a.MinLat), null(a.MinLon), null(a.MaxLat), null(a.MaxLon),
		a.FilePath, a.FileFormat, a.FileHash, stravaID(a.StravaID), bikeID(a.BikeID), now, now)
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	if err := writeDetails(ctx, tx, id, a.Start, samples, laps); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	a.ID = id
	return id, nil
}

func writeDetails(ctx context.Context, tx *sql.Tx, id int64, start time.Time, samples []track.Sample, laps []track.Lap) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM streams WHERE activity_id = ?", id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM laps WHERE activity_id = ?", id); err != nil {
		return err
	}
	if len(samples) > 0 {
		blob, err := EncodeStreams(start, samples)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO streams(activity_id, data) VALUES(?, ?)", id, blob); err != nil {
			return err
		}
	}
	for i, l := range laps {
		off := 0.0
		if !l.Start.IsZero() {
			off = l.Start.Sub(start).Seconds()
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO laps(activity_id, idx, start_offset, elapsed, timer, distance) VALUES(?,?,?,?,?,?)",
			id, i, off, null(l.Elapsed), null(l.Timer), null(l.Distance)); err != nil {
			return err
		}
	}
	return nil
}

// ReplaceComputed overwrites everything derived from the file (used by reprocessing),
// keeping name, description, sport and other user edits.
func (s *Store) ReplaceComputed(ctx context.Context, a *Activity, samples []track.Sample, laps []track.Lap) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := replaceComputed(ctx, tx, a, samples, laps); err != nil {
		return err
	}
	return tx.Commit()
}

func replaceComputed(ctx context.Context, tx *sql.Tx, a *Activity, samples []track.Sample, laps []track.Lap) error {
	m := &a.Summary
	_, err := tx.ExecContext(ctx, `UPDATE activities SET start_time=?, utc_offset=?, device=?,
		distance=?, moving_time=?, elapsed_time=?, ascent=?, descent=?, avg_speed=?, max_speed=?, avg_hr=?, max_hr=?, avg_cadence=?,
		avg_power=?, max_power=?, np=?, work_kj=?, calories=?, avg_temp=?, polyline=?, min_lat=?, min_lon=?, max_lat=?, max_lon=?,
		file_hash=?, updated_at=? WHERE id=?`,
		a.Start.Unix(), a.UTCOffset, a.Device,
		null(m.Distance), null(m.MovingTime), null(m.ElapsedTime), null(m.Ascent), null(m.Descent), null(m.AvgSpeed), null(m.MaxSpeed),
		null(m.AvgHR), null(m.MaxHR), null(m.AvgCadence), null(m.AvgPower), null(m.MaxPower), null(m.NP), null(m.WorkKJ),
		null(m.Calories), null(m.AvgTemp), a.Polyline, null(a.MinLat), null(a.MinLon), null(a.MaxLat), null(a.MaxLon),
		a.FileHash, time.Now().Unix(), a.ID)
	if err != nil {
		return err
	}
	return writeDetails(ctx, tx, a.ID, a.Start, samples, laps)
}

// Activity returns one activity.
func (s *Store) Activity(ctx context.Context, id int64) (*Activity, error) {
	return scanActivity(s.DB.QueryRowContext(ctx, "SELECT "+activityCols+" FROM activities WHERE id = ?", id))
}

// Filter selects activities for listing.
type Filter struct {
	Family        string    // "ride", "run", "walk" or "" for all
	Query         string    // substring of name or description
	Before, After time.Time // start time bounds, exclusive; zero: none
	BikeID        int64     // only activities on this bike; 0: any
	Ascending     bool      // oldest first
	Offset        int
	Limit         int
}

func (f Filter) where() (string, []any) {
	var conds []string
	var args []any
	if c := familyCond(f.Family); c != "" {
		conds = append(conds, c)
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		conds = append(conds, "(name LIKE ? ESCAPE '\\' OR description LIKE ? ESCAPE '\\')")
		like := "%" + strings.NewReplacer("\\", "\\\\", "%", "\\%", "_", "\\_").Replace(q) + "%"
		args = append(args, like, like)
	}
	if f.BikeID != 0 {
		conds = append(conds, "bike_id = ?")
		args = append(args, f.BikeID)
	}
	if !f.Before.IsZero() {
		conds = append(conds, "start_time < ?")
		args = append(args, f.Before.Unix())
	}
	if !f.After.IsZero() {
		conds = append(conds, "start_time > ?")
		args = append(args, f.After.Unix())
	}
	if len(conds) == 0 {
		return "", nil
	}
	return " WHERE " + strings.Join(conds, " AND "), args
}

// Activities lists activities, newest first, and the total count for the filter.
func (s *Store) Activities(ctx context.Context, f Filter) ([]*Activity, int, error) {
	where, args := f.where()
	var total int
	if err := s.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM activities"+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if f.Limit <= 0 {
		f.Limit = 30
	}
	order := " ORDER BY start_time DESC"
	if f.Ascending {
		order = " ORDER BY start_time"
	}
	rows, err := s.DB.QueryContext(ctx, "SELECT "+activityCols+" FROM activities"+where+order+" LIMIT ? OFFSET ?",
		append(args, f.Limit, f.Offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []*Activity
	for rows.Next() {
		a, err := scanActivity(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, a)
	}
	return out, total, rows.Err()
}

// FindDuplicate returns the id of an activity that is the same recording:
// the same file, or the same kind of sport starting within a minute.
func (s *Store) FindDuplicate(ctx context.Context, hash string, start time.Time, sport string) (int64, bool, error) {
	var id int64
	err := s.DB.QueryRowContext(ctx, `SELECT id FROM activities WHERE file_hash = ? AND file_hash != ''
		UNION ALL SELECT activity_id FROM activity_parts WHERE file_hash = ? AND file_hash != '' LIMIT 1`, hash, hash).Scan(&id)
	if err == nil {
		return id, true, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, false, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT id, sport FROM activities WHERE start_time BETWEEN ?1 AND ?2
		UNION ALL SELECT activity_id, sport FROM activity_parts WHERE start_time BETWEEN ?1 AND ?2`, start.Unix()-60, start.Unix()+60)
	if err != nil {
		return 0, false, err
	}
	defer rows.Close()
	for rows.Next() {
		var other string
		if err := rows.Scan(&id, &other); err != nil {
			return 0, false, err
		}
		if track.Family(other) == track.Family(sport) {
			return id, true, nil
		}
	}
	return 0, false, rows.Err()
}

// ActivityEdit holds the fields a user can change.
type ActivityEdit struct {
	Name, Description, Sport string
	Trainer                  bool
}

// UpdateActivity changes the editable fields and marks the activity as edited
// by the user, so a later Strava import keeps the changes.
func (s *Store) UpdateActivity(ctx context.Context, id int64, e ActivityEdit) error {
	return s.updateActivity(ctx, id, e, true)
}

// UpdateActivityByApp changes the editable fields for an app (API). An app
// repeats what it also sends to Strava, so this is not a user edit.
func (s *Store) UpdateActivityByApp(ctx context.Context, id int64, e ActivityEdit) error {
	return s.updateActivity(ctx, id, e, false)
}

func (s *Store) updateActivity(ctx context.Context, id int64, e ActivityEdit, edited bool) error {
	res, err := s.DB.ExecContext(ctx, "UPDATE activities SET name=?, description=?, sport=?, trainer=?, edited=MAX(edited, ?), updated_at=? WHERE id=?",
		e.Name, e.Description, e.Sport, e.Trainer, edited, time.Now().Unix(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteActivity removes an activity; the caller removes its files.
func (s *Store) DeleteActivity(ctx context.Context, id int64) error {
	res, err := s.DB.ExecContext(ctx, "DELETE FROM activities WHERE id = ?", id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Lap is a stored lap.
type Lap struct {
	Index                             int
	StartOffset, Elapsed, Timer, Dist float64
}

// Laps returns the laps of an activity.
func (s *Store) Laps(ctx context.Context, id int64) ([]Lap, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT idx, start_offset, elapsed, timer, distance FROM laps WHERE activity_id = ? ORDER BY idx", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Lap
	for rows.Next() {
		var l Lap
		if err := rows.Scan(&l.Index, &l.StartOffset, nan{&l.Elapsed}, nan{&l.Timer}, nan{&l.Dist}); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// Totals sums activities in [from, to).
type Totals struct {
	Count                                int
	Distance, MovingTime, Ascent, WorkKJ float64
}

// TotalsBetween sums activities that start in [from, to).
func (s *Store) TotalsBetween(ctx context.Context, from, to time.Time) (Totals, error) {
	var t Totals
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(distance),0), COALESCE(SUM(moving_time),0),
		COALESCE(SUM(ascent),0), COALESCE(SUM(work_kj),0) FROM activities WHERE start_time >= ? AND start_time < ?`,
		from.Unix(), to.Unix()).Scan(&t.Count, &t.Distance, &t.MovingTime, &t.Ascent, &t.WorkKJ)
	return t, err
}

// StartTimes returns the local start dates (YYYY-MM-DD) of all activities since from, for streaks.
func (s *Store) StartDays(ctx context.Context, from time.Time) ([]string, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT DISTINCT date(start_time + utc_offset, 'unixepoch') FROM activities
		WHERE start_time >= ? ORDER BY 1`, from.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var d string
		if err := rows.Scan(&d); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func stravaID(id int64) any {
	if id == 0 {
		return nil
	}
	return id
}

// ActivityByStravaID finds the activity imported from (or linked to) a Strava
// activity, also when that is now part of a joined activity.
func (s *Store) ActivityByStravaID(ctx context.Context, stravaID int64) (*Activity, error) {
	return scanActivity(s.DB.QueryRowContext(ctx, "SELECT "+activityCols+` FROM activities WHERE strava_id = ?1
		OR id = (SELECT activity_id FROM activity_parts WHERE strava_id = ?1)`, stravaID))
}

// LinkStrava connects an existing activity with its Strava counterpart. Unless
// the user edited the activity, Strava's name, description and sport win.
func (s *Store) LinkStrava(ctx context.Context, id, stravaID int64, e ActivityEdit) error {
	a, err := s.Activity(ctx, id)
	if err != nil {
		return err
	}
	if a.Edited {
		_, err = s.DB.ExecContext(ctx, "UPDATE activities SET strava_id=? WHERE id=?", stravaID, id)
	} else {
		_, err = s.DB.ExecContext(ctx, "UPDATE activities SET strava_id=?, name=?, description=?, sport=?, trainer=?, updated_at=? WHERE id=?",
			stravaID, e.Name, e.Description, e.Sport, e.Trainer, time.Now().Unix(), id)
	}
	return err
}

// familyCond is the SQL condition for a family of sports ("" for none).
func familyCond(family string) string {
	switch family {
	case "ride":
		return "sport IN ('Ride','VirtualRide','MountainBikeRide','GravelRide','EBikeRide','EMountainBikeRide','Velomobile','Handcycle')"
	case "run":
		return "sport IN ('Run','VirtualRun','TrailRun')"
	case "walk":
		return "sport IN ('Walk','Hike')"
	}
	return ""
}
