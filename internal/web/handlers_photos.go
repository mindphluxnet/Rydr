package web

import (
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"

	"rydr/internal/i18n"
	"rydr/internal/photos"
	"rydr/internal/store"
)

func (s *Server) photoFromPath(w http.ResponseWriter, r *http.Request) (*store.Photo, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return nil, false
	}
	p, err := s.store.Photo(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		http.NotFound(w, r)
		return nil, false
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return nil, false
	}
	return p, true
}

// photoFile serves a photo: "480" and "1600" are the scaled versions, "original" the upload.
func (s *Server) photoFile(w http.ResponseWriter, r *http.Request) {
	p, ok := s.photoFromPath(w, r)
	if !ok {
		return
	}
	rel := p.FilePath
	switch r.PathValue("size") {
	case "480":
		rel = photos.Variant(p.FilePath, photos.Thumb)
	case "1600":
		rel = photos.Variant(p.FilePath, photos.Large)
	case "original":
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"photo-%d%s\"", p.ID, extOf(p.FilePath)))
	default:
		http.NotFound(w, r)
		return
	}
	// The file name contains the content hash, so it never changes.
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	http.ServeFile(w, r, s.store.Path(rel))
}

func extOf(p string) string {
	for i := len(p) - 1; i >= 0 && p[i] != '/'; i-- {
		if p[i] == '.' {
			return p[i:]
		}
	}
	return ""
}

// photoUpload adds one photo per request (the page sends them one after another).
func (s *Server) photoUpload(w http.ResponseWriter, r *http.Request) {
	lang := i18n.FromRequest(r)
	a, ok := s.activityFromPath(w, r)
	if !ok {
		return
	}
	data, ok := readPhoto(w, r)
	if !ok {
		return
	}
	p, dup, err := s.photos.Add(r.Context(), a, data, r.FormValue("caption"))
	if err != nil {
		replyPhotoError(w, lang, err)
		return
	}
	replyJSON(w, http.StatusCreated, uploadResult{ID: p.ID, Duplicate: dup})
}

// photoShared adds a photo shared from the phone (see share.js). Without an
// activity id it goes to the activity under way when it was taken. The reply
// names the activity, not the photo.
func (s *Server) photoShared(w http.ResponseWriter, r *http.Request) {
	lang := i18n.FromRequest(r)
	data, ok := readPhoto(w, r)
	if !ok {
		return
	}
	var a *store.Activity
	var err error
	if id, _ := strconv.ParseInt(r.FormValue("activity"), 10, 64); id > 0 {
		a, err = s.store.Activity(r.Context(), id)
		if errors.Is(err, store.ErrNotFound) {
			replyJSON(w, http.StatusNotFound, uploadResult{Error: i18n.T(lang, "Activity not found.")})
			return
		}
	} else {
		a, err = s.photos.Match(r.Context(), data)
	}
	if err != nil {
		replyPhotoError(w, lang, err)
		return
	}
	_, dup, err := s.photos.Add(r.Context(), a, data, "")
	if err != nil {
		replyPhotoError(w, lang, err)
		return
	}
	replyJSON(w, http.StatusCreated, uploadResult{ID: a.ID, Name: a.Name, Duplicate: dup})
}

// readPhoto reads the uploaded photo of a form post; on failure it has replied.
func readPhoto(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	lang := i18n.FromRequest(r)
	r.Body = http.MaxBytesReader(w, r.Body, photos.MaxSize+1<<20)
	f, _, err := r.FormFile("file")
	if err != nil {
		replyJSON(w, http.StatusBadRequest, uploadResult{Error: i18n.T(lang, "No file received.")})
		return nil, false
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, photos.MaxSize+1))
	if err != nil || len(data) > photos.MaxSize {
		replyJSON(w, http.StatusRequestEntityTooLarge, uploadResult{Error: i18n.T(lang, "The file is too large.")})
		return nil, false
	}
	return data, true
}

func replyPhotoError(w http.ResponseWriter, lang string, err error) {
	switch {
	case errors.Is(err, photos.ErrNotImage):
		replyJSON(w, http.StatusUnprocessableEntity, uploadResult{Error: i18n.T(lang, "This is not a JPEG, PNG, WebP or HEIC image.")})
	case errors.Is(err, photos.ErrNoMatch):
		replyJSON(w, http.StatusUnprocessableEntity, uploadResult{Error: i18n.T(lang, "No activity at the time this photo was taken. Choose one above.")})
	default:
		log.Printf("photo: %v", err)
		replyJSON(w, http.StatusUnprocessableEntity, uploadResult{Error: err.Error()})
	}
}

func (s *Server) photoDelete(w http.ResponseWriter, r *http.Request) {
	p, ok := s.photoFromPath(w, r)
	if !ok {
		return
	}
	if err := s.photos.Delete(r.Context(), p); err != nil {
		s.fail(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/activities/%d?edit#photos", p.ActivityID), http.StatusSeeOther)
}

func (s *Server) photoCaption(w http.ResponseWriter, r *http.Request) {
	p, ok := s.photoFromPath(w, r)
	if !ok {
		return
	}
	caption := strings.TrimSpace(r.FormValue("caption"))
	if rs := []rune(caption); len(rs) > 500 {
		caption = string(rs[:500])
	}
	if err := s.store.SetPhotoCaption(r.Context(), p.ID, caption); err != nil {
		s.fail(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/activities/%d?edit#photos", p.ActivityID), http.StatusSeeOther)
}
