package i18n

import (
	"os"
	"path/filepath"
	"testing"
)

// TestEveryLanguageCarriesEveryKey is the one thing a translator forgets: a key
// that exists in English and not in Russian is a sentence that falls back to
// English in the middle of a Russian page, and nothing fails to tell you.
func TestEveryLanguageCarriesEveryKey(t *testing.T) {
	catalog, err := Shipped()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	english := catalog.Keys(Default)
	if len(english) == 0 {
		t.Fatal("the English dictionary is empty")
	}
	for _, lang := range Languages {
		if lang == Default {
			continue
		}
		missing, extra := diff(english, catalog.Keys(lang))
		for _, key := range missing {
			t.Errorf("%s is missing %q", lang, key)
		}
		for _, key := range extra {
			t.Errorf("%s carries %q, which English does not", lang, key)
		}
	}
}

func diff(want, got []string) (missing, extra []string) {
	have := map[string]bool{}
	for _, key := range got {
		have[key] = true
	}
	wanting := map[string]bool{}
	for _, key := range want {
		wanting[key] = true
		if !have[key] {
			missing = append(missing, key)
		}
	}
	for _, key := range got {
		if !wanting[key] {
			extra = append(extra, key)
		}
	}
	return missing, extra
}

// TestEnglishIsItsOwnSource keeps the English dictionary honest: it is the
// sentence the templates are written in, not a second copy that can drift.
func TestEnglishIsItsOwnSource(t *testing.T) {
	catalog, err := Shipped()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	for _, key := range catalog.Keys(Default) {
		if key == "clients" {
			if got := catalog.Count(Default, key, 1); got != "client" {
				t.Errorf("the counted form of %q is %q", key, got)
			}
			if got := catalog.Count(Default, key, 3); got != "clients" {
				t.Errorf("the counted form of %q is %q", key, got)
			}
			continue
		}
		if got := catalog.T(Default, key); got != key {
			t.Errorf("English %q translates to %q", key, got)
		}
	}
}

// TestTheHeaderPicksTheLanguage: the panel has no switch, so the browser's own
// request is the switch.
func TestTheHeaderPicksTheLanguage(t *testing.T) {
	catalog, err := Shipped()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	cases := []struct{ header, want string }{
		{"", Default},
		{"en-GB,en;q=0.9", "en"},
		{"ru-RU,ru;q=0.9,en;q=0.8", "ru"},
		{"fr-CA", "fr"},
		{"es-419,es;q=0.9", "es"},
		{"zh-CN,zh;q=0.9", "zh-Hans"},
		{"zh-TW,zh;q=0.9", "zh-TW"},
		{"zh-HK", "zh-TW"},
		{"de-DE,de;q=0.9", Default},
		// A q of 0 means "not this one", and a higher q wins wherever it sits.
		{"de-DE;q=0, ru;q=0.5, fr;q=0.9", "fr"},
	}
	for _, c := range cases {
		if got := catalog.Resolve(c.header); got != c.want {
			t.Errorf("Accept-Language %q resolved to %q, want %q", c.header, got, c.want)
		}
	}
}

// TestABrokenDictionaryIsAnError: a language file that is not JSON is a
// programming error, and the loader says so rather than shipping English.
func TestABrokenDictionaryIsAnError(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "translation"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"en.json": `{"Fleet": "Fleet"}`,
		"ru.json": `{"Fleet": `,
	} {
		if err := os.WriteFile(filepath.Join(dir, "translation", name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := load(os.DirFS(dir), "translation"); err == nil {
		t.Error("a malformed dictionary loaded without an error")
	}
}
