package web

import (
	"crypto/subtle"
	"errors"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"rydr/internal/auth"
	"rydr/internal/i18n"
	"rydr/internal/store"
)

// OAuth 2 as Strava does it, so apps written for Strava only need another
// address: /oauth/authorize (also /oauth/mobile/authorize), /oauth/token and
// /oauth/deauthorize.

const (
	accessTTL = 6 * time.Hour // as Strava
	codeTTL   = 10 * time.Minute
)

// knownScopes are Strava's scopes. Rydr has one account and nothing public, so
// read and read_all mean the same; they are kept because apps check for them.
var knownScopes = []string{"read", "read_all", "profile:read_all", "profile:write", "activity:read", "activity:read_all", "activity:write"}

// grantScopes keeps the known scopes of a request, in Strava's comma form.
func grantScopes(req string) string {
	var out []string
	for _, sc := range strings.FieldsFunc(req, func(r rune) bool { return r == ',' || r == ' ' }) {
		if slices.Contains(knownScopes, sc) && !slices.Contains(out, sc) {
			out = append(out, sc)
		}
	}
	if len(out) == 0 {
		out = []string{"read"}
	}
	return strings.Join(out, ",")
}

func hasScope(scopes string, want ...string) bool {
	for _, sc := range strings.Split(scopes, ",") {
		if slices.Contains(want, sc) {
			return true
		}
	}
	return false
}

// checkRedirect accepts a redirect URI whose host is the app's callback
// domain (as Strava's "Authorization Callback Domain"), e.g.
// freewheel://localhost/rydr for an app with the domain localhost.
func checkRedirect(raw string, app *store.App) (*url.URL, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" || u.User != nil {
		return nil, false
	}
	switch strings.ToLower(u.Scheme) {
	case "javascript", "data", "vbscript", "file", "blob":
		return nil, false
	}
	return u, strings.EqualFold(u.Hostname(), app.CallbackDomain)
}

type authorizeData struct {
	App      *store.App
	Redirect string
	Scope    string
	State    string
	Upload   bool // the app may add and change activities
}

// authorize shows the consent page (the user is logged in, see private).
func (s *Server) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	app, err := s.store.AppByClientID(r.Context(), q.Get("client_id"))
	if err != nil {
		s.fail(w, r, http.StatusBadRequest, "Unknown app (client_id). Register it in the settings first.")
		return
	}
	redir, ok := checkRedirect(q.Get("redirect_uri"), app)
	if !ok {
		s.fail(w, r, http.StatusBadRequest, "The redirect address does not match the callback domain of the app.")
		return
	}
	if q.Get("response_type") != "code" {
		s.fail(w, r, http.StatusBadRequest, "Only response_type=code is supported.")
		return
	}
	scope := grantScopes(q.Get("scope"))
	s.allowFormRedirect(w, redir)
	s.render(w, r, http.StatusOK, "authorize", page{Title: "Allow access", Data: authorizeData{
		App: app, Redirect: redir.String(), Scope: scope, State: q.Get("state"), Upload: hasScope(scope, "activity:write"),
	}})
}

// allowFormRedirect lets the consent form redirect to the app: Content
// Security Policy form-action also applies to the redirect after a post.
func (s *Server) allowFormRedirect(w http.ResponseWriter, u *url.URL) {
	src := strings.ToLower(u.Scheme) + ":"
	if u.Scheme == "http" || u.Scheme == "https" {
		src = u.Scheme + "://" + u.Host
	}
	h := w.Header()
	h.Set("Content-Security-Policy", strings.Replace(h.Get("Content-Security-Policy"), "form-action 'self'", "form-action 'self' "+src, 1))
}

// authorizeDecision handles the consent form and sends the browser back to the app.
func (s *Server) authorizeDecision(w http.ResponseWriter, r *http.Request) {
	app, err := s.store.AppByClientID(r.Context(), r.FormValue("client_id"))
	if err != nil {
		s.fail(w, r, http.StatusBadRequest, "Unknown app (client_id). Register it in the settings first.")
		return
	}
	redir, ok := checkRedirect(r.FormValue("redirect_uri"), app)
	if !ok {
		s.fail(w, r, http.StatusBadRequest, "The redirect address does not match the callback domain of the app.")
		return
	}
	q := redir.Query()
	if st := r.FormValue("state"); st != "" {
		q.Set("state", st)
	}
	if r.FormValue("decision") != "allow" {
		q.Set("error", "access_denied")
	} else {
		scope := grantScopes(r.FormValue("scope"))
		code, hash := auth.NewToken()
		if err := s.store.AddCode(r.Context(), hash, app.ID, userFrom(r).ID, scope, time.Now().Add(codeTTL)); err != nil {
			s.fail(w, r, http.StatusInternalServerError, err.Error())
			return
		}
		if s.store.Setting(r.Context(), "lang", "") == "" {
			// Apps send no language; their default activity names follow the browser's.
			s.store.SetSetting(r.Context(), "lang", i18n.FromRequest(r))
		}
		q.Set("code", code)
		q.Set("scope", scope)
		log.Printf("app %q authorized (%s)", app.Name, scope)
	}
	redir.RawQuery = q.Encode()
	s.allowFormRedirect(w, redir)
	http.Redirect(w, r, redir.String(), http.StatusSeeOther)
}

