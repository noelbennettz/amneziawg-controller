package server

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"amneziawg-controller/internal/registry"
	"amneziawg-controller/internal/store"
)

// barePanel is a panel whose volume has no password at all: what a first start
// leaves behind, and the state the first-run page exists for.
func barePanel(t *testing.T) (*Server, *store.Store, *http.Client) {
	t.Helper()
	st, err := store.Open(t.TempDir() + "/state.json")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(st.Close)

	reg := registry.New(st)
	srv, err := New(Config{
		Version:    "test",
		User:       "", // nobody configured a name: the setup page asks for one
		SessionKey: []byte("0123456789abcdef0123456789abcdef"),
		SessionTTL: time.Hour,
		EnrolUses:  1,
		EnrolHours: 24,
	}, st, reg)
	if err != nil {
		t.Fatalf("server: %v", err)
	}
	return srv, st, &http.Client{Transport: transport{app: srv.App()}, Timeout: 20 * time.Second}
}

// beginSetup is what main does on a start with no password anywhere: mint a
// token, keep its digest, print the link.
func beginSetup(t *testing.T, st *store.Store) string {
	t.Helper()
	token := "token-" + t.Name()
	sum := sha256.Sum256([]byte(token))
	st.BeginSetup(hex.EncodeToString(sum[:]), float64(time.Now().Add(time.Hour).Unix()))
	return token
}

// getRedirect is the status and Location of a request that is not followed.
func getRedirect(t *testing.T, client *http.Client, path string) (int, string) {
	t.Helper()
	resp, err := client.Get("http://panel" + path)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	defer resp.Body.Close()
	return resp.StatusCode, resp.Header.Get("Location")
}

