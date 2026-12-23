package server

import (
	"net/http"
	"strings"
	"sync"

	"github.com/gofiber/fiber/v3"

	"amneziawg-controller/internal/accounts"
	"amneziawg-controller/internal/contract"
)

// apiRoutes is the single table every /api/* route is declared in. It drives
// Fiber registration, authorization, and the MCP tools at /mcp. The HTML form
// routes stay in app.go because they are browser forms, not JSON API routes;
// both still go through the same operation catalogue and request builders.
type apiAccessRule struct {
	Permission       string
	AllInstallations bool
	Scoped           bool
	CommandScoped    bool
}

type apiRoute struct {
	Method    string
	Pattern   string
	Handler   func(*Server, fiber.Ctx) error
	Access    apiAccessRule
	Tool      *mcpToolSpec
	Operation string // contract op name for /api/operations/<name>
}

type mcpToolSpec struct {
	Name        string
	Description string
	InputSchema map[string]any
	Operation   string
	Destructive bool
}

func apiObjectSchema(props map[string]any, required ...string) map[string]any {
	if props == nil {
		props = map[string]any{}
	}
	out := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		arr := make([]any, len(required))
		for i, r := range required {
			arr[i] = r
		}
		out["required"] = arr
	}
	return out
}

func apiPropString(desc string) map[string]any {
	return map[string]any{"type": "string", "description": desc}
}

func apiPropBool(desc string) map[string]any {
	return map[string]any{"type": "boolean", "description": desc}
}

func apiPropStringArray(desc string) map[string]any {
	return map[string]any{"type": "array", "description": desc, "items": map[string]any{"type": "string"}}
}

func apiPropEnum(desc string, values ...any) map[string]any {
	return map[string]any{"type": "string", "description": desc, "enum": values}
}

var (
	apiRoutesOnce sync.Once
	apiRoutesList []apiRoute
)

func apiRoutes() []apiRoute {
	apiRoutesOnce.Do(func() { apiRoutesList = apiRouteTable() })
	return apiRoutesList
}

