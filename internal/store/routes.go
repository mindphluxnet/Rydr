package store

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"time"
)

// RouteCandidate is an activity that may lie on the same route as another.
type RouteCandidate struct {
	ID       int64
	Sport    string
	Trainer  bool
	Distance float64
	Polyline string
	RouteID  int64
}

// RouteCandidates returns activities other than id with a track and a
// distance between min and max metres, oldest first.
func (s *Store) RouteCandidates(ctx context.Context, id int64, min, max float64) ([]RouteCandidate, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, sport, trainer, distance, polyline, COALESCE(route_id, 0) FROM activities
		WHERE id != ? AND polyline != '' AND distance BETWEEN ? AND ? ORDER BY start_time`, id, min, max)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RouteCandidate
	for rows.Next() {
		var c RouteCandidate
		if err := rows.Scan(&c.ID, &c.Sport, &c.Trainer, &c.Distance, &c.Polyline, &c.RouteID); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// SetRoute puts activities on a route; route 0 creates one. It returns the route.
func (s *Store) SetRoute(ctx context.Context, route int64, ids ...int64) (int64, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if route == 0 {
		if err := tx.QueryRowContext(ctx, "INSERT INTO routes (created_at) VALUES (?) RETURNING id", time.Now().Unix()).Scan(&route); err != nil {
			return 0, err
		}
	}
	for _, id := range ids {
		if _, err := tx.ExecContext(ctx, "UPDATE activities SET route_id = ? WHERE id = ?", route, id); err != nil {
			return 0, err
		}
	}
	return route, tx.Commit()
}

// LeaveRoute takes an activity off its route. Unnamed routes left with fewer
// than two activities are removed.
func (s *Store) LeaveRoute(ctx context.Context, id int64) error {
	if _, err := s.DB.ExecContext(ctx, "UPDATE activities SET route_id = NULL WHERE id = ?", id); err != nil {
		return err
	}
	return s.pruneRoutes(ctx)
}

func (s *Store) pruneRoutes(ctx context.Context) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM routes WHERE name = ''
		AND (SELECT COUNT(*) FROM activities WHERE route_id = routes.id) < 2`)
	return err
}

// Route is a route ridden or run more than once.
type Route struct {
	ID       int64
	Name     string // as named by the user, or the most used activity name
	Named    bool
	Sport    string
	Trainer  bool // of the latest activity
	Count    int
	Distance float64 // of the latest activity
	Polyline string  // of the latest activity
	Best     float64 // fastest moving time
	BestID   int64
	Last     time.Time
	LastID   int64
}

const routeQuery = `SELECT r.id, r.name,
	COALESCE((SELECT name FROM activities WHERE route_id = r.id GROUP BY name ORDER BY COUNT(*) DESC, MAX(start_time) DESC LIMIT 1), ''),
	(SELECT COUNT(*) FROM activities WHERE route_id = r.id),
	l.sport, l.trainer, l.distance, l.polyline, l.start_time, l.id,
	(SELECT MIN(moving_time) FROM activities WHERE route_id = r.id),
	(SELECT id FROM activities WHERE route_id = r.id ORDER BY moving_time LIMIT 1)
	FROM routes r JOIN activities l ON l.id = (SELECT id FROM activities WHERE route_id = r.id ORDER BY start_time DESC LIMIT 1)`

