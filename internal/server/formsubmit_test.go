package server

import (
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"testing"

	"amneziawg-controller/internal/store"
)

// submit posts one form the way a browser does: every field the page draws,
// plus the CSRF token it carries, and no redirect followed.
func submit(t *testing.T, client *http.Client, csrf, path string, values url.Values) (int, string) {
	t.Helper()
	status, location, _ := submitBody(t, client, csrf, path, values)
	return status, location
}

// submitBody is submit with the answer's body, for the pages that render one.
func submitBody(t *testing.T, client *http.Client, csrf, path string, values url.Values) (int, string, string) {
	t.Helper()
	form := url.Values{"csrf": {csrf}}
	for key, value := range values {
		form[key] = value
	}
	noRedirect := &http.Client{
		Transport:     client.Transport,
		Jar:           client.Jar,
		Timeout:       client.Timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := noRedirect.PostForm("http://panel"+path, form)
	if err != nil {
		t.Fatalf("POST %s: %v", path, err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp.StatusCode, resp.Header.Get("Location"), string(body)
}

// wantQueued asserts that a form queued exactly one new command, and that it is
// the request the installation's own API expects.
func wantQueued(t *testing.T, st *store.Store, rowID string, before map[string]bool, method, path string, fragments ...string) store.Command {
	t.Helper()
	var added []store.Command
	for _, cmd := range st.Commands(rowID) {
		if !before[cmd.ID] {
			added = append(added, cmd)
		}
	}
	if len(added) != 1 {
		t.Fatalf("queued %d new commands, want 1", len(added))
	}
	cmd := added[0]
	if cmd.Method != method || cmd.Path != path {
		t.Fatalf("queued %s %s, want %s %s", cmd.Method, cmd.Path, method, path)
	}
	body := decodeCommandBody(t, cmd)
	for _, fragment := range fragments {
		if !strings.Contains(body, fragment) {
			t.Errorf("the body %s does not carry %s", body, fragment)
		}
	}
	return cmd
}

// commandIDs is what a row held before a form was posted. Two commands created
// in the same second share a CreatedAt, so the new one is found by its id
// rather than by taking the head of a list whose order is then arbitrary.
func commandIDs(st *store.Store, rowID string) map[string]bool {
	out := map[string]bool{}
	for _, cmd := range st.Commands(rowID) {
		out[cmd.ID] = true
	}
	return out
}

// TestEveryFormSubmitsAndQueuesItsOperation walks every form the templates
// carry and posts it with the values its page would send. A 200 or 303 proves
// the route, the CSRF check and the handler agree with the markup; the queued
// command proves the field names are the ones the handler reads.
//
// The form that finishes a first run is here too, on its own panel, because it
// is the one form reachable without a session.
func TestEveryFormSubmitsAndQueuesItsOperation(t *testing.T) {
	srv, st, _, raw := newPanel(t)
	client, jar := browser(t, raw)
	signIn(t, client, jar)
	rowID, sid, cid := enrolledBox(t, st, raw)
	csrf := cookieValue(jar, csrfCookie)
	base := "/installations/" + rowID
	serverBase := base + "/servers/" + sid

	// hit records the route pattern a case exercised; the set is compared
	// with the templates at the end, so a form with no case fails the build.
	covered := map[string]bool{}
	hit := func(pattern string) { covered[normaliseRoute(pattern)] = true }

	// The rename form.
	before := commandIDs(st, rowID)
	if status, location := submit(t, client, csrf, base+"/rename", url.Values{"name": {"edge-renamed"}}); status != http.StatusSeeOther || location != base {
		t.Fatalf("rename = %d to %q, want 303 to %q", status, location, base)
	}
	if row, ok := st.Installation(rowID); !ok || row.Name != "edge-renamed" {
		t.Errorf("the row is not renamed: %+v", row)
	}
	hit("/installations/:id/rename")

	// The create form, with every field a browser submits - including the
	// empty obfuscation block, which must leave the set to the box.
	create := url.Values{
		"name": {"hk-02"}, "port": {"51821"}, "subnet": {"10.1.0.0/24"}, "subnet_v6": {""},
		"mtu": {""}, "endpoint": {"vpn.example.com"}, "dns_via_server": {"false"},
		"dns": {"1.1.1.1, 9.9.9.9"}, "obfuscation": {""}, "auto_start": {""},
		"jc": {""}, "jmin": {""}, "jmax": {""}, "s1": {""}, "s2": {""}, "s3": {""}, "s4": {""},
		"h1": {""}, "h2": {""}, "h3": {""}, "h4": {""},
		"random_trailers": {"1"}, "disable_cookies": {"1"},
		"content_padding_addition": {""}, "rekey_after_time": {""}, "rekey_timeout": {""},
		"reject_after_time": {""}, "keepalive_timeout": {""}, "max_handshake_attempts": {""},
		"persistent_keepalive": {""},
	}
	if status, location := submit(t, client, csrf, base+"/servers", create); status != http.StatusSeeOther || location != base+"/instance" {
		t.Fatalf("create = %d to %q, want 303 to %q", status, location, base+"/instance")
	}
	wantQueued(t, st, rowID, before, "POST", "/api/servers",
		`"name":"hk-02"`, `"port":51821`, `"subnet":"10.1.0.0/24"`,
		`"endpoint":"vpn.example.com"`, `"dns_via_server":false`, `"dns":["1.1.1.1","9.9.9.9"]`)
	hit("/installations/:id/servers")

	// With the server answering DNS itself the list is not the clients'
	// resolver: the form hides it, and the handler drops a hidden field's
	// value rather than sending a list the box would ignore.
	before = commandIDs(st, rowID)
	if status := postForm(t, client, base+"/servers", url.Values{
		"csrf": {csrf}, "name": {"hk-03"}, "dns_via_server": {"true"},
		"dns": {"9.9.9.9"},
	}); status != http.StatusSeeOther {
		t.Fatalf("create with the server's own DNS = %d, want 303", status)
	}
	cmd := wantQueued(t, st, rowID, before, "POST", "/api/servers", `"dns_via_server":true`)
	if body := decodeCommandBody(t, cmd); strings.Contains(body, `"dns"`) {
		t.Errorf("the list travelled beside the server's own resolver: %s", body)
	}

	// The import form.
	before = commandIDs(st, rowID)
	conf := "[Interface]\nPrivateKey = abc\nListenPort = 51820\n"
	if status, location := submit(t, client, csrf, base+"/servers/import", url.Values{
		"name": {""}, "auto_start": {""}, "config": {conf},
	}); status != http.StatusSeeOther || location != base+"/instance" {
		t.Fatalf("import = %d to %q, want 303 to %q", status, location, base+"/instance")
	}
	wantQueued(t, st, rowID, before, "POST", "/api/servers/import",
		`"config":"[Interface]\nPrivateKey = abc\nListenPort = 51820\n"`)
	hit("/installations/:id/servers/import")

	// Start and stop, the same form in two states.
	for _, action := range []string{"start", "stop"} {
		before = commandIDs(st, rowID)
		if status, location := submit(t, client, csrf, serverBase+"/"+action, url.Values{}); status != http.StatusSeeOther || location != serverBase {
			t.Fatalf("%s = %d to %q, want 303 to %q", action, status, location, serverBase)
		}
		wantQueued(t, st, rowID, before, "POST", "/api/servers/"+sid+"/"+action)
		hit("/installations/:id/servers/:sid/:action")
	}

	// The settings form.
	before = commandIDs(st, rowID)
	if status, location := submit(t, client, csrf, serverBase+"/update", url.Values{
		"endpoint": {"vpn2.example.com"}, "mtu": {"1420"}, "dns": {"9.9.9.9"},
		"dns_via_server": {"false"}, "auto_start": {"true"},
	}); status != http.StatusSeeOther || location != serverBase+"/settings" {
		t.Fatalf("settings = %d to %q, want 303 to %q", status, location, serverBase+"/settings")
	}
	wantQueued(t, st, rowID, before, "PUT", "/api/servers/"+sid,
		`"endpoint":"vpn2.example.com"`, `"mtu":1420`, `"dns":["9.9.9.9"]`,
		`"dns_via_server":false`, `"auto_start":true`)
	hit("/installations/:id/servers/:sid/update")

	// The add-client form, with a quota in MB and an expiry in local time.
	before = commandIDs(st, rowID)
	if status, location := submit(t, client, csrf, serverBase+"/clients", url.Values{
		"name": {"tablet"}, "allowed_ips": {"0.0.0.0/0,::/0"},
		"suspend_at": {"2026-12-31T12:00"}, "traffic_limit": {"10"},
		"traffic_limit_unit": {"MB"},
	}); status != http.StatusSeeOther || location != serverBase+"/clients" {
		t.Fatalf("add client = %d to %q, want 303 to %q", status, location, serverBase+"/clients")
	}
	wantQueued(t, st, rowID, before, "POST", "/api/servers/"+sid+"/clients",
		`"name":"tablet"`, `"traffic_limit":10485760`, `"suspend_at":"2026-12-31T12:00:00Z"`)
	hit("/installations/:id/servers/:sid/clients")

	// The I-settings switch on the add form: ticked, the set travels; unticked,
	// the hidden fields are ignored.
	before = commandIDs(st, rowID)
	if status := postForm(t, client, serverBase+"/clients", url.Values{
		"csrf": {csrf}, "name": {"phone-i"}, "apply_i_settings": {"1"}, "i1": {"1.2.3.4"},
	}); status != http.StatusSeeOther {
		t.Fatalf("add a client with I-settings = %d, want 303", status)
	}
	wantQueued(t, st, rowID, before, "POST", "/api/servers/"+sid+"/clients",
		`"apply_i_settings":true`, `"i_settings":{"i1":"1.2.3.4"}`)
	before = commandIDs(st, rowID)
	if status := postForm(t, client, serverBase+"/clients", url.Values{
		"csrf": {csrf}, "name": {"phone-plain"}, "i1": {"1.2.3.4"},
	}); status != http.StatusSeeOther {
		t.Fatalf("add a client without I-settings = %d, want 303", status)
	}
	cmd = wantQueued(t, st, rowID, before, "POST", "/api/servers/"+sid+"/clients")
	if body := decodeCommandBody(t, cmd); strings.Contains(body, "i_settings") || strings.Contains(body, "apply_i_settings") {
		t.Errorf("the unticked switch still sent an I-settings set: %s", body)
	}

	// Suspend and activate, the same form in two states.
	for _, action := range []string{"suspend", "activate"} {
		before = commandIDs(st, rowID)
		if status, location := submit(t, client, csrf, serverBase+"/clients/"+cid+"/"+action, url.Values{}); status != http.StatusSeeOther || location != serverBase+"/clients" {
			t.Fatalf("%s = %d to %q, want 303 to %q", action, status, location, serverBase+"/clients")
		}
		wantQueued(t, st, rowID, before, "POST", "/api/servers/"+sid+"/clients/"+cid+"/"+action)
		hit("/installations/:id/servers/:sid/clients/:cid/:action")
	}

	// The client editor: a quota, a reset counter and one I-setting.
	before = commandIDs(st, rowID)
	if status, location := submit(t, client, csrf, serverBase+"/clients/"+cid+"/update", url.Values{
		"allowed_ips": {"10.0.0.0/8"}, "traffic_limit": {"2"}, "traffic_limit_unit": {"GB"},
		"suspend_at": {""}, "i1": {"1.2.3.4"}, "i2": {""}, "i3": {""}, "i4": {""}, "i5": {""},
		"apply_i_settings": {"1"}, "traffic_reset": {"1"},
	}); status != http.StatusSeeOther || location != serverBase+"/clients" {
		t.Fatalf("client update = %d to %q, want 303 to %q", status, location, serverBase+"/clients")
	}
	wantQueued(t, st, rowID, before, "PUT", "/api/servers/"+sid+"/clients/"+cid,
		`"allowed_ips":"10.0.0.0/8"`, `"traffic_limit":2147483648`,
		`"i_settings":{"i1":"1.2.3.4"}`, `"apply_i_settings":true`, `"traffic_used":0`)
	hit("/installations/:id/servers/:sid/clients/:cid/update")

	// The I-settings block is behind its switch: with the switch off the
	// browser still submits the hidden fields, and the handler must leave the
	// set alone rather than apply what nobody asked for.
	before = commandIDs(st, rowID)
	if status := postForm(t, client, serverBase+"/clients/"+cid+"/update", url.Values{
		"csrf": {csrf}, "allowed_ips": {"10.1.0.0/16"}, "i1": {"9.9.9.9"},
	}); status != http.StatusSeeOther {
		t.Fatalf("client update without the I-settings switch = %d, want 303", status)
	}
	cmd = wantQueued(t, st, rowID, before, "PUT", "/api/servers/"+sid+"/clients/"+cid,
		`"allowed_ips":"10.1.0.0/16"`)
	if body := decodeCommandBody(t, cmd); strings.Contains(body, "i_settings") || strings.Contains(body, "apply_i_settings") {
		t.Errorf("the unticked switch still sent an I-settings set: %s", body)
	}

	// The client's own delete form.
	before = commandIDs(st, rowID)
	if status, location := submit(t, client, csrf, serverBase+"/clients/"+cid+"/delete", url.Values{}); status != http.StatusSeeOther || location != serverBase+"/clients" {
		t.Fatalf("delete client = %d to %q, want 303 to %q", status, location, serverBase+"/clients")
	}
	wantQueued(t, st, rowID, before, "DELETE", "/api/servers/"+sid+"/clients/"+cid)
	hit("/installations/:id/servers/:sid/clients/:cid/delete")

	// The server's delete form needs its name; a wrong one queues nothing.
	before = commandIDs(st, rowID)
	if status := postForm(t, client, serverBase+"/delete", url.Values{"csrf": {csrf}, "confirm": {"wrong"}}); status != http.StatusBadRequest {
		t.Fatalf("a wrong name = %d, want 400", status)
	}
	if got := len(commandIDs(st, rowID)); got != len(before) {
		t.Fatalf("a refused deletion queued %d commands", got-len(before))
	}
	if status, location := submit(t, client, csrf, serverBase+"/delete", url.Values{"confirm": {"hk-01"}}); status != http.StatusSeeOther || location != base {
		t.Fatalf("delete server = %d to %q, want 303 to %q", status, location, base)
	}
	wantQueued(t, st, rowID, before, "DELETE", "/api/servers/"+sid)
	hit("/installations/:id/servers/:sid/delete")

	// Both read forms post the same route with a different view name.
	before = commandIDs(st, rowID)
	if status, location := submit(t, client, csrf, base+"/fetch", url.Values{
		"view": {"server-config"}, "sid": {sid}, "cid": {""}, "back": {serverBase + "/advanced"},
	}); status != http.StatusSeeOther || location != serverBase+"/advanced" {
		t.Fatalf("server read = %d to %q", status, location)
	}
	wantQueued(t, st, rowID, before, "GET", "/api/servers/"+sid+"/config")
	before = commandIDs(st, rowID)
	if status, location := submit(t, client, csrf, base+"/fetch", url.Values{
		"view": {"client-config"}, "sid": {sid}, "cid": {cid}, "back": {serverBase + "/clients"},
	}); status != http.StatusSeeOther || location != serverBase+"/clients" {
		t.Fatalf("client read = %d to %q", status, location)
	}
	wantQueued(t, st, rowID, before, "GET", "/api/servers/"+sid+"/clients/"+cid+"/config")
	hit("/installations/:id/fetch")

	// The hand-written console.
	before = commandIDs(st, rowID)
	if status, location := submit(t, client, csrf, base+"/command", url.Values{
		"method": {"GET"}, "path": {"/api/servers"}, "body": {""}, "label": {"console"},
	}); status != http.StatusSeeOther || location != base+"/advanced" {
		t.Fatalf("console = %d to %q", status, location)
	}
	wantQueued(t, st, rowID, before, "GET", "/api/servers")
	hit("/installations/:id/command")

	// The join-key batch form answers with the plaintext once.
	keysBefore := len(st.JoinKeys())
	status, _, body := submitBody(t, client, csrf, "/keys/new", url.Values{
		"label": {"form"}, "count": {"2"}, "uses": {"1"}, "hours": {"1"},
	})
	if status != http.StatusOK || !strings.Contains(body, "awgj_") {
		t.Fatalf("POST /keys/new = %d, want 200 with the issued keys", status)
	}
	if got := len(st.JoinKeys()); got != keysBefore+2 {
		t.Errorf("join keys = %d, want %d", got, keysBefore+2)
	}
	hit("/keys/new")

	// The revoke button on one of those keys.
	keys := st.JoinKeys()
	sort.Slice(keys, func(i, j int) bool { return keys[i].CreatedAt > keys[j].CreatedAt })
	keyID := keys[0].ID
	if status, location := submit(t, client, csrf, "/keys/"+keyID+"/revoke", url.Values{}); status != http.StatusSeeOther || location != "/keys" {
		t.Fatalf("revoke = %d to %q, want 303 to /keys", status, location)
	}
	revoked := false
	for _, key := range st.JoinKeys() {
		if key.ID == keyID {
			revoked = key.RevokedAt > 0
		}
	}
	if !revoked {
		t.Error("the key is not revoked")
	}
	hit("/keys/:id/revoke")

	// The rotation button issues one more key for this box.
	if status, _, body := submitBody(t, client, csrf, base+"/rotate", url.Values{}); status != http.StatusOK || !strings.Contains(body, "awgj_") {
		t.Fatalf("rotate = %d, want 200 with a rotation key", status)
	}
	hit("/installations/:id/rotate")

	// The theme switch, a form in the top bar of every page.
	if status, location := submit(t, client, csrf, "/theme", url.Values{"back": {"/"}}); status != http.StatusSeeOther || location != "/" {
		t.Fatalf("theme = %d to %q, want 303 to /", status, location)
	}
	hit("/theme")

	// The account page's password form, exercised as the built-in operator:
	// the route refuses (the built-in password belongs to reset-password) but
	// the form action, CSRF check and handler are reached.
	if status, _, _ := submitBody(t, client, csrf, "/account/password", url.Values{
		"current_password": {"correct-horse-battery"},
		"new_password":     {"another-long-password"},
		"confirm":          {"another-long-password"},
	}); status != http.StatusBadRequest {
		t.Fatalf("built-in account password form = %d, want 400", status)
	}
	hit("/account/password")

	// The Users page: create a scoped account, edit it to a server-config
	// account, then delete it. This exercises every account form the
	// templates carry, including the repeated checkbox prefixes.
	if status, location := submit(t, client, csrf, "/users", url.Values{
		"username": {"new-operator"}, "password": {"another-long-password"}, "role": {"viewer"},
	}); status != http.StatusSeeOther || location != "/users" {
		t.Fatalf("create user = %d to %q, want 303 to /users", status, location)
	}
	hit("/users")
	var createdID string
	for _, account := range st.Accounts() {
		if account.Username == "new-operator" {
			createdID = account.ID
		}
	}
	if createdID == "" {
		t.Fatal("the user form created no managed account")
	}
	if status, location := submit(t, client, csrf, "/users/"+createdID, url.Values{
		"username":                  {"new-operator"},
		"role":                      {"server_config"},
		"scope_" + rowID:            {"1"},
		"permission_servers.create": {"1"},
	}); status != http.StatusSeeOther || location != "/users" {
		t.Fatalf("edit user = %d to %q, want 303 to /users", status, location)
	}
	hit("/users/:id")
	if status, location := submit(t, client, csrf, "/users/"+createdID+"/delete", url.Values{}); status != http.StatusSeeOther || location != "/users" {
		t.Fatalf("delete user = %d to %q, want 303 to /users", status, location)
	}
	hit("/users/:id/delete")

	// Revocation of the installation itself.
	if status, location := submit(t, client, csrf, base+"/delete", url.Values{}); status != http.StatusSeeOther || location != "/" {
		t.Fatalf("delete installation = %d to %q, want 303 to /", status, location)
	}
	if _, ok := st.Installation(rowID); ok {
		t.Error("the installation is still there")
	}
	hit("/installations/:id/delete")

	// Signing out, the form in the sidebar.
	if status, location := submit(t, client, csrf, "/logout", url.Values{}); status != http.StatusSeeOther || location != "/login" {
		t.Fatalf("logout = %d to %q, want 303 to /login", status, location)
	}
	if cookieValue(jar, sessionCookie) != "" {
		t.Error("the session cookie survived a sign-out")
	}
	hit("/logout")

	// The sign-in form, walked from an anonymous browser.
	anonymous, anonymousJar := browser(t, raw)
	if _, _, body := getBody(t, anonymous, "/login"); !strings.Contains(body, "Sign in") {
		t.Fatalf("the login page is not served: %s", body)
	}
	loginCSRF := cookieValue(anonymousJar, csrfCookie)
	if status, location := submit(t, anonymous, loginCSRF, "/login", url.Values{
		"user": {"admin"}, "password": {"correct-horse-battery"},
	}); status != http.StatusSeeOther || location != "/" {
		t.Fatalf("login = %d to %q, want 303 to /", status, location)
	}
	hit("/login")

	// The first-run form, on a panel with no password at all.
	_, bare, bareRaw := barePanel(t)
	setupToken := beginSetup(t, bare)
	setupClient, setupJar := browser(t, bareRaw)
	if _, _, body := getBody(t, setupClient, "/setup?token="+setupToken); !strings.Contains(body, "Save the password") {
		t.Fatalf("the setup page does not offer its form: %s", body)
	}
	if status, location := submit(t, setupClient, cookieValue(setupJar, csrfCookie), "/setup", url.Values{
		"token": {setupToken}, "user": {"admin"},
		"password": {"a-long-enough-password"}, "confirm": {"a-long-enough-password"},
	}); status != http.StatusSeeOther || location != "/login" {
		t.Fatalf("setup = %d to %q, want 303 to /login", status, location)
	}
	if bare.SetupPending() {
		t.Error("the first run is still pending after its form was posted")
	}
	hit("/setup")

	// Every form the templates carry was exercised above.
	var missing []string
	for _, action := range templateFormActions(t, postRoutes(srv)) {
		if !covered[action] {
			missing = append(missing, action)
		}
	}
	if len(missing) > 0 {
		t.Errorf("forms with no case in this test: %s", strings.Join(missing, ", "))
	}
}

// getBody reads one page and returns its body.
func getBody(t *testing.T, client *http.Client, path string) (int, string, string) {
	t.Helper()
	resp, err := client.Get("http://panel" + path)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp.StatusCode, resp.Header.Get("Content-Type"), string(body)
}
