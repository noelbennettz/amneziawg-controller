package i18n

import (
	"sort"
	"strconv"
	"strings"
)

// Resolve is the language a request is answered in: the best of what its
// Accept-Language header asks for, and English when it asks for nothing the
// panel speaks.
func (c *Catalog) Resolve(header string) string {
	if tag := BestTag(header); tag != "" {
		return tag
	}
	return Default
}

// BestTag picks the language for an Accept-Language header: a list of tags with
// optional q-values, most wanted first, and the highest q the panel speaks wins.
// It returns "" when the panel speaks none of them, which lets a caller tell
// "nothing asked for" from "asked for English".
func BestTag(header string) string {
	best, bestQ := "", 0.0
	for entry := range strings.SplitSeq(header, ",") {
		tag, params, _ := strings.Cut(entry, ";")
		tag, params = strings.TrimSpace(tag), strings.TrimSpace(params)

		q := 1.0
		if value, ok := strings.CutPrefix(params, "q="); ok {
			// A malformed q is "wanted least", which keeps it from
			// outranking an entry the browser actually asked for.
			parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
			if err != nil {
				continue
			}
			q = parsed
		}
		if q <= 0 {
			continue
		}
		match := match(tag)
		if match != "" && q > bestQ {
			best, bestQ = match, q
		}
	}
	return best
}

// match maps a header tag onto a language the panel speaks, or "". A browser
// sends "zh-CN", "pt-BR" or "en-GB": the primary subtag chooses the dictionary,
// and Chinese is the one language where the subtag after it decides, because
// the panel carries both scripts.
func match(tag string) string {
	lower := strings.ToLower(tag)
	if lower == "zh-hant" || strings.HasPrefix(lower, "zh-tw") ||
		strings.HasPrefix(lower, "zh-hk") || strings.HasPrefix(lower, "zh-mo") {
		return "zh-TW"
	}
	if strings.HasPrefix(lower, "zh") {
		return "zh-Hans"
	}
	primary, _, _ := strings.Cut(lower, "-")
	for _, lang := range Languages {
		if strings.ToLower(lang) == primary {
			return lang
		}
	}
	return ""
}

// T is one sentence in lang. A key the dictionary does not carry - or a counted
// key asked for without a number - comes back as it stands, which is English.
func (c *Catalog) T(lang, key string) string {
	if sentence, ok := c.sentences[lang][key]; ok {
		return sentence
	}
	if sentence, ok := c.sentences[Default][key]; ok {
		return sentence
	}
	return key
}

// Count is a sentence with a number in it, resolved to the form that number
// takes in lang. A key with no forms in either dictionary falls back to T, which
// is what a language without a plural distinction needs.
func (c *Catalog) Count(lang, key string, n int) string {
	form := PluralForm(lang, n)
	if sentence, ok := c.counted[lang][key][form]; ok {
		return sentence
	}
	if sentence, ok := c.counted[lang][key]["other"]; ok {
		return sentence
	}
	if sentence, ok := c.counted[Default][key][form]; ok {
		return sentence
	}
	return c.T(lang, key)
}

// PluralForm is the two forms the dictionaries carry, and the one language
// whose rule is not "1 is singular": French counts zero as a singular.
func PluralForm(lang string, n int) string {
	if n == 1 || (lang == "fr" && n == 0) {
		return "one"
	}
	return "other"
}

// Keys is every key one language carries, sorted: the test that compares the
// dictionaries reads it, and so does a translator looking for what is missing.
func (c *Catalog) Keys(lang string) []string {
	out := make([]string, 0, len(c.sentences[lang])+len(c.counted[lang]))
	for key := range c.sentences[lang] {
		out = append(out, key)
	}
	for key := range c.counted[lang] {
		out = append(out, key)
	}
	sort.Strings(out)
	return out
}
