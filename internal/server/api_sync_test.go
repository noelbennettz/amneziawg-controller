package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestAPIAccountEndpointsBasicAuthAndNoStore(t *testing.T) {
	_, _, _, raw := newPanel(t)
	client := apiTestClient(raw)
	admin := basicAuth("admin", "correct-horse-battery")

	status, body, header := apiCall(t, client, http.MethodGet, "/api/me", admin, nil)
	if status != http.StatusOK {
		t.Fatalf("GET /api/me = %d: %s", status, body)
	}
	if header.Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", header.Get("Cache-Control"))
	}
	me := decodeAPIMap(t, body)
	if me["username"] != "admin" || me["builtin"] != true || me["all_installations"] != true {
		t.Errorf("me = %s", body)
	}

	status, body, _ = apiCall(t, client, http.MethodGet, "/api/version", admin, nil)
	if status != http.StatusOK || !strings.Contains(string(body), `"version"`) {
		t.Errorf("GET /api/version = %d: %s", status, body)
	}

	// Create a managed account through the API.
	status, body, _ = apiCall(t, client, http.MethodPost, "/api/users", admin, map[string]any{
		"username": "api-user", "password": "another-long-password", "role": "viewer",
	})
	if status != http.StatusCreated {
		t.Fatalf("POST /api/users = %d: %s", status, body)
	}
	created := decodeAPIMap(t, body)
	id, _ := created["id"].(string)
	if id == "" || created["username"] != "api-user" {
		t.Fatalf("created user = %s", body)
	}
	if _, hasHash := created["password_hash"]; hasHash {
		t.Error("user API leaked password hash")
	}

	status, body, _ = apiCall(t, client, http.MethodGet, "/api/users", admin, nil)
	if status != http.StatusOK || !strings.Contains(string(body), `"api-user"`) || strings.Contains(string(body), `"password_hash"`) {
		t.Errorf("GET /api/users = %d: %s", status, body)
	}

	// Basic auth works as the managed account; a password change invalidates
	// the old Basic credential and the cached entry.
	userAuth := basicAuth("api-user", "another-long-password")
	if status, _, _ := apiCall(t, client, http.MethodGet, "/api/me", userAuth, nil); status != http.StatusOK {
		t.Fatalf("managed Basic = %d", status)
	}
	status, body, _ = apiCall(t, client, http.MethodPost, "/api/me/password", userAuth, map[string]any{
		"current_password": "another-long-password", "new_password": "updated-long-password",
	})
	if status != http.StatusOK || !strings.Contains(string(body), `"password-changed"`) {
		t.Fatalf("POST /api/me/password = %d: %s", status, body)
	}
	if status, _, _ := apiCall(t, client, http.MethodGet, "/api/me", userAuth, nil); status != http.StatusUnauthorized {
		t.Errorf("old Basic after password change = %d, want 401", status)
	}
	userAuth = basicAuth("api-user", "updated-long-password")
	if status, _, _ := apiCall(t, client, http.MethodGet, "/api/me", userAuth, nil); status != http.StatusOK {
		t.Errorf("new Basic after password change = %d, want 200", status)
	}

	// PUT changes only what is supplied; DELETE removes the account.
	status, body, _ = apiCall(t, client, http.MethodPut, "/api/users/"+id, admin, map[string]any{"role": "feature", "permissions": []string{"fleet.view"}})
	if status != http.StatusOK || !strings.Contains(string(body), `"feature"`) {
		t.Fatalf("PUT /api/users = %d: %s", status, body)
	}
	status, body, _ = apiCall(t, client, http.MethodDelete, "/api/users/"+id, admin, nil)
	if status != http.StatusOK || !strings.Contains(string(body), `"deleted"`) {
		t.Fatalf("DELETE /api/users = %d: %s", status, body)
	}
	if status, _, _ := apiCall(t, client, http.MethodGet, "/api/me", userAuth, nil); status != http.StatusUnauthorized {
		t.Errorf("deleted account Basic = %d, want 401", status)
	}

	// Session cookie writes require X-CSRF-Token.
	browserClient, jar := browser(t, raw)
	signIn(t, browserClient, jar)
	reqBody := `{"username":"session-user","password":"another-long-password","role":"viewer"}`
	req, _ := http.NewRequest(http.MethodPost, "http://panel/api/users", bytes.NewBufferString(reqBody))
	req.Header.Set("Content-Type", "application/json")
	resp, err := browserClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("session POST /api/users without CSRF = %d, want 403", resp.StatusCode)
	}
	req, _ = http.NewRequest(http.MethodPost, "http://panel/api/users", bytes.NewBufferString(reqBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CSRF-Token", cookieValue(jar, csrfCookie))
	resp, err = browserClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Errorf("session POST /api/users with CSRF = %d, want 201", resp.StatusCode)
	}
}

