// Package web is Rydr's website: pages, uploads and later the app API.
package web

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"log"
	"net/http"
	"time"

	"rydr/internal/analysis"
	"rydr/internal/config"
	"rydr/internal/ingest"
	"rydr/internal/photos"
	"rydr/internal/store"
)

// Server serves the website.
type Server struct {
	cfg      *config.Config
	store    *store.Store
	ingest   *ingest.Ingester
	photos   *photos.Service
	job      *importJob
	baseCtx  context.Context // cancelled on shutdown; background work uses it
	tmpl     templates
	version  string
	throttle *throttle
	mux      *http.ServeMux
}

// New builds the server and its routes.
func New(cfg *config.Config, st *store.Store, in *ingest.Ingester, version string) (*Server, error) {
	assetVersion = hashAssets()
	t, err := loadTemplates()
	if err != nil {
		return nil, err
	}
	s := &Server{cfg: cfg, store: st, ingest: in, photos: &photos.Service{Store: st}, job: &importJob{}, baseCtx: context.Background(),
		tmpl: t, version: version, throttle: newThrottle(), mux: http.NewServeMux()}
	s.routes()
	return s, nil
}

func (s *Server) routes() {
	m := s.mux
	m.Handle("GET /static/", cacheStatic(staticFS()))
	m.HandleFunc("GET /manifest.webmanifest", s.manifest)
	m.HandleFunc("GET /sw.js", s.serviceWorker)
	m.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })

	m.HandleFunc("GET /setup", s.setupPage)
	m.HandleFunc("POST /setup", s.setupSubmit)
	m.HandleFunc("GET /login", s.loginPage)
	m.HandleFunc("POST /login", s.loginSubmit)
	m.HandleFunc("POST /logout", s.logout)
	m.HandleFunc("POST /lang", s.setLang)

	m.Handle("GET /{$}", s.private(s.dashboard))
	m.Handle("GET /activities", s.private(s.activityList))
	m.Handle("GET /activities/{id}", s.private(s.activityPage))
	m.Handle("GET /activities/{id}/streams.json", s.private(s.activityStreams))
	m.Handle("GET /activities/{id}/original", s.private(s.activityOriginal))
	m.Handle("POST /activities/{id}", s.private(s.activityEdit))
	m.Handle("POST /activities/{id}/delete", s.private(s.activityDelete))
	m.Handle("POST /activities/{id}/join", s.private(s.activityJoin))
	m.Handle("GET /photos/{id}/{size}", s.private(s.photoFile))
	m.Handle("POST /activities/{id}/photos", s.private(s.photoUpload))
	m.Handle("POST /photos/{id}/delete", s.private(s.photoDelete))
	m.Handle("POST /photos/{id}/caption", s.private(s.photoCaption))
	m.Handle("GET /import", s.private(s.importPage))
	m.Handle("GET /import/status.json", s.private(s.importStatus))
	m.Handle("GET /import/chunk", s.private(s.importChunk))
	m.Handle("POST /import/chunk", s.private(s.importChunk))
	m.Handle("POST /import/start", s.private(s.importStart))
	m.Handle("POST /import/delete", s.private(s.importDelete))
	m.Handle("GET /progress", s.private(s.progressPage))
	m.Handle("GET /routes", s.private(s.routesPage))
	m.Handle("GET /routes/{id}", s.private(s.routePage))
	m.Handle("POST /routes/{id}/name", s.private(s.renameRoute))
	m.Handle("GET /segments", s.private(s.segmentsPage))
	m.Handle("GET /segments/{id}", s.private(s.segmentPage))
	m.Handle("POST /segments/{id}/name", s.private(s.renameSegment))
	m.Handle("POST /segments/{id}/delete", s.private(s.deleteSegment))
	m.Handle("POST /activities/{id}/segments", s.private(s.createSegment))
	m.Handle("GET /heatmap", s.private(s.heatmapPage))
	m.Handle("GET /heatmap.json", s.private(s.heatmapJSON))
	m.Handle("GET /upload", s.private(s.uploadPage))
	m.Handle("POST /upload", s.private(s.uploadFile))
	m.Handle("GET /share", s.private(s.sharePage))
	m.HandleFunc("POST /share", s.shareFallback)
	m.Handle("POST /photos", s.private(s.photoShared))
	m.Handle("GET /settings", s.private(s.settingsPage))
	m.Handle("POST /settings/password", s.private(s.changePassword))
	m.Handle("POST /settings/profile", s.private(s.saveProfile))
	m.Handle("POST /settings/bikes", s.private(s.createBike))
	m.Handle("POST /settings/bikes/{id}", s.private(s.updateBike))
	m.Handle("POST /settings/bikes/{id}/default", s.private(s.defaultBike))
	m.Handle("POST /settings/bikes/{id}/assign", s.private(s.assignBike))
	m.Handle("POST /settings/bikes/{id}/delete", s.private(s.deleteBike))
	m.Handle("POST /settings/apps", s.private(s.createApp))
	m.Handle("POST /settings/apps/{id}/disconnect", s.private(s.disconnectApp))
	m.Handle("POST /settings/apps/{id}/delete", s.private(s.deleteApp))

	// OAuth and API for apps (Strava-compatible)
	m.Handle("GET /oauth/authorize", s.private(s.authorize))
	m.Handle("GET /oauth/mobile/authorize", s.private(s.authorize))
	m.Handle("POST /oauth/authorize", s.private(s.authorizeDecision))
	m.HandleFunc("POST /oauth/token", s.oauthToken)
	m.HandleFunc("POST /oauth/deauthorize", s.oauthDeauthorize)
	s.apiRoutes()
}

// ServeHTTP applies the middleware common to all requests.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	securityHeaders(w, s.cfg)
	if r.Method != http.MethodGet && r.Method != http.MethodHead && !s.sameOrigin(r) {
		http.Error(w, "cross-origin request refused", http.StatusForbidden)
		return
	}
	r = s.withUser(r)
	s.mux.ServeHTTP(w, r)
}

// Run serves until ctx is cancelled, then shuts down gracefully.
func (s *Server) Run(ctx context.Context) error {
	s.baseCtx = ctx
	go analysis.Backfill(ctx, s.store) // best efforts of activities from before this version
	srv := &http.Server{
		Addr:              s.cfg.Listen,
		Handler:           s,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		srv.Shutdown(sctx)
	}()
	go s.housekeeping(ctx)
	log.Printf("rydr listening on %s", s.cfg.Listen)
	if err := srv.ListenAndServe(); err != http.ErrServerClosed {
		return err
	}
	return nil
}

func (s *Server) housekeeping(ctx context.Context) {
	tick := time.NewTicker(time.Hour)
	defer tick.Stop()
	for {
		s.store.PruneSessions(ctx)
		s.throttle.prune()
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// assetVersion changes whenever a static file changes; it busts browser caches.
var assetVersion string

func hashAssets() string {
	h := sha256.New()
	fs.WalkDir(assets, "static", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			b, _ := assets.ReadFile(p)
			h.Write([]byte(p))
			h.Write(b)
		}
		return nil
	})
	return hex.EncodeToString(h.Sum(nil))[:10]
}

func cacheStatic(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("v") == assetVersion {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		h.ServeHTTP(w, r)
	})
}
