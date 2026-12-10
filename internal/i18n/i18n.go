// Package i18n is the panel's six languages, keyed by the English sentence the
// templates are written in - the shape amneziawg-ui uses, so the two panels are
// read and translated the same way.
//
// The dictionaries are embedded: a deployment that forgot to copy a directory
// would otherwise answer in English and call it a language. A key a dictionary
// does not carry comes back as it stands, which is the English sentence - so a
// new string is never a blank space on a page.
package i18n

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"strings"
)

//go:embed translation/*.json
var files embed.FS

// Languages are the tags the panel answers in, in the order amneziawg-ui lists
// them. Order matters only for a tie: an Accept-Language header that asks for
// two of these with the same weight gets the one earlier here.
var Languages = []string{"en", "ru", "fr", "es", "zh-Hans", "zh-TW"}

// Default is what a request that asks for nothing is answered in.
const Default = "en"

// Catalog is every dictionary the binary carries, loaded once at startup. It is
// immutable after load, so it is read without a lock.
type Catalog struct {
	sentences map[string]map[string]string
	counted   map[string]map[string]map[string]string // key -> "one"/"other" -> text
}

// Shipped loads the embedded dictionaries. It fails only if a file in this
// repository is not valid JSON, which the tests catch before a release does.
func Shipped() (*Catalog, error) {
	return load(files, "translation")
}

// load reads every *.json under dir. A file for a language Languages does not
// carry is skipped: it could never be chosen, and loading it would hide the
// mismatch rather than show it.
//
// It takes a file system so a test can be a temporary directory.
func load(fsys fs.FS, dir string) (*Catalog, error) {
	c := &Catalog{sentences: map[string]map[string]string{}, counted: map[string]map[string]map[string]string{}}

	paths, err := fs.Glob(fsys, dir+"/*.json")
	if err != nil {
		return c, err
	}
	for _, file := range paths {
		name := strings.TrimSuffix(path.Base(file), ".json")
		if name != Default && !speaks(name) {
			continue
		}
		raw, err := fs.ReadFile(fsys, file)
		if err != nil {
			return c, err
		}
		var entries map[string]any
		if err := json.Unmarshal(raw, &entries); err != nil {
			return c, fmt.Errorf("%s: %w", file, err)
		}
		c.sentences[name] = map[string]string{}
		c.counted[name] = map[string]map[string]string{}
		for key, value := range entries {
			switch entry := value.(type) {
			case string:
				c.sentences[name][key] = entry
			case map[string]any:
				forms := map[string]string{}
				for form, text := range entry {
					if sentence, ok := text.(string); ok {
						forms[form] = sentence
					}
				}
				c.counted[name][key] = forms
			}
		}
	}
	if _, ok := c.sentences[Default]; !ok {
		return c, fmt.Errorf("no %s.json in %s", Default, dir)
	}
	return c, nil
}

// speaks reports whether tag is one of Languages.
func speaks(tag string) bool {
	for _, lang := range Languages {
		if lang == tag {
			return true
		}
	}
	return false
}