func TestAPINewOperationBuildersAndSchemas(t *testing.T) {
	_, st, _, raw := newPanel(t)
	rowID, sid, cid := enrolledBox(t, st, raw)
	client := apiTestClient(raw)
	auth := basicAuth("admin", "correct-horse-battery")

	before := commandIDs(st, rowID)
	status, body, _ := apiCall(t, client, http.MethodPost, "/api/operations/client.allowedips", auth, map[string]any{
		"installation_id": rowID, "server_id": sid, "client_id": cid,
		"params": map[string]any{"allowed_ips": "10.0.0.0/8, 192.168.0.0/16"},
	})
	if status != http.StatusAccepted {
		t.Fatalf("client.allowedips = %d: %s", status, body)
	}
	wantQueued(t, st, rowID, before, "PUT", "/api/servers/"+sid+"/clients/"+cid+"/allowed-ips",
		`"allowed_ips":"10.0.0.0/8, 192.168.0.0/16"`)

	before = commandIDs(st, rowID)
	status, body, _ = apiCall(t, client, http.MethodPost, "/api/operations/client.isettings", auth, map[string]any{
		"installation_id": rowID, "server_id": sid, "client_id": cid,
		"params": map[string]any{"apply_i_settings": true, "i_settings": map[string]any{"i1": "1.2.3.4", "i2": "<t>"}},
	})
	if status != http.StatusAccepted {
		t.Fatalf("client.isettings = %d: %s", status, body)
	}
	wantQueued(t, st, rowID, before, "PUT", "/api/servers/"+sid+"/clients/"+cid+"/i-settings",
		`"apply_i_settings":true`, `"i_settings":{"i1":"1.2.3.4"`)

	before = commandIDs(st, rowID)
	status, body, _ = apiCall(t, client, http.MethodPost, "/api/operations/client.suspendtime", auth, map[string]any{
		"installation_id": rowID, "server_id": sid, "client_id": cid,
		"params": map[string]any{"suspend_at": ""},
	})
	if status != http.StatusAccepted {
		t.Fatalf("client.suspendtime clear = %d: %s", status, body)
	}
	wantQueued(t, st, rowID, before, "PUT", "/api/servers/"+sid+"/clients/"+cid+"/suspend-time", `"suspend_at":""`)

	before = commandIDs(st, rowID)
	status, body, _ = apiCall(t, client, http.MethodPost, "/api/operations/client.resettraffic", auth, map[string]any{
		"installation_id": rowID, "server_id": sid, "client_id": cid,
	})
	if status != http.StatusAccepted {
		t.Fatalf("client.resettraffic = %d: %s", status, body)
	}
	wantQueued(t, st, rowID, before, "POST", "/api/servers/"+sid+"/clients/"+cid+"/reset-traffic")

	// i_settings must be a map of i1..i5 strings.
	status, body, _ = apiCall(t, client, http.MethodPost, "/api/operations/client.isettings", auth, map[string]any{
		"installation_id": rowID, "server_id": sid, "client_id": cid,
		"params": map[string]any{"i_settings": map[string]any{"bad": "x"}},
	})
	if status != http.StatusBadRequest || !strings.Contains(string(body), `"error"`) {
		t.Errorf("bad i_settings = %d: %s", status, body)
	}
}

