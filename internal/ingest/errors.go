package ingest

import (
	"errors"

	"rydr/internal/formats"
	"rydr/internal/formats/fit"
	"rydr/internal/formats/gpx"
	"rydr/internal/formats/tcx"
	"rydr/internal/i18n"
)

// fileErrors are the reasons a file can be refused, with the text people see.
var fileErrors = []struct {
	err  error
	text string
}{
	{formats.ErrUnknownFormat, "Unknown file format. Rydr reads FIT, GPX and TCX (also gzip-compressed)."},
	{formats.ErrTooLarge, "The file is too large."},
	{formats.ErrDecompress, "The compressed file is damaged."},
	{fit.ErrNotFIT, "This is not a FIT file."},
	{fit.ErrDamaged, "The FIT file is damaged."},
	{fit.ErrNoActivity, "The file contains no activity."},
	{gpx.ErrNoPoints, "The file contains no track points."},
	{tcx.ErrNoPoints, "The file contains no track points."},
	{gpx.ErrNoTimes, "The track has no times: it is a planned route, not an activity."},
}

// ErrorText explains in the given language why a file could not be imported.
// Errors other than those of the file itself keep their own text.
func ErrorText(lang string, err error) string {
	for _, e := range fileErrors {
		if errors.Is(err, e.err) {
			return i18n.T(lang, e.text)
		}
	}
	return err.Error()
}
