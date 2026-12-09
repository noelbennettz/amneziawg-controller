package server

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestTheFleetPageAndAQueuedCommandFromIt(t *testing.T) {
	_, st, _, raw := newPanel(t)
	client, jar := browser(t, raw)
	signIn(t, client, jar)

	// Enrol a box first, so the fleet has a row and a command has a target.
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

	// The detail page offers a command form, and the form queues a command.
	csrf := cookieValue(jar, csrfCookie)
	if csrf == "" {
		t.Fatal("no CSRF cookie on the page")
	}
	detail := "http://panel/installations/" + row.ID
	advanced := detail + "/advanced"
	resp, err = client.Get(advanced)
	if err != nil {
		t.Fatalf("GET %s: %v", advanced, err)
	}
	page, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(page), "/api/servers") {
		t.Errorf("the advanced page shows no command form:\n%s", page)
	}

	form := url.Values{
		"csrf":   {csrf},
		"method": {"POST"},
		"path":   {"/api/servers/s1/stop"},
		"label":  {"stop"},
	}
	resp, err = client.PostForm(detail+"/command", form)
	if err != nil {
		t.Fatalf("POST command: %v", err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("POST command = %d, want 303", resp.StatusCode)
	}
	commands := st.Commands(row.ID)
	if len(commands) != 1 || commands[0].Path != "/api/servers/s1/stop" {
		t.Fatalf("commands = %+v, want the queued stop", commands)
	}
	if commands[0].State != "pending" && commands[0].State != "offered" {
		t.Errorf("state = %q, want pending or offered", commands[0].State)
	}
}

func TestARouteOutsideTheScopesIsNotQueued(t *testing.T) {
	_, st, _, raw := newPanel(t)
	client, jar := browser(t, raw)
	signIn(t, client, jar)

	issued, _ := st.IssueJoinKeys(1, "edge", 1, 3600, "test")
	box := scriptedInstallation(t, &http.Client{Transport: raw.Transport, Timeout: raw.Timeout}, issued[0].Token, "i-1")
	if _, _, err := box.Beat(0); err != nil {
		t.Fatalf("enrolling beat: %v", err)
	}
	row := st.Installations()[0]
	csrf := cookieValue(jar, csrfCookie)

	for _, path := range []string{"/api/settings", "/etc/passwd", "/api/backup"} {
		form := url.Values{"csrf": {csrf}, "method": {"POST"}, "path": {path}}
		resp, err := client.PostForm("http://panel/installations/"+row.ID+"/command", form)
		if err != nil {
			t.Fatalf("POST command: %v", err)
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("path %q = %d, want 400", path, resp.StatusCode)
		}
	}
	if commands := st.Commands(row.ID); len(commands) != 0 {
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
