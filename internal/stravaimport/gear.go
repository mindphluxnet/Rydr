package stravaimport

import (
	"archive/zip"
	"context"
	"encoding/csv"
	"strings"

	"rydr/internal/store"
	"rydr/internal/track"
)

// gearFile is a bike or a pair of shoes from bikes.csv or shoes.csv: the name
// in the first column, the sports it is Strava's default for in the fourth.
type gearFile struct {
	Name     string
	Defaults []string
}

func readGear(f *zip.File) []gearFile {
	if f == nil {
		return nil
	}
	rc, err := f.Open()
	if err != nil {
		return nil
	}
	defer rc.Close()
	cr := csv.NewReader(rc)
	cr.FieldsPerRecord = -1
	cr.LazyQuotes = true
	recs, _ := cr.ReadAll()
	var out []gearFile
	for i, r := range recs {
		if i == 0 || len(r) == 0 || strings.TrimSpace(r[0]) == "" {
			continue
		}
		g := gearFile{Name: strings.TrimSpace(r[0])}
		if len(r) > 3 {
			for _, d := range strings.FieldsFunc(r[3], func(c rune) bool { return c == ',' || c == '|' }) {
				g.Defaults = append(g.Defaults, strings.ToLower(strings.TrimSpace(d)))
			}
		}
		out = append(out, g)
	}
	return out
}

// rideDefaults are how bikes.csv names the plain ride as a default sport.
var rideDefaults = map[string]bool{"ride": true, "cycling": true, "radfahren": true, "radfahrt": true}

// bikes finds the export's bikes in Rydr by name, case ignored.
type bikes struct {
	st    *store.Store
	ids   map[string]int64 // by lower-case name
	shoes map[string]bool
}

// loadBikes creates the bikes of bikes.csv that Rydr does not have yet. If
// Rydr has no default bike, Strava's default bike for rides becomes it.
func (im *Importer) loadBikes(ctx context.Context, files map[string]*zip.File) (*bikes, error) {
	b := &bikes{st: im.Store, ids: map[string]int64{}, shoes: map[string]bool{}}
	have, err := im.Store.Bikes(ctx)
	if err != nil {
		return nil, err
	}
	for _, x := range have {
		b.ids[strings.ToLower(x.Name)] = x.ID
	}
	for _, s := range readGear(files["shoes.csv"]) {
		b.shoes[strings.ToLower(s.Name)] = true
	}
	def := im.Store.DefaultBike(ctx)
	for _, g := range readGear(files["bikes.csv"]) {
		id, err := b.id(ctx, g.Name, kindOf(g.Defaults))
		if err != nil {
			return nil, err
		}
		for _, d := range g.Defaults {
			if def == 0 && rideDefaults[d] {
				def = id
				if err := im.Store.SetDefaultBike(ctx, id); err != nil {
					return nil, err
				}
			}
		}
	}
	return b, nil
}

// kindOf derives the kind of a bike from the sports it is Strava's default
// for, if they name exactly one kind.
func kindOf(defaults []string) string {
	kind := ""
	for _, d := range defaults {
		s := typeNames[d]
		if rideDefaults[d] {
			s = "Ride"
		}
		switch {
		case s == "" || !store.ValidBikeSport(s):
			continue
		case kind != "" && kind != s:
			return "" // several kinds
		}
		kind = s
	}
	return kind
}

// id returns the bike of that name, creating it with that kind if needed.
func (b *bikes) id(ctx context.Context, name, kind string) (int64, error) {
	key := strings.ToLower(name)
	if id, ok := b.ids[key]; ok {
		return id, nil
	}
	id, err := b.st.CreateBike(ctx, &store.Bike{Name: name, Sport: kind})
	if err != nil {
		return 0, err
	}
	b.ids[key] = id
	return id, nil
}

// assign gives a ride the bike Strava names for it, unless it has one already;
// outdoors it becomes the bike's kind of ride.
// It reports whether it did.
func (b *bikes) assign(ctx context.Context, a *store.Activity, gear string) (bool, error) {
	gear = strings.TrimSpace(gear)
	if gear == "" || a.BikeID != 0 || track.Family(a.Sport) != "ride" || b.shoes[strings.ToLower(gear)] {
		return false, nil
	}
	id, err := b.id(ctx, gear, "")
	if err != nil {
		return false, err
	}
	a.BikeID = id
	return true, b.st.SetActivityBike(ctx, a.ID, id, true)
}