func TestMCPSyncProtocolDetails(t *testing.T) {
	_, st, _, raw := newPanel(t)
	rowID, sid, _ := enrolledBox(t, st, raw)
	client := apiTestClient(raw)
	admin := basicAuth("admin", "correct-horse-battery")

	// GET/DELETE are 405 with Allow: POST.
	for _, method := range []string{http.MethodGet, http.MethodDelete} {
		status, body, header := apiCall(t, client, method, "/mcp", admin, nil)
		if status != http.StatusMethodNotAllowed || header.Get("Allow") != "POST" || !strings.Contains(string(body), `"error"`) {
			t.Errorf("%s /mcp = %d Allow=%q: %s", method, status, header.Get("Allow"), body)
		}
	}

	// Initialize echoes a known revision and falls back to the newest.
	status, body, _ := apiCall(t, client, http.MethodPost, "/mcp", admin, map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{"protocolVersion": "2025-06-18"},
	})
	if status != http.StatusOK || !strings.Contains(string(body), `"protocolVersion":"2025-06-18"`) || !strings.Contains(string(body), `"instructions"`) {
		t.Fatalf("initialize known = %d: %s", status, body)
	}
	_, body, _ = apiCall(t, client, http.MethodPost, "/mcp", admin, map[string]any{
		"jsonrpc": "2.0", "id": 2, "method": "initialize", "params": map[string]any{"protocolVersion": "1999-01-01"},
	})
	if !strings.Contains(string(body), `"protocolVersion":"2025-11-25"`) {
		t.Errorf("unknown protocol version answered %s", body)
	}

	// tools/list carries the installation-aligned names and annotations.
	_, body, header := apiCall(t, client, http.MethodPost, "/mcp", admin, map[string]any{"jsonrpc": "2.0", "id": 3, "method": "tools/list"})
	if header.Get("Cache-Control") != "no-store" {
		t.Errorf("MCP Cache-Control = %q, want no-store", header.Get("Cache-Control"))
	}
	var tools struct {
		Result struct {
			Tools []struct {
				Name        string         `json:"name"`
				InputSchema map[string]any `json:"inputSchema"`
				Annotations map[string]any `json:"annotations"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &tools); err != nil {
		t.Fatal(err)
	}
	byName := map[string]struct {
		InputSchema map[string]any
		Annotations map[string]any
	}{}
	for _, tool := range tools.Result.Tools {
		byName[tool.Name] = struct {
			InputSchema map[string]any
			Annotations map[string]any
		}{tool.InputSchema, tool.Annotations}
	}
	for _, name := range []string{
		"list_servers", "create_server", "import_server", "update_server", "delete_server",
		"start_server", "stop_server", "get_server_config", "get_server", "list_server_clients",
		"add_client", "delete_client", "update_client_allowed_ips", "update_client_i_settings",
		"get_client_config", "get_client_link", "update_client", "suspend_client", "activate_client",
		"reset_client_traffic", "set_client_suspend_time", "list_clients", "get_traffic",
		"get_system_status", "get_diagnostics", "get_me", "list_users", "create_user",
		"update_user", "delete_user", "get_version",
	} {
		if _, ok := byName[name]; !ok {
			t.Errorf("tools/list lacks %q", name)
		}
	}
	if byName["get_server_config"].Annotations["readOnlyHint"] != true {
		t.Errorf("get_server_config annotations = %v", byName["get_server_config"].Annotations)
	}
	if byName["delete_server"].Annotations["destructiveHint"] != true {
		t.Errorf("delete_server annotations = %v", byName["delete_server"].Annotations)
	}
	if _, ok := byName["update_client"].InputSchema["properties"].(map[string]any)["i_settings"]; !ok {
		t.Errorf("update_client schema lacks i_settings: %v", byName["update_client"].InputSchema)
	}

	// Batches: notifications produce no response element; requests answer in
	// order; a batch of notifications only answers 202 with no body.
	batch := []any{
		map[string]any{"jsonrpc": "2.0", "id": "a", "method": "ping"},
		map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"},
		map[string]any{"jsonrpc": "2.0", "id": "b", "method": "tools/call", "params": map[string]any{"name": "list_servers", "arguments": map[string]any{"installation_id": rowID, "server_id": sid}}},
	}
	status, body, _ = apiCall(t, client, http.MethodPost, "/mcp", admin, batch)
	if status != http.StatusOK {
		t.Fatalf("batch = %d: %s", status, body)
	}
	var bResponses []map[string]any
	if err := json.Unmarshal(body, &bResponses); err != nil || len(bResponses) != 2 {
		t.Fatalf("batch responses = %s", body)
	}
	if bResponses[0]["id"] != "a" || bResponses[1]["id"] != "b" {
		t.Errorf("batch ids = %v, %v", bResponses[0]["id"], bResponses[1]["id"])
	}
	status, body, _ = apiCall(t, client, http.MethodPost, "/mcp", admin, []any{
		map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"},
	})
	if status != http.StatusAccepted || len(bytes.TrimSpace(body)) != 0 {
		t.Errorf("notification-only batch = %d %q", status, body)
	}

	// Missing required/unexpected arguments and unknown tools are JSON-RPC
	// invalid params; parse errors are HTTP 400.
	for _, tc := range []struct {
		name string
		body any
		code string
	}{
		{"missing required", map[string]any{"jsonrpc": "2.0", "id": 10, "method": "tools/call", "params": map[string]any{"name": "update_server", "arguments": map[string]any{"installation_id": rowID}}}, "-32602"},
		{"unknown tool", map[string]any{"jsonrpc": "2.0", "id": 11, "method": "tools/call", "params": map[string]any{"name": "no_such_tool", "arguments": map[string]any{}}}, "-32602"},
		{"unexpected argument", map[string]any{"jsonrpc": "2.0", "id": 12, "method": "tools/call", "params": map[string]any{"name": "list_users", "arguments": map[string]any{"bogus": true}}}, "-32602"},
	} {
		status, body, _ := apiCall(t, client, http.MethodPost, "/mcp", admin, tc.body)
		if status != http.StatusOK || !strings.Contains(string(body), `"code":`+tc.code) {
			t.Errorf("%s = %d: %s", tc.name, status, body)
		}
	}
	req, _ := http.NewRequest(http.MethodPost, "http://panel/mcp", strings.NewReader("{"))
	req.Header.Set("Authorization", admin)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ = ioReadAll(resp)
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), `-32700`) {
		t.Errorf("parse error = %d: %s", resp.StatusCode, body)
	}

	// A permission failure is a tool result with isError true and the REST
	// error shape as text, not a protocol error.
	addAccount(t, st, "mcp-viewer", accountTestPassword, "viewer", nil, nil)
	viewer := basicAuth("mcp-viewer", accountTestPassword)
	status, body, _ = apiCall(t, client, http.MethodPost, "/mcp", viewer, map[string]any{
		"jsonrpc": "2.0", "id": 20, "method": "tools/call",
		"params": map[string]any{"name": "create_server", "arguments": map[string]any{"installation_id": rowID, "name": "nope"}},
	})
	if status != http.StatusOK || !strings.Contains(string(body), `"isError":true`) || !strings.Contains(string(body), `{\"error\":`) {
		t.Errorf("permission error tool result = %d: %s", status, body)
	}
	// A valid mutation through an MCP tool queues the same command as REST.
	before := commandIDs(st, rowID)
	status, body, _ = apiCall(t, client, http.MethodPost, "/mcp", admin, map[string]any{
		"jsonrpc": "2.0", "id": 21, "method": "tools/call",
		"params": map[string]any{"name": "suspend_client", "arguments": map[string]any{"installation_id": rowID, "server_id": sid, "client_id": "c1"}},
	})
	if status != http.StatusOK || !strings.Contains(string(body), `"isError":false`) {
		t.Fatalf("suspend_client tool = %d: %s", status, body)
	}
	wantQueued(t, st, rowID, before, "POST", "/api/servers/"+sid+"/clients/c1/suspend")

	// The account tools share the REST helpers.
	status, body, _ = apiCall(t, client, http.MethodPost, "/mcp", admin, map[string]any{
		"jsonrpc": "2.0", "id": 22, "method": "tools/call",
		"params": map[string]any{"name": "list_users", "arguments": map[string]any{}},
	})
	if status != http.StatusOK || !strings.Contains(string(body), "admin") || strings.Contains(string(body), "password_hash") {
		t.Errorf("list_users tool = %d: %s", status, body)
	}
}

func ioReadAll(resp *http.Response) ([]byte, error) {
	var buf bytes.Buffer
	_, err := buf.ReadFrom(resp.Body)
	return buf.Bytes(), err
}
