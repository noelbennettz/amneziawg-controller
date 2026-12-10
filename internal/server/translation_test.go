package server

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"

	"amneziawg-controller/internal/i18n"
)

// TestEveryTemplateKeyIsTranslated: a `{{t "..."}}` whose sentence the English
// dictionary does not carry still renders - as itself - which is exactly how a
// typo in a key hides. The scan is over the embedded views, so it sees what the
// binary serves.
func TestEveryTemplateKeyIsTranslated(t *testing.T) {
	catalog, err := i18n.Shipped()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	english := map[string]bool{}
	for _, key := range catalog.Keys(i18n.Default) {
		english[key] = true
	}

	call := regexp.MustCompile(`{{-?\s*(?:t|tn)\s+"([^"]+)"`)
	err = fs.WalkDir(viewFS, "views", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".html") {
			return err
		}
		raw, err := viewFS.ReadFile(path)
		if err != nil {
			return err
		}
		for _, match := range call.FindAllStringSubmatch(string(raw), -1) {
			if !english[match[1]] {
				t.Errorf("%s asks for %q, which the English dictionary does not carry", path, match[1])
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk views: %v", err)
	}
}
