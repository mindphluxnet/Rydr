package photos

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"os"
	"path"
	"testing"
	"time"

	"github.com/gen2brain/h265/heic"

	"rydr/internal/store"
)

// testImage is w×h pixels, the left half red, the right half blue.
func testImage(w, h int) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := color.RGBA{220, 0, 0, 255}
			if x >= w/2 {
				c = color.RGBA{0, 0, 220, 255}
			}
			img.Set(x, y, c)
		}
	}
	return img
}

// exifJPEG builds a JPEG of testImage with an EXIF block (see exifTIFF).
func exifJPEG(t *testing.T, w, h, orientation int, date, offset string, lat, lon float64) []byte {
	var enc bytes.Buffer
	if err := jpeg.Encode(&enc, testImage(w, h), nil); err != nil {
		t.Fatal(err)
	}
	app1 := append([]byte("Exif\x00\x00"), exifTIFF(orientation, date, offset, lat, lon)...)
	out := []byte{0xFF, 0xD8, 0xFF, 0xE1, byte((len(app1) + 2) >> 8), byte(len(app1) + 2)}
	out = append(out, app1...)
	return append(out, enc.Bytes()[2:]...)
}

// exifHEIC builds a HEIC of testImage with an Exif item (see exifTIFF).
func exifHEIC(t *testing.T, w, h, orientation int, date, offset string, lat, lon float64) []byte {
	var enc bytes.Buffer
	if err := heic.Encode(&enc, testImage(w, h), heic.EncodeOptions{Quality: 80, Exif: exifTIFF(orientation, date, offset, lat, lon)}); err != nil {
		t.Fatal(err)
	}
	return enc.Bytes()
}

// exifTIFF is an EXIF block: orientation, DateTimeOriginal, OffsetTimeOriginal and GPS.
func exifTIFF(orientation int, date, offset string, lat, lon float64) []byte {
	// TIFF, little endian. Layout: header(8) IFD0 at 8, Exif IFD, GPS IFD, then data.
	type ent struct {
		tag, typ uint16
		count    uint32
		data     []byte
	}
	le := binary.LittleEndian
	rational := func(vals ...float64) []byte {
		b := make([]byte, 8*len(vals))
		for i, v := range vals {
			le.PutUint32(b[8*i:], uint32(math.Round(v*10000)))
			le.PutUint32(b[8*i+4:], 10000)
		}
		return b
	}
	dms := func(v float64) []byte {
		v = math.Abs(v)
		d := math.Floor(v)
		m := math.Floor((v - d) * 60)
		return rational(d, m, (v-d-m/60)*3600)
	}
	short := func(v int) []byte { b := make([]byte, 2); le.PutUint16(b, uint16(v)); return b }
	long := func(v int) []byte { b := make([]byte, 4); le.PutUint32(b, uint32(v)); return b }
	ascii := func(s string) []byte { return append([]byte(s), 0) }

	var layout func(ifds [][]ent) []byte
	layout = func(ifds [][]ent) []byte {
		// compute offsets: IFDs back to back, data after all IFDs
		off := 8
		ifdOff := make([]int, len(ifds))
		for i, ifd := range ifds {
			ifdOff[i] = off
			off += 2 + 12*len(ifd) + 4
		}
		// patch pointers: IFD0 entries 0x8769 / 0x8825 point to IFD 1 / 2
		buf := make([]byte, off)
		copy(buf, []byte("II*\x00"))
		le.PutUint32(buf[4:], 8)
		var data []byte
		for i, ifd := range ifds {
			p := ifdOff[i]
			le.PutUint16(buf[p:], uint16(len(ifd)))
			for j, e := range ifd {
				q := p + 2 + 12*j
				le.PutUint16(buf[q:], e.tag)
				le.PutUint16(buf[q+2:], e.typ)
				le.PutUint32(buf[q+4:], e.count)
				d := e.data
				if e.tag == 0x8769 {
					d = long(ifdOff[1])
				}
				if e.tag == 0x8825 {
					d = long(ifdOff[2])
				}
				if len(d) <= 4 {
					copy(buf[q+8:], d)
				} else {
					le.PutUint32(buf[q+8:], uint32(off+len(data)))
					data = append(data, d...)
				}
			}
		}
		return append(buf, data...)
	}
	latRef, lonRef := "N", "E"
	if lat < 0 {
		latRef = "S"
	}
	if lon < 0 {
		lonRef = "W"
	}
	return layout([][]ent{
		{{0x0112, 3, 1, short(orientation)}, {0x8769, 4, 1, nil}, {0x8825, 4, 1, nil}},
		{{0x9003, 2, uint32(len(date) + 1), ascii(date)}, {0x9011, 2, uint32(len(offset) + 1), ascii(offset)}},
		{{1, 2, 2, ascii(latRef)}, {2, 5, 3, dms(lat)}, {3, 2, 2, ascii(lonRef)}, {4, 5, 3, dms(lon)}},
	})
}

func TestReadExif(t *testing.T) {
	b := exifJPEG(t, 40, 20, 6, "2026:06:01 18:30:05", "+02:00", 52.0123, -8.5)
	e := ReadExif(b)
	if e.Orientation != 6 || !e.HasOffset {
		t.Fatalf("%+v", e)
	}
	if !e.Taken.UTC().Equal(time.Date(2026, 6, 1, 16, 30, 5, 0, time.UTC)) {
		t.Errorf("taken %v", e.Taken)
	}
	if math.Abs(e.Lat-52.0123) > 1e-4 || math.Abs(e.Lon+8.5) > 1e-4 {
		t.Errorf("position %v %v", e.Lat, e.Lon)
	}
	if e := ReadExif([]byte{0xFF, 0xD8, 0xFF, 0xD9}); e.Orientation != 0 || !math.IsNaN(e.Lat) {
		t.Errorf("no exif: %+v", e)
	}
}

