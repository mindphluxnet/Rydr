package web

import (
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"rydr/internal/store"
)

// bikeForm reads name and earlier distance of a bike; msg is set if they are wrong.
func bikeForm(r *http.Request) (b store.Bike, msg string) {
	b.Name = strings.TrimSpace(r.FormValue("name"))
	if b.Name == "" || utf8.RuneCountInString(b.Name) > 60 {
		return b, "Please give the bike a name (at most 60 characters)."
	}
	if b.Sport = r.FormValue("sport"); !store.ValidBikeSport(b.Sport) {
		b.Sport = ""
	}
	if raw := strings.TrimSpace(r.FormValue("start_km")); raw != "" {
		km, err := parseNum(raw)
		if err != nil || math.IsNaN(km) || km < 0 || km > 1e6 {
			return b, "Please check the kilometres ridden before."
		}
		b.StartDistance = km * 1000
	}
	return b, ""
}

func (s *Server) createBike(w http.ResponseWriter, r *http.Request) {
	b, msg := bikeForm(r)
	if msg != "" {
		s.renderSettings(w, r, http.StatusBadRequest, "", &settingsData{BikeErr: msg})
		return
	}
	ctx := r.Context()
	id, err := s.store.CreateBike(ctx, &b)
	if err == nil && (r.FormValue("default") != "" || s.store.DefaultBike(ctx) == 0) {
		err = s.store.SetDefaultBike(ctx, id)
	}
	if err == nil && r.FormValue("assign") != "" {
		var n int
		n, err = s.store.AssignBikeToRides(ctx, id)
		log.Printf("bike %d given to %d rides", id, n)
	}
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	http.Redirect(w, r, "/settings?done=bike#bikes", http.StatusSeeOther)
}

func (s *Server) bikeFromPath(w http.ResponseWriter, r *http.Request) (*store.Bike, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.fail(w, r, http.StatusNotFound, "Bike not found.")
		return nil, false
	}
	b, err := s.store.Bike(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		s.fail(w, r, http.StatusNotFound, "Bike not found.")
		return nil, false
	}
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, err.Error())
		return nil, false
	}
	return b, true
}

func (s *Server) updateBike(w http.ResponseWriter, r *http.Request) {
	old, ok := s.bikeFromPath(w, r)
	if !ok {
		return
	}
	b, msg := bikeForm(r)
	if msg != "" {
		s.renderSettings(w, r, http.StatusBadRequest, "", &settingsData{BikeErr: msg})
		return
	}
	b.ID, b.Retired = old.ID, r.FormValue("retired") != ""
	if err := s.store.UpdateBike(r.Context(), &b); err != nil {
		s.fail(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	http.Redirect(w, r, "/settings?done=bike#bikes", http.StatusSeeOther)
}

func (s *Server) defaultBike(w http.ResponseWriter, r *http.Request) {
	b, ok := s.bikeFromPath(w, r)
	if !ok {
		return
	}
	id := b.ID
	if b.Default || b.Retired {
		id = 0 // the button takes the default away again
	}
	if err := s.store.SetDefaultBike(r.Context(), id); err != nil {
		s.fail(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	http.Redirect(w, r, "/settings?done=bike#bikes", http.StatusSeeOther)
}

func (s *Server) assignBike(w http.ResponseWriter, r *http.Request) {
	b, ok := s.bikeFromPath(w, r)
	if !ok {
		return
	}
	n, err := s.store.AssignBikeToRides(r.Context(), b.ID)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	log.Printf("bike %d given to %d rides", b.ID, n)
	http.Redirect(w, r, fmt.Sprintf("/settings?done=assigned&n=%d#bikes", n), http.StatusSeeOther)
}

func (s *Server) deleteBike(w http.ResponseWriter, r *http.Request) {
	b, ok := s.bikeFromPath(w, r)
	if !ok {
		return
	}
	if err := s.store.DeleteBike(r.Context(), b.ID); err != nil {
		s.fail(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	log.Printf("bike %d deleted", b.ID)
	http.Redirect(w, r, "/settings?done=bike#bikes", http.StatusSeeOther)
}
