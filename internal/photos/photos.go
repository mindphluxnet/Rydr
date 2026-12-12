// Package photos stores activity photos: the original as uploaded plus scaled,
// correctly rotated JPEGs without metadata for display.
package photos

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	_ "image/png" // decoder registration
	"math"
	"os"
	"path"
	"strings"
	"time"

	"github.com/gen2brain/h265/heic"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp" // decoder registration

	"rydr/internal/store"
)

// Sizes of the scaled versions (longest edge in pixels).
const (
	Large = 1600
	Thumb = 480
)

// ErrNotImage is returned for files that are not JPEG, PNG, WebP or HEIC.
var ErrNotImage = errors.New("not a JPEG, PNG, WebP or HEIC image")

// MaxSize limits photo uploads.
const MaxSize = 40 << 20

// Service adds and removes photos.
type Service struct {
	Store *store.Store
}

// Variant returns the path of a scaled version: "photos/2026/ab12.jpg" → "photos/2026/ab12_480.jpg".
func Variant(original string, size int) string {
	ext := path.Ext(original)
	base := strings.TrimSuffix(original, ext)
	switch size {
	case Large:
		return base + "_1600.jpg"
	case Thumb:
		return base + "_480.jpg"
	}
	return original
}

// Add stores a photo for an activity. A photo already attached (same file) is
// returned with dup set.
func (s *Service) Add(ctx context.Context, a *store.Activity, data []byte, caption string) (p *store.Photo, dup bool, err error) {
	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])
	if p, err := s.Store.PhotoByHash(ctx, a.ID, hash); err == nil {
		return p, true, nil
	} else if !errors.Is(err, store.ErrNotFound) {
		return nil, false, err
	}
	ext, err := kind(data)
	if err != nil {
		return nil, false, err
	}
	img, ex, err := decode(data, ext)
	if err != nil {
		return nil, false, err
	}

	p = &store.Photo{ActivityID: a.ID, Hash: hash, Caption: strings.TrimSpace(caption), Lat: ex.Lat, Lon: ex.Lon}
	b := img.Bounds()
	p.Width, p.Height = b.Dx(), b.Dy()
	if ex.Orientation >= 5 {
		p.Width, p.Height = p.Height, p.Width
	}
	if !ex.Taken.IsZero() {
		t := ex.Taken
		if !ex.HasOffset { // camera clock without zone: assume the activity's local time
			t = time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), 0, time.FixedZone("", a.UTCOffset))
		}
		p.TakenAt = t.UTC()
	}
	if !p.HasPos() && !p.TakenAt.IsZero() {
		p.Lat, p.Lon = s.placeByTime(ctx, a, p.TakenAt)
	}

	p.FilePath = path.Join("photos", a.Start.Format("2006"), hash[:20]+ext)
	large := orient(scale(img, Large), ex.Orientation)
	thumb := scale(large, Thumb)
	written := []string{}
	cleanup := func() {
		for _, f := range written {
			os.Remove(s.Store.Path(f))
		}
	}
	if err := os.MkdirAll(path.Dir(s.Store.Path(p.FilePath)), 0o750); err != nil {
		return nil, false, err
	}
	for _, f := range []struct {
		rel  string
		data func() ([]byte, error)
	}{
		{p.FilePath, func() ([]byte, error) { return data, nil }},
		{Variant(p.FilePath, Large), func() ([]byte, error) { return encode(large) }},
		{Variant(p.FilePath, Thumb), func() ([]byte, error) { return encode(thumb) }},
	} {
		b, err := f.data()
		if err == nil {
			err = os.WriteFile(s.Store.Path(f.rel), b, 0o640)
		}
		if err != nil {
			cleanup()
			return nil, false, err
		}
		written = append(written, f.rel)
	}
	if err := s.Store.InsertPhoto(ctx, p); err != nil {
		cleanup()
		return nil, false, err
	}
	return p, false, nil
}

// Delete removes a photo and its files.
func (s *Service) Delete(ctx context.Context, p *store.Photo) error {
	if err := s.Store.DeletePhoto(ctx, p.ID); err != nil {
		return err
	}
	RemoveFiles(s.Store, []string{p.FilePath})
	return nil
}

