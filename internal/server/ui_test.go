package server

import (
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"testing"
)

// browser is a client with a cookie jar that does not follow redirects: the
// tests assert on the status a form answers with, and following it would turn
// every 303 into the page it points at.
func browser(t *testing.T, client *http.Client) (*http.Client, *cookiejar.Jar) {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("jar: %v", err)
	}
	return &http.Client{
		Transport: client.Transport,
		Jar:       jar,
		Timeout:   client.Timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}, jar
}

func cookieValue(jar *cookiejar.Jar, name string) string {
	base, _ := url.Parse("http://panel/")
	for _, cookie := range jar.Cookies(base) {
		if cookie.Name == name {
			return cookie.Value
		}
	}
	return ""
}

// signIn walks the real login form: GET for the token, then POST.
func signIn(t *testing.T, client *http.Client, jar *cookiejar.Jar) {
	t.Helper()
	resp, err := client.Get("http://panel/login")
	if err != nil {
		t.Fatalf("GET /login: %v", err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()

	csrf := cookieValue(jar, csrfCookie)
	if csrf == "" {
		t.Fatal("the login page set no CSRF cookie")
	}
	form := url.Values{"user": {"admin"}, "password": {"correct-horse-battery"}, "csrf": {csrf}}
	resp, err = client.PostForm("http://panel/login", form)
	if err != nil {
		t.Fatalf("POST /login: %v", err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("POST /login = %d, want 303", resp.StatusCode)
	}
	if cookieValue(jar, sessionCookie) == "" {
		t.Fatal("no session cookie after signing in")
	}
}

func TestAnonymousVisitorsAreSentToTheLoginForm(t *testing.T) {
	_, _, _, client := newPanel(t)
	noRedirect := &http.Client{Transport: client.Transport, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}

	resp, err := noRedirect.Get("http://panel/")
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/login" {
		t.Errorf("GET / = %d to %q, want 303 to /login", resp.StatusCode, resp.Header.Get("Location"))
	}

	resp, err = noRedirect.Get("http://panel/api/installations")
	if err != nil {
		t.Fatalf("GET /api/installations: %v", err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("GET /api/installations = %d, want 401", resp.StatusCode)
	}
}

func TestTheLoginFormNeedsTheCSRFCookieAndThePassword(t *testing.T) {
	_, _, _, raw := newPanel(t)
	client, jar := browser(t, raw)

	resp, err := client.Get("http://panel/login")
	if err != nil {
		t.Fatalf("GET /login: %v", err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()

	// Without the token the form is refused, even with the right password.
	resp, err = client.PostForm("http://panel/login", url.Values{"user": {"admin"}, "password": {"correct-horse-battery"}})
	if err != nil {
		t.Fatalf("POST /login: %v", err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("a form without the token = %d, want 403", resp.StatusCode)
	}

	// With the token and the wrong password it is refused as one answer.
	csrf := cookieValue(jar, csrfCookie)
	resp, err = client.PostForm("http://panel/login", url.Values{"user": {"admin"}, "password": {"wrong"}, "csrf": {csrf}})
	if err != nil {
		t.Fatalf("POST /login: %v", err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("a wrong password = %d, want 401", resp.StatusCode)
	}
	if cookieValue(jar, sessionCookie) != "" {
		t.Error("a session cookie was issued for a wrong password")
	}

	signIn(t, client, jar)
}
