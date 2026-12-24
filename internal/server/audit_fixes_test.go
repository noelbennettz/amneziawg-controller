package server

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"amneziawg-controller/internal/accounts"
	"amneziawg-controller/internal/contract"
	"amneziawg-controller/internal/registry"
	"amneziawg-controller/internal/store"
)

func TestMCPAccountToolsRequireUsersManage(t *testing.T) {
	_, st, _, raw := newPanel(t)
	client := apiTestClient(raw)
	addAccount(t, st, "mcp-viewer-fix", accountTestPassword, accounts.RoleViewer, nil, nil)
	viewer := basicAuth("mcp-viewer-fix", accountTestPassword)

	tools := []map[string]any{
		{"name": "list_users", "arguments": map[string]any{}},
		{"name": "create_user", "arguments": map[string]any{
			"username": "mcp-pwn", "password": "another-long-password", "role": "super_admin",
		}},
		{"name": "update_user", "arguments": map[string]any{
			"user_id": "must-not-exist", "role": "super_admin",
		}},
		{"name": "delete_user", "arguments": map[string]any{"user_id": "must-not-exist"}},
	}
	for _, tool := range tools {
		status, body, _ := apiCall(t, client, http.MethodPost, "/mcp", viewer, map[string]any{
			"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": tool,
		})
		if status != http.StatusOK || !strings.Contains(string(body), `"isError":true`) {
			t.Errorf("%v as viewer = %d: %s", tool["name"], status, body)
		}
		if tool["name"] == "list_users" && (strings.Contains(string(body), `"builtin":true`) || strings.Contains(string(body), `"username\":\"admin`)) {
			t.Errorf("list_users leaked accounts to a viewer: %s", body)
		}
	}
	if _, ok := st.AccountByName("mcp-pwn"); ok {
		t.Error("viewer created an account through MCP")
	}
}

func TestOperationIDsMustBeSinglePathSegments(t *testing.T) {
	_, st, _, raw := newPanel(t)
	rowID, sid, cid := enrolledBox(t, st, raw)
	client := apiTestClient(raw)
	admin := basicAuth("admin", "correct-horse-battery")

	cases := []struct {
		name string
		op   string
		body map[string]any
	}{
		{
			"server.delete with a crafted server_id",
			"server.delete",
			map[string]any{
				"installation_id": rowID,
				"server_id":       sid + "/clients/" + cid,
				"params":          map[string]any{"confirm": sid + "/clients/" + cid},
			},
		},
		{
			"client.delete with a crafted client_id",
			"client.delete",
			map[string]any{
				"installation_id": rowID, "server_id": sid, "client_id": cid + "/../x",
			},
		},
		{
			"dry run with a query in a server_id",
			"server.stop",
			map[string]any{
				"installation_id": rowID, "server_id": sid + "?x=1", "dry_run": true,
			},
		},
	}
	before := len(commandIDs(st, rowID))
	for _, tc := range cases {
		status, body, _ := apiCall(t, client, http.MethodPost, "/api/operations/"+tc.op, admin, tc.body)
		if status != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400: %s", tc.name, status, body)
		}
	}
	if after := len(commandIDs(st, rowID)); after != before {
		t.Errorf("invalid ids queued %d command(s)", after-before)
	}
}

func TestFailedLoginBudgetIsNotResetByAnotherAccount(t *testing.T) {
	_, st, _, raw := newPanel(t)
	addAccount(t, st, "budget-viewer", accountTestPassword, accounts.RoleViewer, nil, nil)

	attacker, attackerJar := browser(t, raw)
	for i := 0; i < 5; i++ {
		if status := tryLogin(t, attacker, attackerJar, "admin", "wrong-password"); status != http.StatusUnauthorized {
			t.Fatalf("wrong admin attempt %d = %d, want 401", i+1, status)
		}
	}
	if status := tryLogin(t, attacker, attackerJar, "admin", "wrong-password"); status != http.StatusTooManyRequests {
		t.Fatalf("sixth wrong admin attempt = %d, want 429", status)
	}

	other, otherJar := browser(t, raw)
	if status := tryLogin(t, other, otherJar, "budget-viewer", accountTestPassword); status != http.StatusSeeOther {
		t.Fatalf("valid viewer login = %d, want 303", status)
	}
	if status := tryLogin(t, attacker, attackerJar, "admin", "wrong-password"); status != http.StatusTooManyRequests {
		t.Errorf("admin budget after another account signed in = %d, want 429", status)
	}
}

