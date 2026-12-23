package server

import (
	"encoding/base64"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"amneziawg-controller/internal/contract"
)

// TestServerSettingsEditDNSIndependentlyOfTheSwitch: the installation API keeps
// the stored DNS list even while the server answers DNS itself, and accepts an
// empty list to clear it in that state. The form must mirror both.
func TestServerSettingsEditDNSIndependentlyOfTheSwitch(t *testing.T) {
	_, st, _, raw := newPanel(t)
	client, jar := browser(t, raw)
	signIn(t, client, jar)
	rowID, sid, _ := enrolledBox(t, st, raw)
	csrf := cookieValue(jar, csrfCookie)
	base := "/installations/" + rowID + "/servers/" + sid

	before := commandIDs(st, rowID)
	if status := postForm(t, client, base+"/update", url.Values{
		"csrf": {csrf}, "dns": {"9.9.9.9, 1.1.1.1"}, "dns_via_server": {"true"},
	}); status != http.StatusSeeOther {
		t.Fatalf("dns list while server answers DNS = %d, want 303", status)
	}
	wantQueued(t, st, rowID, before, "PUT", "/api/servers/"+sid,
		`"dns_via_server":true`, `"dns":["9.9.9.9","1.1.1.1"]`)

	before = commandIDs(st, rowID)
	if status := postForm(t, client, base+"/update", url.Values{
		"csrf": {csrf}, "dns_clear": {"1"}, "dns_via_server": {"true"},
	}); status != http.StatusSeeOther {
		t.Fatalf("clear stored DNS list = %d, want 303", status)
	}
	wantQueued(t, st, rowID, before, "PUT", "/api/servers/"+sid,
		`"dns_via_server":true`, `"dns":[]`)

	before = commandIDs(st, rowID)
	for name, form := range map[string]url.Values{
		"list beside clear": {"csrf": {csrf}, "dns": {"8.8.8.8"}, "dns_clear": {"1"}},
		"clear while off":   {"csrf": {csrf}, "dns_clear": {"1"}, "dns_via_server": {"false"}},
	} {
		if status := postForm(t, client, base+"/update", form); status != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400", name, status)
		}
	}
	if got := len(commandIDs(st, rowID)); got != len(before) {
		t.Errorf("refused DNS edits queued %d commands", got-len(before))
	}
}

// TestClientEditorClearsISettingsExplicitly checks the three states the API's
// UpdateClientRequest carries (keep, set, clear) are explicit controls and
// contradictory choices are refused before a command is queued.
func TestClientEditorClearsISettingsExplicitly(t *testing.T) {
	_, st, _, raw := newPanel(t)
	client, jar := browser(t, raw)
	signIn(t, client, jar)
	rowID, sid, cid := enrolledBox(t, st, raw)
	csrf := cookieValue(jar, csrfCookie)
	path := "/installations/" + rowID + "/servers/" + sid + "/clients/" + cid + "/update"

	before := commandIDs(st, rowID)
	if status := postForm(t, client, path, url.Values{
		"csrf": {csrf}, "clear_i_settings": {"1"}, "i1": {"1.2.3.4"},
	}); status != http.StatusSeeOther {
		t.Fatalf("clear I-settings = %d, want 303", status)
	}
	cmd := wantQueued(t, st, rowID, before, "PUT", "/api/servers/"+sid+"/clients/"+cid,
		`"apply_i_settings":true`, `"i_settings":{}`)
	if body := decodeCommandBody(t, cmd); strings.Contains(body, "1.2.3.4") {
		t.Errorf("hidden I-settings travelled beside the clear switch: %s", body)
	}

	before = commandIDs(st, rowID)
	for name, form := range map[string]url.Values{
		"apply and clear": {"csrf": {csrf}, "apply_i_settings": {"1"}, "clear_i_settings": {"1"}, "i1": {"1.2.3.4"}},
		"apply and empty": {"csrf": {csrf}, "apply_i_settings": {"1"}},
	} {
		if status := postForm(t, client, path, form); status != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400", name, status)
		}
	}
	if got := len(commandIDs(st, rowID)); got != len(before) {
		t.Errorf("refused I-settings edits queued %d commands", got-len(before))
	}
}

