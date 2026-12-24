package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"

	"github.com/gofiber/fiber/v3"

	"amneziawg-controller/internal/accounts"
)

// MCP over Streamable HTTP: POST /mcp with JSON-RPC 2.0. The endpoint is
// stateless, exposes no SSE stream, and derives every tool from apiRoutes /
// operationSpecs; tools/call runs the same operation invocation or account
// helper as the corresponding REST route, so permissions, scope and request
// builders have one implementation.

var mcpProtocolVersions = []string{"2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"}

// mcpBatchLimit bounds one JSON-RPC batch so a single 1 MiB request cannot
// fan out into hundreds of queued commands.
const mcpBatchLimit = 100

const (
	mcpName         = "amneziawg-controller"
	mcpInstructions = "Tools call the controller's REST operations as the signed-in account: permissions and installation scope apply exactly as they do in the API. Config and link reads return private keys or connection secrets; treat their output as sensitive. Operations are asynchronous: queue one, then poll GET /api/commands/{id} (with optional wait) for the installation's answer. Authenticate with HTTP Basic or a session cookie plus X-CSRF-Token."
)

const (
	rpcParseError     = -32700
	rpcInvalidRequest = -32600
	rpcMethodNotFound = -32601
	rpcInvalidParams  = -32602
	rpcInternalError  = -32603
)

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type mcpToolAnnotations struct {
	ReadOnlyHint    bool `json:"readOnlyHint"`
	DestructiveHint bool `json:"destructiveHint"`
	IdempotentHint  bool `json:"idempotentHint"`
	OpenWorldHint   bool `json:"openWorldHint"`
}

type mcpToolDescriptor struct {
	Name        string             `json:"name"`
	Description string             `json:"description"`
	InputSchema map[string]any     `json:"inputSchema"`
	Annotations mcpToolAnnotations `json:"annotations"`
}

type mcpContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type mcpCallResult struct {
	Content           []mcpContent `json:"content"`
	StructuredContent any          `json:"structuredContent,omitempty"`
	IsError           bool         `json:"isError"`
}

var (
	mcpIndexOnce       sync.Once
	mcpToolByName      map[string]apiRoute
	mcpToolDescriptors []mcpToolDescriptor
)

func buildMCPIndex() {
	byName, tools := toolRoutes()
	mcpToolByName = byName
	mcpToolDescriptors = make([]mcpToolDescriptor, 0, len(tools))
	for _, tool := range tools {
		readOnly := false
		if route, ok := byName[tool.Name]; ok {
			if route.Operation != "" {
				if spec, found := operationSpecOf(route.Operation); found {
					readOnly = spec.Kind == surfaceRead || route.Operation == "server.list" || route.Operation == "clients.all" || route.Operation == "instance.info" || route.Operation == "server.config.download"
				}
			} else {
				readOnly = route.Method == http.MethodGet
			}
		}
		mcpToolDescriptors = append(mcpToolDescriptors, mcpToolDescriptor{
			Name:        tool.Name,
			Description: tool.Description,
			InputSchema: tool.InputSchema,
			Annotations: mcpToolAnnotations{
				ReadOnlyHint:    readOnly,
				DestructiveHint: tool.Destructive,
				IdempotentHint:  readOnly,
				OpenWorldHint:   false,
			},
		})
	}
}

func findMCPTool(name string) (apiRoute, bool) {
	mcpIndexOnce.Do(buildMCPIndex)
	route, ok := mcpToolByName[name]
	return route, ok
}

func mcpTools() []mcpToolDescriptor {
	mcpIndexOnce.Do(buildMCPIndex)
	return mcpToolDescriptors
}

func rpcResult(id json.RawMessage, result any) rpcResponse {
	return rpcResponse{JSONRPC: "2.0", ID: id, Result: result}
}

func rpcErrorResponse(id json.RawMessage, code int, message string) rpcResponse {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	return rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: code, Message: message}}
}

func negotiateMCPVersion(raw json.RawMessage) string {
	var in struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	_ = json.Unmarshal(raw, &in)
	for _, v := range mcpProtocolVersions {
		if in.ProtocolVersion == v {
			return v
		}
	}
	return mcpProtocolVersions[0]
}