// TestAFirstStartServesTheSetupPageAndNothingElse: no password means no panel.
// The health stays because a container must be able to say it is alive, the
// enrolment route stays because a fleet enrols before an operator has finished
// the start, and everything else is either the way in or a redirect to it.
func TestAFirstStartServesTheSetupPageAndNothingElse(t *testing.T) {
	_, st, raw := barePanel(t)
	client, _ := browser(t, raw)
	token := beginSetup(t, st)

	if status, _, _ := get(t, client, "/status"); status != http.StatusOK {
		t.Errorf("/status = %d, want 200", status)
	}
	if status, location := getRedirect(t, client, "/"); status != http.StatusSeeOther || location != "/setup" {
		t.Errorf("GET / = %d to %q, want 303 to /setup", status, location)
	}
	if status, location := getRedirect(t, client, "/login"); status != http.StatusSeeOther || location != "/setup" {
		t.Errorf("GET /login = %d to %q, want 303 to /setup", status, location)
	}
	status, _, body := get(t, client, "/api/installations")
	if status != http.StatusServiceUnavailable {
		t.Errorf("/api/installations = %d, want 503", status)
	}
	if !strings.Contains(body, "/setup") {
		t.Errorf("the refusal does not say where to finish the first run: %s", body)
	}

	// A missing or wrong token is a page that says where the current one is,
	// not a 500 and not a form.
	for _, path := range []string{"/setup", "/setup?token=not-the-token"} {
		status, _, body := get(t, client, path)
		if status != http.StatusForbidden {
			t.Errorf("%s = %d, want 403", path, status)
		}
		if !strings.Contains(body, "container log") {
			t.Errorf("%s does not say where the current link is", path)
		}
		if strings.Contains(body, `name="password"`) {
			t.Errorf("%s offers a password field for a token that does not verify", path)
		}
	}

	// The token in force is the one way in, and it is a form.
	status, _, body = get(t, client, "/setup?token="+token)
	if status != http.StatusOK {
		t.Fatalf("GET /setup with the token = %d, want 200", status)
	}
	for _, want := range []string{`action="/setup"`, `name="token"`, `name="user"`, `name="password"`, `name="confirm"`, `minlength="12"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the setup page does not carry %s", want)
		}
	}
}

// TestTheSetupPageFinishesTheFirstRun: the password chosen there is the one the
// login form then takes, the name goes with it, and the link stops working.
func TestTheSetupPageFinishesTheFirstRun(t *testing.T) {
	_, st, raw := barePanel(t)
	client, jar := browser(t, raw)
	token := beginSetup(t, st)
	// The page first: it is what issues the CSRF cookie the form carries.
	if status, _, _ := get(t, client, "/setup?token="+token); status != http.StatusOK {
		t.Fatalf("GET /setup = %d", status)
	}
	csrf := cookieValue(jar, csrfCookie)

	short := url.Values{"csrf": {csrf}, "token": {token}, "user": {"ops"}, "password": {"short"}, "confirm": {"short"}}
	if status, _ := postedTo(t, client, "/setup", short); status != http.StatusBadRequest {
		t.Errorf("a short password = %d, want 400", status)
	}
	mismatch := url.Values{
		"csrf": {csrf}, "token": {token}, "user": {"ops"},
		"password": {"a long enough password"}, "confirm": {"another one, long too"},
	}
	if status, _ := postedTo(t, client, "/setup", mismatch); status != http.StatusBadRequest {
		t.Errorf("a mismatched confirmation = %d, want 400", status)
	}
	noName := url.Values{
		"csrf": {csrf}, "token": {token},
		"password": {"a long enough password"}, "confirm": {"a long enough password"},
	}
	if status, _ := postedTo(t, client, "/setup", noName); status != http.StatusBadRequest {
		t.Errorf("a first run with no name = %d, want 400", status)
	}
	if !st.SetupPending() {
		t.Fatal("a refused form closed the first run")
	}

	form := url.Values{
		"csrf": {csrf}, "token": {token}, "user": {"ops"},
		"password": {"a long enough password"}, "confirm": {"a long enough password"},
	}
	status, location := postedTo(t, client, "/setup", form)
	if status != http.StatusSeeOther || location != "/login" {
		t.Fatalf("POST /setup = %d to %q, want 303 to /login", status, location)
	}
	if st.SetupPending() {
		t.Error("the first run is still pending after a good form")
	}
	if status, location := getRedirect(t, client, "/setup?token="+token); status != http.StatusSeeOther || location != "/login" {
		t.Errorf("the spent link = %d to %q; it must stop being a page", status, location)
	}

	// And the credential it created is the one the panel accepts.
	if status, _ := getRedirect(t, client, "/"); status != http.StatusSeeOther {
		t.Errorf("GET / = %d before signing in, want 303", status)
	}
	csrf = cookieValue(jar, csrfCookie)
	status, location = postedTo(t, client, "/login", url.Values{
		"csrf": {csrf}, "user": {"ops"}, "password": {"a long enough password"},
	})
	if status != http.StatusSeeOther || location != "/" {
		t.Fatalf("POST /login = %d to %q, want 303 to /", status, location)
	}
	status, _, body := get(t, client, "/")
	if status != http.StatusOK {
		t.Fatalf("GET / = %d after signing in", status)
	}
	if !strings.Contains(body, "ops") {
		t.Error("the page does not carry the name chosen on the setup page")
	}
}

// TestTheSetupPageIsLimitedLikeTheLogin: it is the one write without a session,
// so guessing tokens there costs the address as much as guessing passwords does.
func TestTheSetupPageIsLimitedLikeTheLogin(t *testing.T) {
	_, st, raw := barePanel(t)
	client, jar := browser(t, raw)
	token := beginSetup(t, st)
	if status, _, _ := get(t, client, "/setup?token="+token); status != http.StatusOK {
		t.Fatalf("GET /setup = %d", status)
	}
	csrf := cookieValue(jar, csrfCookie)

	attempt := url.Values{
		"csrf": {csrf}, "token": {"wrong"}, "user": {"ops"},
		"password": {"a long enough password"}, "confirm": {"a long enough password"},
	}
	for i := 0; i < 5; i++ {
		postedTo(t, client, "/setup", attempt)
	}
	if status, _ := postedTo(t, client, "/setup", attempt); status != http.StatusTooManyRequests {
		t.Errorf("the sixth wrong token = %d, want 429", status)
	}
}