// TestServerSettingsDisablesMTUWhileRunning checks the edit is not offered by
// the page while the last beat reports the interface up, with the reason.
func TestServerSettingsDisablesMTUWhileRunning(t *testing.T) {
	_, st, _, raw := newPanel(t)
	client, jar := browser(t, raw)
	signIn(t, client, jar)
	rowID, sid, _ := enrolledBox(t, st, raw)
	page := html.UnescapeString(pageOf(t, client, "/installations/"+rowID+"/servers/"+sid+"/settings"))
	mtuInput := regexp.MustCompile(`<input[^>]*name="mtu"[^>]*>`).FindString(page)
	if mtuInput == "" {
		t.Fatal("the settings page has no MTU input")
	}
	if !strings.Contains(mtuInput, "disabled") {
		t.Errorf("the MTU input is not disabled while the server runs: %s", mtuInput)
	}
	if !strings.Contains(page, "stop the server to edit it") {
		t.Error("the settings page does not explain why MTU cannot be edited")
	}
}

// TestTheClientConfigHasASingleTrigger: the row's Config button queues the
// read; the disclosure only shows the answer, and the other named reads keep
// their own buttons.
func TestTheClientConfigHasASingleTrigger(t *testing.T) {
	_, st, _, raw := newPanel(t)
	client, jar := browser(t, raw)
	signIn(t, client, jar)
	rowID, sid, cid := enrolledBox(t, st, raw)
	page := html.UnescapeString(pageOf(t, client, "/installations/"+rowID+"/servers/"+sid+"/clients"))

	if got := strings.Count(page, `name="view" value="client-config"`); got != 1 {
		t.Errorf("client-config form appears %d times on the clients page, want 1", got)
	}
	for _, want := range []string{
		`name="view" value="client-config-both"`,
		`name="view" value="client-link"`,
		"Both .conf files",
		"vpn:// link",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the clients page lacks %q", want)
		}
	}

	csrf := cookieValue(jar, csrfCookie)
	before := commandIDs(st, rowID)
	if status := postForm(t, client, "/installations/"+rowID+"/fetch", url.Values{
		"csrf": {csrf}, "view": {"client-config-both"}, "sid": {sid}, "cid": {cid},
		"back": {"/installations/" + rowID + "/servers/" + sid + "/clients"},
	}); status != http.StatusSeeOther {
		t.Fatalf("config-both read = %d, want 303", status)
	}
	wantQueued(t, st, rowID, before, "GET", "/api/servers/"+sid+"/clients/"+cid+"/config-both")

	before = commandIDs(st, rowID)
	if status := postForm(t, client, "/installations/"+rowID+"/fetch", url.Values{
		"csrf": {csrf}, "view": {"server-info"}, "sid": {sid},
		"back": {"/installations/" + rowID + "/servers/" + sid + "/diagnostics"},
	}); status != http.StatusSeeOther {
		t.Fatalf("server-info read = %d, want 303", status)
	}
	wantQueued(t, st, rowID, before, "GET", "/api/servers/"+sid+"/info")

	serverPage := html.UnescapeString(pageOf(t, client, "/installations/"+rowID+"/servers/"+sid+"/diagnostics"))
	for _, want := range []string{"Server details", "Server config", "Clients, as the box reports them"} {
		if !strings.Contains(serverPage, want) {
			t.Errorf("the server diagnostics page lacks %q", want)
		}
	}
}

