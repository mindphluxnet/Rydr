package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// App is a program using the Strava-compatible API, e.g. Freewheel or Hausrunde.
type App struct {
	ID             int64
	ClientID       string
	SecretHash     []byte
	Name           string
	CallbackDomain string // host the OAuth redirect must go to
	CreatedAt      time.Time
	UsedAt         time.Time // zero: never
	Tokens         int       // active connections
}

const appCols = "id, client_id, secret_hash, name, callback_domain, created_at, COALESCE(used_at,0), (SELECT COUNT(*) FROM tokens t WHERE t.app_id = apps.id)"

func scanApp(r scanner) (*App, error) {
	var a App
	var created, used int64
	if err := r.Scan(&a.ID, &a.ClientID, &a.SecretHash, &a.Name, &a.CallbackDomain, &created, &used, &a.Tokens); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	a.CreatedAt = time.Unix(created, 0).UTC()
	if used > 0 {
		a.UsedAt = time.Unix(used, 0).UTC()
	}
	return &a, nil
}

// CreateApp registers an app.
func (s *Store) CreateApp(ctx context.Context, a *App) (int64, error) {
	res, err := s.DB.ExecContext(ctx, "INSERT INTO apps(client_id, secret_hash, name, callback_domain, created_at) VALUES(?, ?, ?, ?, ?)",
		a.ClientID, a.SecretHash, a.Name, a.CallbackDomain, time.Now().Unix())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// Apps lists the registered apps, oldest first.
func (s *Store) Apps(ctx context.Context) ([]*App, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT "+appCols+" FROM apps ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*App
	for rows.Next() {
		a, err := scanApp(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// AppByClientID finds an app by its OAuth client id.
func (s *Store) AppByClientID(ctx context.Context, clientID string) (*App, error) {
	return scanApp(s.DB.QueryRowContext(ctx, "SELECT "+appCols+" FROM apps WHERE client_id = ?", clientID))
}

// AppByID finds an app by its id.
func (s *Store) AppByID(ctx context.Context, id int64) (*App, error) {
	return scanApp(s.DB.QueryRowContext(ctx, "SELECT "+appCols+" FROM apps WHERE id = ?", id))
}

// DeleteApp removes an app with all its tokens.
func (s *Store) DeleteApp(ctx context.Context, id int64) error {
	_, err := s.DB.ExecContext(ctx, "DELETE FROM apps WHERE id = ?", id)
	return err
}

// DisconnectApp ends all connections of an app; it has to be authorized again.
func (s *Store) DisconnectApp(ctx context.Context, id int64) error {
	_, err := s.DB.ExecContext(ctx, "DELETE FROM tokens WHERE app_id = ?", id)
	return err
}

// AddCode stores an authorization code (by hash) until it is exchanged.
func (s *Store) AddCode(ctx context.Context, hash []byte, appID, userID int64, scope string, expires time.Time) error {
	_, err := s.DB.ExecContext(ctx, "DELETE FROM oauth_codes WHERE expires_at < ?", time.Now().Unix())
	if err != nil {
		return err
	}
	_, err = s.DB.ExecContext(ctx, "INSERT INTO oauth_codes(hash, app_id, user_id, scope, expires_at) VALUES(?, ?, ?, ?, ?)",
		hash, appID, userID, scope, expires.Unix())
	return err
}

// TakeCode redeems an authorization code once: it returns the user and scope
// and deletes the code.
func (s *Store) TakeCode(ctx context.Context, hash []byte, appID int64) (userID int64, scope string, err error) {
	err = s.DB.QueryRowContext(ctx, "DELETE FROM oauth_codes WHERE hash = ? AND app_id = ? AND expires_at >= ? RETURNING user_id, scope",
		hash, appID, time.Now().Unix()).Scan(&userID, &scope)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return
}

// Token is an app's access to the account.
type Token struct {
	ID, AppID, UserID int64
	Scope             string
	ExpiresAt         time.Time
}

// AddToken stores a new access and refresh token pair (by hash).
func (s *Store) AddToken(ctx context.Context, appID, userID int64, access, refresh []byte, scope string, expires time.Time) error {
	_, err := s.DB.ExecContext(ctx, "INSERT INTO tokens(app_id, user_id, access_hash, refresh_hash, scope, expires_at, created_at) VALUES(?, ?, ?, ?, ?, ?, ?)",
		appID, userID, access, refresh, scope, expires.Unix(), time.Now().Unix())
	return err
}

// RefreshToken replaces the access token of the connection with the given
// refresh token. The refresh token stays valid, as with Strava.
func (s *Store) RefreshToken(ctx context.Context, appID int64, refresh, access []byte, expires time.Time) (*Token, error) {
	t := Token{AppID: appID}
	var exp int64
	err := s.DB.QueryRowContext(ctx, "UPDATE tokens SET access_hash = ?, expires_at = ? WHERE refresh_hash = ? AND app_id = ? RETURNING id, user_id, scope, expires_at",
		access, expires.Unix(), refresh, appID).Scan(&t.ID, &t.UserID, &t.Scope, &exp)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	t.ExpiresAt = time.Unix(exp, 0).UTC()
	return &t, nil
}

// TokenByAccess finds a valid access token and notes that its app was used.
func (s *Store) TokenByAccess(ctx context.Context, access []byte) (*Token, error) {
	var t Token
	var exp int64
	err := s.DB.QueryRowContext(ctx, "SELECT id, app_id, user_id, scope, expires_at FROM tokens WHERE access_hash = ? AND expires_at > ?",
		access, time.Now().Unix()).Scan(&t.ID, &t.AppID, &t.UserID, &t.Scope, &exp)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	t.ExpiresAt = time.Unix(exp, 0).UTC()
	s.DB.ExecContext(ctx, "UPDATE apps SET used_at = ? WHERE id = ? AND COALESCE(used_at,0) < ?", time.Now().Unix(), t.AppID, time.Now().Add(-time.Minute).Unix())
	return &t, nil
}

// RevokeToken ends the connection that an access token belongs to.
func (s *Store) RevokeToken(ctx context.Context, access []byte) (bool, error) {
	res, err := s.DB.ExecContext(ctx, "DELETE FROM tokens WHERE access_hash = ?", access)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// Upload is the record of a file an app sent, as Strava reports it.
type Upload struct {
	ID         int64
	AppID      int64
	ExternalID string
	ActivityID int64 // 0: none (error, or the activity was deleted)
	Error      string
}

// AddUpload records the outcome of an upload.
func (s *Store) AddUpload(ctx context.Context, u *Upload) (int64, error) {
	var act any
	if u.ActivityID > 0 {
		act = u.ActivityID
	}
	res, err := s.DB.ExecContext(ctx, "INSERT INTO uploads(app_id, external_id, activity_id, error, created_at) VALUES(?, ?, ?, ?, ?)",
		u.AppID, u.ExternalID, act, u.Error, time.Now().Unix())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// UploadByID returns an upload of the given app.
func (s *Store) UploadByID(ctx context.Context, id, appID int64) (*Upload, error) {
	u := Upload{ID: id, AppID: appID}
	err := s.DB.QueryRowContext(ctx, "SELECT external_id, COALESCE(activity_id,0), error FROM uploads WHERE id = ? AND app_id = ?", id, appID).
		Scan(&u.ExternalID, &u.ActivityID, &u.Error)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &u, err
}
