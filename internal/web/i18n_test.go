package web

import (
	"io/fs"
	"regexp"
	"testing"

	"rydr/internal/i18n"
)

// Every text the templates translate must have a German translation.
func TestTemplateTextsTranslated(t *testing.T) {
	re := regexp.MustCompile(`\{\{-?\s*t(?:f)?\s+"((?:[^"\\]|\\.)*)"`)
	fs.WalkDir(assets, "templates", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, _ := assets.ReadFile(p)
		for _, m := range re.FindAllStringSubmatch(string(b), -1) {
			if !i18n.Has("de", m[1]) {
				t.Errorf("%s: no German text for %q", p, m[1])
			}
		}
		return nil
	})
}
