package web

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log"
	"math/big"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"rydr/internal/auth"
	"rydr/internal/i18n"
	"rydr/internal/store"
)

type settingsData struct {
	Apps    []*store.App
	NewApp  *newApp // just created: the secret is shown this once
	BaseURL string  // what to enter in an app as the server address
	Err     string

	Profile    profile
	ProfileErr string

	Bikes   []*store.Bike
	BikeErr string
}

type newApp struct {
	Name, ClientID, Secret string
}

func (s *Server) renderSettings(w http.ResponseWriter, r *http.Request, status int, flash string, d *settingsData) {
	if d == nil {
		d = &settingsData{}
	}
	apps, err := s.store.Apps(r.Context())
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	d.Apps = apps
	if d.Bikes, err = s.store.Bikes(r.Context()); err != nil {
		s.fail(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	d.BaseURL = s.baseURL(r)
	d.Profile = s.profile(r.Context())
	if i18n.FromRequest(r) == "de" { // as stored, with a German decimal comma
		for _, t := range []*string{&d.Profile.FTPText, &d.Profile.WeightText, &d.Profile.MaxHRText, &d.Profile.GoalText} {
			*t = strings.ReplaceAll(*t, ".", ",")
		}
	}
	s.render(w, r, status, "settings", page{Title: "Settings", Nav: "settings", Flash: flash, Data: d})
}

// baseURL is the address of this Rydr as seen from outside.
func (s *Server) baseURL(r *http.Request) string {
	if s.cfg.BaseURL != nil {
		return strings.TrimSuffix(s.cfg.BaseURL.String(), "/")
	}
	scheme := "http"
	if s.secure(r) {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

var hostRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*$`)

func (s *Server) createApp(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.FormValue("name"))
	domain := strings.ToLower(strings.TrimSpace(r.FormValue("callback_domain")))
	if domain == "" {
		domain = "localhost"
	}
	if name == "" || utf8.RuneCountInString(name) > 60 {
		s.renderSettings(w, r, http.StatusBadRequest, "", &settingsData{Err: "Please give the app a name (at most 60 characters)."})
		return
	}
	if !hostRE.MatchString(domain) || len(domain) > 253 {
		s.renderSettings(w, r, http.StatusBadRequest, "", &settingsData{Err: "The callback domain must be a host name such as localhost."})
		return
	}
	secretBytes := make([]byte, 20)
	rand.Read(secretBytes)
	secret := hex.EncodeToString(secretBytes)
	a := &store.App{Name: name, CallbackDomain: domain, SecretHash: auth.HashToken(secret)}
	// Numeric client ids, as Strava's: some apps keep them in number fields.
	var err error
	for range 10 {
		n, _ := rand.Int(rand.Reader, big.NewInt(900000))
		a.ClientID = strconv.FormatInt(n.Int64()+100000, 10)
		if _, err = s.store.CreateApp(r.Context(), a); err == nil {
			break
		}
	}
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	log.Printf("app %q registered", name)
	s.renderSettings(w, r, http.StatusOK, "", &settingsData{NewApp: &newApp{Name: name, ClientID: a.ClientID, Secret: secret}})
}

func (s *Server) appFromPath(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id, err == nil
}

func (s *Server) disconnectApp(w http.ResponseWriter, r *http.Request) {
	if id, ok := s.appFromPath(r); ok {
		if err := s.store.DisconnectApp(r.Context(), id); err != nil {
			s.fail(w, r, http.StatusInternalServerError, err.Error())
			return
		}
	}
	http.Redirect(w, r, "/settings#apps", http.StatusSeeOther)
}

func (s *Server) deleteApp(w http.ResponseWriter, r *http.Request) {
	if id, ok := s.appFromPath(r); ok {
		if err := s.store.DeleteApp(r.Context(), id); err != nil {
			s.fail(w, r, http.StatusInternalServerError, fmt.Sprint(err))
			return
		}
	}
	http.Redirect(w, r, "/settings#apps", http.StatusSeeOther)
}
