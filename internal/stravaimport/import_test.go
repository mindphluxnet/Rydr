package stravaimport

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rydr/internal/ingest"
	"rydr/internal/photos"
	"rydr/internal/store"
)

func gpx(start time.Time) []byte {
	var b strings.Builder
	b.WriteString(`<gpx><trk><name>Fahrt am Morgen</name><type>cycling</type><trkseg>`)
	for i := 0; i < 120; i++ {
		fmt.Fprintf(&b, `<trkpt lat="%.6f" lon="8.8"><time>%s</time></trkpt>`, 52+float64(i)*0.00006, start.Add(time.Duration(i)*time.Second).Format(time.RFC3339))
	}
	b.WriteString(`</trkseg></trk></gpx>`)
	return []byte(b.String())
}

func gz(b []byte) []byte {
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	w.Write(b)
	w.Close()
	return buf.Bytes()
}

func photo() []byte {
	var buf bytes.Buffer
	jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 30, 20)), nil)
	return buf.Bytes()
}

// The column layout follows real exports: fixed first columns, the file name at
// 12, duplicated "Distance" (localized, then raw), media, tags last.
const deHeader = `Aktivitäts-ID,Aktivitätsdatum,Name der Aktivität,Aktivitätsart,Aktivitätsbeschreibung,Verstrichene Zeit,Distanz,Max. Herzfrequenz,Relative Leistung,Pendeln,Hinweis zur Privatsphäre für Aktivitäten,Aktivitätsausrüstung,Dateiname,Verstrichene Zeit,Bewegungszeit,Distanz,Höhenzunahme,Medien,Tag`
const enHeader = `Activity ID,Activity Date,Activity Name,Activity Type,Activity Description,Elapsed Time,Distance,Max Heart Rate,Relative Effort,Commute,Activity Private Note,Activity Gear,Filename,Elapsed Time,Moving Time,Distance,Elevation Gain,Media,Tags`

func buildZip(t *testing.T, header string, rows []string, files map[string][]byte) string {
	p := filepath.Join(t.TempDir(), "export.zip")
	f, _ := os.Create(p)
	zw := zip.NewWriter(f)
	w, _ := zw.Create("activities.csv")
	w.Write([]byte(header + "\n" + strings.Join(rows, "\n") + "\n"))
	w, _ = zw.Create("media.csv")
	w.Write([]byte("Medien-Dateiname,Medienunterschrift\nmedia/a.jpg,Am See\n"))
	for name, data := range files {
		w, _ := zw.Create(name)
		w.Write(data)
	}
	zw.Close()
	f.Close()
	return p
}

func newImporter(t *testing.T) (*Importer, *store.Store) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	in := &ingest.Ingester{Store: st, Zone: time.UTC}
	return &Importer{Store: st, Ingest: in, Photos: &photos.Service{Store: st}, Lang: "de"}, st
}

