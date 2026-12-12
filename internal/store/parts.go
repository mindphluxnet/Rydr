package store

import (
	"context"
	"strings"
	"time"

	"rydr/internal/track"
)

// Part is a recording joined into an activity besides the activity's own file.
type Part struct {
	Index      int // 1, 2, …
	Start      time.Time
	Sport      string
	Source     string
	ExternalID string
	StravaID   int64
	FilePath   string
	FileFormat string
	FileHash   string
}

// Parts returns the recordings joined into an activity after its own file.
func (s *Store) Parts(ctx context.Context, id int64) ([]Part, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT idx, start_time, sport, source, external_id, COALESCE(strava_id, 0), file_path, file_format, file_hash
		FROM activity_parts WHERE activity_id = ? ORDER BY idx`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Part
	for rows.Next() {
		var p Part
		var start int64
		if err := rows.Scan(&p.Index, &start, &p.Sport, &p.Source, &p.ExternalID, &p.StravaID, &p.FilePath, &p.FileFormat, &p.FileHash); err != nil {
			return nil, err
		}
		p.Start = time.Unix(start, 0).UTC()
		out = append(out, p)
	}
	return out, rows.Err()
}

// AsPart describes an activity's own file as a part of another activity.
func (a *Activity) AsPart() Part {
	return Part{Start: a.Start, Sport: a.Sport, Source: a.Source, ExternalID: a.ExternalID, StravaID: a.StravaID,
		FilePath: a.FilePath, FileFormat: a.FileFormat, FileHash: a.FileHash}
}

// JoinActivities makes activity `gone` a part of activity `keep`: its
// recordings become parts of keep, its photos and uploads move over and it is
// deleted. a holds keep's new computed values (as from ReplaceComputed), parts
// all of keep's parts afterwards in order. Descriptions are put together. A
// photo in both stays once; photo files are named by content, so it has one file.
func (s *Store) JoinActivities(ctx context.Context, a *Activity, gone *Activity, parts []Part, samples []track.Sample, laps []track.Lap) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	exec := func(q string, args ...any) {
		if err == nil {
			_, err = tx.ExecContext(ctx, q, args...)
		}
	}
	// gone's Strava id moves to its part: free it first for the unique index
	exec("UPDATE activities SET strava_id = NULL, route_id = NULL WHERE id = ?", gone.ID)
	exec("DELETE FROM activity_parts WHERE activity_id IN (?, ?)", a.ID, gone.ID)
	for i, p := range parts {
		exec(`INSERT INTO activity_parts (activity_id, idx, start_time, sport, source, external_id, strava_id, file_path, file_format, file_hash)
			VALUES (?,?,?,?,?,?,?,?,?,?)`, a.ID, i+1, p.Start.Unix(), p.Sport, p.Source, p.ExternalID, stravaID(p.StravaID), p.FilePath, p.FileFormat, p.FileHash)
	}
	exec(`UPDATE OR IGNORE photos SET activity_id = ?1,
		position = position + 1 + (SELECT COALESCE(MAX(position), -1) FROM photos WHERE activity_id = ?1) WHERE activity_id = ?2`, a.ID, gone.ID)
	exec("UPDATE uploads SET activity_id = ? WHERE activity_id = ?", a.ID, gone.ID)
	exec("UPDATE segments SET activity_id = ? WHERE activity_id = ?", a.ID, gone.ID)
	exec("UPDATE activities SET bike_id = COALESCE(bike_id, ?) WHERE id = ?", bikeID(gone.BikeID), a.ID)
	if d := strings.TrimSpace(gone.Description); d != "" {
		exec(`UPDATE activities SET description = CASE WHEN TRIM(description) = '' THEN ?1
			ELSE description || char(10) || char(10) || ?1 END WHERE id = ?2`, d, a.ID)
	}
	if err != nil {
		return err
	}
	if err := replaceComputed(ctx, tx, a, samples, laps); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM activities WHERE id = ?", gone.ID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return s.pruneRoutes(ctx)
}
