package store

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"time"
)

// Photo belongs to an activity. FilePath is the original; scaled versions sit
// next to it (see package photos).
type Photo struct {
	ID         int64
	ActivityID int64
	Hash       string
	FilePath   string
	Width      int
	Height     int
	TakenAt    time.Time // zero if unknown
	Lat, Lon   float64   // NaN if unknown
	Caption    string
	Position   int
}

// HasPos reports whether the photo has a place on the map.
func (p *Photo) HasPos() bool { return !math.IsNaN(p.Lat) && !math.IsNaN(p.Lon) }

const photoCols = "id, activity_id, hash, file_path, width, height, taken_at, lat, lon, caption, position"

func scanPhoto(r scanner) (*Photo, error) {
	p := &Photo{}
	var taken sql.NullInt64
	err := r.Scan(&p.ID, &p.ActivityID, &p.Hash, &p.FilePath, &p.Width, &p.Height, &taken, nan{&p.Lat}, nan{&p.Lon}, &p.Caption, &p.Position)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if taken.Valid {
		p.TakenAt = time.Unix(taken.Int64, 0).UTC()
	}
	return p, nil
}

// InsertPhoto adds a photo at the end of the activity's photos.
func (s *Store) InsertPhoto(ctx context.Context, p *Photo) error {
	var taken any
	if !p.TakenAt.IsZero() {
		taken = p.TakenAt.Unix()
	}
	res, err := s.DB.ExecContext(ctx, `INSERT INTO photos (activity_id, hash, file_path, width, height, taken_at, lat, lon, caption, position, created_at)
		VALUES (?,?,?,?,?,?,?,?,?, (SELECT COALESCE(MAX(position), -1) + 1 FROM photos WHERE activity_id = ?), ?)`,
		p.ActivityID, p.Hash, p.FilePath, p.Width, p.Height, taken, null(p.Lat), null(p.Lon), p.Caption, p.ActivityID, time.Now().Unix())
	if err != nil {
		return err
	}
	p.ID, err = res.LastInsertId()
	return err
}

// PhotoByHash finds a photo of an activity by the hash of its file.
func (s *Store) PhotoByHash(ctx context.Context, activityID int64, hash string) (*Photo, error) {
	return scanPhoto(s.DB.QueryRowContext(ctx, "SELECT "+photoCols+" FROM photos WHERE activity_id = ? AND hash = ?", activityID, hash))
}

// Photo returns one photo.
func (s *Store) Photo(ctx context.Context, id int64) (*Photo, error) {
	return scanPhoto(s.DB.QueryRowContext(ctx, "SELECT "+photoCols+" FROM photos WHERE id = ?", id))
}

// Photos returns the photos of an activity in order.
func (s *Store) Photos(ctx context.Context, activityID int64) ([]*Photo, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT "+photoCols+" FROM photos WHERE activity_id = ? ORDER BY position, id", activityID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Photo
	for rows.Next() {
		p, err := scanPhoto(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// PhotoFilesOf returns the file paths of all photos of an activity (to remove them with it).
func (s *Store) PhotoFilesOf(ctx context.Context, activityID int64) ([]string, error) {
	ps, err := s.Photos(ctx, activityID)
	var out []string
	for _, p := range ps {
		out = append(out, p.FilePath)
	}
	return out, err
}

// FirstPhotos returns the first photo of each given activity.
func (s *Store) FirstPhotos(ctx context.Context, ids []int64) (map[int64]*Photo, error) {
	out := map[int64]*Photo{}
	if len(ids) == 0 {
		return out, nil
	}
	args := make([]any, len(ids))
	q := ""
	for i, id := range ids {
		args[i] = id
		if i > 0 {
			q += ","
		}
		q += "?"
	}
	rows, err := s.DB.QueryContext(ctx, "SELECT "+photoCols+" FROM photos WHERE activity_id IN ("+q+") ORDER BY position DESC, id DESC", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		p, err := scanPhoto(rows)
		if err != nil {
			return nil, err
		}
		out[p.ActivityID] = p // descending order: the first photo is written last
	}
	return out, rows.Err()
}

// SetPhotoCaption changes a caption.
func (s *Store) SetPhotoCaption(ctx context.Context, id int64, caption string) error {
	_, err := s.DB.ExecContext(ctx, "UPDATE photos SET caption = ? WHERE id = ?", caption, id)
	return err
}

// DeletePhoto removes a photo row; the caller removes the files.
func (s *Store) DeletePhoto(ctx context.Context, id int64) error {
	_, err := s.DB.ExecContext(ctx, "DELETE FROM photos WHERE id = ?", id)
	return err
}