func TestImportGerman(t *testing.T) {
	im, st := newImporter(t)
	ctx := context.Background()
	start := time.Date(2026, 8, 21, 6, 39, 15, 0, time.UTC)

	// The same ride is in Rydr already (uploaded by an app) – it must be linked, not duplicated.
	pre, err := im.Ingest.Import(ctx, gpx(start.Add(24*time.Hour)), ingest.Options{FileName: "app.gpx"})
	if err != nil {
		t.Fatal(err)
	}

	rows := []string{
		`101,"21.08.2026, 06:39:15",Weserrunde,Radfahrt,"Schön, windig",120,"0,71",,,false,Notiz,Rad,activities/101.gpx.gz,120.0,120.0,712.0,5.0,media/a.jpg|media/b.jpg,riding`,
		`102,"22.08.2026, 06:39:15",Zweimal hochgeladen,Virtuelle Radfahrt,,120,"0,71",,,false,,,activities/102.gpx,120.0,120.0,712.0,0.0,,riding|virtual`,
		`103,"23.08.2026, 18:00:00",Krafttraining,Training,,1800,"0,00",,,false,,,,1800.0,1800.0,0.0,0.0,|,workout`,
	}
	files := map[string][]byte{
		"activities/101.gpx.gz": gz(gpx(start)),
		"activities/102.gpx":    gpx(start.Add(24 * time.Hour)),
		"media/a.jpg":           photo(),
		"media/b.jpg":           append(photo(), 0), // different bytes, second photo
		"bikes.csv":             []byte("Fahrradname,Fahrradmarke,Fahrradmodell,Fahrrad-Standardsportarten\nAltes Rad,,,\"\"\nRad,Marke,Modell,Radfahren\nMTB,,,Mountainbike-Fahrt\n"),
	}
	zipPath := buildZip(t, deHeader, rows, files)

	var last Progress
	p, err := im.Run(ctx, zipPath, func(pr Progress) { last = pr })
	if err != nil {
		t.Fatal(err)
	}
	if p.Total != 3 || p.Added != 2 || p.Linked != 1 || p.Failed != 0 || p.Photos != 2 || p.Bikes != 1 || !last.Finished {
		t.Fatalf("%+v", p)
	}

	a, err := st.ActivityByStravaID(ctx, 101)
	if err != nil {
		t.Fatal(err)
	}
	if a.Name != "Weserrunde" || a.Description != "Schön, windig\n\nNotiz" || a.Sport != "Ride" || a.Trainer {
		t.Errorf("101: %q %q %s %v", a.Name, a.Description, a.Sport, a.Trainer)
	}
	bikes, _ := st.Bikes(ctx)
	if len(bikes) != 3 || bikes[2].Name != "Rad" || !bikes[2].Default || a.BikeID != bikes[2].ID || bikes[2].Sport != "Ride" ||
		bikes[1].Name != "MTB" || bikes[1].Sport != "MountainBikeRide" || bikes[0].Sport != "" {
		t.Errorf("bikes %+v, ride on %d", bikes, a.BikeID)
	}
	ps, _ := st.Photos(ctx, a.ID)
	if len(ps) != 2 || ps[0].Caption != "Am See" {
		t.Errorf("photos %d %+v", len(ps), ps)
	}

	linked, err := st.ActivityByStravaID(ctx, 102)
	if err != nil || linked.ID != pre.ID || linked.Name != "Zweimal hochgeladen" || linked.Sport != "VirtualRide" || !linked.Trainer {
		t.Fatalf("102: %+v %v", linked, err)
	}

	manual, err := st.ActivityByStravaID(ctx, 103)
	if err != nil || manual.MovingTime != 1800 || manual.Sport != "Workout" || manual.HasMap() {
		t.Fatalf("103: %+v %v", manual, err)
	}

	if linked.BikeID != 0 {
		t.Error("virtual ride without gear got a bike")
	}

	// Running it again changes nothing, and keeps a bike the user chose.
	st.SetActivityBike(ctx, a.ID, bikes[0].ID, false)
	p, err = im.Run(ctx, zipPath, func(Progress) {})
	if a, _ := st.Activity(ctx, a.ID); a.BikeID != bikes[0].ID {
		t.Error("the user's bike was replaced")
	}
	if err != nil || p.Skipped != 3 || p.Added+p.Linked+p.Photos+p.Bikes != 0 {
		t.Fatalf("second run: %+v %v", p, err)
	}
	_, total, _ := st.Activities(ctx, store.Filter{})
	if total != 3 {
		t.Errorf("%d activities", total)
	}
}

func TestImportEnglishAndUserEdits(t *testing.T) {
	im, st := newImporter(t)
	ctx := context.Background()
	start := time.Date(2026, 3, 1, 15, 0, 0, 0, time.UTC)
	pre, _ := im.Ingest.Import(ctx, gpx(start), ingest.Options{FileName: "app.gpx"})
	// The user renamed it in Rydr: Strava must not overwrite that.
	st.UpdateActivity(ctx, pre.ID, store.ActivityEdit{Name: "Mein Name", Sport: "Ride"})

	rows := []string{`7,"Mar 1, 2026, 3:00:00 PM",Afternoon Ride,Ride,,120,0.71,,,false,,,activities/7.gpx,120.0,120.0,712.0,0.0,,riding`}
	p, err := im.Run(ctx, buildZip(t, enHeader, rows, map[string][]byte{"activities/7.gpx": gpx(start)}), func(Progress) {})
	if err != nil || p.Linked != 1 {
		t.Fatalf("%+v %v", p, err)
	}
	a, _ := st.Activity(ctx, pre.ID)
	if a.Name != "Mein Name" || a.StravaID != 7 {
		t.Errorf("%q %d", a.Name, a.StravaID)
	}
}

func TestNotAnExport(t *testing.T) {
	im, _ := newImporter(t)
	p := filepath.Join(t.TempDir(), "x.zip")
	f, _ := os.Create(p)
	zip.NewWriter(f).Close()
	f.Close()
	if _, err := im.Run(context.Background(), p, func(Progress) {}); err == nil || !strings.Contains(err.Error(), "activities.csv") {
		t.Fatal(err)
	}
}