func TestLogoutEndsEverySessionOfTheAccount(t *testing.T) {
	_, st, _, raw := newPanel(t)
	addAccount(t, st, "logout-viewer", accountTestPassword, accounts.RoleViewer, nil, nil)

	for _, tc := range []struct{ user, pass string }{
		{"admin", "correct-horse-battery"},
		{"logout-viewer", accountTestPassword},
	} {
		first, firstJar := browser(t, raw)
		if status := tryLogin(t, first, firstJar, tc.user, tc.pass); status != http.StatusSeeOther {
			t.Fatalf("first login %s = %d", tc.user, status)
		}
		second, secondJar := browser(t, raw)
		if status := tryLogin(t, second, secondJar, tc.user, tc.pass); status != http.StatusSeeOther {
			t.Fatalf("second login %s = %d", tc.user, status)
		}
		if status, _, _ := get(t, second, "/"); status != http.StatusOK {
			t.Fatalf("second session %s before logout = %d", tc.user, status)
		}
		status, location := postedTo(t, first, "/logout", url.Values{"csrf": {csrfOf(t, firstJar)}})
		if status != http.StatusSeeOther || location != "/login" {
			t.Fatalf("logout %s = %d to %q", tc.user, status, location)
		}
		if status, _, _ := get(t, second, "/"); status != http.StatusSeeOther {
			t.Errorf("%s session still valid after logout = %d, want 303", tc.user, status)
		}
	}
}

func TestSensitiveResponsesAreNoStore(t *testing.T) {
	_, st, _, raw := newPanel(t)
	rowID, _, _ := enrolledBox(t, st, raw)
	client, jar := browser(t, raw)
	signIn(t, client, jar)

	status, header, _ := get(t, client, "/")
	if status != http.StatusOK || header.Get("Cache-Control") != "no-store" {
		t.Errorf("GET / = %d Cache-Control=%q, want 200 no-store", status, header.Get("Cache-Control"))
	}
	cmd, err := st.QueueCommand(rowID, "GET", "/api/servers", "", "view:test", "admin")
	if err != nil {
		t.Fatalf("queue: %v", err)
	}
	st.ApplyResults(rowID, []contract.ControllerResult{{
		ID: cmd.ID, Status: 200, Body: "UFJJVkFURV9DT05G",
	}})
	status, header, body := get(t, client, "/commands/"+cmd.ID+"/body")
	if status != http.StatusOK || header.Get("Cache-Control") != "no-store" || !strings.Contains(body, "PRIVATE_CONF") {
		t.Errorf("body download = %d Cache-Control=%q body=%q", status, header.Get("Cache-Control"), body)
	}
	status, header, _ = get(t, client, "/static/app.css")
	if status != http.StatusOK || !strings.Contains(header.Get("Cache-Control"), "max-age") {
		t.Errorf("static CSS Cache-Control=%q, want its public max-age", header.Get("Cache-Control"))
	}
}

func TestRandomUsernamesDoNotBypassTheLoginBudget(t *testing.T) {
	_, _, _, raw := newPanel(t)
	client, jar := browser(t, raw)
	for i := 0; i < 30; i++ {
		user := "nobody-" + string(rune('a'+i%26)) + string(rune('0'+i/26))
		if status := tryLogin(t, client, jar, user, "wrong-password"); status != http.StatusUnauthorized {
			t.Fatalf("wrong attempt %d for %s = %d, want 401", i+1, user, status)
		}
	}
	if status := tryLogin(t, client, jar, "nobody-final", "wrong-password"); status != http.StatusTooManyRequests {
		t.Errorf("attempt after the per-source budget = %d, want 429", status)
	}
}

