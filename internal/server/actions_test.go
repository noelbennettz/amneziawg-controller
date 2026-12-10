package server

import (
	"encoding/base64"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"amneziawg-controller/internal/contract"
	"amneziawg-controller/internal/store"
)

func TestCreateServerQueuesTheInstallationsOwnRequest(t *testing.T) {
	_, st, _, raw := newPanel(t)
	client, jar := browser(t, raw)
	signIn(t, client, jar)
	rowID, _, _ := enrolledBox(t, st, raw)
	csrf := cookieValue(jar, csrfCookie)

	status := postForm(t, client, "/installations/"+rowID+"/servers", url.Values{
		"csrf": {csrf}, "name": {"hk-02"}, "port": {"51821"}, "subnet": {"10.1.0.0/24"},
		"dns": {"1.1.1.1, 9.9.9.9"}, "obfuscation": {"true"}, "auto_start": {"true"},
	})
	if status != http.StatusSeeOther {
		t.Fatalf("create = %d, want 303", status)
	}

	commands := commandsOf(st, rowID)
	if len(commands) != 1 {
		t.Fatalf("commands = %d, want 1", len(commands))
	}
	cmd := commands[0]
	if cmd.Method != "POST" || cmd.Path != "/api/servers" {
		t.Errorf("queued %s %s, want POST /api/servers", cmd.Method, cmd.Path)
	}
	body := decodeCommandBody(t, cmd)
	for _, want := range []string{`"name":"hk-02"`, `"port":51821`, `"obfuscation":true`, `"auto_start":true`, `"dns":["1.1.1.1","9.9.9.9"]`} {
		if !strings.Contains(body, want) {
			t.Errorf("the body %s does not carry %s", body, want)
		}
	}
	// A field the operator left alone is left out, so the installation's own
	// default decides rather than receiving a false.
	if strings.Contains(body, "dns_via_server") {
		t.Errorf("an untouched switch was sent: %s", body)
	}
}

func TestAddClientQueuesTheQuotaAndTheExpiry(t *testing.T) {
	_, st, _, raw := newPanel(t)
	client, jar := browser(t, raw)
	signIn(t, client, jar)
	rowID, sid, _ := enrolledBox(t, st, raw)
	csrf := cookieValue(jar, csrfCookie)

	status := postForm(t, client, "/installations/"+rowID+"/servers/"+sid+"/clients", url.Values{
		"csrf": {csrf}, "name": {"phone"}, "allowed_ips": {"0.0.0.0/0"},
		"traffic_limit": {"50"}, "traffic_limit_unit": {"GB"},
		"suspend_at": {"2026-12-31T12:00"},
	})
	if status != http.StatusSeeOther {
		t.Fatalf("add client = %d, want 303", status)
	}
	commands := commandsOf(st, rowID)
	if len(commands) != 1 || commands[0].Path != "/api/servers/s1/clients" {
		t.Fatalf("commands = %+v, want one add-client", commands)
	}
	body := decodeCommandBody(t, commands[0])
	if !strings.Contains(body, `"traffic_limit":53687091200`) {
		t.Errorf("50 GB is not 53687091200 bytes in %s", body)
	}
	if !strings.Contains(body, `"suspend_at":"2026-12-31T12:00:00Z"`) {
		t.Errorf("the expiry is not RFC 3339 in %s", body)
	}
}

func TestAClientActionQueuesTheRightRoute(t *testing.T) {
	_, st, _, raw := newPanel(t)
	client, jar := browser(t, raw)
	signIn(t, client, jar)
	rowID, sid, cid := enrolledBox(t, st, raw)
	csrf := cookieValue(jar, csrfCookie)

	for _, action := range []string{"suspend", "activate", "resettraffic"} {
		if status := postForm(t, client, "/installations/"+rowID+"/servers/"+sid+"/clients/"+cid+"/"+action,
			url.Values{"csrf": {csrf}}); status != http.StatusSeeOther {
			t.Fatalf("%s = %d, want 303", action, status)
		}
	}
	commands := commandsOf(st, rowID)
	if len(commands) != 3 {
		t.Fatalf("commands = %d, want 3", len(commands))
	}
	want := map[string]bool{
		"POST /api/servers/s1/clients/c1/suspend":       false,
		"POST /api/servers/s1/clients/c1/activate":      false,
		"POST /api/servers/s1/clients/c1/reset-traffic": false,
	}
	for _, cmd := range commands {
		key := cmd.Method + " " + cmd.Path
		if _, ok := want[key]; !ok {
			t.Errorf("unexpected command %s", key)
			continue
		}
		want[key] = true
	}
	for key, seen := range want {
		if !seen {
			t.Errorf("%s was never queued", key)
		}
	}
}

// base64Decode is what the store does to a command body before it is queued.
func base64Decode(encoded string) ([]byte, error) {
	return base64.StdEncoding.DecodeString(encoded)
}