// apiMCP answers POST /mcp.
func (s *Server) apiMCP(c fiber.Ctx) error {
	c.Set(fiber.HeaderCacheControl, "no-store")
	body := c.Body()
	if len(strings.TrimSpace(string(body))) == 0 {
		return c.Status(fiber.StatusBadRequest).JSON(rpcErrorResponse(json.RawMessage("null"), rpcParseError, "parse error: empty body"))
	}
	if !json.Valid(body) {
		return c.Status(fiber.StatusBadRequest).JSON(rpcErrorResponse(json.RawMessage("null"), rpcParseError, "parse error: body is not valid JSON"))
	}
	trimmed := strings.TrimSpace(string(body))
	if trimmed[0] == '[' {
		var items []json.RawMessage
		if err := json.Unmarshal([]byte(trimmed), &items); err != nil {
			return c.Status(fiber.StatusBadRequest).JSON(rpcErrorResponse(json.RawMessage("null"), rpcParseError, "parse error: "+err.Error()))
		}
		if len(items) == 0 {
			return c.Status(fiber.StatusOK).JSON(rpcErrorResponse(json.RawMessage("null"), rpcInvalidRequest, "invalid request: empty batch"))
		}
		if len(items) > mcpBatchLimit {
			return c.Status(fiber.StatusBadRequest).JSON(rpcErrorResponse(json.RawMessage("null"), rpcInvalidRequest, "invalid request: batch is too large"))
		}
		responses := make([]rpcResponse, 0, len(items))
		for _, item := range items {
			resp, notification := s.handleMCPRPC(c, item)
			if !notification {
				responses = append(responses, resp)
			}
		}
		if len(responses) == 0 {
			return c.Status(fiber.StatusAccepted).Send(nil)
		}
		return c.Status(fiber.StatusOK).JSON(responses)
	}
	resp, notification := s.handleMCPRPC(c, json.RawMessage(trimmed))
	if notification {
		return c.Status(fiber.StatusAccepted).Send(nil)
	}
	return c.Status(fiber.StatusOK).JSON(resp)
}

func (s *Server) handleMCPRPC(c fiber.Ctx, raw json.RawMessage) (rpcResponse, bool) {
	var req rpcRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return rpcErrorResponse(json.RawMessage("null"), rpcInvalidRequest, "invalid request: "+err.Error()), false
	}
	if req.JSONRPC != "2.0" || req.Method == "" {
		return rpcErrorResponse(req.ID, rpcInvalidRequest, "invalid request: jsonrpc must be 2.0 and method is required"), false
	}
	if len(req.ID) == 0 {
		return rpcResponse{}, true
	}
	switch req.Method {
	case "initialize":
		return rpcResult(req.ID, map[string]any{
			"protocolVersion": negotiateMCPVersion(req.Params),
			"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
			"serverInfo":      map[string]any{"name": mcpName, "version": s.cfg.Version},
			"instructions":    mcpInstructions,
		}), false
	case "ping":
		return rpcResult(req.ID, map[string]any{}), false
	case "tools/list":
		return rpcResult(req.ID, map[string]any{"tools": mcpTools()}), false
	case "tools/call":
		result, rpcErr := s.mcpToolsCall(c, req.Params)
		if rpcErr != nil {
			return rpcErrorResponse(req.ID, rpcErr.Code, rpcErr.Message), false
		}
		return rpcResult(req.ID, result), false
	default:
		return rpcErrorResponse(req.ID, rpcMethodNotFound, "method not found: "+req.Method), false
	}
}

