// Package fit decodes activity files in the Garmin FIT format: the messages
// Rydr needs (file_id, record, lap, session, sport, activity) and nothing else.
// Unknown messages and developer fields are skipped.
package fit

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"time"

	"rydr/internal/track"
)

// fitEpoch is 1989-12-31T00:00:00Z, the zero of FIT timestamps.
const fitEpoch = 631065600

// Message numbers.
const (
	msgFileID   = 0
	msgSport    = 12
	msgSession  = 18
	msgLap      = 19
	msgRecord   = 20
	msgActivity = 34
)

type fieldDef struct {
	num, size, base byte
}

type definition struct {
	global   uint16
	big      bool
	fields   []fieldDef
	devBytes int
}

// value is a decoded field: numeric values as float64 (NaN if invalid), strings separately.
type message struct {
	num    uint16
	values map[byte]float64
	strs   map[byte]string
}

func (m *message) get(n byte) float64 {
	if v, ok := m.values[n]; ok {
		return v
	}
	return math.NaN()
}

// Decode parses a FIT file. Chained files are read one after another.
func Decode(data []byte) (*track.Activity, error) {
	d := &decoder{act: &track.Activity{Totals: track.EmptyTotals()}, sport: math.NaN(), subSport: math.NaN()}
	for len(data) > 0 {
		n, err := d.file(data)
		if err != nil {
			if len(d.act.Samples) > 0 {
				break // keep what we have from a truncated file
			}
			return nil, err
		}
		data = data[n:]
		if len(data) < 12 {
			break
		}
	}
	return d.finish()
}

type decoder struct {
	act      *track.Activity
	defs     [16]*definition
	lastTS   uint32
	sport    float64
	subSport float64
	manuf    float64
	product  float64
	prodName string
	sessions int
}

// Errors a FIT file can fail with.
var (
	ErrNotFIT     = errors.New("fit: not a FIT file")
	ErrDamaged    = errors.New("fit: damaged file")
	ErrNoActivity = errors.New("fit: no activity data in file")
)

// file reads one FIT file (header, records, CRC) and returns its length.
func (d *decoder) file(b []byte) (int, error) {
	if len(b) < 12 {
		return 0, ErrNotFIT
	}
	hlen := int(b[0])
	if hlen < 12 || len(b) < hlen || string(b[8:12]) != ".FIT" {
		return 0, ErrNotFIT
	}
	size := int(binary.LittleEndian.Uint32(b[4:8]))
	end := hlen + size
	if end > len(b) {
		end = len(b) // truncated: read what is there
	}
	p := hlen
	for p < end {
		h := b[p]
		p++
		if h&0x80 != 0 { // compressed timestamp header
			local := (h >> 5) & 0x03
			offset := uint32(h & 0x1f)
			ts := d.lastTS&^0x1f | offset
			if offset < d.lastTS&0x1f {
				ts += 0x20
			}
			d.lastTS = ts
			n, err := d.data(b[p:end], local, ts)
			if err != nil {
				return 0, err
			}
			p += n
			continue
		}
		local := h & 0x0f
		if h&0x40 != 0 {
			n, err := d.definition(b[p:end], local, h&0x20 != 0)
			if err != nil {
				return 0, err
			}
			p += n
		} else {
			n, err := d.data(b[p:end], local, 0)
			if err != nil {
				return 0, err
			}
			p += n
		}
	}
	return min(len(b), hlen+size+2), nil
}

func (d *decoder) definition(b []byte, local byte, dev bool) (int, error) {
	if len(b) < 5 {
		return 0, fmt.Errorf("%w: truncated definition", ErrDamaged)
	}
	def := &definition{big: b[1] == 1}
	if def.big {
		def.global = binary.BigEndian.Uint16(b[2:4])
	} else {
		def.global = binary.LittleEndian.Uint16(b[2:4])
	}
	nf := int(b[4])
	p := 5
	if len(b) < p+3*nf {
		return 0, fmt.Errorf("%w: truncated definition", ErrDamaged)
	}
	for i := 0; i < nf; i++ {
		def.fields = append(def.fields, fieldDef{b[p], b[p+1], b[p+2]})
		p += 3
	}
	if dev {
		if len(b) < p+1 {
			return 0, fmt.Errorf("%w: truncated definition", ErrDamaged)
		}
		nd := int(b[p])
		p++
		if len(b) < p+3*nd {
			return 0, fmt.Errorf("%w: truncated definition", ErrDamaged)
		}
		for i := 0; i < nd; i++ {
			def.devBytes += int(b[p+1])
			p += 3
		}
	}
	d.defs[local] = def
	return p, nil
}

