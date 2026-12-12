package fit

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"testing"
	"time"
)

// builder writes minimal FIT files for tests.
type builder struct{ body bytes.Buffer }

func (b *builder) define(local byte, global uint16, fields [][3]byte) {
	b.body.WriteByte(0x40 | local)
	b.body.Write([]byte{0, 0})
	binary.Write(&b.body, binary.LittleEndian, global)
	b.body.WriteByte(byte(len(fields)))
	for _, f := range fields {
		b.body.Write(f[:])
	}
}

func (b *builder) data(local byte, vals ...any) {
	b.body.WriteByte(local)
	for _, v := range vals {
		binary.Write(&b.body, binary.LittleEndian, v)
	}
}

func (b *builder) bytes() []byte {
	var out bytes.Buffer
	out.Write([]byte{14, 0x20, 0, 0})
	binary.Write(&out, binary.LittleEndian, uint32(b.body.Len()))
	out.WriteString(".FIT")
	out.Write([]byte{0, 0})
	out.Write(b.body.Bytes())
	out.Write([]byte{0, 0})
	return out.Bytes()
}

func TestDecodeSynthetic(t *testing.T) {
	start := time.Date(2026, 5, 4, 7, 0, 0, 0, time.UTC)
	ts := uint32(start.Unix() - fitEpoch)
	var b builder
	b.define(0, msgFileID, [][3]byte{{0, 1, 0x00}, {1, 2, 0x84}, {2, 2, 0x84}})
	b.data(0, uint8(4), uint16(1), uint16(3121))
	// record: timestamp, lat, lon, enhanced_altitude, distance, enhanced_speed, heart_rate, power
	b.define(1, msgRecord, [][3]byte{{253, 4, 0x86}, {0, 4, 0x85}, {1, 4, 0x85}, {78, 4, 0x86}, {5, 4, 0x86}, {73, 4, 0x86}, {3, 1, 0x02}, {7, 2, 0x84}})
	for i := 0; i < 120; i++ {
		lat := semi(52.0)
		lon := semi(8.8 + float64(i)*0.0001)
		alt := uint32((100 + float64(i)/10 + 500) * 5)
		b.data(1, ts+uint32(i), lat, lon, alt, uint32(i*700), uint32(7000), uint8(130), uint16(200))
	}
	// one record with a compressed timestamp header (local 1, offset = next second)
	next := ts + 120
	b.body.WriteByte(0x80 | 1<<5 | byte(next&0x1f))
	binary.Write(&b.body, binary.LittleEndian, uint32(0xffffffff)) // timestamp field invalid, header wins
	binary.Write(&b.body, binary.LittleEndian, semi(52.0))
	binary.Write(&b.body, binary.LittleEndian, semi(8.8+0.012))
	binary.Write(&b.body, binary.LittleEndian, uint32((112+500)*5))
	binary.Write(&b.body, binary.LittleEndian, uint32(120*700))
	binary.Write(&b.body, binary.LittleEndian, uint32(7000))
	b.body.WriteByte(131)
	binary.Write(&b.body, binary.LittleEndian, uint16(210))
	// session: start_time, sport, sub_sport, total_elapsed, total_timer, total_distance, total_ascent
	b.define(2, msgSession, [][3]byte{{2, 4, 0x86}, {5, 1, 0x00}, {6, 1, 0x00}, {7, 4, 0x86}, {8, 4, 0x86}, {9, 4, 0x86}, {22, 2, 0x84}})
	b.data(2, ts, uint8(2), uint8(0), uint32(121000), uint32(121000), uint32(84000), uint16(12))
	// activity: timestamp, local_timestamp (UTC+2)
	b.define(3, msgActivity, [][3]byte{{253, 4, 0x86}, {5, 4, 0x86}})
	b.data(3, ts+121, ts+121+7200)

	a, err := Decode(b.bytes())
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Samples) != 121 {
		t.Fatalf("samples = %d, want 121", len(a.Samples))
	}
	last := a.Samples[120]
	if !last.Time.Equal(start.Add(120 * time.Second)) {
		t.Errorf("compressed timestamp = %v", last.Time)
	}
	if last.HR != 131 || last.Power != 210 {
		t.Errorf("last sample hr/power = %v/%v", last.HR, last.Power)
	}
	if math.Abs(a.Samples[0].Lat-52) > 1e-6 || math.Abs(a.Samples[0].Alt-100) > 0.01 {
		t.Errorf("first sample lat/alt = %v/%v", a.Samples[0].Lat, a.Samples[0].Alt)
	}
	if a.Sport != "Ride" || a.Trainer {
		t.Errorf("sport = %s trainer = %v", a.Sport, a.Trainer)
	}
	if a.UTCOffset == nil || *a.UTCOffset != 7200 {
		t.Errorf("utc offset = %v", a.UTCOffset)
	}
	if a.Device != "Garmin (3121)" {
		t.Errorf("device = %q", a.Device)
	}
	s := a.Summarize()
	if s.Distance != 840 || s.Ascent != 12 {
		t.Errorf("distance/ascent = %v/%v", s.Distance, s.Ascent)
	}
	if math.Abs(s.AvgPower-200) > 1 || s.MaxPower != 210 {
		t.Errorf("avg/max power = %v/%v", s.AvgPower, s.MaxPower)
	}
	if math.Abs(s.MovingTime-120) > 0.5 {
		t.Errorf("moving time = %v", s.MovingTime)
	}
}

func TestRejectsGarbage(t *testing.T) {
	if _, err := Decode([]byte("<gpx></gpx> not a fit file")); err == nil {
		t.Fatal("expected error")
	}
}

// TestRealFile decodes a real recording if RYDR_FIT is set (kept out of the repo).
func TestRealFile(t *testing.T) {
	path := os.Getenv("RYDR_FIT")
	if path == "" {
		t.Skip("RYDR_FIT not set")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	a, err := Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	s := a.Summarize()
	off := "none"
	if a.UTCOffset != nil {
		off = time.Duration(*a.UTCOffset * int(time.Second)).String()
	}
	t.Logf("start %v offset %s sport %s trainer %v device %q name %q samples %d laps %d",
		a.Start, off, a.Sport, a.Trainer, a.Device, a.Name, len(a.Samples), len(a.Laps))
	t.Logf("totals %+v", a.Totals)
	t.Logf("summary %+v", s)
}

func semi(deg float64) int32 { return int32(deg / semicircle) }
