package server

import (
	"strings"

	"github.com/gofiber/fiber/v3"

	"amneziawg-controller/internal/contract"
)

// apiOpenAPI renders the controller's single JSON API document (OpenAPI 3.1).
// It is public, needs no token, and is derived from contract.Ops,
// operationSpecs and the same parameter lists the MCP tools expose.
func (s *Server) apiOpenAPI(c fiber.Ctx) error {
	opNames := make([]string, 0, len(contract.Ops))
	paths := map[string]any{
		"/api/me": map[string]any{"get": map[string]any{
			"operationId": "me", "summary": "The account behind the request",
			"responses": map[string]any{"200": map[string]any{"description": "Identity, permissions and scope"}},
		}},
		"/api/installations": map[string]any{"get": map[string]any{
			"operationId": "list_installations", "summary": "List installations visible to this account",
			"responses": map[string]any{"200": map[string]any{"description": "Installations with the last beat's inventory"}},
		}},
		"/api/installations/{id}": map[string]any{"get": map[string]any{
			"operationId": "get_installation", "summary": "One installation with the last beat's inventory",
			"parameters": []any{map[string]any{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}}},
			"responses":  map[string]any{"200": map[string]any{"description": "One installation"}, "404": map[string]any{"description": "Not found"}},
		}},
		"/api/events": map[string]any{"get": map[string]any{
			"operationId": "list_events", "summary": "The audit ring, newest first",
			"parameters": []any{map[string]any{"name": "limit", "in": "query", "required": false, "schema": map[string]any{"type": "integer", "minimum": 1, "maximum": 5000}}},
			"responses":  map[string]any{"200": map[string]any{"description": "Events"}},
		}},
		"/api/me/password": map[string]any{"post": map[string]any{
			"operationId": "change_own_password", "summary": "Change the signed-in managed account's password",
			"responses": map[string]any{"200": map[string]any{"description": "Password changed; sign in again"}},
		}},
		"/api/users": map[string]any{
			"get":  map[string]any{"operationId": "list_users", "summary": "List accounts without password hashes", "responses": map[string]any{"200": map[string]any{"description": "Built-in operator followed by managed accounts"}}},
			"post": map[string]any{"operationId": "create_user", "summary": "Create a managed account", "responses": map[string]any{"201": map[string]any{"description": "Created account"}}},
		},
		"/api/users/{id}": map[string]any{
			"put":    map[string]any{"operationId": "update_user", "summary": "Update a managed account", "responses": map[string]any{"200": map[string]any{"description": "Updated account"}}},
			"delete": map[string]any{"operationId": "delete_user", "summary": "Delete a managed account", "responses": map[string]any{"200": map[string]any{"description": "Deleted"}}},
		},
		"/api/version": map[string]any{"get": map[string]any{
			"operationId": "get_version", "summary": "Running build information", "responses": map[string]any{"200": map[string]any{"description": "Version, commit and build time"}},
		}},
		"/api/commands/{id}": map[string]any{"get": map[string]any{
			"operationId": "get_command", "summary": "One queued command and its result",
			"parameters": []any{
				map[string]any{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}},
				map[string]any{"name": "wait", "in": "query", "required": false, "description": "Seconds to wait for settlement, 0-25", "schema": map[string]any{"type": "integer", "minimum": 0, "maximum": 25}},
			},
			"responses": map[string]any{"200": map[string]any{"description": "Command state and optional result"}, "404": map[string]any{"description": "Not found"}},
		}},
		"/api/openapi.json": map[string]any{"get": map[string]any{
			"operationId": "openapi", "summary": "This document", "security": []any{}, "responses": map[string]any{"200": map[string]any{"description": "OpenAPI 3.1 JSON"}},
		}},
		"/mcp": map[string]any{"post": map[string]any{
			"operationId": "mcp", "summary": "MCP Streamable HTTP endpoint (JSON-RPC 2.0, Basic or session auth)",
			"responses": map[string]any{"200": map[string]any{"description": "JSON-RPC response"}, "202": map[string]any{"description": "Notification accepted"}},
		}},
	}
	for _, op := range contract.Ops {
		spec, ok := operationSpecOf(op.Name)
		if !ok || spec.Permission == "" {
			continue
		}
		opNames = append(opNames, op.Name)
		props := map[string]any{
			"installation_id": map[string]any{"type": "string", "description": "Controller row id from /api/installations"},
			"params":          apiJSONSchemaFor(spec.Params),
			"dry_run":         map[string]any{"type": "boolean", "description": "Validate and preview without queueing"},
		}
		required := []string{"installation_id"}
		if op.HasServer() {
			props["server_id"] = map[string]any{"type": "string", "description": "Server id from the installation inventory"}
			required = append(required, "server_id")
		}
		if op.HasClient() {
			props["client_id"] = map[string]any{"type": "string", "description": "Client id from the installation inventory"}
			required = append(required, "client_id")
		}
		desc := op.Label
		if spec.Kind == surfaceRead {
			desc += ". Queues a named read and returns a command id to poll."
		} else {
			desc += ". Queues the request and returns a command id to poll."
		}
		reqSchema := map[string]any{"type": "object", "properties": props, "required": required, "additionalProperties": false}
		paths["/api/operations/"+op.Name] = map[string]any{"post": map[string]any{
			"operationId":  "op_" + strings.ReplaceAll(op.Name, ".", "_"),
			"summary":      op.Label,
			"description":  desc,
			"x-permission": spec.Permission,
			"x-surface":    spec.Kind,
			"x-tool":       spec.Tool,
			"x-async":      true,
			"requestBody":  map[string]any{"required": true, "content": map[string]any{"application/json": map[string]any{"schema": reqSchema}}},
			"responses": map[string]any{
				"200": map[string]any{"description": "Dry run validation and preview"},
				"202": map[string]any{"description": "Queued command"},
				"400": map[string]any{"description": "Invalid parameters"},
				"401": map[string]any{"description": "Missing or invalid token"},
				"403": map[string]any{"description": "Permission or scope refused"},
				"409": map[string]any{"description": "Installation cannot take commands"},
			},
		}}
	}
	return c.JSON(fiber.Map{
		"openapi": "3.1.0",
		"info": fiber.Map{
			"title":       "AmneziaWG Controller API",
			"version":     s.cfg.Version,
			"description": "The controller's centralized JSON API for scripts and AI agents. Authenticate with HTTP Basic (username and password of an account) or a session cookie with X-CSRF-Token on writes. The same operations are exposed as MCP tools at POST /mcp; HTML forms use the same request builders.",
		},
		"paths": paths,
		"components": fiber.Map{
			"securitySchemes": fiber.Map{
				"basicAuth": fiber.Map{"type": "http", "scheme": "basic"},
				"sessionCSRF": fiber.Map{
					"type": "apiKey", "in": "header", "name": csrfHeader,
					"description": "Session-cookie authentication also needs X-CSRF-Token matching the CSRF cookie (__Host-awgc_csrf over HTTPS, awgc_csrf on plain HTTP) on POST/PUT/DELETE.",
				},
			},
			"schemas": fiber.Map{
				"Error": fiber.Map{"type": "object", "required": []string{"error"}, "properties": fiber.Map{
					"error": fiber.Map{"type": "string"},
				}},
			},
		},
		"security":     []any{map[string]any{"basicAuth": []string{}}},
		"x-operations": opNames,
	})
}
