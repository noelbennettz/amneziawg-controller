package server

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"amneziawg-controller/internal/accounts"
	"amneziawg-controller/internal/contract"
	"amneziawg-controller/internal/store"
)

func apiTestClient(raw *http.Client) *http.Client {
	return &http.Client{Transport: raw.Transport, Timeout: raw.Timeout}
}

func basicAuth(user, pass string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+pass))
}

// apiCall sends one request to the API surface with an optional Authorization
// header value and returns the status, body and headers.
func apiCall(t *testing.T, client *http.Client, method, path, auth string, body any) (int, []byte, http.Header) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, "http://panel"+path, reader)
	if err != nil {
		t.Fatal(err)
	}
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, raw, resp.Header
}

func decodeAPIMap(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("JSON answer %s: %v", raw, err)
	}
	return out
}

func TestAPIOpenAPIIsPublicAndNeedsNoToken(t *testing.T) {
	_, _, _, raw := newPanel(t)
	client := apiTestClient(raw)

	status, body, _ := apiCall(t, client, http.MethodGet, "/api/openapi.json", "", nil)
	if status != http.StatusOK {
		t.Fatalf("GET openapi = %d: %s", status, body)
	}
	doc := decodeAPIMap(t, body)
	if doc["openapi"] != "3.1.0" {
		t.Errorf("openapi version = %v", doc["openapi"])
	}
	ops, ok := doc["x-operations"].([]any)
	if !ok || len(ops) != 28 {
		t.Errorf("x-operations = %v, want 28 offered operations", doc["x-operations"])
	}
	text := string(body)
	for _, want := range []string{
		`"/api/operations/server.create"`, `"/api/operations/client.update"`,
		`"/api/commands/{id}"`, `"x-permission"`, `"/mcp"`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("openapi lacks %q", want)
		}
	}
	if !strings.Contains(text, `/api/operations/server.list`) || !strings.Contains(text, `/api/operations/server.config.download`) {
		t.Error("openapi is missing a contract operation")
	}

	// Every /api/* route other than the document itself needs a token, and the
	// error shape is the same structured object everywhere.
	for _, path := range []string{"/api/me", "/api/installations", "/api/events", "/api/commands/abc"} {
		status, fresh, _ := apiCall(t, client, http.MethodGet, path, "", nil)
		if status != http.StatusUnauthorized {
			t.Errorf("GET %s without token = %d, want 401", path, status)
			continue
		}
		if string(fresh) != `{"error":"authentication required"}` {
			t.Errorf("%s error shape = %s", path, fresh)
		}
	}
}

