package web

import (
	"context"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"rydr/internal/analysis"
	"sort"
	"strconv"
	"sync"
	"time"

	"rydr/internal/i18n"
	"rydr/internal/stravaimport"
)

// Large archives are uploaded in chunks (Cloudflare limits a request to 100 MB)
// into the import folder; a partial upload can be resumed.
const maxChunk = 33 << 20

var importName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,120}\.zip$`)

// importJob is the one Strava import that can run at a time.
type importJob struct {
	mu   sync.Mutex
	file string
	p    stravaimport.Progress
}

func (j *importJob) snapshot() (string, stravaimport.Progress) {
	j.mu.Lock()
	defer j.mu.Unlock()
	p := j.p
	p.Errors = append([]string(nil), j.p.Errors...)
	return j.file, p
}

type importFile struct {
	Name     string
	Size     int64
	Modified time.Time
}

type importData struct {
	Files    []importFile
	Job      stravaimport.Progress
	JobFile  string
	ChunkMax int
}

func (s *Server) importDir() string { return s.store.Path("import") }

func (s *Server) importFiles() []importFile {
	entries, _ := os.ReadDir(s.importDir())
	var out []importFile
	for _, e := range entries {
		if e.IsDir() || !importName.MatchString(e.Name()) {
			continue
		}
		if info, err := e.Info(); err == nil {
			out = append(out, importFile{e.Name(), info.Size(), info.ModTime()})
		}
	}
	sort.Slice(out, func(i, k int) bool { return out[i].Modified.After(out[k].Modified) })
	return out
}

func (s *Server) importPage(w http.ResponseWriter, r *http.Request) {
	file, p := s.job.snapshot()
	s.render(w, r, http.StatusOK, "import", page{Title: "Strava import", Nav: "upload",
		Data: importData{Files: s.importFiles(), Job: p, JobFile: file, ChunkMax: maxChunk}})
}

func (s *Server) importStatus(w http.ResponseWriter, r *http.Request) {
	_, p := s.job.snapshot()
	replyJSON(w, http.StatusOK, p)
}

// importChunk: GET tells how much of a file has arrived (to resume), POST appends a chunk.
func (s *Server) importChunk(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("name")
	if !importName.MatchString(name) {
		replyJSON(w, http.StatusBadRequest, map[string]string{"error": i18n.T(i18n.FromRequest(r), "Please choose the ZIP file of the Strava export.")})
		return
	}
	part := filepath.Join(s.importDir(), name+".part")
	size := int64(0)
	if info, err := os.Stat(part); err == nil {
		size = info.Size()
	}
	if r.Method == http.MethodGet {
		if info, err := os.Stat(filepath.Join(s.importDir(), name)); err == nil {
			replyJSON(w, http.StatusOK, map[string]any{"size": info.Size(), "done": true})
			return
		}
		replyJSON(w, http.StatusOK, map[string]any{"size": size, "done": false})
		return
	}
	offset, err1 := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	total, err2 := strconv.ParseInt(r.URL.Query().Get("total"), 10, 64)
	if err1 != nil || err2 != nil || offset < 0 || total <= 0 || offset > total {
		replyJSON(w, http.StatusBadRequest, map[string]string{"error": "bad offset or total"})
		return
	}
	if offset != size { // out of order: tell the client where to continue
		replyJSON(w, http.StatusConflict, map[string]int64{"size": size})
		return
	}
	f, err := os.OpenFile(part, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o640)
	if err != nil {
		replyJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	n, err := io.Copy(f, io.LimitReader(r.Body, min(maxChunk, total-offset)))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		replyJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	size += n
	done := size == total
	if done {
		if err := os.Rename(part, filepath.Join(s.importDir(), name)); err != nil {
			replyJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
	}
	replyJSON(w, http.StatusOK, map[string]any{"size": size, "done": done})
}

func (s *Server) importStart(w http.ResponseWriter, r *http.Request) {
	name := r.FormValue("name")
	path := filepath.Join(s.importDir(), name)
	if _, err := os.Stat(path); !importName.MatchString(name) || err != nil {
		s.fail(w, r, http.StatusNotFound, "File not found.")
		return
	}
	s.job.mu.Lock()
	if s.job.p.Running {
		s.job.mu.Unlock()
		http.Redirect(w, r, "/import", http.StatusSeeOther)
		return
	}
	s.job.file = name
	s.job.p = stravaimport.Progress{Running: true}
	s.job.mu.Unlock()

	im := &stravaimport.Importer{Store: s.store, Ingest: s.ingest, Photos: s.photos, Lang: i18n.FromRequest(r)}
	go func() {
		started := time.Now()
		p, err := im.Run(s.baseCtx, path, func(p stravaimport.Progress) {
			s.job.mu.Lock()
			s.job.p = p
			s.job.mu.Unlock()
		})
		if err != nil && !errors.Is(err, context.Canceled) {
			log.Printf("strava import %s: %v", name, err)
		}
		log.Printf("strava import %s: %d new, %d linked, %d skipped, %d failed, %d photos, %d bikes given in %s",
			name, p.Added, p.Linked, p.Skipped, p.Failed, p.Photos, p.Bikes, time.Since(started).Round(time.Second))
		analysis.Backfill(s.baseCtx, s.store) // manual activities and links
	}()
	if r.Header.Get("Accept") == "application/json" {
		replyJSON(w, http.StatusAccepted, map[string]bool{"started": true})
		return
	}
	http.Redirect(w, r, "/import", http.StatusSeeOther)
}

func (s *Server) importDelete(w http.ResponseWriter, r *http.Request) {
	name := r.FormValue("name")
	file, p := s.job.snapshot()
	if importName.MatchString(name) && !(p.Running && file == name) {
		os.Remove(filepath.Join(s.importDir(), name))
		os.Remove(filepath.Join(s.importDir(), name+".part"))
	}
	http.Redirect(w, r, "/import", http.StatusSeeOther)
}