// oauthError answers like Strava's OAuth endpoints.
func oauthError(w http.ResponseWriter, status int, field, code string) {
	replyJSON(w, status, map[string]any{
		"message": map[int]string{400: "Bad Request", 401: "Authorization Error"}[status],
		"errors":  []map[string]string{{"resource": "Application", "field": field, "code": code}},
	})
}

// clientApp checks client_id and client_secret of a token request.
func (s *Server) clientApp(r *http.Request) (*store.App, error) {
	app, err := s.store.AppByClientID(r.Context(), strings.TrimSpace(r.FormValue("client_id")))
	if err != nil {
		return nil, err
	}
	if subtle.ConstantTimeCompare(auth.HashToken(strings.TrimSpace(r.FormValue("client_secret"))), app.SecretHash) != 1 {
		return nil, errors.New("wrong client secret")
	}
	return app, nil
}

// oauthToken exchanges an authorization code or a refresh token for an access
// token. Secrets and tokens are random (160 and 256 bits), so there is no
// throttling; it would only lock out the login of an app's misconfigured owner.
func (s *Server) oauthToken(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		oauthError(w, http.StatusBadRequest, "body", "invalid")
		return
	}
	app, err := s.clientApp(r)
	if err != nil {
		oauthError(w, http.StatusUnauthorized, "client_id", "invalid")
		return
	}
	access, accessHash := auth.NewToken()
	expires := time.Now().Add(accessTTL).Truncate(time.Second)
	out := map[string]any{"token_type": "Bearer", "access_token": access, "expires_at": expires.Unix(), "expires_in": int(accessTTL.Seconds())}

	switch r.FormValue("grant_type") {
	case "authorization_code":
		userID, scope, err := s.store.TakeCode(r.Context(), auth.HashToken(r.FormValue("code")), app.ID)
		if err != nil {
			oauthError(w, http.StatusBadRequest, "code", "invalid")
			return
		}
		refresh, refreshHash := auth.NewToken()
		if err := s.store.AddToken(r.Context(), app.ID, userID, accessHash, refreshHash, scope, expires); err != nil {
			oauthError(w, http.StatusInternalServerError, "token", "error")
			return
		}
		out["refresh_token"] = refresh
		out["scope"] = scope
		if u, err := s.store.FirstUser(r.Context()); err == nil {
			out["athlete"] = athleteJSON(u)
		}
		log.Printf("app %q connected", app.Name)
	case "refresh_token":
		refresh := r.FormValue("refresh_token")
		t, err := s.store.RefreshToken(r.Context(), app.ID, auth.HashToken(refresh), accessHash, expires)
		if err != nil {
			oauthError(w, http.StatusBadRequest, "refresh_token", "invalid")
			return
		}
		out["refresh_token"] = refresh
		out["scope"] = t.Scope
	default:
		oauthError(w, http.StatusBadRequest, "grant_type", "invalid")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	replyJSON(w, http.StatusOK, out)
}

// oauthDeauthorize ends the connection of an access token.
func (s *Server) oauthDeauthorize(w http.ResponseWriter, r *http.Request) {
	token := r.FormValue("access_token")
	if token == "" {
		token = bearer(r)
	}
	if ok, err := s.store.RevokeToken(r.Context(), auth.HashToken(token)); err != nil || !ok {
		oauthError(w, http.StatusUnauthorized, "access_token", "invalid")
		return
	}
	replyJSON(w, http.StatusOK, map[string]string{"access_token": token})
}

func bearer(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if len(h) > 7 && strings.EqualFold(h[:7], "bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return ""
}

func athleteJSON(u *store.User) map[string]any {
	return map[string]any{"id": u.ID, "resource_state": 2, "username": u.Username, "firstname": u.Username, "lastname": ""}
}