func TestAPIBasicAuthSessionCSRFAndDisabledAccount(t *testing.T) {
	_, st, _, raw := newPanel(t)
	client := apiTestClient(raw)
	adminAuth := basicAuth("admin", "correct-horse-battery")

	status, body, _ := apiCall(t, client, http.MethodGet, "/api/me", adminAuth, nil)
	if status != http.StatusOK {
		t.Fatalf("me = %d: %s", status, body)
	}
	me := decodeAPIMap(t, body)
	if me["username"] != "admin" || me["role"] != accounts.RoleSuperAdmin || me["builtin"] != true {
		t.Errorf("me = %s", body)
	}
	if perms, _ := me["permissions"].([]any); len(perms) == 0 {
		t.Errorf("me carries no permissions: %s", body)
	}
	if status, _, _ := apiCall(t, client, http.MethodGet, "/api/me", basicAuth("admin", "wrong"), nil); status != http.StatusUnauthorized {
		t.Errorf("wrong Basic password = %d, want 401", status)
	}
	if status, _, _ := apiCall(t, client, http.MethodGet, "/api/me", "Bearer not-a-token", nil); status != http.StatusUnauthorized {
		t.Errorf("Bearer token = %d, want 401", status)
	}

	// A managed account's Basic credential works, then stops when disabled.
	addAccount(t, st, "ai-viewer", accountTestPassword, accounts.RoleViewer, nil, nil)
	viewerAuth := basicAuth("ai-viewer", accountTestPassword)
	if status, _, _ := apiCall(t, client, http.MethodGet, "/api/me", viewerAuth, nil); status != http.StatusOK {
		t.Fatalf("managed account Basic = %d", status)
	}
	disabled := true
	if _, err := st.UpdateAccount(mustAccountID(t, st, "ai-viewer"), store.AccountUpdate{Disabled: &disabled}, "admin"); err != nil {
		t.Fatal(err)
	}
	if status, _, _ := apiCall(t, client, http.MethodGet, "/api/me", viewerAuth, nil); status != http.StatusUnauthorized {
		t.Errorf("disabled account Basic = %d, want 401", status)
	}

	// Session cookie auth works for reads, and writes need X-CSRF-Token.
	browserClient, jar := browser(t, raw)
	signIn(t, browserClient, jar)
	if status, _, _ := apiCall(t, browserClient, http.MethodGet, "/api/me", "", nil); status != http.StatusOK {
		t.Errorf("session GET /api/me = %d, want 200", status)
	}
	rowID, sid, _ := enrolledBox(t, st, raw)
	// Use a separate panel row? enrolledBox is on st, cookie sign-in sees it.
	bodyReq := map[string]any{"installation_id": rowID, "server_id": sid}
	if status, _, _ := apiCall(t, browserClient, http.MethodPost, "/api/operations/server.stop", "", bodyReq); status != http.StatusForbidden {
		t.Errorf("session POST without CSRF header = %d, want 403", status)
	}
	req, _ := http.NewRequest(http.MethodPost, "http://panel/api/operations/server.stop", bytes.NewReader(mustJSONBytes(bodyReq)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CSRF-Token", cookieValue(jar, csrfCookie))
	resp, err := browserClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Errorf("session POST with CSRF header = %d: %s", resp.StatusCode, body)
	}
}

func mustAccountID(t *testing.T, st *store.Store, username string) string {
	t.Helper()
	user, ok := st.AccountByName(username)
	if !ok {
		t.Fatalf("no account %s", username)
	}
	return user.ID
}

func mustJSONBytes(v any) []byte {
	raw, _ := json.Marshal(v)
	return raw
}

func TestAPIOperationsUseSharedBuildersAndQueueCommands(t *testing.T) {
	_, st, _, raw := newPanel(t)
	rowID, sid, cid := enrolledBox(t, st, raw)
	client := apiTestClient(raw)
	token := basicAuth("admin", "correct-horse-battery")

	status, body, _ := apiCall(t, client, http.MethodGet, "/api/installations", token, nil)
	if status != http.StatusOK || !strings.Contains(string(body), rowID) || !strings.Contains(string(body), `"inventory"`) {
		t.Fatalf("installations = %d: %s", status, body)
	}
	status, body, _ = apiCall(t, client, http.MethodGet, "/api/installations/"+rowID, token, nil)
	if status != http.StatusOK || !strings.Contains(string(body), `"s1"`) {
		t.Fatalf("installation = %d: %s", status, body)
	}

	// A write returns 202 with a command id and queues the same route a form
	// would queue, with the account and token label in the audit actor.
	before := commandIDs(st, rowID)
	status, body, _ = apiCall(t, client, http.MethodPost, "/api/operations/server.stop", token, map[string]any{
		"installation_id": rowID, "server_id": sid,
	})
	if status != http.StatusAccepted {
		t.Fatalf("server.stop = %d: %s", status, body)
	}
	answer := decodeAPIMap(t, body)
	cmdID, _ := answer["command_id"].(string)
	if cmdID == "" || answer["state"] != store.StatePending {
		t.Fatalf("stop answer = %s", body)
	}
	cmd := wantQueued(t, st, rowID, before, "POST", "/api/servers/"+sid+"/stop")
	if cmd.ID != cmdID || cmd.Actor != "admin" {
		t.Errorf("queued command = %+v", cmd)
	}

	status, body, _ = apiCall(t, client, http.MethodGet, "/api/commands/"+cmdID, token, nil)
	if status != http.StatusOK || !strings.Contains(string(body), `"settled":false`) {
		t.Fatalf("pending command status = %d: %s", status, body)
	}
	st.ApplyResults(rowID, []contract.ControllerResult{{ID: cmdID, Status: 200, Body: base64.StdEncoding.EncodeToString([]byte(`{"ok":true}`))}})
	status, body, _ = apiCall(t, client, http.MethodGet, "/api/commands/"+cmdID, token, nil)
	if status != http.StatusOK || !strings.Contains(string(body), `"state":"acked"`) || !strings.Contains(string(body), `"settled":true`) || !strings.Contains(string(body), `"body":"{\"ok\":true}"`) {
		t.Fatalf("acked command status = %d: %s", status, body)
	}

	// Dry run validates through the shared builder without queueing.
	before = commandIDs(st, rowID)
	status, body, _ = apiCall(t, client, http.MethodPost, "/api/operations/server.update", token, map[string]any{
		"installation_id": rowID, "server_id": sid, "dry_run": true,
		"params": map[string]any{"dns": []string{"9.9.9.9"}, "dns_via_server": true},
	})
	if status != http.StatusOK || !strings.Contains(string(body), `"valid":true`) || !strings.Contains(string(body), `"dns":["9.9.9.9"]`) {
		t.Fatalf("dry run = %d: %s", status, body)
	}
	if got := len(commandIDs(st, rowID)); got != len(before) {
		t.Errorf("dry run queued %d commands", got-len(before))
	}
	status, body, _ = apiCall(t, client, http.MethodPost, "/api/operations/server.update", token, map[string]any{
		"installation_id": rowID, "server_id": sid,
		"params": map[string]any{"dns": []string{"9.9.9.9"}, "dns_via_server": true},
	})
	if status != http.StatusAccepted {
		t.Fatalf("server.update = %d: %s", status, body)
	}
	wantQueued(t, st, rowID, before, "PUT", "/api/servers/"+sid,
		`"dns_via_server":true`, `"dns":["9.9.9.9"]`)

	// Client update keeps the explicit clear semantics of the editor.
	before = commandIDs(st, rowID)
	status, body, _ = apiCall(t, client, http.MethodPost, "/api/operations/client.update", token, map[string]any{
		"installation_id": rowID, "server_id": sid, "client_id": cid,
		"params": map[string]any{"clear_i_settings": true},
	})
	if status != http.StatusAccepted {
		t.Fatalf("client.update = %d: %s", status, body)
	}
	wantQueued(t, st, rowID, before, "PUT", "/api/servers/"+sid+"/clients/"+cid,
		`"apply_i_settings":true`, `"i_settings":{}`)

	// Named read maps to the same GET and label the card uses.
	before = commandIDs(st, rowID)
	status, body, _ = apiCall(t, client, http.MethodPost, "/api/operations/server.info", token, map[string]any{
		"installation_id": rowID, "server_id": sid,
	})
	if status != http.StatusAccepted {
		t.Fatalf("server.info = %d: %s", status, body)
	}
	readCmd := wantQueued(t, st, rowID, before, "GET", "/api/servers/"+sid+"/info")
	if readCmd.Label != "view:server-info:"+sid {
		t.Errorf("read label = %q", readCmd.Label)
	}

	// Delete keeps the typed-name confirmation.
	before = commandIDs(st, rowID)
	status, body, _ = apiCall(t, client, http.MethodPost, "/api/operations/server.delete", token, map[string]any{
		"installation_id": rowID, "server_id": sid, "params": map[string]any{"confirm": "wrong"},
	})
	if status != http.StatusBadRequest || !strings.Contains(string(body), `"error":"type the server's name to confirm the deletion"`) {
		t.Fatalf("wrong delete confirm = %d: %s", status, body)
	}
	if got := len(commandIDs(st, rowID)); got != len(before) {
		t.Error("a refused delete queued a command")
	}
	status, body, _ = apiCall(t, client, http.MethodPost, "/api/operations/server.delete", token, map[string]any{
		"installation_id": rowID, "server_id": sid, "params": map[string]any{"confirm": "hk-01"},
	})
	if status != http.StatusAccepted {
		t.Fatalf("server.delete = %d: %s", status, body)
	}
	wantQueued(t, st, rowID, before, "DELETE", "/api/servers/"+sid)

	// Unknown parameters, not-offered operations and a missing target fail
	// with structured JSON instead of queueing a broken command.
	if status, body, _ = apiCall(t, client, http.MethodPost, "/api/operations/server.stop", token, map[string]any{
		"installation_id": rowID, "server_id": sid, "params": map[string]any{"bogus": true},
	}); status != http.StatusBadRequest || !strings.Contains(string(body), `"error":`) {
		t.Errorf("unknown parameter = %d: %s", status, body)
	}
	if status, _, _ = apiCall(t, client, http.MethodPost, "/api/operations/server.nope", token, map[string]any{"installation_id": rowID}); status != http.StatusNotFound {
		t.Errorf("unknown operation = %d, want 404", status)
	}
	if status, _, _ = apiCall(t, client, http.MethodPost, "/api/operations/server.stop", token, map[string]any{"installation_id": rowID}); status != http.StatusBadRequest {
		t.Errorf("missing server_id = %d, want 400", status)
	}
}

func TestAPIScopedAccountPermissionsAndEvents(t *testing.T) {
	_, st, _, raw := newPanel(t)
	rowA := enrollRow(t, st, raw, "edge-a", "inst-a", "s1", "hk-01", "c1", "laptop")
	rowB := enrollRow(t, st, raw, "edge-b", "inst-b", "s2", "fra-01", "c2", "phone")
	addAccount(t, st, "scoped-viewer", accountTestPassword, accounts.RoleViewer, nil, []string{rowA})
	token := basicAuth("scoped-viewer", accountTestPassword)
	client := apiTestClient(raw)

	status, body, _ := apiCall(t, client, http.MethodGet, "/api/installations", token, nil)
	if status != http.StatusOK || !strings.Contains(string(body), rowA) || strings.Contains(string(body), rowB) {
		t.Fatalf("scoped installations = %d: %s", status, body)
	}
	if status, _, _ := apiCall(t, client, http.MethodGet, "/api/installations/"+rowB, token, nil); status != http.StatusForbidden {
		t.Errorf("other installation = %d, want 403", status)
	}
	// Viewer can queue a named read on its installation but not write.
	if status, body, _ := apiCall(t, client, http.MethodPost, "/api/operations/traffic", token, map[string]any{"installation_id": rowA}); status != http.StatusAccepted {
		t.Errorf("viewer named read = %d: %s", status, body)
	}
	if status, _, _ := apiCall(t, client, http.MethodPost, "/api/operations/server.stop", token, map[string]any{"installation_id": rowA, "server_id": "s1"}); status != http.StatusForbidden {
		t.Errorf("viewer write = %d, want 403", status)
	}
	if status, _, _ := apiCall(t, client, http.MethodPost, "/api/operations/traffic", token, map[string]any{"installation_id": rowB}); status != http.StatusForbidden {
		t.Errorf("viewer read outside scope = %d, want 403", status)
	}
	// Another installation's command cannot be inspected.
	otherCmd, err := st.QueueCommand(rowB, "GET", "/api/servers", "", "view:traffic", "admin")
	if err != nil {
		t.Fatal(err)
	}
	if status, _, _ := apiCall(t, client, http.MethodGet, "/api/commands/"+otherCmd.ID, token, nil); status != http.StatusForbidden {
		t.Errorf("other installation's command = %d, want 403", status)
	}
	// Events are filtered to the scope and honour the limit.
	if status, body, _ := apiCall(t, client, http.MethodGet, "/api/events?limit=50", token, nil); status != http.StatusOK || strings.Contains(string(body), rowB) {
		t.Errorf("scoped events = %d: %s", status, body)
	}
	if status, _, _ := apiCall(t, client, http.MethodGet, "/api/events?limit=0", token, nil); status != http.StatusBadRequest {
		t.Errorf("events limit=0 = %d, want 400", status)
	}
}

func TestMCPInitializesListsToolsAndCallsTheSameOperations(t *testing.T) {
	_, st, _, raw := newPanel(t)
	rowID, sid, _ := enrolledBox(t, st, raw)
	client := apiTestClient(raw)
	token := basicAuth("admin", "correct-horse-battery")

	// Without a bearer token the endpoint is closed with the structured error.
	if status, body, _ := apiCall(t, client, http.MethodPost, "/mcp", "", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"}); status != http.StatusUnauthorized || !strings.Contains(string(body), `"error":"authentication required"`) {
		t.Fatalf("unauthenticated MCP = %d: %s", status, body)
	}

	status, body, header := apiCall(t, client, http.MethodPost, "/mcp", token, map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "initialize",
		"params": map[string]any{"protocolVersion": "2025-03-26", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "test", "version": "1"}},
	})
	if status != http.StatusOK || !strings.Contains(string(header.Get("Content-Type")), "application/json") {
		t.Fatalf("initialize = %d %s: %s", status, header.Get("Content-Type"), body)
	}
	init := decodeAPIMap(t, body)
	result, _ := init["result"].(map[string]any)
	if result == nil || result["protocolVersion"] != "2025-03-26" {
		t.Fatalf("initialize result = %s", body)
	}
	if info, _ := result["serverInfo"].(map[string]any); info == nil || info["name"] != "amneziawg-controller" {
		t.Errorf("serverInfo = %s", body)
	}

	// A notification is accepted with no JSON-RPC response body.
	if status, body, _ := apiCall(t, client, http.MethodPost, "/mcp", token, map[string]any{
		"jsonrpc": "2.0", "method": "notifications/initialized",
	}); status != http.StatusAccepted || len(bytes.TrimSpace(body)) != 0 {
		t.Errorf("notification = %d %q, want 202 empty", status, body)
	}

	status, body, _ = apiCall(t, client, http.MethodPost, "/mcp", token, map[string]any{"jsonrpc": "2.0", "id": 2, "method": "tools/list"})
	if status != http.StatusOK {
		t.Fatalf("tools/list = %d: %s", status, body)
	}
	var list struct {
		Result struct {
			Tools []struct {
				Name        string         `json:"name"`
				Description string         `json:"description"`
				InputSchema map[string]any `json:"inputSchema"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Result.Tools) != 31 {
		t.Errorf("tools = %d, want 31", len(list.Result.Tools))
	}
	foundUpdate := false
	for _, tool := range list.Result.Tools {
		if tool.Name == "server_list" || tool.Name == "server_config_download" {
			t.Errorf("tool list carries an unexpected tool %q", tool.Name)
		}
		if tool.Name == "update_server" {
			foundUpdate = true
			props, _ := tool.InputSchema["properties"].(map[string]any)
			for _, field := range []string{"installation_id", "server_id", "dns", "dns_via_server", "dns_clear", "dry_run"} {
				if _, ok := props[field]; !ok {
					t.Errorf("update_server tool lacks property %q", field)
				}
			}
		}
	}
	if !foundUpdate {
		t.Error("tools/list has no update_server tool")
	}

	// tools/call dry-run uses the shared builder and does not queue work.
	before := commandIDs(st, rowID)
	status, body, _ = apiCall(t, client, http.MethodPost, "/mcp", token, map[string]any{
		"jsonrpc": "2.0", "id": 3, "method": "tools/call",
		"params": map[string]any{"name": "update_server", "arguments": map[string]any{
			"installation_id": rowID, "server_id": sid, "dns": []string{"9.9.9.9"}, "dns_via_server": true, "dry_run": true,
		}},
	})
	if status != http.StatusOK || !strings.Contains(string(body), `"isError":false`) || !strings.Contains(string(body), `"valid":true`) {
		t.Fatalf("dry-run tool call = %d: %s", status, body)
	}
	if got := len(commandIDs(st, rowID)); got != len(before) {
		t.Error("MCP dry run queued a command")
	}

	// A real tool call queues the same command as REST and returns the id.
	status, body, _ = apiCall(t, client, http.MethodPost, "/mcp", token, map[string]any{
		"jsonrpc": "2.0", "id": 4, "method": "tools/call",
		"params": map[string]any{"name": "stop_server", "arguments": map[string]any{
			"installation_id": rowID, "server_id": sid,
		}},
	})
	if status != http.StatusOK || !strings.Contains(string(body), `"command_id"`) {
		t.Fatalf("server_stop tool = %d: %s", status, body)
	}
	cmd := wantQueued(t, st, rowID, before, "POST", "/api/servers/"+sid+"/stop")
	if cmd.Actor != "admin" {
		t.Errorf("tool command actor = %q", cmd.Actor)
	}

	// Unknown tools and protocol methods answer in the right JSON-RPC shape.
	status, body, _ = apiCall(t, client, http.MethodPost, "/mcp", token, map[string]any{
		"jsonrpc": "2.0", "id": 5, "method": "tools/call",
		"params": map[string]any{"name": "no_such_tool", "arguments": map[string]any{}},
	})
	if status != http.StatusOK || !strings.Contains(string(body), `-32602`) {
		t.Errorf("unknown tool = %d: %s", status, body)
	}
	status, body, _ = apiCall(t, client, http.MethodPost, "/mcp", token, map[string]any{"jsonrpc": "2.0", "id": 6, "method": "no/such"})
	if status != http.StatusOK || !strings.Contains(string(body), `-32601`) {
		t.Errorf("unknown method = %d: %s", status, body)
	}
}
