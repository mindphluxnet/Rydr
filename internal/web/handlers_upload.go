package web

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"

	"rydr/internal/formats"
	"rydr/internal/i18n"
	"rydr/internal/ingest"
)

// maxUpload stays below Cloudflare's 100 MB request limit.
const maxUpload = 95 << 20

func (s *Server) uploadPage(w http.ResponseWriter, r *http.Request) {
	s.render(w, r, http.StatusOK, "upload", page{Title: "Upload", Nav: "upload"})
}

type uploadResult struct {
	ID        int64  `json:"id,omitempty"`
	Duplicate bool   `json:"duplicate,omitempty"`
	Name      string `json:"name,omitempty"`
	Error     string `json:"error,omitempty"`
}

// uploadFile imports one file per request (the page sends them one after another).
func (s *Server) uploadFile(w http.ResponseWriter, r *http.Request) {
	lang := i18n.FromRequest(r)
	r.Body = http.MaxBytesReader(w, r.Body, maxUpload)
	reply := func(status int, res uploadResult) { replyJSON(w, status, res) }
	f, hdr, err := r.FormFile("file")
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			reply(http.StatusRequestEntityTooLarge, uploadResult{Error: i18n.T(lang, "The file is too large.")})
			return
		}
		reply(http.StatusBadRequest, uploadResult{Error: i18n.T(lang, "No file received.")})
		return
	}
	defer f.Close()
	data, err := io.ReadAll(f)
	if err != nil {
		reply(http.StatusBadRequest, uploadResult{Error: err.Error()})
		return
	}
	res, err := s.ingest.Import(r.Context(), data, ingest.Options{FileName: hdr.Filename, Source: "upload", Lang: lang})
	if err != nil {
		msg := err.Error()
		if errors.Is(err, formats.ErrUnknownFormat) {
			msg = i18n.T(lang, "Unknown file format. Rydr reads FIT, GPX and TCX (also gzip-compressed).")
		}
		log.Printf("upload %q: %v", hdr.Filename, err)
		reply(http.StatusUnprocessableEntity, uploadResult{Error: msg})
		return
	}
	out := uploadResult{ID: res.ID, Duplicate: res.Duplicate}
	if a, err := s.store.Activity(r.Context(), res.ID); err == nil {
		out.Name = a.Name
	}
	status := http.StatusCreated
	if res.Duplicate {
		status = http.StatusOK
	}
	reply(status, out)
}

func replyJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}
