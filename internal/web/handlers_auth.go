package web

import (
	"log"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"rydr/internal/auth"
	"rydr/internal/i18n"
)

const minPassword = 10

func (s *Server) setupPage(w http.ResponseWriter, r *http.Request) {
	if ok, _ := s.store.HasUser(r.Context()); ok {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	s.render(w, r, http.StatusOK, "setup", page{Title: "Welcome"})
}

func (s *Server) setupSubmit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if ok, _ := s.store.HasUser(ctx); ok {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	lang := i18n.FromRequest(r)
	name := strings.TrimSpace(r.FormValue("username"))
	pw := r.FormValue("password")
	errMsg := ""
	switch {
	case name == "" || utf8.RuneCountInString(name) > 64:
		errMsg = "Please choose a user name."
	case utf8.RuneCountInString(pw) < minPassword:
		errMsg = "The password needs at least 10 characters."
	case pw != r.FormValue("password2"):
		errMsg = "The passwords don't match."
	}
	if errMsg != "" {
		s.render(w, r, http.StatusBadRequest, "setup", page{Title: "Welcome", Flash: errMsg, Data: name})
		return
	}
	hash, err := auth.HashPassword(pw)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	id, err := s.store.CreateUser(ctx, name, hash)
	if err != nil {
		s.fail(w, r, http.StatusConflict, err.Error())
		return
	}
	s.store.SetSetting(ctx, "lang", lang)
	log.Printf("account %q created", name)
	if err := s.startSession(w, r, id); err != nil {
		s.fail(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	http.Redirect(w, r, "/upload", http.StatusSeeOther)
}

func (s *Server) loginPage(w http.ResponseWriter, r *http.Request) {
	if ok, _ := s.store.HasUser(r.Context()); !ok {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}
	if userFrom(r) != nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	s.render(w, r, http.StatusOK, "login", page{Title: "Log in", Data: loginData{Next: safeNext(r.URL.Query().Get("next"))}})
}

type loginData struct {
	Next, Username string
}

func (s *Server) loginSubmit(w http.ResponseWriter, r *http.Request) {
	ip := s.clientIP(r)
	next := safeNext(r.FormValue("next"))
	name := strings.TrimSpace(r.FormValue("username"))
	data := loginData{Next: next, Username: name}
	lang := i18n.FromRequest(r)
	if d := s.throttle.wait(ip); d > 0 {
		s.render(w, r, http.StatusTooManyRequests, "login", page{Title: "Log in", Data: data,
			Flash: i18n.Tf(lang, "Too many failed attempts. Please wait %s.", d)})
		return
	}
	u, err := s.store.UserByName(r.Context(), name)
	ok := false
	if err == nil {
		ok, _ = auth.CheckPassword(r.FormValue("password"), u.PasswordHash)
	} else {
		auth.CheckPassword(r.FormValue("password"), dummyHash) // same timing for unknown names
	}
	if !ok {
		s.throttle.fail(ip)
		log.Printf("failed login from %s", ip)
		s.render(w, r, http.StatusUnauthorized, "login", page{Title: "Log in", Data: data, Flash: "User name or password is wrong."})
		return
	}
	s.throttle.success(ip)
	if err := s.startSession(w, r, u.ID); err != nil {
		s.fail(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}

var dummyHash, _ = auth.HashPassword("not the password")

// safeNext only allows local paths as redirect targets.
func safeNext(next string) string {
	if !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.HasPrefix(next, "/\\") {
		return "/"
	}
	return next
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		s.store.DeleteSession(r.Context(), auth.HashToken(c.Value))
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: s.secure(r), SameSite: http.SameSiteLaxMode})
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

func (s *Server) setLang(w http.ResponseWriter, r *http.Request) {
	lang := r.FormValue("lang")
	if i18n.Supported(lang) {
		http.SetCookie(w, &http.Cookie{Name: "lang", Value: lang, Path: "/", MaxAge: 10 * 365 * 24 * 3600, Secure: s.secure(r), SameSite: http.SameSiteLaxMode})
		if userFrom(r) != nil {
			s.store.SetSetting(r.Context(), "lang", lang)
		}
	}
	http.Redirect(w, r, safeNext(r.FormValue("next")), http.StatusSeeOther)
}

func (s *Server) settingsPage(w http.ResponseWriter, r *http.Request) {
	flash := ""
	switch r.URL.Query().Get("done") {
	case "password":
		flash = "Password changed."
	case "profile":
		flash = "Profile saved."
	case "bike":
		flash = "Bikes saved."
	case "assigned":
		n, _ := strconv.Atoi(r.URL.Query().Get("n"))
		flash = i18n.Tf(i18n.FromRequest(r), "The bike was given to %d rides.", n)
	}
	s.renderSettings(w, r, http.StatusOK, flash, nil)
}

func (s *Server) changePassword(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	ok, _ := auth.CheckPassword(r.FormValue("current"), u.PasswordHash)
	pw := r.FormValue("password")
	msg := ""
	switch {
	case !ok:
		msg = "The current password is wrong."
	case utf8.RuneCountInString(pw) < minPassword:
		msg = "The password needs at least 10 characters."
	case pw != r.FormValue("password2"):
		msg = "The passwords don't match."
	}
	if msg != "" {
		s.renderSettings(w, r, http.StatusBadRequest, msg, nil)
		return
	}
	hash, err := auth.HashPassword(pw)
	if err == nil {
		err = s.store.SetPassword(r.Context(), u.ID, hash) // ends all sessions
	}
	if err == nil {
		err = s.startSession(w, r, u.ID)
	}
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	http.Redirect(w, r, "/settings?done=password", http.StatusSeeOther)
}