func scanRoute(sc scanner) (*Route, error) {
	var r Route
	var auto string
	var last int64
	var best sql.NullFloat64
	if err := sc.Scan(&r.ID, &r.Name, &auto, &r.Count, &r.Sport, &r.Trainer, nan{&r.Distance}, &r.Polyline, &last, &r.LastID, &best, &r.BestID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	r.Named = r.Name != ""
	if !r.Named {
		r.Name = auto
	}
	r.Best = math.NaN()
	if best.Valid {
		r.Best = best.Float64
	}
	r.Last = time.Unix(last, 0).UTC()
	return &r, nil
}

// Routes returns all routes, the most recently used first.
func (s *Store) Routes(ctx context.Context) ([]*Route, error) {
	rows, err := s.DB.QueryContext(ctx, routeQuery+" ORDER BY l.start_time DESC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Route
	for rows.Next() {
		r, err := scanRoute(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Route returns one route.
func (s *Store) Route(ctx context.Context, id int64) (*Route, error) {
	return scanRoute(s.DB.QueryRowContext(ctx, routeQuery+" WHERE r.id = ?", id))
}

// RenameRoute names a route; an empty name goes back to the automatic one.
func (s *Store) RenameRoute(ctx context.Context, id int64, name string) error {
	_, err := s.DB.ExecContext(ctx, "UPDATE routes SET name = ? WHERE id = ?", name, id)
	if err == nil && name == "" {
		err = s.pruneRoutes(ctx)
	}
	return err
}

// RouteActivities returns the activities on a route, oldest first.
func (s *Store) RouteActivities(ctx context.Context, id int64) ([]*Activity, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT "+activityCols+" FROM activities WHERE route_id = ? ORDER BY start_time", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Activity
	for rows.Next() {
		a, err := scanActivity(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ---- segments ------------------------------------------------------------------

// Segment is a stretch marked by the user; every pass over it is an effort.
type Segment struct {
	ID                             int64
	Name                           string
	Family                         string
	Polyline                       string
	Distance, Ascent               float64
	Outdoor                        bool
	MinLat, MinLon, MaxLat, MaxLon float64
	ActivityID                     int64
	CreatedAt                      time.Time
	Count                          int     // efforts
	Best                           float64 // fastest, seconds
}

const segmentCols = `s.id, s.name, s.family, s.polyline, s.distance, s.ascent, s.outdoor, s.min_lat, s.min_lon, s.max_lat, s.max_lon,
	COALESCE(s.activity_id, 0), s.created_at,
	(SELECT COUNT(*) FROM segment_efforts WHERE segment_id = s.id), COALESCE((SELECT MIN(secs) FROM segment_efforts WHERE segment_id = s.id), 0)`

func scanSegment(sc scanner) (*Segment, error) {
	var g Segment
	var created int64
	err := sc.Scan(&g.ID, &g.Name, &g.Family, &g.Polyline, &g.Distance, &g.Ascent, &g.Outdoor, &g.MinLat, &g.MinLon, &g.MaxLat, &g.MaxLon,
		&g.ActivityID, &created, &g.Count, &g.Best)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	g.CreatedAt = time.Unix(created, 0).UTC()
	return &g, err
}

// AddSegment stores a new segment and returns its id.
func (s *Store) AddSegment(ctx context.Context, g *Segment) (int64, error) {
	err := s.DB.QueryRowContext(ctx, `INSERT INTO segments (name, family, polyline, distance, ascent, outdoor, min_lat, min_lon, max_lat, max_lon, activity_id, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`, g.Name, g.Family, g.Polyline, g.Distance, g.Ascent, g.Outdoor,
		g.MinLat, g.MinLon, g.MaxLat, g.MaxLon, g.ActivityID, time.Now().Unix()).Scan(&g.ID)
	return g.ID, err
}

// Segments returns all segments, by name.
func (s *Store) Segments(ctx context.Context) ([]*Segment, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT "+segmentCols+" FROM segments s ORDER BY s.name COLLATE NOCASE")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Segment
	for rows.Next() {
		g, err := scanSegment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// Segment returns one segment.
func (s *Store) Segment(ctx context.Context, id int64) (*Segment, error) {
	return scanSegment(s.DB.QueryRowContext(ctx, "SELECT "+segmentCols+" FROM segments s WHERE s.id = ?", id))
}

// RenameSegment changes the name of a segment.
func (s *Store) RenameSegment(ctx context.Context, id int64, name string) error {
	_, err := s.DB.ExecContext(ctx, "UPDATE segments SET name = ? WHERE id = ?", name, id)
	return err
}

// DeleteSegment removes a segment and its efforts.
func (s *Store) DeleteSegment(ctx context.Context, id int64) error {
	_, err := s.DB.ExecContext(ctx, "DELETE FROM segments WHERE id = ?", id)
	return err
}

// SegmentsInBox returns the segments outdoors or not lying inside a bounding box.
func (s *Store) SegmentsInBox(ctx context.Context, outdoor bool, minLat, minLon, maxLat, maxLon float64) ([]*Segment, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT "+segmentCols+` FROM segments s
		WHERE s.outdoor = ? AND s.min_lat >= ? AND s.min_lon >= ? AND s.max_lat <= ? AND s.max_lon <= ?`, outdoor, minLat, minLon, maxLat, maxLon)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Segment
	for rows.Next() {
		g, err := scanSegment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// ActivitiesAround returns the ids of activities outdoors (or indoors and
// virtual) whose bounding box contains the given one, oldest first.
func (s *Store) ActivitiesAround(ctx context.Context, outdoor bool, minLat, minLon, maxLat, maxLon float64) ([]int64, error) {
	cond := " AND trainer = 0 AND sport NOT LIKE 'Virtual%'"
	if !outdoor {
		cond = " AND (trainer = 1 OR sport LIKE 'Virtual%')"
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT id FROM activities WHERE polyline != ''
		AND min_lat <= ? AND min_lon <= ? AND max_lat >= ? AND max_lon >= ?`+cond+` ORDER BY start_time`, minLat, minLon, maxLat, maxLon)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// SegmentEffort is one pass over a segment.
type SegmentEffort struct {
	SegmentID, ActivityID int64
	Start                 float64 // seconds after the activity start
	Secs                  float64
	AvgPower, AvgHR       float64 // NaN if not recorded
	// with the activity or the segment, depending on the query
	Name      string
	When      time.Time // activity start
	UTCOffset int
	Rank      int // 1 = fastest of all efforts on the segment
	Of        int
}

// Local returns the activity start in its own time zone.
func (e *SegmentEffort) Local() time.Time { return e.When.In(time.FixedZone("", e.UTCOffset)) }

// ReplaceSegmentEfforts stores the efforts of one segment in one activity.
func (s *Store) ReplaceSegmentEfforts(ctx context.Context, segment, activity int64, efforts []SegmentEffort) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM segment_efforts WHERE segment_id = ? AND activity_id = ?", segment, activity); err != nil {
		return err
	}
	for _, e := range efforts {
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO segment_efforts (segment_id, activity_id, start_offset, secs, avg_power, avg_hr)
			VALUES (?, ?, ?, ?, ?, ?)`, segment, activity, e.Start, e.Secs, null(e.AvgPower), null(e.AvgHR)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ClearActivityEfforts removes all segment efforts of an activity.
func (s *Store) ClearActivityEfforts(ctx context.Context, activity int64) error {
	_, err := s.DB.ExecContext(ctx, "DELETE FROM segment_efforts WHERE activity_id = ?", activity)
	return err
}

const effortRank = `(SELECT COUNT(*) FROM segment_efforts o WHERE o.segment_id = e.segment_id AND o.secs < e.secs) + 1,
	(SELECT COUNT(*) FROM segment_efforts o WHERE o.segment_id = e.segment_id)`

// SegmentEfforts returns all efforts on a segment, fastest first, with the activity name.
func (s *Store) SegmentEfforts(ctx context.Context, segment int64) ([]SegmentEffort, error) {
	return s.efforts(ctx, `SELECT e.segment_id, e.activity_id, e.start_offset, e.secs, e.avg_power, e.avg_hr, a.name, a.start_time, a.utc_offset, `+effortRank+`
		FROM segment_efforts e JOIN activities a ON a.id = e.activity_id WHERE e.segment_id = ? ORDER BY e.secs`, segment)
}

// ActivityEfforts returns the efforts of an activity in the order ridden, with the segment name.
func (s *Store) ActivityEfforts(ctx context.Context, activity int64) ([]SegmentEffort, error) {
	return s.efforts(ctx, `SELECT e.segment_id, e.activity_id, e.start_offset, e.secs, e.avg_power, e.avg_hr, g.name, a.start_time, a.utc_offset, `+effortRank+`
		FROM segment_efforts e JOIN segments g ON g.id = e.segment_id JOIN activities a ON a.id = e.activity_id
		WHERE e.activity_id = ? ORDER BY e.start_offset`, activity)
}

func (s *Store) efforts(ctx context.Context, q string, arg any) ([]SegmentEffort, error) {
	rows, err := s.DB.QueryContext(ctx, q, arg)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SegmentEffort
	for rows.Next() {
		var e SegmentEffort
		var when int64
		if err := rows.Scan(&e.SegmentID, &e.ActivityID, &e.Start, &e.Secs, nan{&e.AvgPower}, nan{&e.AvgHR}, &e.Name, &when, &e.UTCOffset, &e.Rank, &e.Of); err != nil {
			return nil, err
		}
		e.When = time.Unix(when, 0).UTC()
		out = append(out, e)
	}
	return out, rows.Err()
}

// HeatTrack is the simplified track of an activity for the heatmap.
type HeatTrack struct {
	ID       int64
	Polyline string
}

// HeatTracks returns the tracks of outdoor activities, optionally of one
// family and one year (0: all), with their bounding boxes' union.
func (s *Store) HeatTracks(ctx context.Context, family string, year int) ([]HeatTrack, error) {
	where := " WHERE polyline != '' AND trainer = 0 AND sport NOT LIKE 'Virtual%'"
	var args []any
	if c := familyCond(family); c != "" {
		where += " AND " + c
	}
	if year > 0 {
		where += " AND CAST(strftime('%Y', start_time + utc_offset, 'unixepoch') AS INTEGER) = ?"
		args = append(args, year)
	}
	rows, err := s.DB.QueryContext(ctx, "SELECT id, polyline FROM activities"+where+" ORDER BY start_time", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []HeatTrack
	for rows.Next() {
		var t HeatTrack
		if err := rows.Scan(&t.ID, &t.Polyline); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// Years returns the local years that have activities, newest first.
func (s *Store) Years(ctx context.Context) ([]int, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT DISTINCT CAST(strftime('%Y', start_time + utc_offset, 'unixepoch') AS INTEGER) y
		FROM activities ORDER BY y DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int
	for rows.Next() {
		var y int
		if err := rows.Scan(&y); err != nil {
			return nil, err
		}
		out = append(out, y)
	}
	return out, rows.Err()
}
