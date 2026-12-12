package ingest

import (
	"testing"

	"rydr/internal/formats"
	"rydr/internal/i18n"
)

func TestErrorTextTranslated(t *testing.T) {
	for _, e := range fileErrors {
		if i18n.T("de", e.text) == e.text {
			t.Errorf("no German text for %q", e.text)
		}
	}
}

func TestErrorTextPlannedRoute(t *testing.T) {
	route := `<?xml version="1.0"?><gpx version="1.1"><trk><trkseg>
<trkpt lat="50.0" lon="8.0"/><trkpt lat="50.001" lon="8.001"/></trkseg></trk></gpx>`
	_, _, _, err := formats.Decode([]byte(route), "route.gpx")
	if err == nil {
		t.Fatal("a route without times was accepted")
	}
	if got, want := ErrorText("de", err), "Die Spur hat keine Zeiten: Das ist eine geplante Route, keine Aktivität."; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
