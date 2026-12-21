package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"testing"

	"amneziawg-controller/internal/accounts"
	"amneziawg-controller/internal/contract"
	"amneziawg-controller/internal/store"
)

const accountTestPassword = "another-long-password"

// addAccount creates one managed account directly in the store, hashing the
// password the way the handler does.
func addAccount(t *testing.T, st *store.Store, username, password, role string, permissions, ids []string) accounts.User {
	t.Helper()
	hash, err := HashPassword(password)
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	user, err := st.CreateAccount(username, hash, role, permissions, ids, false, "admin")
	if err != nil {
		t.Fatalf("CreateAccount(%s): %v", username, err)
	}
	return user
}

// enrollRow enrols one scripted installation with one server and one client,
// and answers the controller row id.
func enrollRow(t *testing.T, st *store.Store, raw *http.Client, label, instanceID, sid, serverName, cid, clientName string) string {
	t.Helper()
	issued, err := st.IssueJoinKeys(1, label, 1, 3600, "test")
	if err != nil {
		t.Fatalf("issue key for %s: %v", label, err)
	}
	box := scriptedInstallation(t, raw, issued[0].Token, instanceID)
	box.Document.Inventory = &contract.InstanceInventory{
		Servers: []contract.InventoryServer{{
			ID: sid, Name: serverName, Protocol: "amneziawg", Status: "running",
			PublicIP: "203.0.113.9", Endpoint: "vpn.example.com", Port: 51820,
			Subnet: "10.0.0.0/24", ClientsCount: 1,
			Clients: []contract.InventoryClient{{
				ID: cid, Name: clientName, Status: "active", ClientIP: "10.0.0.2",
				AllowedIPs: "0.0.0.0/0,::/0", TrafficUsed: 1 << 20, TrafficLimit: 1 << 30,
			}},
		}},
	}
	if _, _, err := box.Beat(0); err != nil {
		t.Fatalf("enrolling %s: %v", label, err)
	}
	for _, row := range st.Installations() {
		if row.InstanceID == instanceID {
			return row.ID
		}
	}
	t.Fatalf("no row for %s after its enrolling beat", instanceID)
	return ""
}

