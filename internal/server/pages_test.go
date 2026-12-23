package server

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestTheFleetPageAndItsDiagnosticsPage(t *testing.T) {
	_, st, _, raw := newPanel(t)
	client, jar := browser(t, raw)
	signIn(t, client, jar)

	// Enrol a box first, so the fleet has a row and the detail page has content.
	issued, err := st.IssueJoinKeys(1, "edge", 1, 3600, "test")
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	box := scriptedInstallation(t, &http.Client{Transport: raw.Transport, Timeout: raw.Timeout}, issued[0].Token, "i-1")
	if _, _, err := box.Beat(0); err != nil {
		t.Fatalf("enrolling beat: %v", err)
	}
	row := st.Installations()[0]

	resp, err := client.Get("http://panel/")
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET / = %d, want 200", resp.StatusCode)
	}
	if !strings.Contains(string(body), "edge") {
		t.Errorf("the fleet page does not name the enrolled installation:\n%s", body)
	}

	// The diagnostics page offers named reads, never the removed free-form
	// request console.
	resp, err = client.Get("http://panel/installations/" + row.ID + "/diagnostics")
	if err != nil {
		t.Fatalf("GET diagnostics: %v", err)
	}
	page, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET diagnostics = %d, want 200", resp.StatusCode)
	}
	for _, want := range []string{`action="/installations/` + row.ID + `/fetch"`, "Traffic", "System status"} {
		if !strings.Contains(string(page), want) {
			t.Errorf("the diagnostics page lacks %q", want)
		}
	}
	if strings.Contains(string(page), `action="/installations/`+row.ID+`/command"`) {
		t.Error("the diagnostics page still offers the removed request console")
	}
	if strings.Contains(string(page), "Send a request by hand") {
		t.Error("the diagnostics page still carries the console wording")
	}
}

func TestTheRemovedConsoleRouteQueuesNothing(t *testing.T) {
	_, st, _, raw := newPanel(t)
	client, jar := browser(t, raw)
	signIn(t, client, jar)
	rowID, _, _ := enrolledBox(t, st, raw)
	csrf := cookieValue(jar, csrfCookie)

	for _, form := range []url.Values{
		{"csrf": {csrf}, "method": {"POST"}, "path": {"/api/settings"}},
		{"csrf": {csrf}, "method": {"GET"}, "path": {"/api/servers"}},
	} {
		resp, err := client.PostForm("http://panel/installations/"+rowID+"/command", form)
		if err != nil {
			t.Fatalf("POST command: %v", err)
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("POST /command = %d, want 404", resp.StatusCode)
		}
	}
	if commands := st.Commands(rowID); len(commands) != 0 {
		t.Errorf("commands = %+v, want none queued", commands)
	}
}

func TestTheEventsPageAndTheStatusEndpoint(t *testing.T) {
	_, st, _, raw := newPanel(t)
	client, jar := browser(t, raw)
	signIn(t, client, jar)

	issued, _ := st.IssueJoinKeys(1, "edge", 1, 3600, "test")
	box := scriptedInstallation(t, &http.Client{Transport: raw.Transport, Timeout: raw.Timeout}, issued[0].Token, "i-1")
	box.Beat(0)

	resp, err := client.Get("http://panel/events")
	if err != nil {
		t.Fatalf("GET /events: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "enrolled") {
		t.Errorf("GET /events = %d, body has no enrolled event:\n%s", resp.StatusCode, body)
	}

	// /status answers without a session, and names no credential.
	anon := &http.Client{Transport: raw.Transport}
	resp, err = anon.Get("http://panel/status")
	if err != nil {
		t.Fatalf("GET /status: %v", err)
	}
	status, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /status = %d, want 200", resp.StatusCode)
	}
	if !strings.Contains(string(status), `"installations":1`) {
		t.Errorf("/status = %s, want one installation", status)
	}
	if strings.Contains(string(status), issued[0].Token) || strings.Contains(string(status), box.StoredToken) {
		t.Error("/status leaks a credential")
	}
}
