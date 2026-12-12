// Package store keeps Rydr's data: an SQLite database plus original files and
// photos in the data directory.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

// Store is the data directory with its database.
type Store struct {
	DB  *sql.DB
	Dir string
}

// ErrNotFound is returned when a row does not exist.
var ErrNotFound = errors.New("not found")

// Open opens (and creates or migrates) the database in dir.
func Open(dir string) (*Store, error) {
	for _, sub := range []string{"", "originals", "photos", "import"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o750); err != nil {
			return nil, err
		}
	}
	dsn := "file:" + filepath.Join(dir, "rydr.db") +
		"?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(10000)&_pragma=synchronous(NORMAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	s := &Store{DB: db, Dir: dir}
	if err := s.migrate(context.Background()); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return s, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.DB.Close() }

// Path returns an absolute path for a path relative to the data directory.
func (s *Store) Path(rel string) string { return filepath.Join(s.Dir, filepath.FromSlash(rel)) }

// migrations are applied in order; PRAGMA user_version counts how many ran.
// Never edit a released migration, append a new one.
var migrations = []string{
	`CREATE TABLE users (
		id INTEGER PRIMARY KEY,
		username TEXT NOT NULL UNIQUE,
		password_hash TEXT NOT NULL,
		created_at INTEGER NOT NULL
	);
	CREATE TABLE sessions (
		token_hash BLOB PRIMARY KEY,
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		created_at INTEGER NOT NULL,
		expires_at INTEGER NOT NULL,
		user_agent TEXT NOT NULL DEFAULT ''
	);
	CREATE TABLE settings (
		key TEXT PRIMARY KEY,
		value TEXT NOT NULL
	);
	CREATE TABLE activities (
		id INTEGER PRIMARY KEY,
		start_time INTEGER NOT NULL,
		utc_offset INTEGER NOT NULL DEFAULT 0,
		sport TEXT NOT NULL,
		trainer INTEGER NOT NULL DEFAULT 0,
		name TEXT NOT NULL,
		description TEXT NOT NULL DEFAULT '',
		source TEXT NOT NULL,
		external_id TEXT,
		device TEXT NOT NULL DEFAULT '',
		distance REAL, moving_time REAL, elapsed_time REAL,
		ascent REAL, descent REAL,
		avg_speed REAL, max_speed REAL,
		avg_hr REAL, max_hr REAL,
		avg_cadence REAL,
		avg_power REAL, max_power REAL, np REAL, work_kj REAL,
		calories REAL, avg_temp REAL,
		polyline TEXT NOT NULL DEFAULT '',
		min_lat REAL, min_lon REAL, max_lat REAL, max_lon REAL,
		file_path TEXT NOT NULL DEFAULT '',
		file_format TEXT NOT NULL DEFAULT '',
		file_hash TEXT NOT NULL DEFAULT '',
		created_at INTEGER NOT NULL,
		updated_at INTEGER NOT NULL
	);
	CREATE INDEX activities_start ON activities(start_time);
	CREATE INDEX activities_hash ON activities(file_hash);
	CREATE INDEX activities_external ON activities(source, external_id);
	CREATE TABLE streams (
		activity_id INTEGER PRIMARY KEY REFERENCES activities(id) ON DELETE CASCADE,
		data BLOB NOT NULL
	);
	CREATE TABLE laps (
		activity_id INTEGER NOT NULL REFERENCES activities(id) ON DELETE CASCADE,
		idx INTEGER NOT NULL,
		start_offset REAL NOT NULL,
		elapsed REAL, timer REAL, distance REAL,
		PRIMARY KEY (activity_id, idx)
	);`,
	// 2: photos, the link to the Strava activity, and whether the user edited an activity.
	`ALTER TABLE activities ADD COLUMN strava_id INTEGER;
	ALTER TABLE activities ADD COLUMN edited INTEGER NOT NULL DEFAULT 0;
	CREATE UNIQUE INDEX activities_strava ON activities(strava_id) WHERE strava_id IS NOT NULL;
	CREATE TABLE photos (
		id INTEGER PRIMARY KEY,
		activity_id INTEGER NOT NULL REFERENCES activities(id) ON DELETE CASCADE,
		hash TEXT NOT NULL,
		file_path TEXT NOT NULL,
		width INTEGER NOT NULL,
		height INTEGER NOT NULL,
		taken_at INTEGER,
		lat REAL, lon REAL,
		caption TEXT NOT NULL DEFAULT '',
		position INTEGER NOT NULL DEFAULT 0,
		created_at INTEGER NOT NULL
	);
	CREATE UNIQUE INDEX photos_hash ON photos(activity_id, hash);
	CREATE INDEX photos_activity ON photos(activity_id, position);`,
	// 3: apps using the Strava-compatible API (OAuth clients, codes, tokens) and their uploads.
	`CREATE TABLE apps (
		id INTEGER PRIMARY KEY,
		client_id TEXT NOT NULL UNIQUE,
		secret_hash BLOB NOT NULL,
		name TEXT NOT NULL,
		callback_domain TEXT NOT NULL,
		created_at INTEGER NOT NULL,
		used_at INTEGER
	);
	CREATE TABLE oauth_codes (
		hash BLOB PRIMARY KEY,
		app_id INTEGER NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		scope TEXT NOT NULL,
		expires_at INTEGER NOT NULL
	);
	CREATE TABLE tokens (
		id INTEGER PRIMARY KEY,
		app_id INTEGER NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		access_hash BLOB NOT NULL UNIQUE,
		refresh_hash BLOB NOT NULL UNIQUE,
		scope TEXT NOT NULL,
		expires_at INTEGER NOT NULL,
		created_at INTEGER NOT NULL
	);
	CREATE TABLE uploads (
		id INTEGER PRIMARY KEY,
		app_id INTEGER REFERENCES apps(id) ON DELETE SET NULL,
		external_id TEXT NOT NULL DEFAULT '',
		activity_id INTEGER REFERENCES activities(id) ON DELETE SET NULL,
		error TEXT NOT NULL DEFAULT '',
		created_at INTEGER NOT NULL
	);`,
	// 4: best efforts per activity (power curve, best times over distances) and
	// the version of the analysis that computed them.
	`CREATE TABLE power_bests (
		activity_id INTEGER NOT NULL REFERENCES activities(id) ON DELETE CASCADE,
		secs INTEGER NOT NULL,
		watts REAL NOT NULL,
		start_offset REAL NOT NULL,
		PRIMARY KEY (activity_id, secs)
	);
	CREATE INDEX power_bests_secs ON power_bests(secs, watts);
	CREATE TABLE distance_bests (
		activity_id INTEGER NOT NULL REFERENCES activities(id) ON DELETE CASCADE,
		meters INTEGER NOT NULL,
		secs REAL NOT NULL,
		start_offset REAL NOT NULL,
		PRIMARY KEY (activity_id, meters)
	);
	CREATE INDEX distance_bests_meters ON distance_bests(meters, secs);
	ALTER TABLE activities ADD COLUMN analyzed INTEGER NOT NULL DEFAULT 0;`,

	// 5: profile values with the date they apply from, FTP tests, heart rate sums
	// for the training load, repeated routes and segments.
	`CREATE TABLE profile_history (
		key TEXT NOT NULL,     -- ftp, weight, max_hr
		at INTEGER NOT NULL,   -- unix time from which the value applies
		value REAL,            -- NULL: from here on estimated again
		PRIMARY KEY (key, at)
	);
	INSERT INTO profile_history (key, at, value)
		SELECT key, 0, CAST(value AS REAL) FROM settings WHERE key IN ('ftp', 'weight', 'max_hr') AND value <> '';
	ALTER TABLE activities ADD COLUMN ftp_test INTEGER NOT NULL DEFAULT 0; -- 1 ramp test, 2 20-minute test
	UPDATE activities SET ftp_test = 1 WHERE lower(name) LIKE '%ramp%test%';
	-- heart rate over moving samples: seconds, sum of HR·s and of HR²·s
	ALTER TABLE activities ADD COLUMN hr_secs REAL;
	ALTER TABLE activities ADD COLUMN hr_sum REAL;
	ALTER TABLE activities ADD COLUMN hr_sq REAL;
	CREATE TABLE routes (
		id INTEGER PRIMARY KEY,
		name TEXT NOT NULL DEFAULT '',
		created_at INTEGER NOT NULL
	);
	ALTER TABLE activities ADD COLUMN route_id INTEGER REFERENCES routes(id) ON DELETE SET NULL;
	CREATE INDEX activities_route ON activities(route_id);
	CREATE TABLE segments (
		id INTEGER PRIMARY KEY,
		name TEXT NOT NULL,
		family TEXT NOT NULL,
		polyline TEXT NOT NULL,
		distance REAL NOT NULL,
		ascent REAL NOT NULL DEFAULT 0,
		outdoor INTEGER NOT NULL DEFAULT 1, -- matched only with activities outdoors (1) or indoors/virtual (0)
		min_lat REAL NOT NULL, min_lon REAL NOT NULL, max_lat REAL NOT NULL, max_lon REAL NOT NULL,
		activity_id INTEGER REFERENCES activities(id) ON DELETE SET NULL, -- where it was marked
		created_at INTEGER NOT NULL
	);
	CREATE TABLE segment_efforts (
		segment_id INTEGER NOT NULL REFERENCES segments(id) ON DELETE CASCADE,
		activity_id INTEGER NOT NULL REFERENCES activities(id) ON DELETE CASCADE,
		start_offset REAL NOT NULL, -- seconds after the activity start
		secs REAL NOT NULL,
		avg_power REAL,
		avg_hr REAL,
		PRIMARY KEY (segment_id, activity_id, start_offset)
	);
	CREATE INDEX segment_efforts_activity ON segment_efforts(activity_id);`,

	// 6: further recordings joined into an activity, such as the second half of
	// a ride recorded in two parts. The activity's own file is the first part.
	`CREATE TABLE activity_parts (
		activity_id INTEGER NOT NULL REFERENCES activities(id) ON DELETE CASCADE,
		idx INTEGER NOT NULL, -- 1, 2, … in the order of their start
		start_time INTEGER NOT NULL,
		sport TEXT NOT NULL,
		source TEXT NOT NULL DEFAULT '',
		external_id TEXT NOT NULL DEFAULT '',
		strava_id INTEGER,
		file_path TEXT NOT NULL,
		file_format TEXT NOT NULL,
		file_hash TEXT NOT NULL,
		PRIMARY KEY (activity_id, idx)
	);
	CREATE INDEX activity_parts_hash ON activity_parts(file_hash);
	CREATE INDEX activity_parts_start ON activity_parts(start_time);
	CREATE UNIQUE INDEX activity_parts_strava ON activity_parts(strava_id) WHERE strava_id IS NOT NULL;`,

	// 7: activities uploaded by an app whose file names no device carry the app's name.
	`UPDATE activities SET device = (SELECT a.name FROM uploads u JOIN apps a ON a.id = u.app_id
			WHERE u.activity_id = activities.id ORDER BY u.id LIMIT 1)
		WHERE device = '' AND EXISTS (SELECT 1 FROM uploads u JOIN apps a ON a.id = u.app_id WHERE u.activity_id = activities.id);`,

	// 8: bikes and the bike an activity was ridden on. The default bike is the
	// setting default_bike.
	`CREATE TABLE bikes (
		id INTEGER PRIMARY KEY,
		name TEXT NOT NULL,
		start_distance REAL NOT NULL DEFAULT 0, -- metres ridden before Rydr knew the bike
		retired INTEGER NOT NULL DEFAULT 0,
		created_at INTEGER NOT NULL
	);
	ALTER TABLE activities ADD COLUMN bike_id INTEGER REFERENCES bikes(id) ON DELETE SET NULL;
	CREATE INDEX activities_bike ON activities(bike_id);`,

	// 9: the kind of bike, as the sport its rides outdoors get ('' for none).
	`ALTER TABLE bikes ADD COLUMN sport TEXT NOT NULL DEFAULT '';`,
}

func (s *Store) migrate(ctx context.Context) error {
	var v int
	if err := s.DB.QueryRowContext(ctx, "PRAGMA user_version").Scan(&v); err != nil {
		return err
	}
	for i := v; i < len(migrations); i++ {
		tx, err := s.DB.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, migrations[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
		if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", i+1)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// Setting returns a stored setting or def.
func (s *Store) Setting(ctx context.Context, key, def string) string {
	var v string
	if err := s.DB.QueryRowContext(ctx, "SELECT value FROM settings WHERE key = ?", key).Scan(&v); err != nil {
		return def
	}
	return v
}

// SetSetting stores a setting.
func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	_, err := s.DB.ExecContext(ctx, "INSERT INTO settings(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value", key, value)
	return err
}

// Backup writes a consistent copy of the database to path, replacing an
// older copy only once the new one is complete.
func (s *Store) Backup(ctx context.Context, path string) error {
	tmp := path + ".tmp"
	os.Remove(tmp) // left over from an interrupted backup; VACUUM INTO refuses existing files
	if _, err := s.DB.ExecContext(ctx, "VACUUM INTO ?", tmp); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}