func TestHeadUsesTheGetAccessRule(t *testing.T) {
	_, st, _, raw := newPanel(t)
	addAccount(t, st, "head-viewer", accountTestPassword, accounts.RoleFeature, []string{accounts.PermFleetView}, nil)
	client, jar := browser(t, raw)
	if status := tryLogin(t, client, jar, "head-viewer", accountTestPassword); status != http.StatusSeeOther {
		t.Fatalf("login = %d", status)
	}
	req, _ := http.NewRequest(http.MethodHead, "http://panel/keys", nil)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("HEAD /keys: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("HEAD /keys without keys.view = %d, want 403", resp.StatusCode)
	}

	admin, adminJar := browser(t, raw)
	signIn(t, admin, adminJar)
	req, _ = http.NewRequest(http.MethodHead, "http://panel/keys", nil)
	resp, err = admin.Do(req)
	if err != nil {
		t.Fatalf("HEAD /keys as admin: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("HEAD /keys as admin = %d, want 200", resp.StatusCode)
	}
}

func TestMCPBatchIsBounded(t *testing.T) {
	_, _, _, raw := newPanel(t)
	client := apiTestClient(raw)
	admin := basicAuth("admin", "correct-horse-battery")
	items := make([]any, 0, mcpBatchLimit+1)
	for i := 0; i < mcpBatchLimit+1; i++ {
		items = append(items, map[string]any{"jsonrpc": "2.0", "id": i, "method": "ping"})
	}
	status, body, _ := apiCall(t, client, http.MethodPost, "/mcp", admin, items)
	if status != http.StatusBadRequest || !strings.Contains(string(body), "batch is too large") {
		t.Errorf("oversized batch = %d: %s", status, body)
	}
}

func TestAPIOperationRejectsTrailingJSON(t *testing.T) {
	_, st, _, raw := newPanel(t)
	rowID, sid, _ := enrolledBox(t, st, raw)
	admin := basicAuth("admin", "correct-horse-battery")
	req, _ := http.NewRequest(http.MethodPost, "http://panel/api/operations/server.stop",
		strings.NewReader(`{"installation_id":"`+rowID+`","server_id":"`+sid+`"} {"extra":true}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", admin)
	resp, err := apiTestClient(raw).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("trailing JSON operation = %d, want 400", resp.StatusCode)
	}
}

func TestBackRedirectRejectsControlCharacters(t *testing.T) {
	_, _, _, raw := newPanel(t)
	client, jar := browser(t, raw)
	signIn(t, client, jar)
	csrf := csrfOf(t, jar)
	for _, back := range []string{"/\t/evil.example", "/\n/evil.example", "//evil.example", `/\evil.example`} {
		status, location := postedTo(t, client, "/theme", url.Values{"csrf": {csrf}, "back": {back}})
		if status != http.StatusSeeOther {
			t.Errorf("theme back %q = %d, want 303", back, status)
		}
		if location != "/" {
			t.Errorf("theme back %q redirected to %q, want fallback /", back, location)
		}
	}
}

func TestSecureModeUsesHostPrefixedCookies(t *testing.T) {
	st, err := store.Open(t.TempDir() + "/state.json")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(st.Close)
	hash, err := HashPassword("correct-horse-battery")
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	st.SetOperatorPassword("admin", hash)
	srv, err := New(Config{
		Version: "test", User: "admin",
		SessionKey: []byte("0123456789abcdef0123456789abcdef"), SessionTTL: time.Hour,
		SecureCookies: true, EnrolUses: 1, EnrolHours: 24,
	}, st, registry.New(st))
	if err != nil {
		t.Fatalf("server: %v", err)
	}
	base := &http.Client{Transport: transport{app: srv.App()}, Timeout: 20 * time.Second}
	client, jar := browser(t, base)
	secureURL := &url.URL{Scheme: "https", Host: "panel", Path: "/"}
	secureCookie := func(name string) string {
		for _, c := range jar.Cookies(secureURL) {
			if c.Name == name {
				return c.Value
			}
		}
		return ""
	}
	resp, err := client.Get("https://panel/login")
	if err != nil {
		t.Fatalf("GET /login: %v", err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	csrf := secureCookie("__Host-" + csrfCookie)
	if csrf == "" {
		t.Fatalf("HTTPS login set no __Host- CSRF cookie: %q", resp.Header.Values("Set-Cookie"))
	}
	if got := secureCookie(csrfCookie); got != "" {
		t.Error("HTTPS login also set the legacy CSRF cookie")
	}
	resp, err = client.PostForm("https://panel/login", url.Values{
		"user": {"admin"}, "password": {"correct-horse-battery"}, "csrf": {csrf},
	})
	if err != nil {
		t.Fatalf("POST /login: %v", err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("POST /login = %d, want 303", resp.StatusCode)
	}
	if got := secureCookie("__Host-" + sessionCookie); got == "" {
		t.Fatal("HTTPS login set no __Host- session cookie")
	}
	if got := secureCookie(sessionCookie); got != "" {
		t.Error("HTTPS login also set the legacy session cookie")
	}
	// Check the raw Set-Cookie attributes the browser enforces.
	for _, sc := range resp.Header.Values("Set-Cookie") {
		if strings.Contains(sc, "__Host-"+sessionCookie+"=") {
			lower := strings.ToLower(sc)
			if !strings.Contains(lower, "path=/") || !strings.Contains(lower, "secure") || !strings.Contains(lower, "httponly") {
				t.Errorf("session Set-Cookie missing Host-prefix requirements: %s", sc)
			}
			if strings.Contains(lower, "domain=") {
				t.Errorf("__Host- session cookie carries Domain: %s", sc)
			}
		}
	}
	req, _ := http.NewRequest(http.MethodGet, "https://panel/", nil)
	home, err := client.Do(req)
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	io.Copy(io.Discard, home.Body)
	home.Body.Close()
	if home.StatusCode != http.StatusOK {
		t.Errorf("GET / with __Host- session cookie = %d, want 200", home.StatusCode)
	}
}

func TestForwardedHeaderTakesTheLastHop(t *testing.T) {
	cases := map[string]string{
		"":                     "",
		"1.2.3.4":              "1.2.3.4",
		"1.2.3.4, 10.0.0.9":    "10.0.0.9",
		"1.2.3.4, 10.0.0.9,  ": "10.0.0.9",
		"spoof, 2001:db8::1":   "2001:db8::1",
		"http, https":          "https",
	}
	for header, want := range cases {
		if got := lastForwardedValue(header); got != want {
			t.Errorf("lastForwardedValue(%q) = %q, want %q", header, got, want)
		}
	}
}

func TestWrongCurrentPasswordIsRateLimited(t *testing.T) {
	_, st, _, raw := newPanel(t)
	addAccount(t, st, "pw-budget", accountTestPassword, accounts.RoleViewer, nil, nil)
	client, jar := browser(t, raw)
	tryLogin(t, client, jar, "pw-budget", accountTestPassword)
	csrf := csrfOf(t, jar)
	form := url.Values{
		"current_password": {"wrong-password"},
		"new_password":     {"new-long-password"},
		"confirm":          {"new-long-password"},
		"csrf":             {csrf},
	}
	for i := 0; i < 5; i++ {
		status, _ := postedTo(t, client, "/account/password", form)
		if status != http.StatusForbidden {
			t.Fatalf("wrong current password attempt %d = %d, want 403", i+1, status)
		}
	}
	if status, _ := postedTo(t, client, "/account/password", form); status != http.StatusTooManyRequests {
		t.Errorf("sixth wrong current password = %d, want 429", status)
	}
}