// tryLogin walks the real login form as username/password and answers the POST
// status, leaving the session cookie in jar when it succeeded.
func tryLogin(t *testing.T, client *http.Client, jar *cookiejar.Jar, username, password string) int {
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
	form := url.Values{"user": {username}, "password": {password}, "csrf": {csrf}}
	resp, err = client.PostForm("http://panel/login", form)
	if err != nil {
		t.Fatalf("POST /login: %v", err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	return resp.StatusCode
}

func signInAccount(t *testing.T, client *http.Client, jar *cookiejar.Jar, username, password string) {
	t.Helper()
	if status := tryLogin(t, client, jar, username, password); status != http.StatusSeeOther {
		t.Fatalf("login as %q = %d, want 303", username, status)
	}
}

func newAccountBrowser(t *testing.T, raw *http.Client) (*http.Client, *cookiejar.Jar) {
	t.Helper()
	return browser(t, raw)
}

func expect(t *testing.T, client *http.Client, method, path, csrf string, form url.Values, want int) (string, string) {
	t.Helper()
	if method == http.MethodGet {
		status, _, body := getBody(t, client, path)
		if status != want {
			t.Errorf("GET %s = %d, want %d", path, status, want)
		}
		return "", body
	}
	values := url.Values{}
	for k, v := range form {
		values[k] = v
	}
	values.Set("csrf", csrf)
	status, location, body := submitBody(t, client, csrf, path, values)
	if status != want {
		t.Errorf("%s %s = %d, want %d: %s", method, path, status, want, body)
	}
	return location, body
}

func csrfOf(t *testing.T, jar *cookiejar.Jar) string {
	t.Helper()
	csrf := cookieValue(jar, csrfCookie)
	if csrf == "" {
		t.Fatal("no CSRF cookie in the jar")
	}
	return csrf
}

// TestManagedViewerIsReadOnly checks the viewer role across the UI and every
// write action: read pages and named reads work, everything that changes an
// installation, key or account is a 403 with no form offered.
func TestManagedViewerIsReadOnly(t *testing.T) {
	_, st, _, raw := newPanel(t)
	rowA := enrollRow(t, st, raw, "edge-a", "inst-a", "s1", "hk-01", "c1", "laptop")
	rowB := enrollRow(t, st, raw, "edge-b", "inst-b", "s2", "fra-01", "c2", "phone")
	addAccount(t, st, "vera", accountTestPassword, accounts.RoleViewer, nil, nil)

	client, jar := newAccountBrowser(t, raw)
	signInAccount(t, client, jar, "vera", accountTestPassword)
	csrf := csrfOf(t, jar)

	// Fleet, keys and events are read pages; the sidebar shows the read links
	// and the account link, never Users or another write surface.
	_, fleet := expect(t, client, http.MethodGet, "/", "", nil, http.StatusOK)
	for _, want := range []string{"edge-a", "edge-b", `href="/keys"`, `href="/events"`, `href="/account"`} {
		if !strings.Contains(fleet, want) {
			t.Errorf("viewer fleet page lacks %q", want)
		}
	}
	for _, forbidden := range []string{`href="/users"`, `href="/keys/new"`} {
		if strings.Contains(fleet, forbidden) {
			t.Errorf("viewer fleet page offers %q", forbidden)
		}
	}
	_, keys := expect(t, client, http.MethodGet, "/keys", "", nil, http.StatusOK)
	for _, forbidden := range []string{`action="/keys/new"`, `/revoke"`} {
		if strings.Contains(keys, forbidden) {
			t.Errorf("viewer keys page offers %q", forbidden)
		}
	}
	_, events := expect(t, client, http.MethodGet, "/events", "", nil, http.StatusOK)
	if !strings.Contains(events, rowA) || !strings.Contains(events, rowB) {
		t.Error("unrestricted viewer does not see both installations' events")
	}
	expect(t, client, http.MethodGet, "/users", "", nil, http.StatusForbidden)
	_, account := expect(t, client, http.MethodGet, "/account", "", nil, http.StatusOK)
	if !strings.Contains(account, `action="/account/password"`) {
		t.Error("the managed account's account page offers no password form")
	}

	// Installation and server pages read, but offer no write forms.
	for _, path := range []string{
		"/installations/" + rowA,
		"/installations/" + rowA + "/instance",
		"/installations/" + rowA + "/advanced",
		"/installations/" + rowA + "/danger",
		"/installations/" + rowA + "/servers/s1/clients",
		"/installations/" + rowA + "/servers/s1/settings",
		"/installations/" + rowA + "/servers/s1/advanced",
		"/installations/" + rowA + "/servers/s1/danger",
	} {
		_, body := expect(t, client, http.MethodGet, path, "", nil, http.StatusOK)
		for _, forbidden := range []string{
			`/rename"`, `/rotate"`, `/command"`,
			`action="/installations/` + rowA + `/servers"`,
			`action="/installations/` + rowA + `/servers/import"`,
			`action="/installations/` + rowA + `/servers/s1/update"`,
			`action="/installations/` + rowA + `/servers/s1/delete"`,
			`action="/installations/` + rowA + `/servers/s1/clients"`,
			`action="/installations/` + rowA + `/delete"`,
		} {
			if strings.Contains(body, forbidden) {
				t.Errorf("%s offers %q to a viewer", path, forbidden)
			}
		}
	}
	// Advanced still shows the read cards, whose fetch forms are the viewer's
	// one POST (a GET queued on the box, allowed by commands.read).
	_, advanced := expect(t, client, http.MethodGet, "/installations/"+rowA+"/advanced", "", nil, http.StatusOK)
	if !strings.Contains(advanced, `action="/installations/`+rowA+`/fetch"`) {
		t.Error("viewer's advanced page offers no named read")
	}

	// Named reads are allowed and queue a GET; every changing route is 403.
	location, _ := expect(t, client, http.MethodPost, "/installations/"+rowA+"/fetch", csrf, url.Values{
		"view": {"traffic"}, "back": {"/installations/" + rowA + "/advanced"},
	}, http.StatusSeeOther)
	if location != "/installations/"+rowA+"/advanced" {
		t.Errorf("viewer fetch redirected to %q", location)
	}
	commands := st.Commands(rowA)
	if len(commands) == 0 || commands[0].Method != "GET" || commands[0].Actor != "vera" {
		t.Errorf("viewer's named read was not queued as vera: %+v", commands)
	}
	keyID := st.JoinKeys()[0].ID
	for _, path := range []string{
		"/installations/" + rowA + "/servers",
		"/installations/" + rowA + "/servers/import",
		"/installations/" + rowA + "/servers/s1/start",
		"/installations/" + rowA + "/servers/s1/stop",
		"/installations/" + rowA + "/servers/s1/update",
		"/installations/" + rowA + "/servers/s1/delete",
		"/installations/" + rowA + "/servers/s1/clients",
		"/installations/" + rowA + "/servers/s1/clients/c1/suspend",
		"/installations/" + rowA + "/servers/s1/clients/c1/delete",
		"/installations/" + rowA + "/command",
		"/installations/" + rowA + "/rename",
		"/installations/" + rowA + "/rotate",
		"/installations/" + rowA + "/delete",
		"/keys/new",
		"/keys/" + keyID + "/revoke",
		"/users",
		"/users/primary/delete",
	} {
		expect(t, client, http.MethodPost, path, csrf, url.Values{"name": {"x"}, "confirm": {"hk-01"}, "path": {"/api/servers"}, "method": {"GET"}}, http.StatusForbidden)
	}
	// The viewer's own password form is the one account write allowed.
	expect(t, client, http.MethodPost, "/account/password", csrf, url.Values{
		"current_password": {accountTestPassword}, "new_password": {"viewer-new-password"}, "confirm": {"viewer-new-password"},
	}, http.StatusSeeOther)
}

// TestScopedServerConfigEditsOnlyItsInstallation covers the selected-server
// configuration role: inside its installation it edits servers and clients and
// queues reads, the console obeys the same permissions, and everything outside
// the scope or above its role is refused.
func TestScopedServerConfigEditsOnlyItsInstallation(t *testing.T) {
	_, st, _, raw := newPanel(t)
	rowA := enrollRow(t, st, raw, "edge-a", "inst-a", "s1", "hk-01", "c1", "laptop")
	rowB := enrollRow(t, st, raw, "edge-b", "inst-b", "s2", "fra-01", "c2", "phone")
	editor := addAccount(t, st, "edit-a", accountTestPassword, accounts.RoleServerConfig, nil, []string{rowA})

	// A read command on the other installation, queued by the admin, exists
	// only so the scoped account can be refused on its body.
	otherCmd, err := st.QueueCommand(rowB, "GET", "/api/servers", "", "view:traffic", "admin")
	if err != nil {
		t.Fatal(err)
	}

	client, jar := newAccountBrowser(t, raw)
	signInAccount(t, client, jar, "edit-a", accountTestPassword)
	csrf := csrfOf(t, jar)

	// Fleet list, JSON and events are all trimmed to the allowed row.
	_, fleet := expect(t, client, http.MethodGet, "/", "", nil, http.StatusOK)
	if !strings.Contains(fleet, "edge-a") || strings.Contains(fleet, "edge-b") {
		t.Error("scoped editor's fleet page names an installation outside its scope")
	}
	if strings.Contains(fleet, `href="/keys"`) || strings.Contains(fleet, `href="/events"`) || strings.Contains(fleet, `href="/users"`) {
		t.Error("scoped editor's sidebar offers join keys, events or users")
	}
	_, rawInstalls := expect(t, client, http.MethodGet, "/api/installations", "", nil, http.StatusOK)
	var installs struct {
		Installations []struct {
			ID string `json:"id"`
		} `json:"installations"`
	}
	if err := json.Unmarshal([]byte(rawInstalls), &installs); err != nil || len(installs.Installations) != 1 || installs.Installations[0].ID != rowA {
		t.Errorf("scoped /api/installations = %s, want only %s", rawInstalls, rowA)
	}
	// The server_config role has no events.view at all.
	expect(t, client, http.MethodGet, "/events", "", nil, http.StatusForbidden)
	expect(t, client, http.MethodGet, "/api/events", "", nil, http.StatusForbidden)

	// Its own pages render the write forms it may use.
	_, summary := expect(t, client, http.MethodGet, "/installations/"+rowA, "", nil, http.StatusOK)
	if strings.Contains(summary, `/rename"`) {
		t.Error("server_config was offered the rename form")
	}
	_, advanced := expect(t, client, http.MethodGet, "/installations/"+rowA+"/advanced", "", nil, http.StatusOK)
	for _, want := range []string{`action="/installations/` + rowA + `/command"`, `action="/installations/` + rowA + `/fetch"`} {
		if !strings.Contains(advanced, want) {
			t.Errorf("editor advanced page lacks %q", want)
		}
	}
	if strings.Contains(advanced, `/rotate"`) {
		t.Error("server_config was offered the rotate form")
	}
	_, instance := expect(t, client, http.MethodGet, "/installations/"+rowA+"/instance", "", nil, http.StatusOK)
	if !strings.Contains(instance, `/servers/s1/stop"`) || strings.Contains(instance, `action="/installations/`+rowA+`/servers"`) {
		t.Error("instance page should allow start/stop but not creating servers for server_config")
	}
	_, danger := expect(t, client, http.MethodGet, "/installations/"+rowA+"/danger", "", nil, http.StatusOK)
	if strings.Contains(danger, `action="/installations/`+rowA+`/delete"`) {
		t.Error("server_config was offered the revoke installation form")
	}
	_, settings := expect(t, client, http.MethodGet, "/installations/"+rowA+"/servers/s1/settings", "", nil, http.StatusOK)
	if !strings.Contains(settings, `/servers/s1/update"`) {
		t.Error("server_config was not offered the server settings form")
	}
	_, clients := expect(t, client, http.MethodGet, "/installations/"+rowA+"/servers/s1/clients", "", nil, http.StatusOK)
	for _, want := range []string{`/servers/s1/clients"`, `/clients/c1/update"`, `/clients/c1/suspend"`, `/clients/c1/delete"`} {
		if !strings.Contains(clients, want) {
			t.Errorf("server_config client page lacks %q", want)
		}
	}
	_, serverDanger := expect(t, client, http.MethodGet, "/installations/"+rowA+"/servers/s1/danger", "", nil, http.StatusOK)
	if strings.Contains(serverDanger, `/servers/s1/delete"`) {
		t.Error("server_config was offered server deletion")
	}
	expect(t, client, http.MethodGet, "/installations/"+rowB, "", nil, http.StatusForbidden)
	expect(t, client, http.MethodGet, "/keys", "", nil, http.StatusForbidden)
	expect(t, client, http.MethodGet, "/events", "", nil, http.StatusForbidden)

	// Allowed actions on its own installation queue the installation's API.
	queue := func(path string, form url.Values, want int) {
		t.Helper()
		expect(t, client, http.MethodPost, path, csrf, form, want)
	}
	queue("/installations/"+rowA+"/servers/s1/update", url.Values{"endpoint": {"vpn.example.com"}}, http.StatusSeeOther)
	queue("/installations/"+rowA+"/servers/s1/stop", url.Values{}, http.StatusSeeOther)
	queue("/installations/"+rowA+"/servers/s1/clients", url.Values{"name": {"tablet"}}, http.StatusSeeOther)
	queue("/installations/"+rowA+"/servers/s1/clients/c1/suspend", url.Values{}, http.StatusSeeOther)
	queue("/installations/"+rowA+"/fetch", url.Values{"view": {"traffic"}, "back": {"/installations/" + rowA + "/advanced"}}, http.StatusSeeOther)
	queue("/installations/"+rowA+"/command", url.Values{"method": {"POST"}, "path": {"/api/servers/s1/start"}, "label": {"start-s1"}}, http.StatusSeeOther)
	queue("/installations/"+rowA+"/command", url.Values{"method": {"GET"}, "path": {"/api/servers"}, "label": {"list"}}, http.StatusSeeOther)
	var sawStart, sawUpdate, sawClient, sawRead bool
	for _, cmd := range st.Commands(rowA) {
		if cmd.Actor != editor.Username {
			t.Errorf("queued command actor = %q, want %q", cmd.Actor, editor.Username)
		}
		switch {
		case cmd.Method == "POST" && cmd.Path == "/api/servers/s1/start":
			sawStart = true
		case cmd.Method == "PUT" && cmd.Path == "/api/servers/s1":
			sawUpdate = true
		case cmd.Method == "POST" && cmd.Path == "/api/servers/s1/clients":
			sawClient = true
		case cmd.Method == "GET" && cmd.Path == "/api/servers":
			sawRead = true
		}
	}
	if !sawStart || !sawUpdate || !sawClient || !sawRead {
		t.Errorf("commands queued by editor missing: start=%v update=%v client=%v read=%v", sawStart, sawUpdate, sawClient, sawRead)
	}

	// Above its role: create/delete server, rename/revoke/rotate the box,
	// keys, accounts and the other installation are all 403.
	for _, path := range []string{
		"/installations/" + rowA + "/servers",
		"/installations/" + rowA + "/servers/import",
		"/installations/" + rowA + "/servers/s1/delete",
		"/installations/" + rowA + "/rename",
		"/installations/" + rowA + "/rotate",
		"/installations/" + rowA + "/delete",
		"/installations/" + rowB + "/servers/s2/update",
		"/installations/" + rowB + "/fetch",
		"/keys/new",
		"/users",
	} {
		expect(t, client, http.MethodPost, path, csrf, url.Values{"name": {"x"}, "confirm": {"hk-01"}, "view": {"traffic"}}, http.StatusForbidden)
	}
	// The console is not a way around the missing create/delete permissions.
	queue("/installations/"+rowA+"/command", url.Values{"method": {"POST"}, "path": {"/api/servers"}, "label": {"create"}}, http.StatusForbidden)
	queue("/installations/"+rowA+"/command", url.Values{"method": {"DELETE"}, "path": {"/api/servers/s1"}, "label": {"delete"}}, http.StatusForbidden)
	// Downloading a command body on the other installation is refused.
	expect(t, client, http.MethodGet, "/commands/"+otherCmd.ID+"/body", "", nil, http.StatusForbidden)
}

// TestServerAdminManagesInstallationsButNotGlobalSurfaces covers the
// server_admin role: it can rename/revoke installations and manage servers and
// clients, but join keys, events and accounts are outside its role.
func TestServerAdminManagesInstallationsButNotGlobalSurfaces(t *testing.T) {
	_, st, _, raw := newPanel(t)
	rowA := enrollRow(t, st, raw, "edge-a", "inst-a", "s1", "hk-01", "c1", "laptop")
	addAccount(t, st, "ops", accountTestPassword, accounts.RoleServerAdmin, nil, nil)
	client, jar := newAccountBrowser(t, raw)
	signInAccount(t, client, jar, "ops", accountTestPassword)
	csrf := csrfOf(t, jar)

	_, fleet := expect(t, client, http.MethodGet, "/", "", nil, http.StatusOK)
	if strings.Contains(fleet, `href="/keys"`) || strings.Contains(fleet, `href="/events"`) || strings.Contains(fleet, `href="/users"`) {
		t.Error("server_admin's sidebar offers keys, events or users")
	}
	for _, path := range []string{"/keys", "/events", "/users"} {
		expect(t, client, http.MethodGet, path, "", nil, http.StatusForbidden)
	}
	expect(t, client, http.MethodPost, "/installations/"+rowA+"/rename", csrf, url.Values{"name": {"edge-renamed"}}, http.StatusSeeOther)
	if row, _ := st.Installation(rowA); row.Name != "edge-renamed" {
		t.Errorf("rename did not take effect: %+v", row)
	}
	expect(t, client, http.MethodPost, "/installations/"+rowA+"/servers", csrf, url.Values{"name": {"hk-02"}}, http.StatusSeeOther)
	expect(t, client, http.MethodPost, "/installations/"+rowA+"/servers/s1/delete", csrf, url.Values{"confirm": {"hk-01"}}, http.StatusSeeOther)
	expect(t, client, http.MethodPost, "/installations/"+rowA+"/command", csrf, url.Values{"method": {"GET"}, "path": {"/api/servers"}}, http.StatusSeeOther)
	expect(t, client, http.MethodPost, "/keys/new", csrf, url.Values{"label": {"x"}}, http.StatusForbidden)
	expect(t, client, http.MethodPost, "/installations/"+rowA+"/rotate", csrf, url.Values{}, http.StatusForbidden)
	expect(t, client, http.MethodPost, "/installations/"+rowA+"/delete", csrf, url.Values{}, http.StatusSeeOther)
	if _, ok := st.Installation(rowA); ok {
		t.Error("server_admin's revoke did not remove the installation")
	}
}

// TestFeatureAccountUsesOnlySelectedPermissions builds a custom account with
// clients.manage, commands.read and commands.run only: client writes work, the
// console obeys the missing server permissions, and a scoped keys.issue account
// can rotate only its own installation.
func TestFeatureAccountUsesOnlySelectedPermissions(t *testing.T) {
	_, st, _, raw := newPanel(t)
	rowA := enrollRow(t, st, raw, "edge-a", "inst-a", "s1", "hk-01", "c1", "laptop")
	rowB := enrollRow(t, st, raw, "edge-b", "inst-b", "s2", "fra-01", "c2", "phone")
	addAccount(t, st, "featured", accountTestPassword, accounts.RoleFeature,
		[]string{accounts.PermClientsManage, accounts.PermCommandsRead, accounts.PermCommandsRun}, nil)
	addAccount(t, st, "rotator", accountTestPassword, accounts.RoleFeature,
		[]string{accounts.PermKeysIssue}, []string{rowA})

	client, jar := newAccountBrowser(t, raw)
	signInAccount(t, client, jar, "featured", accountTestPassword)
	csrf := csrfOf(t, jar)

	// get permissions: the fleet landing, named reads, events and keys are closed.
	expect(t, client, http.MethodGet, "/", "", nil, http.StatusOK)
	expect(t, client, http.MethodGet, "/keys", "", nil, http.StatusForbidden)
	expect(t, client, http.MethodGet, "/events", "", nil, http.StatusForbidden)
	expect(t, client, http.MethodPost, "/installations/"+rowA+"/servers/s1/clients", csrf, url.Values{"name": {"tablet"}}, http.StatusSeeOther)
	expect(t, client, http.MethodPost, "/installations/"+rowA+"/fetch", csrf, url.Values{"view": {"traffic"}}, http.StatusSeeOther)
	expect(t, client, http.MethodPost, "/installations/"+rowA+"/command", csrf, url.Values{"method": {"GET"}, "path": {"/api/servers"}}, http.StatusSeeOther)
	expect(t, client, http.MethodPost, "/installations/"+rowA+"/command", csrf, url.Values{"method": {"PUT"}, "path": {"/api/servers/s1/clients/c1"}, "body": {"{}"}}, http.StatusSeeOther)
	// Not granted: server edits/starts and anything about the installation itself.
	expect(t, client, http.MethodPost, "/installations/"+rowA+"/servers/s1/update", csrf, url.Values{"endpoint": {"x"}}, http.StatusForbidden)
	expect(t, client, http.MethodPost, "/installations/"+rowA+"/servers/s1/start", csrf, url.Values{}, http.StatusForbidden)
	expect(t, client, http.MethodPost, "/installations/"+rowA+"/command", csrf, url.Values{"method": {"POST"}, "path": {"/api/servers/s1/stop"}}, http.StatusForbidden)
	expect(t, client, http.MethodPost, "/installations/"+rowA+"/rename", csrf, url.Values{"name": {"x"}}, http.StatusForbidden)

	// A scoped keys.issue account cannot open the fleet-wide keys page or
	// issue global keys, but can rotate the installation it is scoped to.
	rotClient, rotJar := newAccountBrowser(t, raw)
	signInAccount(t, rotClient, rotJar, "rotator", accountTestPassword)
	rotCSRF := csrfOf(t, rotJar)
	expect(t, rotClient, http.MethodGet, "/keys", "", nil, http.StatusForbidden)
	expect(t, rotClient, http.MethodPost, "/keys/new", rotCSRF, url.Values{"label": {"x"}}, http.StatusForbidden)
	_, body := expect(t, rotClient, http.MethodPost, "/installations/"+rowA+"/rotate", rotCSRF, url.Values{}, http.StatusOK)
	if !strings.Contains(body, "awgj_") {
		t.Error("scoped keys.issue rotation returned no key")
	}
	expect(t, rotClient, http.MethodPost, "/installations/"+rowB+"/rotate", rotCSRF, url.Values{}, http.StatusForbidden)
}

// TestAccountManagementAndSessionInvalidation walks the Users page as the
// super administrator: create, scope, edit, disable, delete, duplicate and
// validation refusals, the built-in operator's protections, self-protection and
// the managed account's own password change.
func TestAccountManagementAndSessionInvalidation(t *testing.T) {
	_, st, _, raw := newPanel(t)
	rowA := enrollRow(t, st, raw, "edge-a", "inst-a", "s1", "hk-01", "c1", "laptop")
	rowB := enrollRow(t, st, raw, "edge-b", "inst-b", "s2", "fra-01", "c2", "phone")

	admin, adminJar := browser(t, raw)
	signIn(t, admin, adminJar)
	csrf := csrfOf(t, adminJar)
	_, usersPage := expect(t, admin, http.MethodGet, "/users", "", nil, http.StatusOK)
	// No managed account exists yet, so there is no edit panel yet; the
	// built-in row and the new-user form are there.
	for _, want := range []string{"admin", "built-in", `action="/users"`, `value="viewer" selected`} {
		if !strings.Contains(usersPage, want) {
			t.Errorf("Users page lacks %q", want)
		}
	}

	// Create a managed viewer through the form.
	location, _ := expect(t, admin, http.MethodPost, "/users", csrf, url.Values{
		"username": {"newbie"}, "password": {"newbie-long-password"}, "role": {"viewer"},
	}, http.StatusSeeOther)
	if location != "/users" {
		t.Errorf("create user redirected to %q", location)
	}
	created, ok := st.AccountByName("newbie")
	if !ok {
		t.Fatal("the form created no account")
	}
	newbie, newbieJar := newAccountBrowser(t, raw)
	signInAccount(t, newbie, newbieJar, "newbie", "newbie-long-password")
	expect(t, newbie, http.MethodGet, "/", "", nil, http.StatusOK)

	// Edit role, scope and password together: the old session and old password
	// stop working, the new scope is enforced on the next login.
	expect(t, admin, http.MethodPost, "/users/"+created.ID, csrf, url.Values{
		"username":                  {"newbie"},
		"password":                  {"updated-long-password"},
		"role":                      {"feature"},
		"permission_clients.manage": {"1"},
		"scope_" + rowA:             {"1"},
	}, http.StatusSeeOther)
	if status, _, _ := getBody(t, newbie, "/"); status != http.StatusSeeOther {
		t.Errorf("pre-edit session after an account update = %d, want 303", status)
	}
	oldClient, oldJar := newAccountBrowser(t, raw)
	if status := tryLogin(t, oldClient, oldJar, "newbie", "newbie-long-password"); status != http.StatusUnauthorized {
		t.Errorf("old password after edit = %d, want 401", status)
	}
	fresh, freshJar := newAccountBrowser(t, raw)
	signInAccount(t, fresh, freshJar, "newbie", "updated-long-password")
	_, rawInstalls := expect(t, fresh, http.MethodGet, "/api/installations", "", nil, http.StatusOK)
	if !strings.Contains(rawInstalls, rowA) || strings.Contains(rawInstalls, rowB) {
		t.Errorf("edited feature account /api/installations = %s, want only %s", rawInstalls, rowA)
	}
	// clients.manage was granted, so it can add a client now on its own row.
	freshCSRF := csrfOf(t, freshJar)
	expect(t, fresh, http.MethodPost, "/installations/"+rowA+"/servers/s1/clients", freshCSRF, url.Values{"name": {"tablet"}}, http.StatusSeeOther)
	expect(t, fresh, http.MethodPost, "/installations/"+rowB+"/servers/s2/clients", freshCSRF, url.Values{"name": {"tablet"}}, http.StatusForbidden)

	// Changing the role away from feature clears the custom permission list
	// and an empty scope means all installations; an empty password keeps the
	// current hash.
	expect(t, admin, http.MethodPost, "/users/"+created.ID, csrf, url.Values{
		"username": {"newbie"}, "role": {"viewer"},
	}, http.StatusSeeOther)
	viewer, viewerJar := newAccountBrowser(t, raw)
	signInAccount(t, viewer, viewerJar, "newbie", "updated-long-password")
	_, rawInstalls = expect(t, viewer, http.MethodGet, "/api/installations", "", nil, http.StatusOK)
	if !strings.Contains(rawInstalls, rowA) || !strings.Contains(rawInstalls, rowB) {
		t.Errorf("viewer after role change /api/installations = %s, want both rows", rawInstalls)
	}

	// Disable: existing cookie and new logins are refused. Re-enable works.
	expect(t, admin, http.MethodPost, "/users/"+created.ID, csrf, url.Values{
		"username": {"newbie"}, "role": {"viewer"}, "disabled": {"1"},
	}, http.StatusSeeOther)
	if status, _, _ := getBody(t, viewer, "/"); status != http.StatusSeeOther {
		t.Errorf("disabled account's session = %d, want 303", status)
	}
	disabledClient, disabledJar := newAccountBrowser(t, raw)
	if status := tryLogin(t, disabledClient, disabledJar, "newbie", "updated-long-password"); status != http.StatusUnauthorized {
		t.Errorf("disabled account login = %d, want 401", status)
	}
	expect(t, admin, http.MethodPost, "/users/"+created.ID, csrf, url.Values{
		"username": {"newbie"}, "role": {"viewer"},
	}, http.StatusSeeOther)
	enabledClient, enabledJar := newAccountBrowser(t, raw)
	signInAccount(t, enabledClient, enabledJar, "newbie", "updated-long-password")

	// Delete: the session ends and the password stops working.
	expect(t, admin, http.MethodPost, "/users/"+created.ID+"/delete", csrf, url.Values{}, http.StatusSeeOther)
	if status, _, _ := getBody(t, enabledClient, "/"); status != http.StatusSeeOther {
		t.Errorf("deleted account's session = %d, want 303", status)
	}
	goneClient, goneJar := newAccountBrowser(t, raw)
	if status := tryLogin(t, goneClient, goneJar, "newbie", "updated-long-password"); status != http.StatusUnauthorized {
		t.Errorf("deleted account login = %d, want 401", status)
	}

	// The account validators' refusals keep their status codes; the built-in
	// row is read-only on every account route.
	refusals := []struct {
		path string
		form url.Values
		want int
	}{
		{"/users", url.Values{"username": {"admin"}, "password": {accountTestPassword}, "role": {"viewer"}}, http.StatusConflict},
		{"/users", url.Values{"username": {"x1"}, "password": {"short"}, "role": {"viewer"}}, http.StatusBadRequest},
		{"/users", url.Values{"username": {"x2"}, "password": {accountTestPassword}, "role": {"feature"}}, http.StatusBadRequest},
		{"/users", url.Values{"username": {"x3"}, "password": {accountTestPassword}, "role": {"feature"}, "permission_users.manage": {"1"}}, http.StatusBadRequest},
		{"/users", url.Values{"username": {"x4"}, "password": {accountTestPassword}, "role": {"server_config"}}, http.StatusBadRequest},
		{"/users", url.Values{"username": {"x5"}, "password": {accountTestPassword}, "role": {"viewer"}, "scope_missing": {"1"}}, http.StatusBadRequest},
		{"/users", url.Values{"username": {"x6"}, "password": {accountTestPassword}, "role": {"root"}}, http.StatusBadRequest},
		{"/users/primary", url.Values{"username": {"admin"}, "role": {"viewer"}}, http.StatusBadRequest},
		{"/users/primary/delete", url.Values{}, http.StatusBadRequest},
		{"/account/password", url.Values{"current_password": {"correct-horse-battery"}, "new_password": {"new-long-password"}, "confirm": {"new-long-password"}}, http.StatusBadRequest},
	}
	for _, tc := range refusals {
		expect(t, admin, http.MethodPost, tc.path, csrf, tc.form, tc.want)
	}
	expect(t, admin, http.MethodPost, "/users", csrf, url.Values{"username": {"dup"}, "password": {accountTestPassword}, "role": {"viewer"}}, http.StatusSeeOther)
	expect(t, admin, http.MethodPost, "/users", csrf, url.Values{"username": {"DUP"}, "password": {accountTestPassword}, "role": {"viewer"}}, http.StatusConflict)
	if dup, ok := st.AccountByName("dup"); ok {
		expect(t, admin, http.MethodPost, "/users/"+dup.ID+"/delete", csrf, url.Values{}, http.StatusSeeOther)
	}

	// A managed super administrator can manage other accounts but not disable,
	// demote or delete itself.
	root := addAccount(t, st, "root2", accountTestPassword, accounts.RoleSuperAdmin, nil, nil)
	rootClient, rootJar := newAccountBrowser(t, raw)
	signInAccount(t, rootClient, rootJar, "root2", accountTestPassword)
	rootCSRF := csrfOf(t, rootJar)
	expect(t, rootClient, http.MethodGet, "/users", "", nil, http.StatusOK)
	expect(t, rootClient, http.MethodPost, "/users/"+root.ID, rootCSRF, url.Values{"username": {"root2"}, "role": {"viewer"}}, http.StatusBadRequest)
	expect(t, rootClient, http.MethodPost, "/users/"+root.ID, rootCSRF, url.Values{"username": {"root2"}, "role": {"super_admin"}, "disabled": {"1"}}, http.StatusBadRequest)
	expect(t, rootClient, http.MethodPost, "/users/"+root.ID+"/delete", rootCSRF, url.Values{}, http.StatusBadRequest)
	expect(t, rootClient, http.MethodPost, "/users", rootCSRF, url.Values{"username": {"root-made"}, "password": {accountTestPassword}, "role": {"viewer"}}, http.StatusSeeOther)
	if mad, ok := st.AccountByName("root-made"); ok {
		expect(t, rootClient, http.MethodPost, "/users/"+mad.ID+"/delete", rootCSRF, url.Values{}, http.StatusSeeOther)
	}

	// A managed account changes its own password after proving the current
	// one; the change ends its sessions and the login page explains why.
	self := addAccount(t, st, "selfpager", accountTestPassword, accounts.RoleViewer, nil, nil)
	selfClient, selfJar := newAccountBrowser(t, raw)
	signInAccount(t, selfClient, selfJar, "selfpager", accountTestPassword)
	selfCSRF := csrfOf(t, selfJar)
	_, accountPage := expect(t, selfClient, http.MethodGet, "/account", "", nil, http.StatusOK)
	if !strings.Contains(accountPage, `action="/account/password"`) {
		t.Error("managed account page carries no password form")
	}
	expect(t, selfClient, http.MethodPost, "/account/password", selfCSRF, url.Values{
		"current_password": {"wrong-password"}, "new_password": {"self-new-long-password"}, "confirm": {"self-new-long-password"},
	}, http.StatusForbidden)
	location, _ = expect(t, selfClient, http.MethodPost, "/account/password", selfCSRF, url.Values{
		"current_password": {accountTestPassword}, "new_password": {"self-new-long-password"}, "confirm": {"self-new-long-password"},
	}, http.StatusSeeOther)
	if location != "/login?changed=1" {
		t.Errorf("own password change redirected to %q", location)
	}
	if status, _, _ := getBody(t, selfClient, "/"); status != http.StatusSeeOther {
		t.Errorf("own session after password change = %d, want 303", status)
	}
	oldSelf, oldSelfJar := newAccountBrowser(t, raw)
	if status := tryLogin(t, oldSelf, oldSelfJar, "selfpager", accountTestPassword); status != http.StatusUnauthorized {
		t.Errorf("old self password = %d, want 401", status)
	}
	newSelf, newSelfJar := newAccountBrowser(t, raw)
	signInAccount(t, newSelf, newSelfJar, "selfpager", "self-new-long-password")
	_, loginPageBody := expect(t, newAccountBrowser3(t, raw), http.MethodGet, "/login?changed=1", "", nil, http.StatusOK)
	if !strings.Contains(loginPageBody, "Password changed. Sign in again with the new password.") {
		t.Error("login page after a password change does not carry the explanation")
	}
	_ = self

	// The built-in admin session was never disturbed by managed account edits.
	expect(t, admin, http.MethodGet, "/", "", nil, http.StatusOK)
}

// newAccountBrowser3 is an anonymous no-redirect browser for reading a public
// page such as /login?changed=1.
func newAccountBrowser3(t *testing.T, raw *http.Client) *http.Client {
	t.Helper()
	client, _ := browser(t, raw)
	return client
}

// TestScopedViewerIsTrimmedToItsInstallation covers the read-only role when it
// is restricted: fleet, API, events and pages only show the chosen row, and
// keys (a fleet-wide page) and every write are closed.
func TestScopedViewerIsTrimmedToItsInstallation(t *testing.T) {
	_, st, _, raw := newPanel(t)
	rowA := enrollRow(t, st, raw, "edge-a", "inst-a", "s1", "hk-01", "c1", "laptop")
	rowB := enrollRow(t, st, raw, "edge-b", "inst-b", "s2", "fra-01", "c2", "phone")
	addAccount(t, st, "scoped-viewer", accountTestPassword, accounts.RoleViewer, nil, []string{rowA})
	client, jar := newAccountBrowser(t, raw)
	signInAccount(t, client, jar, "scoped-viewer", accountTestPassword)
	csrf := csrfOf(t, jar)

	_, fleet := expect(t, client, http.MethodGet, "/", "", nil, http.StatusOK)
	if !strings.Contains(fleet, "edge-a") || strings.Contains(fleet, "edge-b") {
		t.Error("scoped viewer's fleet page is not trimmed to its row")
	}
	if strings.Contains(fleet, `href="/keys"`) {
		t.Error("scoped viewer's sidebar offers the fleet-wide keys page")
	}
	_, rawInstalls := expect(t, client, http.MethodGet, "/api/installations", "", nil, http.StatusOK)
	if !strings.Contains(rawInstalls, rowA) || strings.Contains(rawInstalls, rowB) {
		t.Errorf("scoped viewer /api/installations = %s, want only %s", rawInstalls, rowA)
	}
	_, events := expect(t, client, http.MethodGet, "/events", "", nil, http.StatusOK)
	if !strings.Contains(events, rowA) || strings.Contains(events, rowB) {
		t.Error("scoped viewer's events page is not trimmed to its row")
	}
	_, rawEvents := expect(t, client, http.MethodGet, "/api/events", "", nil, http.StatusOK)
	if !strings.Contains(rawEvents, rowA) || strings.Contains(rawEvents, rowB) {
		t.Errorf("scoped viewer /api/events = %s, want only %s", rawEvents, rowA)
	}

	expect(t, client, http.MethodGet, "/installations/"+rowA, "", nil, http.StatusOK)
	expect(t, client, http.MethodGet, "/installations/"+rowB, "", nil, http.StatusForbidden)
	expect(t, client, http.MethodGet, "/keys", "", nil, http.StatusForbidden)
	_, advanced := expect(t, client, http.MethodGet, "/installations/"+rowA+"/servers/s1/advanced", "", nil, http.StatusOK)
	if !strings.Contains(advanced, `action="/installations/`+rowA+`/fetch"`) {
		t.Error("scoped viewer's server advanced page has no read card")
	}
	expect(t, client, http.MethodPost, "/installations/"+rowA+"/fetch", csrf, url.Values{"view": {"client-config"}, "sid": {"s1"}, "cid": {"c1"}}, http.StatusSeeOther)
	expect(t, client, http.MethodPost, "/installations/"+rowB+"/fetch", csrf, url.Values{"view": {"traffic"}}, http.StatusForbidden)
	expect(t, client, http.MethodPost, "/installations/"+rowA+"/servers/s1/clients", csrf, url.Values{"name": {"x"}}, http.StatusForbidden)
}

// TestEveryProtectedRouteHasAnAccessRule compares the routes the app registers
// with the allow list. A route added later without an entry fails here rather
// than silently passing through to its handler for every signed-in account.
func TestEveryProtectedRouteHasAnAccessRule(t *testing.T) {
	srv, _, _, _ := newPanel(t)
	for _, route := range srv.App().GetRoutes(true) {
		if route.Method == http.MethodHead {
			continue
		}
		path := route.Path
		for _, segment := range strings.Split(path, "/") {
			if strings.HasPrefix(segment, ":") {
				path = strings.Replace(path, "/"+segment, "/sample", 1)
			}
		}
		if publicPath(path) {
			continue
		}
		if _, _, ok := matchAccess(route.Method, path); !ok {
			t.Errorf("route %s %s has no entry in the access table", route.Method, route.Path)
		}
	}
}
