package server

import (
	"io"
	"net/http"
	"testing"
)

// The two static files are routes, not a directory, so nothing in the router
// would notice if one went missing or came back with the wrong type - and a
// browser quietly ignores an icon it cannot type.
func TestTheTwoStaticFilesAreServedWithTheirType(t *testing.T) {
	_, _, _, raw := newPanel(t)
	client, jar := browser(t, raw)
	signIn(t, client, jar)

	for _, c := range []struct{ path, want string }{
		{"/static/app.css", "text/css; charset=utf-8"},
		{"/static/icon.svg", "image/svg+xml"},
	} {
		resp, err := client.Get("http://panel" + c.path)
		if err != nil {
			t.Fatalf("GET %s: %v", c.path, err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Errorf("%s = %d, want 200", c.path, resp.StatusCode)
		}
		if got := resp.Header.Get("Content-Type"); got != c.want {
			t.Errorf("%s is %q, want %q", c.path, got, c.want)
		}
		if len(body) < 100 {
			t.Errorf("%s is %d bytes, which is not the file", c.path, len(body))
		}
	}
}