// decodeCommandBody is the JSON a command carries, base64 decoded.
func decodeCommandBody(t *testing.T, cmd store.Command) string {
	t.Helper()
	if cmd.Body == "" {
		return ""
	}
	raw, err := base64Decode(cmd.Body)
	if err != nil {
		t.Fatalf("the body is not base64: %v", err)
	}
	return string(raw)
}

func TestAFetchQueuesANamedReadAndThePageShowsTheAnswer(t *testing.T) {
	_, st, _, raw := newPanel(t)
	client, jar := browser(t, raw)
	signIn(t, client, jar)
	rowID, sid, _ := enrolledBox(t, st, raw)
	csrf := cookieValue(jar, csrfCookie)

	status := postForm(t, client, "/installations/"+rowID+"/fetch", url.Values{
		"csrf": {csrf}, "view": {"server-config"}, "sid": {sid}, "back": {"/installations/" + rowID + "/servers/" + sid + "/advanced"},
	})
	if status != http.StatusSeeOther {
		t.Fatalf("fetch = %d, want 303", status)
	}
	commands := commandsOf(st, rowID)
	if len(commands) != 1 {
		t.Fatalf("commands = %d, want 1", len(commands))
	}
	cmd := commands[0]
	if cmd.Method != "GET" || cmd.Path != "/api/servers/s1/config" {
		t.Fatalf("queued %s %s, want GET /api/servers/s1/config", cmd.Method, cmd.Path)
	}
	if cmd.Label != "view:server-config:s1" {
		t.Errorf("label = %q, want view:server-config:s1", cmd.Label)
	}

	// The answer arrives on the next beat, and the page shows it indented.
	st.ApplyResults(rowID, []contract.ControllerResult{{
		ID: cmd.ID, Status: 200,
		Body: base64Encode(`{"server_id":"s1","config_path":"/etc/amnezia/wg-s1.conf"}`),
	}})
	resp, err := client.Get("http://panel/installations/" + rowID + "/servers/" + sid + "/advanced")
	if err != nil {
		t.Fatalf("GET the server page: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	page := string(body)
	if !strings.Contains(page, `"config_path": "/etc/amnezia/wg-s1.conf"`) {
		t.Errorf("the answer is not on the page indented:\n%s", page)
	}
	if !strings.Contains(page, "Server config") {
		t.Error("the card for the read is not on the page")
	}
}

func TestTheDeleteFormNeedsTheServersName(t *testing.T) {
	_, st, _, raw := newPanel(t)
	client, jar := browser(t, raw)
	signIn(t, client, jar)
	rowID, sid, _ := enrolledBox(t, st, raw)
	csrf := cookieValue(jar, csrfCookie)

	if status := postForm(t, client, "/installations/"+rowID+"/servers/"+sid+"/delete",
		url.Values{"csrf": {csrf}, "confirm": {"wrong"}}); status != http.StatusBadRequest {
		t.Fatalf("a wrong name = %d, want 400", status)
	}
	if commands := commandsOf(st, rowID); len(commands) != 0 {
		t.Fatalf("a refused deletion queued %+v", commands)
	}

	if status := postForm(t, client, "/installations/"+rowID+"/servers/"+sid+"/delete",
		url.Values{"csrf": {csrf}, "confirm": {"hk-01"}}); status != http.StatusSeeOther {
		t.Fatalf("the right name = %d, want 303", status)
	}
	commands := commandsOf(st, rowID)
	if len(commands) != 1 || commands[0].Method != "DELETE" || commands[0].Path != "/api/servers/s1" {
		t.Fatalf("commands = %+v, want one DELETE", commands)
	}
}

func TestTheAllowListIsTheWholeOfWhatACommandMayReach(t *testing.T) {
	_, st, _, raw := newPanel(t)
	client, jar := browser(t, raw)
	signIn(t, client, jar)
	rowID, _, _ := enrolledBox(t, st, raw)
	csrf := cookieValue(jar, csrfCookie)

	// In the table, and inside the scopes the box reported.
	if status := postForm(t, client, "/installations/"+rowID+"/command", url.Values{
		"csrf": {csrf}, "method": {"POST"}, "path": {"/api/servers/s1/stop"},
	}); status != http.StatusSeeOther {
		t.Fatalf("a listed route = %d, want 303", status)
	}
	// In the installation's API but outside every scope a token reaches.
	for _, path := range []string{"/api/settings", "/api/backup", "/api/system/audit-log", "/api/system/refresh-ip"} {
		if status := postForm(t, client, "/installations/"+rowID+"/command", url.Values{
			"csrf": {csrf}, "method": {"POST"}, "path": {path},
		}); status != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400: it is outside the controller's allow list", path, status)
		}
	}
	// A method the table does not carry for that route.
	if status := postForm(t, client, "/installations/"+rowID+"/command", url.Values{
		"csrf": {csrf}, "method": {"DELETE"}, "path": {"/api/servers/s1/stop"},
	}); status != http.StatusBadRequest {
		t.Errorf("a method the table does not carry = %d, want 400", status)
	}
	if commands := commandsOf(st, rowID); len(commands) != 1 {
		t.Errorf("commands = %d, want only the one that was allowed", len(commands))
	}
}
