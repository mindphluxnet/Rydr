package formats

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func sampleGPX(n int) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<gpx creator="StravaGPX" version="1.1" xmlns="http://www.topografix.com/GPX/1/1" xmlns:gpxtpx="http://www.garmin.com/xmlschemas/TrackPointExtension/v1">
 <trk><name>Morning Ride</name><type>cycling</type><trkseg>`)
	t0 := time.Date(2026, 5, 4, 7, 0, 0, 0, time.UTC)
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, `<trkpt lat="%.7f" lon="8.8"><ele>%.1f</ele><time>%s</time>
<extensions><power>%d</power><gpxtpx:TrackPointExtension><gpxtpx:hr>%d</gpxtpx:hr><gpxtpx:cad>80</gpxtpx:cad><gpxtpx:atemp>17</gpxtpx:atemp></gpxtpx:TrackPointExtension></extensions></trkpt>`,
			52+float64(i)*0.00005, 100+float64(i)/10, t0.Add(time.Duration(i)*time.Second).Format(time.RFC3339), 180, 120+i%10)
	}
	b.WriteString(`</trkseg></trk></gpx>`)
	return b.String()
}

func TestGPX(t *testing.T) {
	a, format, _, err := Decode([]byte(sampleGPX(300)), "")
	if err != nil || format != "gpx" {
		t.Fatal(format, err)
	}
	if a.Sport != "Ride" || a.Name != "Morning Ride" || len(a.Samples) != 300 {
		t.Fatalf("sport %s name %q samples %d", a.Sport, a.Name, len(a.Samples))
	}
	s := a.Summarize()
	// 299 steps of 0.00005° latitude ≈ 5.56 m each
	if math.Abs(s.Distance-1662) > 5 {
		t.Errorf("distance %v", s.Distance)
	}
	if math.Abs(s.AvgPower-180) > 0.5 || s.MaxHR != 129 || math.Abs(s.AvgTemp-17) > 0.01 {
		t.Errorf("power %v maxhr %v temp %v", s.AvgPower, s.MaxHR, s.AvgTemp)
	}
	if math.Abs(s.Ascent-29.9) > 3 {
		t.Errorf("ascent %v", s.Ascent)
	}
}

func TestGPXRouteRejected(t *testing.T) {
	_, _, _, err := Decode([]byte(`<gpx><rte><rtept lat="52" lon="8"/><rtept lat="52.1" lon="8"/></rte></gpx>`), "")
	if err == nil || !strings.Contains(err.Error(), "route") {
		t.Fatal(err)
	}
}

// Hausrunde's TCX layout.
const sampleTCX = `
<?xml version="1.0" encoding="UTF-8"?>
<TrainingCenterDatabase xmlns="http://www.garmin.com/xmlschemas/TrainingCenterDatabase/v2" xmlns:ns3="http://www.garmin.com/xmlschemas/ActivityExtension/v2">
<Activities><Activity Sport="Biking"><Id>2026-11-27T12:22:00Z</Id>
<Lap StartTime="2026-11-27T12:22:00Z"><TotalTimeSeconds>3</TotalTimeSeconds>
<DistanceMeters>20.0</DistanceMeters><Calories>12</Calories>
<Intensity>Active</Intensity><TriggerMethod>Manual</TriggerMethod><Track>
<Trackpoint><Time>2026-11-27T12:22:00Z</Time><DistanceMeters>0.0</DistanceMeters><HeartRateBpm><Value>110</Value></HeartRateBpm><Cadence>0</Cadence><Extensions><ns3:TPX><ns3:Speed>6.50</ns3:Speed><ns3:Watts>150</ns3:Watts></ns3:TPX></Extensions></Trackpoint>
<Trackpoint><Time>2026-11-27T12:22:01Z</Time><DistanceMeters>6.5</DistanceMeters><HeartRateBpm><Value>112</Value></HeartRateBpm><Cadence>0</Cadence><Extensions><ns3:TPX><ns3:Speed>6.60</ns3:Speed><ns3:Watts>160</ns3:Watts></ns3:TPX></Extensions></Trackpoint>
<Trackpoint><Time>2026-11-27T12:22:02Z</Time><DistanceMeters>13.2</DistanceMeters><HeartRateBpm><Value>114</Value></HeartRateBpm><Cadence>0</Cadence><Extensions><ns3:TPX><ns3:Speed>6.70</ns3:Speed><ns3:Watts>170</ns3:Watts></ns3:TPX></Extensions></Trackpoint>
<Trackpoint><Time>2026-11-27T12:22:03Z</Time><DistanceMeters>20.0</DistanceMeters><HeartRateBpm><Value>116</Value></HeartRateBpm><Cadence>0</Cadence><Extensions><ns3:TPX><ns3:Speed>6.80</ns3:Speed><ns3:Watts>180</ns3:Watts></ns3:TPX></Extensions></Trackpoint>
</Track></Lap></Activity></Activities></TrainingCenterDatabase>`

func TestTCXGzip(t *testing.T) {
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	w.Write([]byte(sampleTCX))
	w.Close()
	a, format, raw, err := Decode(buf.Bytes(), "ride.tcx.gz")
	if err != nil || format != "tcx" || string(raw) != sampleTCX {
		t.Fatal(format, err)
	}
	if a.Sport != "Ride" || !a.Trainer || len(a.Samples) != 4 || len(a.Laps) != 1 {
		t.Fatalf("sport %s trainer %v samples %d laps %d", a.Sport, a.Trainer, len(a.Samples), len(a.Laps))
	}
	s := a.Summarize()
	if s.Distance != 20 || s.MovingTime != 3 || s.Calories != 12 || s.MaxPower != 180 {
		t.Errorf("%+v", s)
	}
	if !math.IsNaN(s.AvgCadence) {
		t.Errorf("zero cadence should be missing, got %v", s.AvgCadence)
	}
}

func TestUnknown(t *testing.T) {
	if _, _, _, err := Decode([]byte("hello"), "x.txt"); err != ErrUnknownFormat {
		t.Fatal(err)
	}
}

// TestRealFiles decodes every file in $RYDR_SAMPLES (kept out of the repo).
func TestRealFiles(t *testing.T) {
	dir := os.Getenv("RYDR_SAMPLES")
	if dir == "" {
		t.Skip("RYDR_SAMPLES not set")
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*"))
	for _, f := range files {
		data, _ := os.ReadFile(f)
		a, format, _, err := Decode(data, f)
		if err != nil {
			t.Logf("%s: %v", filepath.Base(f), err)
			continue
		}
		s := a.Summarize()
		t.Logf("%s [%s] %s %s trainer=%v n=%d dist=%.2fkm moving=%s elapsed=%s up=%.0fm avg=%.1fkm/h max=%.1fkm/h hr=%.0f/%.0f cad=%.0f P=%.0f NP=%.0f",
			filepath.Base(f), format, a.Start.Format(time.RFC3339), a.Sport, a.Trainer, len(a.Samples), s.Distance/1000,
			time.Duration(s.MovingTime)*time.Second, time.Duration(s.ElapsedTime)*time.Second, s.Ascent, s.AvgSpeed*3.6, s.MaxSpeed*3.6,
			s.AvgHR, s.MaxHR, s.AvgCadence, s.AvgPower, s.NP)
	}
}