func (s *Server) mcpToolsCall(c fiber.Ctx, params json.RawMessage) (mcpCallResult, *rpcError) {
	var in struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(params, &in); err != nil {
		return mcpCallResult{}, &rpcError{Code: rpcInvalidParams, Message: "invalid params: " + err.Error()}
	}
	if in.Name == "" {
		return mcpCallResult{}, &rpcError{Code: rpcInvalidParams, Message: "invalid params: name is required"}
	}
	route, ok := findMCPTool(in.Name)
	if !ok {
		return mcpCallResult{}, &rpcError{Code: rpcInvalidParams, Message: "unknown tool: " + in.Name}
	}
	args := strings.TrimSpace(string(in.Arguments))
	if args == "" || args == "null" {
		args = "{}"
	}
	var input map[string]json.RawMessage
	if err := json.Unmarshal([]byte(args), &input); err != nil || input == nil {
		return mcpCallResult{}, &rpcError{Code: rpcInvalidParams, Message: "invalid params: arguments must be a JSON object"}
	}
	if err := validateMCPArguments(route.Tool.InputSchema, input); err != nil {
		return mcpCallResult{}, &rpcError{Code: rpcInvalidParams, Message: err.Error()}
	}

	principal, ok := s.principal(c)
	if !ok {
		return mcpToolError(fiber.StatusUnauthorized, "authentication required"), nil
	}
	// Every tool carries the access rule of the REST route it mirrors. The
	// operation tools check permission and scope again inside
	// invokeAPIOperation (which resolves the installation), but account tools
	// exist only here, so this gate is their whole permission check.
	if route.Access.Permission != "" && !principal.Has(route.Access.Permission) {
		return mcpToolErrorFrom(fail(fiber.StatusForbidden, "this account may not call tool %s", route.Tool.Name)), nil
	}
	if route.Access.AllInstallations && !principal.AllInstallations() {
		return mcpToolErrorFrom(fail(fiber.StatusForbidden, "this account is limited to selected installations and may not call tool %s", route.Tool.Name)), nil
	}
	if route.Operation != "" {
		instID, sid, cid, dryRun, err := mcpOperationTargets(input)
		if err != nil {
			return mcpCallResult{}, &rpcError{Code: rpcInvalidParams, Message: err.Error()}
		}
		paramsMap := map[string]any{}
		for key, raw := range input {
			switch key {
			case "installation_id", "server_id", "client_id", "dry_run":
				continue
			}
			dec := json.NewDecoder(strings.NewReader(string(raw)))
			dec.UseNumber()
			var value any
			if err := dec.Decode(&value); err != nil {
				return mcpCallResult{}, &rpcError{Code: rpcInvalidParams, Message: "invalid params: " + err.Error()}
			}
			paramsMap[key] = value
		}
		payload, status, err := s.invokeAPIOperation(c, principal, route.Operation, instID, sid, cid, paramsMap, dryRun)
		if err != nil {
			return mcpToolErrorFrom(err), nil
		}
		return mcpToolSuccess(status, payload), nil
	}
	payload, status, err := s.mcpAccountTool(c, principal, route.Tool.Name, input)
	if err != nil {
		return mcpToolErrorFrom(err), nil
	}
	return mcpToolSuccess(status, payload), nil
}

func validateMCPArguments(schema map[string]any, input map[string]json.RawMessage) error {
	props, _ := schema["properties"].(map[string]any)
	if required, ok := schema["required"].([]any); ok {
		for _, raw := range required {
			name, _ := raw.(string)
			if name == "" {
				continue
			}
			if _, exists := input[name]; !exists {
				return fmt.Errorf("invalid params: missing required argument %q", name)
			}
		}
	}
	if required, ok := schema["required"].([]string); ok {
		for _, name := range required {
			if _, exists := input[name]; !exists {
				return fmt.Errorf("invalid params: missing required argument %q", name)
			}
		}
	}
	var unknown []string
	for name := range input {
		if _, exists := props[name]; !exists {
			unknown = append(unknown, name)
		}
	}
	if len(unknown) > 0 {
		return fmt.Errorf("invalid params: unexpected argument(s): %s", strings.Join(unknown, ", "))
	}
	return nil
}

func mcpOperationTargets(input map[string]json.RawMessage) (instID, sid, cid string, dryRun bool, err error) {
	str := func(name string, required bool) (string, error) {
		raw, ok := input[name]
		if !ok {
			if required {
				return "", fmt.Errorf("invalid params: missing required argument %q", name)
			}
			return "", nil
		}
		var value string
		if err := json.Unmarshal(raw, &value); err != nil {
			return "", fmt.Errorf("invalid params: argument %q must be a string", name)
		}
		if required && value == "" {
			return "", fmt.Errorf("invalid params: argument %q must not be empty", name)
		}
		return value, nil
	}
	instID, err = str("installation_id", true)
	if err != nil {
		return "", "", "", false, err
	}
	if sid, err = str("server_id", false); err != nil {
		return "", "", "", false, err
	}
	if cid, err = str("client_id", false); err != nil {
		return "", "", "", false, err
	}
	if raw, ok := input["dry_run"]; ok {
		if err := json.Unmarshal(raw, &dryRun); err != nil {
			return "", "", "", false, fmt.Errorf("invalid params: argument \"dry_run\" must be a boolean")
		}
	}
	return instID, sid, cid, dryRun, nil
}

