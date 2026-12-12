// Package formats detects the file format of an activity upload and decodes it.
package formats

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"strings"

	"rydr/internal/formats/fit"
	"rydr/internal/formats/gpx"
	"rydr/internal/formats/tcx"
	"rydr/internal/track"
)

// MaxFileSize limits decompressed activity files (a long ride is a few MB).
const MaxFileSize = 64 << 20

// ErrTooLarge: the (unpacked) file exceeds MaxFileSize.
var ErrTooLarge = errors.New("file too large")

// ErrDecompress: a .gz file that cannot be unpacked.
var ErrDecompress = errors.New("decompress")

// ErrUnknownFormat is returned for files that are neither FIT, GPX nor TCX.
var ErrUnknownFormat = errors.New("unknown file format (expected FIT, GPX or TCX)")

// Unpack returns the decompressed content if data is gzip-compressed.
func Unpack(data []byte) ([]byte, error) {
	if len(data) < 2 || data[0] != 0x1f || data[1] != 0x8b {
		return data, nil
	}
	r, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	out, err := io.ReadAll(io.LimitReader(r, MaxFileSize+1))
	if err != nil {
		return nil, err
	}
	if len(out) > MaxFileSize {
		return nil, ErrTooLarge
	}
	return out, nil
}

// Detect returns "fit", "gpx" or "tcx" from the content; hint (file name or
// Strava data_type) only decides between equally plausible formats.
func Detect(data []byte, hint string) string {
	if len(data) >= 12 && string(data[8:12]) == ".FIT" {
		return "fit"
	}
	head := strings.ToLower(string(data[:min(len(data), 2048)]))
	switch {
	case strings.Contains(head, "<trainingcenterdatabase"):
		return "tcx"
	case strings.Contains(head, "<gpx"):
		return "gpx"
	}
	hint = strings.ToLower(hint)
	for _, f := range []string{"fit", "tcx", "gpx"} {
		if strings.Contains(hint, f) {
			return f
		}
	}
	return ""
}

// Decode unpacks and parses an activity file. It returns the format and the
// decompressed bytes as well (for hashing and storage decisions).
func Decode(data []byte, hint string) (*track.Activity, string, []byte, error) {
	raw, err := Unpack(data)
	if err != nil {
		return nil, "", nil, fmt.Errorf("%w: %w", ErrDecompress, err)
	}
	format := Detect(raw, hint)
	var a *track.Activity
	switch format {
	case "fit":
		a, err = fit.Decode(raw)
	case "gpx":
		a, err = gpx.Decode(raw)
	case "tcx":
		a, err = tcx.Decode(raw)
	default:
		return nil, "", raw, ErrUnknownFormat
	}
	if err != nil {
		return nil, format, raw, err
	}
	return a, format, raw, nil
}
