package web

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"rydr/internal/auth"
	"rydr/internal/config"
	"rydr/internal/store"
)

const sessionCookie = "rydr_session"

type ctxKey int

const userKey ctxKey = 1

func userFrom(r *http.Request) *store.User {
	u, _ := r.Context().Value(userKey).(*store.User)
	return u
}

// withUser attaches the user of a valid session cookie to the request.
func (s *Server) withUser(r *http.Request) *http.Request {
	c, err := r.Cookie(sessionCookie)
	if err != nil || c.Value == "" {
		return r
	}
	u, err := s.store.SessionUser(r.Context(), auth.HashToken(c.Value))
	if err != nil {
		return r
	}
	return r.WithContext(context.WithValue(r.Context(), userKey, u))
}

// private requires a logged-in user; without one it sends the browser to the
// login page (or to setup while no account exists).
func (s *Server) private(h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if userFrom(r) != nil {
			h(w, r)
			return
		}
		if ok, _ := s.store.HasUser(r.Context()); !ok {
			http.Redirect(w, r, "/setup", http.StatusSeeOther)
			return
		}
		if r.Method == http.MethodGet && !strings.HasSuffix(r.URL.Path, ".json") {
			http.Redirect(w, r, "/login?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusSeeOther)
			return
		}
		http.Error(w, "login required", http.StatusUnauthorized)
	})
}

// secure reports whether cookies must be marked Secure.
func (s *Server) secure(r *http.Request) bool {
	if s.cfg.BaseURL != nil {
		return s.cfg.BaseURL.Scheme == "https"
	}
	return r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
}

func (s *Server) startSession(w http.ResponseWriter, r *http.Request, userID int64) error {
	token, hash := auth.NewToken()
	expires := time.Now().Add(90 * 24 * time.Hour)
	if err := s.store.CreateSession(r.Context(), hash, userID, expires, r.UserAgent()); err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: token, Path: "/", Expires: expires,
		HttpOnly: true, Secure: s.secure(r), SameSite: http.SameSiteLaxMode,
	})
	return nil
}

// sameOrigin protects form posts against cross-site requests: the browser's
// Origin (or Referer) must be this site. Requests without either (apps,
// scripts) carry no cookies worth stealing and are let through; the API checks tokens.
func (s *Server) sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		if ref := r.Header.Get("Referer"); ref != "" {
			if u, err := url.Parse(ref); err == nil {
				origin = u.Scheme + "://" + u.Host
			}
		}
	}
	if origin == "" {
		_, err := r.Cookie(sessionCookie)
		return err != nil // a browser with a session always sends Origin on POST
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	if s.cfg.BaseURL != nil && strings.EqualFold(u.Host, s.cfg.BaseURL.Host) {
		return true
	}
	return strings.EqualFold(u.Host, r.Host)
}

func securityHeaders(w http.ResponseWriter, cfg *config.Config) {
	h := w.Header()
	img := "'self' data: blob:"
	if o := cfg.TileOrigin(); o != "" {
		img += " " + o
	}
	h.Set("Content-Security-Policy", "default-src 'self'; img-src "+img+"; style-src 'self'; script-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "same-origin")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
}

// clientIP is the address used for login throttling.
func (s *Server) clientIP(r *http.Request) string {
	if s.cfg.ClientIPHeader != "" {
		if v := strings.TrimSpace(strings.Split(r.Header.Get(s.cfg.ClientIPHeader), ",")[0]); v != "" {
			return v
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// throttle slows down password guessing: after 5 failures from an address,
// each further attempt has to wait, doubling up to an hour.
type throttle struct {
	mu sync.Mutex
	m  map[string]*attempts
}

type attempts struct {
	fails int
	until time.Time
	last  time.Time
}

func newThrottle() *throttle { return &throttle{m: map[string]*attempts{}} }

// wait returns how long ip must wait before the next attempt.
func (t *throttle) wait(ip string) time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	if a := t.m[ip]; a != nil && time.Now().Before(a.until) {
		return time.Until(a.until).Round(time.Second)
	}
	return 0
}

func (t *throttle) fail(ip string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	a := t.m[ip]
	if a == nil {
		a = &attempts{}
		t.m[ip] = a
	}
	a.fails++
	a.last = time.Now()
	if a.fails >= 5 {
		d := 30 * time.Second << min(a.fails-5, 7)
		a.until = time.Now().Add(min(d, time.Hour))
	}
}

func (t *throttle) success(ip string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.m, ip)
}

func (t *throttle) prune() {
	t.mu.Lock()
	defer t.mu.Unlock()
	for ip, a := range t.m {
		if time.Since(a.last) > 24*time.Hour {
			delete(t.m, ip)
		}
	}
}
