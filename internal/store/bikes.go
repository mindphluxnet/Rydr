package store

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"time"
)

// Bike is a bike with what was ridden on it.
type Bike struct {
	ID            int64
	Name          string
	StartDistance float64 // metres ridden before Rydr knew the bike
	Retired       bool
	Default       bool

	Count      int     // activities on the bike
	Ridden     float64 // metres in those activities
	MovingTime float64
	LastUsed   time.Time // zero: never
}

// Distance is the bike's total: what was ridden before plus the activities.
func (b *Bike) Distance() float64 { return b.StartDistance + b.Ridden }

const defaultBikeKey = "default_bike"

func bikeID(id int64) any {
	if id == 0 {
		return nil
	}
	return id
}

// Bikes returns all bikes with their totals: in use first, then by name.
func (s *Store) Bikes(ctx context.Context) ([]*Bike, error) {
	def := s.DefaultBike(ctx)
	rows, err := s.DB.QueryContext(ctx, `SELECT b.id, b.name, b.start_distance, b.retired,
			COUNT(a.id), COALESCE(SUM(a.distance), 0), COALESCE(SUM(a.moving_time), 0), COALESCE(MAX(a.start_time), 0)
		FROM bikes b LEFT JOIN activities a ON a.bike_id = b.id
		GROUP BY b.id ORDER BY b.retired, b.name COLLATE NOCASE, b.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Bike
	for rows.Next() {
		b := &Bike{}
		var last int64
		if err := rows.Scan(&b.ID, &b.Name, &b.StartDistance, &b.Retired, &b.Count, &b.Ridden, &b.MovingTime, &last); err != nil {
			return nil, err
		}
		if last != 0 {
			b.LastUsed = time.Unix(last, 0).UTC()
		}
		b.Default = b.ID == def
		out = append(out, b)
	}
	return out, rows.Err()
}

// Bike returns one bike, without totals.
func (s *Store) Bike(ctx context.Context, id int64) (*Bike, error) {
	b := &Bike{ID: id}
	err := s.DB.QueryRowContext(ctx, "SELECT name, start_distance, retired FROM bikes WHERE id = ?", id).
		Scan(&b.Name, &b.StartDistance, &b.Retired)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	b.Default = b.ID == s.DefaultBike(ctx)
	return b, nil
}

// CreateBike adds a bike.
func (s *Store) CreateBike(ctx context.Context, b *Bike) (int64, error) {
	res, err := s.DB.ExecContext(ctx, "INSERT INTO bikes (name, start_distance, retired, created_at) VALUES (?, ?, ?, ?)",
		b.Name, b.StartDistance, b.Retired, time.Now().Unix())
	if err != nil {
		return 0, err
	}
	b.ID, err = res.LastInsertId()
	return b.ID, err
}

// UpdateBike changes name, earlier distance and whether the bike is retired.
// A retired bike stops being the default.
func (s *Store) UpdateBike(ctx context.Context, b *Bike) error {
	res, err := s.DB.ExecContext(ctx, "UPDATE bikes SET name = ?, start_distance = ?, retired = ? WHERE id = ?",
		b.Name, b.StartDistance, b.Retired, b.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if b.Retired && s.DefaultBike(ctx) == b.ID {
		return s.SetDefaultBike(ctx, 0)
	}
	return nil
}

// DeleteBike removes a bike; its activities keep no bike.
func (s *Store) DeleteBike(ctx context.Context, id int64) error {
	res, err := s.DB.ExecContext(ctx, "DELETE FROM bikes WHERE id = ?", id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if s.DefaultBike(ctx) == id {
		return s.SetDefaultBike(ctx, 0)
	}
	return nil
}

// DefaultBike returns the bike new rides get, 0 for none.
func (s *Store) DefaultBike(ctx context.Context) int64 {
	id, _ := strconv.ParseInt(s.Setting(ctx, defaultBikeKey, ""), 10, 64)
	return id
}

// SetDefaultBike sets the bike new rides get (0: none).
func (s *Store) SetDefaultBike(ctx context.Context, id int64) error {
	v := ""
	if id != 0 {
		v = strconv.FormatInt(id, 10)
	}
	return s.SetSetting(ctx, defaultBikeKey, v)
}

// SetActivityBike sets the bike of an activity (0: none).
func (s *Store) SetActivityBike(ctx context.Context, activityID, bike int64) error {
	_, err := s.DB.ExecContext(ctx, "UPDATE activities SET bike_id = ? WHERE id = ?", bikeID(bike), activityID)
	return err
}

// AssignBikeToRides gives the bike to every ride that has none and returns how
// many there were.
func (s *Store) AssignBikeToRides(ctx context.Context, bike int64) (int, error) {
	res, err := s.DB.ExecContext(ctx, "UPDATE activities SET bike_id = ? WHERE bike_id IS NULL AND "+familyCond("ride"), bike)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}
