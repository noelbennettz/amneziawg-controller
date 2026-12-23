package server

import (
	"io"
	"net/http"
	"net/url"
	"testing"
)

// postedTo posts a form and returns the status and the Location it answers with:
// a form returns to the page that owns it, and that is worth asserting.
func postedTo(t *testing.T, client *http.Client, path string, form url.Values) (int, string) {
	t.Helper()
	noRedirect := &http.Client{
		Transport: client.Transport,
		Jar:       client.Jar, // the session, or every form is anonymous
		Timeout:   client.Timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := noRedirect.PostForm("http://panel"+path, form)
	if err != nil {
		t.Fatalf("POST %s: %v", path, err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	return resp.StatusCode, resp.Header.Get("Location")
}

func TestAFormReturnsToThePageItWasOn(t *testing.T) {
	_, st, _, raw := newPanel(t)
	client, jar := browser(t, raw)
	signIn(t, client, jar)
	rowID, sid, cid := enrolledBox(t, st, raw)
	csrf := cookieValue(jar, csrfCookie)
	base := "/installations/" + rowID + "/servers/" + sid

	cases := []struct {
		name   string
		path   string
		form   url.Values
		expect string
	}{
		{
			"a new client", base + "/clients",
			url.Values{"name": {"phone"}},
			base + "/clients",
		},
		{
			"the client editor", base + "/clients/" + cid + "/update",
			url.Values{"allowed_ips": {"0.0.0.0/0"}},
			base + "/clients",
		},
		{
			"the server settings", base + "/update",
			url.Values{"endpoint": {"vpn.example.com"}},
			base + "/settings",
		},
		{
			"a new server", "/installations/" + rowID + "/servers",
			url.Values{"name": {"hk-02"}},
			"/installations/" + rowID + "/instance",
		},
	}
	for _, c := range cases {
		form := url.Values{"csrf": {csrf}}
		for k, v := range c.form {
			form[k] = v
		}
		status, location := postedTo(t, client, c.path, form)
		if status != http.StatusSeeOther {
			t.Errorf("%s = %d, want 303", c.name, status)
			continue
		}
		if location != c.expect {
			t.Errorf("%s went to %q, want %q", c.name, location, c.expect)
		}
	}
}

func TestOldAdvancedLinksLandOnDiagnostics(t *testing.T) {
	_, st, _, raw := newPanel(t)
	client, jar := browser(t, raw)
	signIn(t, client, jar)
	rowID, sid, _ := enrolledBox(t, st, raw)
	noRedirect := &http.Client{
		Transport:     client.Transport,
		Jar:           client.Jar,
		Timeout:       client.Timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}

	for old, want := range map[string]string{
		"/installations/" + rowID + "/advanced":                     "/installations/" + rowID + "/diagnostics",
		"/installations/" + rowID + "/servers/" + sid + "/advanced": "/installations/" + rowID + "/servers/" + sid + "/diagnostics",
	} {
		resp, err := noRedirect.Get("http://panel" + old)
		if err != nil {
			t.Fatalf("GET %s: %v", old, err)
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		status, location := resp.StatusCode, resp.Header.Get("Location")
		if status != http.StatusSeeOther || location != want {
			t.Errorf("GET %s = %d to %q, want 303 to %q", old, status, location, want)
		}
	}
}