func (d *decoder) data(b []byte, local byte, ts uint32) (int, error) {
	def := d.defs[local]
	if def == nil {
		return 0, fmt.Errorf("%w: data for undefined local message %d", ErrDamaged, local)
	}
	m := message{num: def.global, values: map[byte]float64{}}
	p := 0
	for _, f := range def.fields {
		if len(b) < p+int(f.size) {
			return 0, fmt.Errorf("%w: truncated data message", ErrDamaged)
		}
		raw := b[p : p+int(f.size)]
		p += int(f.size)
		if f.base&0x1f == 0x07 { // string
			if m.strs == nil {
				m.strs = map[byte]string{}
			}
			m.strs[f.num] = cString(raw)
			continue
		}
		m.values[f.num] = decodeNumber(raw, f.base, def.big)
	}
	if len(b) < p+def.devBytes {
		return 0, fmt.Errorf("%w: truncated developer data", ErrDamaged)
	}
	p += def.devBytes
	if v, ok := m.values[253]; ok && !math.IsNaN(v) {
		d.lastTS = uint32(v)
	} else if ts != 0 {
		m.values[253] = float64(ts)
	}
	d.handle(&m)
	return p, nil
}

func cString(b []byte) string {
	for i, c := range b {
		if c == 0 {
			return string(b[:i])
		}
	}
	return string(b)
}

// decodeNumber reads the first element of a field and maps FIT invalid values to NaN.
func decodeNumber(raw []byte, base byte, big bool) float64 {
	var bo binary.ByteOrder = binary.LittleEndian
	if big {
		bo = binary.BigEndian
	}
	switch base & 0x1f {
	case 0x00, 0x02, 0x0a, 0x0d: // enum, uint8, uint8z, byte
		v := raw[0]
		if (v == 0xff && base&0x1f != 0x0a) || (v == 0 && base&0x1f == 0x0a) {
			return math.NaN()
		}
		return float64(v)
	case 0x01: // sint8
		if raw[0] == 0x7f {
			return math.NaN()
		}
		return float64(int8(raw[0]))
	case 0x03: // sint16
		if len(raw) < 2 {
			return math.NaN()
		}
		v := bo.Uint16(raw)
		if v == 0x7fff {
			return math.NaN()
		}
		return float64(int16(v))
	case 0x04, 0x0b: // uint16, uint16z
		if len(raw) < 2 {
			return math.NaN()
		}
		v := bo.Uint16(raw)
		if (v == 0xffff && base&0x1f == 0x04) || (v == 0 && base&0x1f == 0x0b) {
			return math.NaN()
		}
		return float64(v)
	case 0x05: // sint32
		if len(raw) < 4 {
			return math.NaN()
		}
		v := bo.Uint32(raw)
		if v == 0x7fffffff {
			return math.NaN()
		}
		return float64(int32(v))
	case 0x06, 0x0c: // uint32, uint32z
		if len(raw) < 4 {
			return math.NaN()
		}
		v := bo.Uint32(raw)
		if (v == 0xffffffff && base&0x1f == 0x06) || (v == 0 && base&0x1f == 0x0c) {
			return math.NaN()
		}
		return float64(v)
	case 0x08: // float32
		if len(raw) < 4 {
			return math.NaN()
		}
		v := bo.Uint32(raw)
		if v == 0xffffffff {
			return math.NaN()
		}
		return float64(math.Float32frombits(v))
	case 0x09: // float64
		if len(raw) < 8 {
			return math.NaN()
		}
		v := bo.Uint64(raw)
		if v == 0xffffffffffffffff {
			return math.NaN()
		}
		return math.Float64frombits(v)
	case 0x0e, 0x0f, 0x10: // sint64, uint64, uint64z
		if len(raw) < 8 {
			return math.NaN()
		}
		v := bo.Uint64(raw)
		if v == 0xffffffffffffffff || v == 0x7fffffffffffffff || (v == 0 && base&0x1f == 0x10) {
			return math.NaN()
		}
		if base&0x1f == 0x0e {
			return float64(int64(v))
		}
		return float64(v)
	}
	return math.NaN()
}

func fitTime(v float64) time.Time {
	return time.Unix(int64(v)+fitEpoch, 0).UTC()
}
