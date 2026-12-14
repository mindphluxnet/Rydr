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
	Sport         string  // the sport its rides outdoors get, one of BikeKinds; "" for none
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

// BikeKind is a kind of bike and the sport its rides get.
type BikeKind struct{ Sport, Label string }

// BikeKinds are the kinds a bike can be.
var BikeKinds = []BikeKind{
	{"Ride", "Road bike / other"},
	{"GravelRide", "Gravel bike"},
	{"MountainBikeRide", "Mountain bike"},
	{"EBikeRide", "E-bike"},
	{"EMountainBikeRide", "E-mountain bike"},
}

// KindLabel names the kind of the bike ("" for none).
func (b *Bike) KindLabel() string {
	for _, k := range BikeKinds {
		if k.Sport == b.Sport {
			return k.Label
		}
	}
	return ""
}

// ValidBikeSport reports whether s is the sport of a kind of bike or "".
func ValidBikeSport(s string) bool {
	if s == "" {
		return true
	}
	for _, k := range BikeKinds {
		if k.Sport == s {
			return true
		}
	}
	return false
}

// outdoorRide is the SQL condition for rides a bike's kind applies to: not on
// a trainer, not virtual.
const outdoorRide = "trainer = 0 AND sport NOT LIKE 'Virtual%' AND "

func bikeID(id int64) any {
	if id == 0 {
		return nil
	}
	return id
}

// Bikes returns all bikes with their totals: in use first, then by name.
func (s *Store) Bikes(ctx context.Context) ([]*Bike, error) {
	def := s.DefaultBike(ctx)
	rows, err := s.DB.QueryContext(ctx, `SELECT b.id, b.name, b.sport, b.start_distance, b.retired,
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
		if err := rows.Scan(&b.ID, &b.Name, &b.Sport, &b.StartDistance, &b.Retired, &b.Count, &b.Ridden, &b.MovingTime, &last); err != nil {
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
	err := s.DB.QueryRowContext(ctx, "SELECT name, sport, start_distance, retired FROM bikes WHERE id = ?", id).
		Scan(&b.Name, &b.Sport, &b.StartDistance, &b.Retired)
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
	res, err := s.DB.ExecContext(ctx, "INSERT INTO bikes (name, sport, start_distance, retired, created_at) VALUES (?, ?, ?, ?, ?)",
		b.Name, b.Sport, b.StartDistance, b.Retired, time.Now().Unix())
	if err != nil {
		return 0, err
	}
	b.ID, err = res.LastInsertId()
	return b.ID, err
}

// UpdateBike changes name, kind, earlier distance and whether the bike is
// retired. A new kind applies to all its rides outdoors. A retired bike stops
// being the default.
func (s *Store) UpdateBike(ctx context.Context, b *Bike) error {
	old, err := s.Bike(ctx, b.ID)
	if err != nil {
		return err
	}
	if _, err := s.DB.ExecContext(ctx, "UPDATE bikes SET name = ?, sport = ?, start_distance = ?, retired = ? WHERE id = ?",
		b.Name, b.Sport, b.StartDistance, b.Retired, b.ID); err != nil {
		return err
	}
	if b.Sport != "" && b.Sport != old.Sport {
		if _, err := s.DB.ExecContext(ctx, "UPDATE activities SET sport = ? WHERE bike_id = ? AND "+outdoorRide+familyCond("ride"),
			b.Sport, b.ID); err != nil {
			return err
		}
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

// DefaultBike returns the bike new rides outdoors get, 0 for none.
func (s *Store) DefaultBike(ctx context.Context) int64 {
	id, _ := strconv.ParseInt(s.Setting(ctx, defaultBikeKey, ""), 10, 64)
	return id
}

// SetDefaultBike sets the bike new rides outdoors get (0: none).
func (s *Store) SetDefaultBike(ctx context.Context, id int64) error {
	v := ""
	if id != 0 {
		v = strconv.FormatInt(id, 10)
	}
	return s.SetSetting(ctx, defaultBikeKey, v)
}

// bikeSport sets the sport of rides outdoors to the kind of bike ?1, if it has one.
var bikeSport = `sport = CASE WHEN ` + outdoorRide + familyCond("ride") + ` AND (SELECT sport FROM bikes WHERE id = ?1) <> ''
	THEN (SELECT sport FROM bikes WHERE id = ?1) ELSE sport END`

// SetActivityBike sets the bike of an activity (0: none). With kind, a ride
// outdoors also becomes the bike's kind of ride.
func (s *Store) SetActivityBike(ctx context.Context, activityID, bike int64, kind bool) error {
	q := "UPDATE activities SET bike_id = ?1 WHERE id = ?2"
	if kind {
		q = "UPDATE activities SET bike_id = ?1, " + bikeSport + " WHERE id = ?2"
	}
	_, err := s.DB.ExecContext(ctx, q, bikeID(bike), activityID)
	return err
}

// AssignBikeToRides gives the bike to every ride outdoors that has none and
// returns how many there were. They become the bike's kind of ride.
func (s *Store) AssignBikeToRides(ctx context.Context, bike int64) (int, error) {
	res, err := s.DB.ExecContext(ctx, "UPDATE activities SET bike_id = ?1, "+bikeSport+" WHERE bike_id IS NULL AND "+outdoorRide+familyCond("ride"), bike)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}