func TestAddPhoto(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	a := &store.Activity{Start: time.Date(2026, 6, 1, 16, 0, 0, 0, time.UTC), UTCOffset: 7200, Sport: "Ride", Name: "x", Source: "test"}
	a.Summary.ElapsedTime = 3600
	if _, err := st.InsertActivity(ctx, a, nil, nil); err != nil {
		t.Fatal(err)
	}
	svc := &Service{Store: st}
	data := exifJPEG(t, 2400, 1200, 6, "2026:06:01 18:30:05", "+02:00", 52.0123, 8.5)
	p, dup, err := svc.Add(ctx, a, data, " Gipfel ")
	if err != nil || dup {
		t.Fatal(err, dup)
	}
	// Orientation 6: stored upright, i.e. portrait.
	if p.Width != 1200 || p.Height != 2400 || p.Caption != "Gipfel" || !p.HasPos() {
		t.Fatalf("%+v", p)
	}
	f, _ := os.Open(st.Path(Variant(p.FilePath, Large)))
	img, err := jpeg.Decode(f)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != 800 || b.Dy() != 1600 {
		t.Fatalf("large %v", b)
	}
	// Rotated 90° clockwise: the left (red) half of the original is now on top.
	if r, _, bl, _ := img.At(400, 100).RGBA(); r < bl {
		t.Error("rotation wrong: top is not red")
	}
	if _, dup, _ := svc.Add(ctx, a, data, ""); !dup {
		t.Error("same photo added twice")
	}
	if _, _, err := svc.Add(ctx, a, []byte("\x00\x00\x00\x18ftypheic...."), ""); !errors.Is(err, ErrNotImage) {
		t.Errorf("broken heic: %v", err)
	}
	if err := svc.Delete(ctx, p); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(st.Path(Variant(p.FilePath, Thumb))); !os.IsNotExist(err) {
		t.Error("thumbnail not removed")
	}
}

func TestAddHEIC(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	a := &store.Activity{Start: time.Date(2026, 6, 1, 16, 0, 0, 0, time.UTC), UTCOffset: 7200, Sport: "Ride", Name: "x", Source: "test"}
	a.Summary.ElapsedTime = 3600
	if _, err := st.InsertActivity(ctx, a, nil, nil); err != nil {
		t.Fatal(err)
	}
	svc := &Service{Store: st}
	// The Exif orientation of a HEIC only repeats the container's own: the
	// picture must not be turned by it.
	data := exifHEIC(t, 640, 320, 6, "2026:06:01 18:30:05", "+02:00", 52.0123, 8.5)
	p, _, err := svc.Add(ctx, a, data, "")
	if err != nil {
		t.Fatal(err)
	}
	if p.Width != 640 || p.Height != 320 || !p.HasPos() || math.Abs(p.Lat-52.0123) > 1e-4 {
		t.Fatalf("%+v", p)
	}
	if !p.TakenAt.Equal(time.Date(2026, 6, 1, 16, 30, 5, 0, time.UTC)) {
		t.Errorf("taken %v", p.TakenAt)
	}
	if path.Ext(p.FilePath) != ".heic" {
		t.Errorf("original stored as %s", p.FilePath)
	}
	f, _ := os.Open(st.Path(Variant(p.FilePath, Thumb)))
	img, err := jpeg.Decode(f)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != 480 || b.Dy() != 240 {
		t.Fatalf("thumbnail %v", b)
	}
	if r, _, bl, _ := img.At(60, 120).RGBA(); r < bl {
		t.Error("left is not red")
	}
}

func TestMatch(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	add := func(start time.Time, offset int, secs float64) *store.Activity {
		a := &store.Activity{Start: start, UTCOffset: offset, Sport: "Ride", Name: "x", Source: "test"}
		a.Summary.ElapsedTime = secs
		id, err := st.InsertActivity(ctx, a, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		a.ID = id
		return a
	}
	morning := add(time.Date(2026, 6, 1, 6, 0, 0, 0, time.UTC), 7200, 3600)  // 08:00–09:00 local
	evening := add(time.Date(2026, 6, 1, 16, 0, 0, 0, time.UTC), 7200, 7200) // 18:00–20:00 local
	svc := &Service{Store: st}
	for _, c := range []struct {
		date, offset string
		want         *store.Activity
	}{
		{"2026:06:01 18:30:05", "+02:00", evening},
		{"2026:06:01 18:30:05", "", evening}, // no zone: the activity's local time
		{"2026:06:01 20:25:00", "+02:00", evening},
		{"2026:06:01 07:45:00", "", morning},
		{"2026:06:01 13:00:00", "+02:00", nil},
		{"2026:06:02 18:30:05", "+02:00", nil},
	} {
		a, err := svc.Match(ctx, exifJPEG(t, 40, 30, 1, c.date, c.offset, math.NaN(), math.NaN()))
		switch {
		case c.want == nil && !errors.Is(err, ErrNoMatch):
			t.Errorf("%s %s: want no match, got %v %v", c.date, c.offset, a, err)
		case c.want != nil && (err != nil || a.ID != c.want.ID):
			t.Errorf("%s %s: want %d, got %v %v", c.date, c.offset, c.want.ID, a, err)
		}
	}
	if _, err := svc.Match(ctx, []byte("nope")); !errors.Is(err, ErrNotImage) {
		t.Errorf("not an image: %v", err)
	}
}
