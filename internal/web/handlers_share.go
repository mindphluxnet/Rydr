package web

import (
	"encoding/json"
	"net/http"

	"rydr/internal/store"
)

// Rydr is an installable web app (PWA). Installed on Android, it appears in
// the share menu: activity files and photos shared to it land on /share. The
// service worker (static/sw.js) takes the shared files, keeps them in the
// browser and opens /share, whose script uploads them as the logged-in user.

// shareAccept lists what Android may share with Rydr. Track files often come
// without a specific type, hence octet-stream; the upload rejects other files.
var shareAccept = []string{
	"image/*",
	".fit", "application/vnd.ant.fit", "application/fit",
	".gpx", "application/gpx+xml",
	".tcx", "application/vnd.garmin.tcx+xml",
	".gz", "application/gzip", "application/x-gzip",
	"application/xml", "text/xml", "application/octet-stream",
}

func (s *Server) manifest(w http.ResponseWriter, r *http.Request) {
	type icon struct {
		Src     string `json:"src"`
		Sizes   string `json:"sizes"`
		Type    string `json:"type"`
		Purpose string `json:"purpose,omitempty"`
	}
	icons := []icon{
		{staticURL("icon-192.png"), "192x192", "image/png", ""},
		{staticURL("icon-512.png"), "512x512", "image/png", ""},
		{staticURL("icon-maskable-512.png"), "512x512", "image/png", "maskable"},
		{staticURL("icon.svg"), "any", "image/svg+xml", ""},
	}
	m := map[string]any{
		"id":               "/",
		"name":             "Rydr",
		"short_name":       "Rydr",
		"start_url":        "/",
		"scope":            "/",
		"display":          "standalone",
		"theme_color":      "#0f766e",
		"background_color": "#f6f7f5",
		"icons":            icons,
		"share_target": map[string]any{
			"action":  "/share",
			"method":  "POST",
			"enctype": "multipart/form-data",
			"params": map[string]any{
				"files": []map[string]any{{"name": "files", "accept": shareAccept}},
			},
		},
	}
	w.Header().Set("Content-Type", "application/manifest+json")
	w.Header().Set("Cache-Control", "no-cache")
	json.NewEncoder(w).Encode(m)
}

// serviceWorker serves sw.js from the root, so that its scope is the whole site.
func (s *Server) serviceWorker(w http.ResponseWriter, r *http.Request) {
	b, err := assets.ReadFile("static/sw.js")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Write(b)
}

type sharePage struct {
	Recent []*store.Activity
}

// sharePage uploads what the service worker received (see share.js).
func (s *Server) sharePage(w http.ResponseWriter, r *http.Request) {
	recent, _, err := s.store.Activities(r.Context(), store.Filter{Limit: 20})
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	s.render(w, r, http.StatusOK, "share", page{Title: "Shared with Rydr", Nav: "upload", Data: sharePage{Recent: recent}})
}

// shareFallback answers a share the service worker did not catch (it was not
// installed yet). The files are lost; the page says there is nothing to upload.
func (s *Server) shareFallback(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "/share", http.StatusSeeOther)
}
