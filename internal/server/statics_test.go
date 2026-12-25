package server

import (
	"io"
	"net/http"
	"strings"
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

// TestTheSignedInShellLeavesOutTheSubtitleAndBuildLine: the brand in the
// sidebar is the mark and the product name, like amneziawg-ui's own panel, and
// the foot stops at Sign out instead of repeating the build and the contract.
func TestTheSignedInShellLeavesOutTheSubtitleAndBuildLine(t *testing.T) {
	_, _, _, raw := newPanel(t)
	client, jar := browser(t, raw)
	signIn(t, client, jar)

	_, _, body := get(t, client, "/")
	if !strings.Contains(body, `class="brand"`) {
		t.Fatal("the signed-in shell has no brand")
	}
	if strings.Contains(body, `class="brand-sub"`) {
		t.Error("the signed-in brand still carries a subtitle")
	}
	if strings.Contains(body, `class="build"`) || strings.Contains(body, "api_version 4") {
		t.Error("the signed-in sidebar still carries the build and contract line")
	}
}