func apiRouteTable() []apiRoute {
	routes := []apiRoute{
		{Method: http.MethodGet, Pattern: "/api/openapi.json", Handler: (*Server).apiOpenAPI},
		{
			Method: http.MethodGet, Pattern: "/api/me", Handler: (*Server).apiMe,
			Tool: &mcpToolSpec{Name: "get_me", Description: "The signed-in account: username, role, effective permissions and installation scope.", InputSchema: apiObjectSchema(nil)},
		},
		{Method: http.MethodPost, Pattern: "/api/me/password", Handler: (*Server).apiChangeOwnPassword},
		{
			Method: http.MethodGet, Pattern: "/api/users", Handler: (*Server).apiListUsers,
			Access: apiAccessRule{Permission: accounts.PermUsersManage},
			Tool:   &mcpToolSpec{Name: "list_users", Description: "List accounts: the built-in first operator followed by managed accounts, without password hashes.", InputSchema: apiObjectSchema(nil)},
		},
		{
			Method: http.MethodPost, Pattern: "/api/users", Handler: (*Server).apiCreateUser,
			Access: apiAccessRule{Permission: accounts.PermUsersManage},
			Tool: &mcpToolSpec{
				Name: "create_user", Description: "Create a managed account with a role, optional custom permissions and installation scope.",
				InputSchema: apiObjectSchema(map[string]any{
					"username":         apiPropString("Unique login name."),
					"password":         apiPropString("Password, at least 12 characters."),
					"role":             apiPropEnum("Account role.", accounts.RoleSuperAdmin, accounts.RoleFeature, accounts.RoleServerAdmin, accounts.RoleServerConfig, accounts.RoleViewer),
					"permissions":      apiPropStringArray("Custom permissions for the feature role; ignored for other roles."),
					"installation_ids": apiPropStringArray("Installation IDs the account may touch; empty means all."),
					"disabled":         apiPropBool("Create the account disabled."),
				}, "username", "password", "role"),
			},
		},
		{
			Method: http.MethodPut, Pattern: "/api/users/:id", Handler: (*Server).apiUpdateUser,
			Access: apiAccessRule{Permission: accounts.PermUsersManage},
			Tool: &mcpToolSpec{
				Name: "update_user", Description: "Change a managed account's username, password, role, permissions, installation scope or disabled state. Omitted fields stay; the built-in primary account is read-only.",
				InputSchema: apiObjectSchema(map[string]any{
					"user_id":          apiPropString("Managed account ID from list_users."),
					"username":         apiPropString("New login name."),
					"password":         apiPropString("New password; omitted or empty keeps the current one."),
					"role":             apiPropEnum("Account role.", accounts.RoleSuperAdmin, accounts.RoleFeature, accounts.RoleServerAdmin, accounts.RoleServerConfig, accounts.RoleViewer),
					"permissions":      apiPropStringArray("Custom permissions for the feature role."),
					"installation_ids": apiPropStringArray("Installation IDs the account may touch; empty means all."),
					"disabled":         apiPropBool("Disable or enable the account."),
				}, "user_id"),
			},
		},
		{
			Method: http.MethodDelete, Pattern: "/api/users/:id", Handler: (*Server).apiDeleteUser,
			Access: apiAccessRule{Permission: accounts.PermUsersManage},
			Tool: &mcpToolSpec{
				Name: "delete_user", Description: "Remove a managed account; its sessions and Basic credentials stop working at once.", Destructive: true,
				InputSchema: apiObjectSchema(map[string]any{"user_id": apiPropString("Managed account ID from list_users.")}, "user_id"),
			},
		},
		{
			Method: http.MethodGet, Pattern: "/api/version", Handler: (*Server).apiVersion,
			Tool: &mcpToolSpec{Name: "get_version", Description: "Running build information: version, commit and build time.", InputSchema: apiObjectSchema(nil)},
		},
		{
			Method: http.MethodGet, Pattern: "/api/installations", Handler: (*Server).apiInstallations,
			Access: apiAccessRule{Permission: accounts.PermFleetView},
		},
		{
			Method: http.MethodGet, Pattern: "/api/installations/:id", Handler: (*Server).apiInstallation,
			Access: apiAccessRule{Permission: accounts.PermFleetView, Scoped: true},
		},
		{
			Method: http.MethodGet, Pattern: "/api/events", Handler: (*Server).apiEvents,
			Access: apiAccessRule{Permission: accounts.PermEventsView},
		},
		{
			Method: http.MethodGet, Pattern: "/api/commands/:id", Handler: (*Server).apiCommand,
			Access: apiAccessRule{Permission: accounts.PermCommandsRead, CommandScoped: true},
		},
	}
	for _, op := range contract.Ops {
		spec, ok := operationSpecOf(op.Name)
		if !ok || spec.Permission == "" {
			continue
		}
		route := apiRoute{
			Method:    http.MethodPost,
			Pattern:   "/api/operations/" + op.Name,
			Handler:   (*Server).apiOperation,
			Access:    apiAccessRule{Permission: spec.Permission},
			Operation: op.Name,
		}
		if spec.Tool != "" {
			route.Tool = &mcpToolSpec{
				Name:        spec.Tool,
				Description: operationToolDescription(op, spec),
				InputSchema: operationToolSchema(op, spec),
				Operation:   op.Name,
				Destructive: spec.Destructive,
			}
		}
		routes = append(routes, route)
	}
	return routes
}

func operationToolDescription(op contract.Op, spec operationSpec) string {
	desc := op.Label + ". Permission: " + spec.Permission + "."
	if spec.Kind == surfaceRead {
		desc += " Queues a named read; returns command_id to poll at /api/commands/{id}."
	} else {
		desc += " Queues the request; returns command_id to poll at /api/commands/{id}."
	}
	if spec.Destructive {
		desc += " Destructive."
	}
	return desc
}

func operationToolSchema(op contract.Op, spec operationSpec) map[string]any {
	props := map[string]any{
		"installation_id": apiPropString("Controller installation id from /api/installations."),
		"dry_run":         apiPropBool("Validate and preview without queueing."),
	}
	required := []string{"installation_id"}
	if op.HasServer() {
		props["server_id"] = apiPropString("Server id from the installation inventory.")
		required = append(required, "server_id")
	}
	if op.HasClient() {
		props["client_id"] = apiPropString("Client id from the installation inventory.")
		required = append(required, "client_id")
	}
	for _, param := range spec.Params {
		props[param.Name] = apiParamProperty(param)
		if param.Required {
			required = append(required, param.Name)
		}
	}
	return apiObjectSchema(props, required...)
}

// toolRoutes builds the MCP lookup map from the same route table.
func toolRoutes() (map[string]apiRoute, []*mcpToolSpec) {
	byName := map[string]apiRoute{}
	tools := make([]*mcpToolSpec, 0, len(apiRoutes()))
	for _, route := range apiRoutes() {
		if route.Tool == nil {
			continue
		}
		byName[route.Tool.Name] = route
		tools = append(tools, route.Tool)
	}
	return byName, tools
}

var _ = strings.TrimSpace