// TestWorkStatusAppearsNearTheAction: after a form queues work the page shows
// the sentence, state and waiting line; a failed answer shows its status and
// the waiting line disappears once settled.
func TestWorkStatusAppearsNearTheAction(t *testing.T) {
	_, st, _, raw := newPanel(t)
	client, jar := browser(t, raw)
	signIn(t, client, jar)
	rowID, sid, cid := enrolledBox(t, st, raw)
	csrf := cookieValue(jar, csrfCookie)
	base := "/installations/" + rowID + "/servers/" + sid

	before := commandIDs(st, rowID)
	if status, location := submit(t, client, csrf, base+"/stop", url.Values{}); status != http.StatusSeeOther || location != base {
		t.Fatalf("stop = %d to %q, want 303 to %q", status, location, base)
	}
	cmd := wantQueued(t, st, rowID, before, "POST", "/api/servers/"+sid+"/stop")
	page := html.UnescapeString(pageOf(t, client, base))
	for _, want := range []string{"Stop hk-01", "queued", "waiting for the box's next beat"} {
		if !strings.Contains(page, want) {
			t.Errorf("the server page lacks %q after queueing stop", want)
		}
	}

	st.ApplyResults(rowID, []contract.ControllerResult{{ID: cmd.ID, Status: 200, Body: base64.StdEncoding.EncodeToString([]byte(`{"ok":true}`))}})
	page = html.UnescapeString(pageOf(t, client, base))
	if !strings.Contains(page, "done") || strings.Contains(page, "waiting for the box's next beat") {
		t.Error("a settled command still reads as waiting, or has no done badge")
	}

	before = commandIDs(st, rowID)
	if status := postForm(t, client, base+"/clients/"+cid+"/update", url.Values{
		"csrf": {csrf}, "allowed_ips": {"0.0.0.0/0"},
	}); status != http.StatusSeeOther {
		t.Fatalf("client update = %d, want 303", status)
	}
	cmd = wantQueued(t, st, rowID, before, "PUT", "/api/servers/"+sid+"/clients/"+cid)
	st.ApplyResults(rowID, []contract.ControllerResult{{ID: cmd.ID, Status: 409, Error: "interface is running"}})
	page = html.UnescapeString(pageOf(t, client, base+"/clients"))
	for _, want := range []string{"Change laptop", "failed", "interface is running"} {
		if !strings.Contains(page, want) {
			t.Errorf("the clients page lacks %q after a failed command", want)
		}
	}
}

// TestClientMoreStaysOpenAcrossAutoRefresh: the client disclosure travels in
// ?open=<id>, the self-reload keeps that query and anchor, and a read card
// posted from inside it returns to the same open panel instead of folding it.
func TestClientMoreStaysOpenAcrossAutoRefresh(t *testing.T) {
	_, st, _, raw := newPanel(t)
	client, jar := browser(t, raw)
	signIn(t, client, jar)
	rowID, sid, cid := enrolledBox(t, st, raw)
	csrf := cookieValue(jar, csrfCookie)
	base := "/installations/" + rowID + "/servers/" + sid + "/clients"

	// A pending read gives the clients page its auto-refresh.
	if status := postForm(t, client, "/installations/"+rowID+"/fetch", url.Values{
		"csrf": {csrf}, "view": {"client-config"}, "sid": {sid}, "cid": {cid}, "back": {base},
	}); status != http.StatusSeeOther {
		t.Fatalf("queue client read = %d, want 303", status)
	}

	closed := html.UnescapeString(pageOf(t, client, base))
	if !strings.Contains(closed, `href="?open=`+cid+`#client-`+cid+`"`) {
		t.Error("the closed client row has no link that opens its panel")
	}
	if strings.Contains(closed, `class="more-panel open"`) {
		t.Error("a closed clients page rendered an open panel")
	}
	if !strings.Contains(closed, `action="/installations/`+rowID+`/servers/`+sid+`/clients/`+cid+`/update"`) {
		t.Error("the closed panel dropped its form from the page")
	}

	open := html.UnescapeString(pageOf(t, client, base+"?open="+cid))
	if !strings.Contains(open, `class="more-panel open" id="client-`+cid+`"`) {
		t.Error("?open= did not render the client's panel open")
	}
	if !strings.Contains(open, `http-equiv="refresh"`) || !strings.Contains(open, `url=`+base+`?open=`+cid+`#client-`+cid+`"`) {
		t.Error("the auto-refresh drops the open panel query or anchor")
	}
	if !strings.Contains(open, `value="`+base+`?open=`+cid+`"`) {
		t.Error("a read form inside the open panel would return to the folded page")
	}
}
