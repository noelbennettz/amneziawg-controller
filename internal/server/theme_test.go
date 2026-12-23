package server

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// get reads one page and returns its body and headers.
func get(t *testing.T, client *http.Client, path string) (int, http.Header, string) {
	t.Helper()
	resp, err := client.Get("http://panel" + path)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp.StatusCode, resp.Header, string(body)
}

// TestTheThemeSwitchIsACookieAndComesBackToThePage: the switch is a form, so the
// scheme is in the document when it is rendered and no script has to run before
// the first paint.
func TestTheThemeSwitchIsACookieAndComesBackToThePage(t *testing.T) {
	_, _, _, raw := newPanel(t)
	client, jar := browser(t, raw)
	signIn(t, client, jar)

	if _, _, body := get(t, client, "/"); !strings.Contains(body, `data-theme="dark"`) {
		t.Error("a page with no cookie is not drawn in the dark scheme")
	}
	if got := cookieValue(jar, themeCookie); got != "" {
		t.Errorf("a theme cookie exists before the switch was pressed: %q", got)
	}

	csrf := cookieValue(jar, csrfCookie)
	status, location := postedTo(t, client, "/theme", url.Values{"csrf": {csrf}, "back": {"/keys"}})
	if status != http.StatusSeeOther || location != "/keys" {
		t.Fatalf("POST /theme = %d to %q, want 303 to /keys", status, location)
	}
	if got := cookieValue(jar, themeCookie); got != themeLight {
		t.Fatalf("the cookie is %q after one press, want %q", got, themeLight)
	}

	_, _, body := get(t, client, "/keys")
	if !strings.Contains(body, `data-theme="light"`) {
		t.Error("the page after the switch is not drawn in the light scheme")
	}
	if !strings.Contains(body, `name="theme-color" content="#fafafa"`) {
		t.Error("the browser's own chrome is not told the light page colour")
	}

	// A second press goes back, so the switch is a switch and not a one-way trip.
	if status, location := postedTo(t, client, "/theme", url.Values{"csrf": {csrf}, "back": {"/keys"}}); status != http.StatusSeeOther || location != "/keys" {
		t.Fatalf("the second press = %d to %q", status, location)
	}
	if got := cookieValue(jar, themeCookie); got != themeDark {
		t.Errorf("the cookie is %q after two presses, want %q", got, themeDark)
	}
}

// TestTheThemeSwitchRefusesAForeignReturn: the destination travels in a form
// field, so it is an open redirect unless it is checked.
func TestTheThemeSwitchRefusesAForeignReturn(t *testing.T) {
	_, _, _, raw := newPanel(t)
	client, jar := browser(t, raw)
	signIn(t, client, jar)
	csrf := cookieValue(jar, csrfCookie)

	for _, back := range []string{"https://evil.example/", "//evil.example/", "evil.example", ""} {
		status, location := postedTo(t, client, "/theme", url.Values{"csrf": {csrf}, "back": {back}})
		if status != http.StatusSeeOther {
			t.Fatalf("back=%q = %d, want 303", back, status)
		}
		if location != "/" {
			t.Errorf("back=%q is answered with %q; a form must not choose where the browser goes next", back, location)
		}
	}

	// The form still needs the token, like every other POST.
	if status, _ := postedTo(t, client, "/theme", url.Values{"back": {"/keys"}}); status != http.StatusForbidden {
		t.Errorf("a theme form without the token = %d, want 403", status)
	}
}

// TestEveryPageIsDrawnInTheShellAndWithoutAScript: the panel borrows
// amneziawg-ui's shell, and the one deliberate divergence is that it borrows
// only the look. A <script> anywhere would be a page that needs scripting off to
// be trusted, and the CSP header would be the lie.
func TestEveryPageIsDrawnInTheShellAndWithoutAScript(t *testing.T) {
	_, st, _, raw := newPanel(t)
	client, jar := browser(t, raw)
	signIn(t, client, jar)
	rowID, sid, _ := enrolledBox(t, st, raw)

	pages := []struct{ path, current string }{
		{"/", "/"},
		{"/keys", "/keys"},
		{"/events", "/events"},
		{"/installations/" + rowID, "/"},
		{"/installations/" + rowID + "/instance", "/"},
		{"/installations/" + rowID + "/activity", "/"},
		{"/installations/" + rowID + "/diagnostics", "/"},
		{"/installations/" + rowID + "/danger", "/"},
		{"/installations/" + rowID + "/servers/" + sid, "/"},
		{"/installations/" + rowID + "/servers/" + sid + "/clients", "/"},
		{"/installations/" + rowID + "/servers/" + sid + "/settings", "/"},
		{"/installations/" + rowID + "/servers/" + sid + "/diagnostics", "/"},
		{"/installations/" + rowID + "/servers/" + sid + "/danger", "/"},
	}

	for _, page := range pages {
		status, header, body := get(t, client, page.path)
		if status != http.StatusOK {
			t.Fatalf("%s = %d", page.path, status)
		}
		if strings.Contains(body, "<script") {
			t.Errorf("%s carries a script; the panel has none", page.path)
		}
		// The policy names no script at all, and `default-src 'none'` is what
		// makes that true for any script the templates could grow later.
		if got := header.Get("Content-Security-Policy"); !strings.Contains(got, "default-src 'none'") || strings.Contains(got, "script-src") {
			t.Errorf("%s is answered with %q", page.path, got)
		}
		for _, want := range []string{`class="sidebar"`, `id="main"`, `class="nav"`, `action="/logout"`, `action="/theme"`} {
			if !strings.Contains(body, want) {
				t.Errorf("%s does not carry %s", page.path, want)
			}
		}
		if !strings.Contains(body, `href="`+page.current+`" aria-current="page"`) {
			t.Errorf("%s does not mark %s as the current section", page.path, page.current)
		}
	}

	// The theme switch is on the sign-in page too: a page an operator reads in
	// the dark all day is one they may want in the light before signing in.
	anon, _ := browser(t, raw)
	if _, _, body := get(t, anon, "/login"); !strings.Contains(body, `action="/theme"`) {
		t.Error("the sign-in page has no theme switch")
	}
}

// TestTheThemeSwitchWorksOnTheFirstRunPage: the bar's switch is on that page
// too, and the page's URL carries the setup token. Without the route being
// open and the return path keeping the token, pressing it answered with "this
// link is no longer valid" - a form that could not work.
func TestTheThemeSwitchWorksOnTheFirstRunPage(t *testing.T) {
	_, st, raw := barePanel(t)
	token := beginSetup(t, st)
	client, jar := browser(t, raw)
	back := "/setup?token=" + token

	if status, _, body := getBody(t, client, back); status != http.StatusOK || !strings.Contains(body, `data-theme="dark"`) {
		t.Fatalf("GET %s = %d, want 200 in the dark scheme", back, status)
	}
	csrf := cookieValue(jar, csrfCookie)
	if status, location := postedTo(t, client, "/theme", url.Values{"csrf": {csrf}, "back": {back}}); status != http.StatusSeeOther || location != back {
		t.Fatalf("the switch = %d to %q, want 303 to %q", status, location, back)
	}
	if got := cookieValue(jar, themeCookie); got != themeLight {
		t.Fatalf("the cookie is %q after one press, want %q", got, themeLight)
	}
	if status, _, body := getBody(t, client, back); status != http.StatusOK || !strings.Contains(body, `data-theme="light"`) {
		t.Errorf("the first-run page after the switch = %d, and is not light", status)
	}
}
