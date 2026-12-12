package photos

import (
	"encoding/binary"
	"math"
	"strings"
	"time"
)

// Exif holds the few EXIF values Rydr uses.
type Exif struct {
	Orientation int       // 1–8, 0 if unknown
	Taken       time.Time // as recorded; zone is the recorded offset, else UTC with HasOffset false
	HasOffset   bool
	Lat, Lon    float64 // NaN if missing
}

// ReadExif extracts orientation, capture time and GPS position from a JPEG.
// Anything malformed is ignored; the zero value plus NaN positions comes back.
func ReadExif(jpeg []byte) Exif {
	return readTIFF(findExif(jpeg))
}

// readTIFF reads the values from an Exif TIFF block (as in a JPEG's APP1
// segment or a HEIC's Exif item).
func readTIFF(tiff []byte) Exif {
	e := Exif{Lat: math.NaN(), Lon: math.NaN()}
	if len(tiff) < 8 {
		return e
	}
	var bo binary.ByteOrder
	switch string(tiff[:2]) {
	case "II":
		bo = binary.LittleEndian
	case "MM":
		bo = binary.BigEndian
	default:
		return e
	}
	r := &tiffReader{b: tiff, bo: bo}
	ifd0 := r.ifd(int(bo.Uint32(tiff[4:8])))
	if v, ok := ifd0[0x0112]; ok {
		e.Orientation = int(r.short(v))
	}
	var date, offset string
	if p, ok := ifd0[0x8769]; ok {
		sub := r.ifd(int(r.long(p)))
		if v, ok := sub[0x9003]; ok {
			date = r.ascii(v)
		}
		if v, ok := sub[0x9011]; ok {
			offset = r.ascii(v)
		}
	}
	if date == "" {
		if v, ok := ifd0[0x0132]; ok {
			date = r.ascii(v)
		}
	}
	if t, err := time.Parse("2006:01:02 15:04:05", strings.TrimSpace(date)); err == nil {
		e.Taken = t
		if o, err := time.Parse("-07:00", strings.TrimSpace(offset)); err == nil {
			_, sec := o.Zone()
			e.Taken = time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), 0, time.FixedZone("", sec))
			e.HasOffset = true
		}
	}
	if p, ok := ifd0[0x8825]; ok {
		gps := r.ifd(int(r.long(p)))
		lat, lon := r.degrees(gps[2]), r.degrees(gps[4])
		if strings.HasPrefix(r.ascii(gps[1]), "S") {
			lat = -lat
		}
		if strings.HasPrefix(r.ascii(gps[3]), "W") {
			lon = -lon
		}
		if !math.IsNaN(lat) && !math.IsNaN(lon) && (lat != 0 || lon != 0) && math.Abs(lat) <= 90 && math.Abs(lon) <= 180 {
			e.Lat, e.Lon = lat, lon
		}
	}
	return e
}

// findExif returns the TIFF block of the APP1 Exif segment.
func findExif(b []byte) []byte {
	if len(b) < 4 || b[0] != 0xFF || b[1] != 0xD8 {
		return nil
	}
	p := 2
	for p+4 <= len(b) {
		if b[p] != 0xFF {
			return nil
		}
		marker := b[p+1]
		if marker == 0xDA || marker == 0xD9 { // start of scan / end: no more metadata
			return nil
		}
		l := int(binary.BigEndian.Uint16(b[p+2 : p+4]))
		if l < 2 || p+2+l > len(b) {
			return nil
		}
		seg := b[p+4 : p+2+l]
		if marker == 0xE1 && len(seg) > 6 && string(seg[:6]) == "Exif\x00\x00" {
			return seg[6:]
		}
		p += 2 + l
	}
	return nil
}

// entry is a raw IFD entry: type, count and the 4-byte value/offset field.
type entry struct {
	typ   uint16
	count uint32
	value []byte
}

type tiffReader struct {
	b  []byte
	bo binary.ByteOrder
}

func (r *tiffReader) ifd(off int) map[uint16]entry {
	out := map[uint16]entry{}
	if off < 8 || off+2 > len(r.b) {
		return out
	}
	n := int(r.bo.Uint16(r.b[off:]))
	for i := 0; i < n && i < 512; i++ {
		p := off + 2 + 12*i
		if p+12 > len(r.b) {
			break
		}
		out[r.bo.Uint16(r.b[p:])] = entry{r.bo.Uint16(r.b[p+2:]), r.bo.Uint32(r.b[p+4:]), r.b[p+8 : p+12]}
	}
	return out
}

var typeSize = map[uint16]int{1: 1, 2: 1, 3: 2, 4: 4, 5: 8, 7: 1, 9: 4, 10: 8}

// data returns the bytes of an entry's value, inline or at its offset.
func (r *tiffReader) data(e entry) []byte {
	size := typeSize[e.typ] * int(e.count)
	if size <= 0 || e.count > 1<<20 {
		return nil
	}
	if size <= 4 {
		return e.value[:size]
	}
	off := int(r.bo.Uint32(e.value))
	if off < 0 || off+size > len(r.b) {
		return nil
	}
	return r.b[off : off+size]
}

func (r *tiffReader) short(e entry) uint16 {
	if d := r.data(e); len(d) >= 2 && e.typ == 3 {
		return r.bo.Uint16(d)
	}
	return 0
}

func (r *tiffReader) long(e entry) uint32 {
	d := r.data(e)
	switch {
	case e.typ == 4 && len(d) >= 4:
		return r.bo.Uint32(d)
	case e.typ == 3 && len(d) >= 2:
		return uint32(r.bo.Uint16(d))
	}
	return 0
}

func (r *tiffReader) ascii(e entry) string {
	if e.typ != 2 {
		return ""
	}
	return strings.TrimRight(string(r.data(e)), "\x00 ")
}

// degrees reads three rationals (degrees, minutes, seconds).
func (r *tiffReader) degrees(e entry) float64 {
	d := r.data(e)
	if e.typ != 5 || len(d) < 24 {
		return math.NaN()
	}
	v := 0.0
	for i, div := range []float64{1, 60, 3600} {
		num, den := r.bo.Uint32(d[8*i:]), r.bo.Uint32(d[8*i+4:])
		if den == 0 {
			if num == 0 {
				continue
			}
			return math.NaN()
		}
		v += float64(num) / float64(den) / div
	}
	return v
}