func (s *Server) mcpAccountTool(c fiber.Ctx, principal accounts.Principal, name string, input map[string]json.RawMessage) (any, int, error) {
	switch name {
	case "get_me":
		return principalAPIView(principal), fiber.StatusOK, nil
	case "list_users":
		return s.apiUsersPayload(), fiber.StatusOK, nil
	case "get_version":
		return fiber.Map{"version": s.cfg.Version, "commit": s.cfg.Commit, "build_time": s.cfg.BuildTime}, fiber.StatusOK, nil
	case "create_user":
		var req apiCreateUserRequest
		if err := json.Unmarshal(mustJSON(input), &req); err != nil {
			return nil, 0, fail(fiber.StatusBadRequest, "invalid params: %s", err.Error())
		}
		payload, err := s.createUserAPI(principal, req)
		if err != nil {
			return nil, 0, err
		}
		return payload, fiber.StatusCreated, nil
	case "update_user":
		idRaw, ok := input["user_id"]
		if !ok {
			return nil, 0, fail(fiber.StatusBadRequest, "missing required argument \"user_id\"")
		}
		var id string
		if err := json.Unmarshal(idRaw, &id); err != nil || id == "" {
			return nil, 0, fail(fiber.StatusBadRequest, "argument \"user_id\" must be a non-empty string")
		}
		rest := copyWithout(input, "user_id")
		var req apiUpdateUserRequest
		if err := json.Unmarshal(mustJSON(rest), &req); err != nil {
			return nil, 0, fail(fiber.StatusBadRequest, "invalid params: %s", err.Error())
		}
		payload, err := s.updateUserAPI(principal, id, req)
		if err != nil {
			return nil, 0, err
		}
		return payload, fiber.StatusOK, nil
	case "delete_user":
		idRaw, ok := input["user_id"]
		if !ok {
			return nil, 0, fail(fiber.StatusBadRequest, "missing required argument \"user_id\"")
		}
		var id string
		if err := json.Unmarshal(idRaw, &id); err != nil || id == "" {
			return nil, 0, fail(fiber.StatusBadRequest, "argument \"user_id\" must be a non-empty string")
		}
		payload, err := s.deleteUserAPI(principal, id)
		if err != nil {
			return nil, 0, err
		}
		return payload, fiber.StatusOK, nil
	}
	return nil, 0, fail(fiber.StatusNotFound, "unknown tool %q", name)
}

func mustJSON(input map[string]json.RawMessage) []byte {
	raw, _ := json.Marshal(input)
	return raw
}

func copyWithout(input map[string]json.RawMessage, key string) map[string]json.RawMessage {
	out := make(map[string]json.RawMessage, len(input))
	for k, v := range input {
		if k != key {
			out[k] = v
		}
	}
	return out
}

func mcpToolSuccess(status int, payload any) mcpCallResult {
	raw, _ := json.Marshal(payload)
	result := mcpCallResult{Content: []mcpContent{{Type: "text", Text: string(raw)}}, IsError: status < 200 || status >= 300}
	if !result.IsError {
		if obj, ok := payload.(fiber.Map); ok {
			result.StructuredContent = obj
		} else if m, ok := payload.(map[string]any); ok {
			result.StructuredContent = m
		}
	}
	return result
}

func mcpToolErrorFrom(err error) mcpCallResult {
	message := "internal server error"
	var httpErr *httpError
	if errors.As(err, &httpErr) {
		message = httpErr.msg
	}
	return mcpToolError(0, message)
}

func mcpToolError(_ int, message string) mcpCallResult {
	raw, _ := json.Marshal(map[string]string{"error": message})
	return mcpCallResult{Content: []mcpContent{{Type: "text", Text: string(raw)}}, IsError: true}
}

// mcpMethodNotAllowed answers GET/DELETE /mcp.
func (s *Server) mcpMethodNotAllowed(c fiber.Ctx) error {
	c.Set("Allow", "POST")
	return c.Status(fiber.StatusMethodNotAllowed).JSON(map[string]string{
		"error": "MCP endpoint accepts POST only (Streamable HTTP, no SSE stream or session)",
	})
}
