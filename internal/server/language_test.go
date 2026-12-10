package server

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

// TestAPageSpeaksTheBrowsersLanguage: the panel has no language switch, so the
// browser's own header is the switch, and the whole page comes back in it - the
// sidebar, the headings, the labels, the buttons.
func TestAPageSpeaksTheBrowsersLanguage(t *testing.T) {
	_, _, _, raw := newPanel(t)
	client, jar := browser(t, raw)
	signIn(t, client, jar)

	cases := []struct {
		header string
		lang   string
		want   []string
	}{
		{"es-ES,es;q=0.9", "es", []string{"Flota", "Claves de unión", "Eventos"}},
		{"ru-RU,ru;q=0.9", "ru", []string{"Парк", "Ключи подключения", "События"}},
		{"zh-CN,zh;q=0.9", "zh-Hans", []string{"机群", "加入密钥", "事件"}},
		{"zh-TW", "zh-TW", []string{"機群", "加入金鑰", "事件"}},
		// A language the panel does not speak is an English page, not a broken
		// one, and the tag says so.
		{"de-DE,de;q=0.9", "en", []string{"Fleet", "Join keys"}},
	}

	for _, c := range cases {
		req, err := http.NewRequest(http.MethodGet, "http://panel/keys", nil)
		if err != nil {
			t.Fatalf("request: %v", err)
		}
		req.Header.Set("Accept-Language", c.header)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("GET /keys as %s: %v", c.header, err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		text := string(body)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s = %d, want 200", c.header, resp.StatusCode)
		}
		if !strings.Contains(text, `<html lang="`+c.lang+`"`) {
			t.Errorf("Accept-Language %q: the document is not tagged %q", c.header, c.lang)
		}
		for _, want := range c.want {
			if !strings.Contains(text, want) {
				t.Errorf("Accept-Language %q: the page does not say %q", c.header, want)
			}
		}
	}
}
