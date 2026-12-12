package store

import (
	"bytes"
	"compress/zlib"
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"time"

	"rydr/internal/track"
)

// Streams are the per-sample channels of an activity, all of length N.
// Time is seconds since the activity start; missing values are NaN.
type Streams struct {
	N        int
	Channels map[string][]float64
}

// Channel names, in storage order. Lat/lon are stored as float64, the rest as float32.
var channelNames = []string{"time", "lat", "lon", "alt", "dist", "speed", "hr", "cad", "power", "temp"}

func channelValue(s track.Sample, start time.Time, name string) float64 {
	switch name {
	case "time":
		return s.Time.Sub(start).Seconds()
	case "lat":
		return s.Lat
	case "lon":
		return s.Lon
	case "alt":
		return s.Alt
	case "dist":
		return s.Dist
	case "speed":
		return s.Speed
	case "hr":
		return s.HR
	case "cad":
		return s.Cad
	case "power":
		return s.Power
	case "temp":
		return s.Temp
	}
	return math.NaN()
}

const streamMagic = "RYS1"

// EncodeStreams packs samples column by column; channels without any value are left out.
func EncodeStreams(start time.Time, samples []track.Sample) ([]byte, error) {
	var buf bytes.Buffer
	zw := zlib.NewWriter(&buf)
	w := func(v any) { binary.Write(zw, binary.LittleEndian, v) }
	zw.Write([]byte(streamMagic))
	w(uint32(len(samples)))
	for _, name := range channelNames {
		vals := make([]float64, len(samples))
		any := false
		for i, s := range samples {
			vals[i] = channelValue(s, start, name)
			if !math.IsNaN(vals[i]) {
				any = true
			}
		}
		if !any {
			continue
		}
		width := byte(4)
		if name == "lat" || name == "lon" {
			width = 8
		}
		w(byte(len(name)))
		zw.Write([]byte(name))
		w(width)
		if width == 8 {
			w(vals)
		} else {
			f := make([]float32, len(vals))
			for i, v := range vals {
				f[i] = float32(v)
			}
			w(f)
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// DecodeStreams is the inverse of EncodeStreams.
func DecodeStreams(blob []byte) (*Streams, error) {
	zr, err := zlib.NewReader(bytes.NewReader(blob))
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(zr)
	if err != nil {
		return nil, err
	}
	r := bytes.NewReader(data)
	magic := make([]byte, 4)
	if _, err := io.ReadFull(r, magic); err != nil || string(magic) != streamMagic {
		return nil, errors.New("streams: bad header")
	}
	var n uint32
	if err := binary.Read(r, binary.LittleEndian, &n); err != nil {
		return nil, err
	}
	if int(n)*4 > len(data) {
		return nil, errors.New("streams: bad length")
	}
	st := &Streams{N: int(n), Channels: map[string][]float64{}}
	for r.Len() > 0 {
		l, _ := r.ReadByte()
		name := make([]byte, l)
		if _, err := io.ReadFull(r, name); err != nil {
			return nil, err
		}
		width, err := r.ReadByte()
		if err != nil {
			return nil, err
		}
		vals := make([]float64, n)
		switch width {
		case 8:
			err = binary.Read(r, binary.LittleEndian, vals)
		case 4:
			f := make([]float32, n)
			err = binary.Read(r, binary.LittleEndian, f)
			for i, v := range f {
				vals[i] = float64(v)
			}
		default:
			return nil, fmt.Errorf("streams: bad width %d", width)
		}
		if err != nil {
			return nil, err
		}
		st.Channels[string(name)] = vals
	}
	return st, nil
}

// Streams loads the streams of an activity; nil without any.
func (s *Store) Streams(ctx context.Context, id int64) (*Streams, error) {
	var blob []byte
	err := s.DB.QueryRowContext(ctx, "SELECT data FROM streams WHERE activity_id = ?", id).Scan(&blob)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return DecodeStreams(blob)
}