// RemoveFiles deletes the originals and scaled versions of photos.
func RemoveFiles(st *store.Store, originals []string) {
	for _, f := range originals {
		for _, v := range []string{f, Variant(f, Large), Variant(f, Thumb)} {
			os.Remove(st.Path(v))
		}
	}
}

func kind(b []byte) (string, error) {
	switch {
	case len(b) > 3 && b[0] == 0xFF && b[1] == 0xD8 && b[2] == 0xFF:
		return ".jpg", nil
	case len(b) > 8 && string(b[:8]) == "\x89PNG\r\n\x1a\n":
		return ".png", nil
	case len(b) > 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		return ".webp", nil
	case len(b) > 12 && string(b[4:8]) == "ftyp" && strings.Contains("heic heix hevc heim heis mif1 msf1", string(b[8:12])):
		return ".heic", nil
	}
	return "", ErrNotImage
}

// decode reads the image and its EXIF values. The result is not yet turned
// upright: Exif.Orientation says how.
func decode(data []byte, ext string) (image.Image, Exif, error) {
	ex := Exif{Lat: math.NaN(), Lon: math.NaN()}
	switch ext {
	case ".heic":
		// HEIF turns the picture with its own properties (irot, imir), which the
		// decoder applies; an Exif orientation is only a copy of them.
		img, err := heic.Decode(bytes.NewReader(data), heic.Options{AutoRotate: true})
		if err != nil {
			return nil, ex, fmt.Errorf("%w: %w", ErrNotImage, err)
		}
		if tiff, err := heic.RawExif(bytes.NewReader(data)); err == nil {
			ex = readTIFF(tiff)
		}
		ex.Orientation = 0
		return img, ex, nil
	case ".jpg":
		ex = ReadExif(data)
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	return img, ex, err
}

// placeByTime finds where the activity was when the photo was taken.
func (s *Service) placeByTime(ctx context.Context, a *store.Activity, t time.Time) (float64, float64) {
	off := t.Sub(a.Start).Seconds()
	if off < -300 || off > a.ElapsedTime+300 {
		return math.NaN(), math.NaN()
	}
	st, err := s.Store.Streams(ctx, a.ID)
	if err != nil || st == nil {
		return math.NaN(), math.NaN()
	}
	ts, lat, lon := st.Channels["time"], st.Channels["lat"], st.Channels["lon"]
	if lat == nil || lon == nil {
		return math.NaN(), math.NaN()
	}
	best, bestD := -1, math.Inf(1)
	for i, x := range ts {
		if d := math.Abs(x - off); d < bestD && !math.IsNaN(lat[i]) {
			best, bestD = i, d
		}
	}
	if best < 0 || bestD > 300 {
		return math.NaN(), math.NaN()
	}
	return lat[best], lon[best]
}

// scale fits an image into max×max pixels (never enlarging).
func scale(img image.Image, max int) image.Image {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= max && h <= max {
		return img
	}
	if w >= h {
		h = int(math.Round(float64(h) * float64(max) / float64(w)))
		w = max
	} else {
		w = int(math.Round(float64(w) * float64(max) / float64(h)))
		h = max
	}
	dst := image.NewRGBA(image.Rect(0, 0, max1(w), max1(h)))
	draw.CatmullRom.Scale(dst, dst.Bounds(), img, b, draw.Src, nil)
	return dst
}

func max1(v int) int {
	if v < 1 {
		return 1
	}
	return v
}

// orient applies the EXIF orientation so the image is upright without metadata.
func orient(img image.Image, o int) image.Image {
	if o <= 1 || o > 8 {
		return img
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	dw, dh := w, h
	if o >= 5 {
		dw, dh = h, w
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var dx, dy int
			switch o {
			case 2:
				dx, dy = w-1-x, y
			case 3:
				dx, dy = w-1-x, h-1-y
			case 4:
				dx, dy = x, h-1-y
			case 5:
				dx, dy = y, x
			case 6:
				dx, dy = h-1-y, x
			case 7:
				dx, dy = h-1-y, w-1-x
			case 8:
				dx, dy = y, w-1-x
			}
			dst.Set(dx, dy, img.At(b.Min.X+x, b.Min.Y+y))
		}
	}
	return dst
}

func encode(img image.Image) ([]byte, error) {
	var buf bytes.Buffer
	err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 82})
	return buf.Bytes(), err
}
