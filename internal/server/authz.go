package server

import (
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"

	"amneziawg-controller/internal/accounts"
	"amneziawg-controller/internal/contract"
	"amneziawg-controller/internal/store"
)

// Authorization for signed-in accounts. The table is an allow list kept next
// to the routes in app.go: a route without an entry is never handed to its
// handler for an account, so a new page or action cannot silently be open to
// everyone. The built-in first operator and super administrators carry every
// permission and every installation; a scoped account is checked twice - the
// permission names the kind of operation, the installation id names which box.
//
// The enrolment route (/api/register) and the public pages are outside this
// table: they authenticate with their own credential or do not write anything.

const (
	ruleAny = ""
)

type accessRule struct {
	method  string
	pattern string
	// permission is the accounts.Perm* required; empty means any signed-in
	// account (still subject to the flags below).
	permission string
	// scoped requires the :id installation to be in the account's scope.
	scoped bool
	// commandScope resolves the command's installation and requires it to be
	// in the account's scope.
	commandScope bool
	// allInstallations refuses an account restricted to selected
	// installations; join keys and other fleet-wide pages use it.
	allInstallations bool
}

func rule(method, pattern, permission string, opts ...func(*accessRule)) accessRule {
	r := accessRule{method: method, pattern: pattern, permission: permission}
	for _, opt := range opts {
		opt(&r)
	}
	return r
}

func scoped() func(*accessRule)        { return func(r *accessRule) { r.scoped = true } }
func commandScoped() func(*accessRule) { return func(r *accessRule) { r.commandScope = true } }
func fleetWide() func(*accessRule)     { return func(r *accessRule) { r.allInstallations = true } }

var accessRules = []accessRule{
	// Pages.
	rule(fiber.MethodGet, "/", accounts.PermFleetView),
	rule(fiber.MethodGet, "/installations/:id", accounts.PermFleetView, scoped()),
	rule(fiber.MethodGet, "/installations/:id/:section", accounts.PermFleetView, scoped()),
	rule(fiber.MethodGet, "/installations/:id/servers/:sid", accounts.PermFleetView, scoped()),
	rule(fiber.MethodGet, "/installations/:id/servers/:sid/:section", accounts.PermFleetView, scoped()),
	rule(fiber.MethodGet, "/keys", accounts.PermKeysView, fleetWide()),
	rule(fiber.MethodGet, "/events", accounts.PermEventsView),
	rule(fiber.MethodGet, "/commands/:id/body", accounts.PermCommandsRead, commandScoped()),

	// JSON for scripts: the same login, scope-filtered.
	rule(fiber.MethodGet, "/api/installations", accounts.PermFleetView),
	rule(fiber.MethodGet, "/api/events", accounts.PermEventsView),

	// Installation and server actions.
	rule(fiber.MethodPost, "/installations/:id/fetch", accounts.PermCommandsRead, scoped()),
	rule(fiber.MethodPost, "/installations/:id/servers", accounts.PermServersCreate, scoped()),
	rule(fiber.MethodPost, "/installations/:id/servers/import", accounts.PermServersCreate, scoped()),
	rule(fiber.MethodPost, "/installations/:id/servers/:sid/clients", accounts.PermClientsManage, scoped()),
	rule(fiber.MethodPost, "/installations/:id/servers/:sid/clients/:cid/:action", accounts.PermClientsManage, scoped()),
	rule(fiber.MethodPost, "/installations/:id/servers/:sid/start", accounts.PermServersUpdate, scoped()),
	rule(fiber.MethodPost, "/installations/:id/servers/:sid/stop", accounts.PermServersUpdate, scoped()),
	rule(fiber.MethodPost, "/installations/:id/servers/:sid/update", accounts.PermServersUpdate, scoped()),
	rule(fiber.MethodPost, "/installations/:id/servers/:sid/delete", accounts.PermServersDelete, scoped()),
	// The route table registers one handler for every :action; known actions
	// match the rules above, and an unknown one reaches the handler's 404 only
	// after the account has been authenticated and scoped.
	rule(fiber.MethodPost, "/installations/:id/servers/:sid/:action", ruleAny, scoped()),
	rule(fiber.MethodPost, "/installations/:id/command", accounts.PermCommandsRun, scoped()),
	rule(fiber.MethodPost, "/installations/:id/rename", accounts.PermInstallationsRename, scoped()),
	rule(fiber.MethodPost, "/installations/:id/rotate", accounts.PermKeysIssue, scoped()),
	rule(fiber.MethodPost, "/installations/:id/delete", accounts.PermInstallationsDelete, scoped()),

	// Join keys are fleet-wide: a scoped account cannot issue or revoke them.
	rule(fiber.MethodPost, "/keys/new", accounts.PermKeysIssue, fleetWide()),
	rule(fiber.MethodPost, "/keys/:id/revoke", accounts.PermKeysRevoke, fleetWide()),

	// Account management and self-service.
	rule(fiber.MethodGet, "/users", accounts.PermUsersManage),
	rule(fiber.MethodPost, "/users", accounts.PermUsersManage),
	rule(fiber.MethodPost, "/users/:id", accounts.PermUsersManage),
	rule(fiber.MethodPost, "/users/:id/delete", accounts.PermUsersManage),
	rule(fiber.MethodGet, "/account", ruleAny),
	rule(fiber.MethodPost, "/account/password", ruleAny),
}

// publicPath is everything that runs before a session is required: health,
// static files, sign-in and sign-out, theme switch, first run, and enrolment.
// /logout and /theme check their own CSRF token; /api/register carries its own
// credential.
func publicPath(path string) bool {
	switch path {
	case "/status", "/static/app.css", "/static/icon.svg", "/favicon.ico",
		setupPath, "/login", "/logout", "/theme", "/api/register":
		return true
	}
	return false
}

// authorize authenticates every non-public request and enforces accessRules
// before the handler runs. It runs after the setup gate so a panel waiting for
// its first operator password still answers only /status and /setup.
func (s *Server) authorize(c fiber.Ctx) error {
	if publicPath(c.Path()) {
		return c.Next()
	}
	principal, ok := s.sessionPrincipal(c)
	if !ok {
		if strings.HasPrefix(c.Path(), "/api/") {
			return fail(fiber.StatusUnauthorized, "sign in first")
		}
		return c.Redirect().Status(fiber.StatusSeeOther).To("/login")
	}
	c.Locals(principalLocalKey, principal)

	rule, params, matched := matchAccess(c.Method(), c.Path())
	if !matched {
		// No access-table entry: a path Fiber has no route for is a plain 404
		// rather than a second answer the table would have to maintain.
		return c.Next()
	}
	if rule.permission != ruleAny && !principal.Has(rule.permission) {
		return fail(fiber.StatusForbidden, "this account may not call %s %s", c.Method(), c.Path())
	}
	if rule.allInstallations && !principal.AllInstallations() {
		return fail(fiber.StatusForbidden, "this account is limited to selected installations and may not call %s %s", c.Method(), c.Path())
	}
	if rule.scoped {
		id, _ := params["id"]
		if !principal.CanAccessInstallation(id) {
			return fail(fiber.StatusForbidden, "this account may not access installation %s", id)
		}
	}
	if rule.commandScope {
		if cmd, found := s.store.Command(params["id"]); found && !principal.CanAccessInstallation(cmd.Installation) {
			return fail(fiber.StatusForbidden, "this account may not access that command's installation")
		}
	}
	return c.Next()
}

func matchAccess(method, path string) (accessRule, map[string]string, bool) {
	for _, candidate := range accessRules {
		if candidate.method != method {
			continue
		}
		params, matched := pathParams(candidate.pattern, path)
		if !matched {
			continue
		}
		return candidate, params, true
	}
	return accessRule{}, nil, false
}

// pathParams compares a route pattern with a request path segment by segment;
// ":name" matches one non-empty segment and is returned in params.
func pathParams(pattern, path string) (map[string]string, bool) {
	want := strings.Split(strings.Trim(pattern, "/"), "/")
	got := strings.Split(strings.Trim(path, "/"), "/")
	if len(want) != len(got) {
		return nil, false
	}
	var params map[string]string
	for i := range want {
		if strings.HasPrefix(want[i], ":") {
			if got[i] == "" {
				return nil, false
			}
			if params == nil {
				params = map[string]string{}
			}
			params[want[i][1:]] = got[i]
			continue
		}
		if want[i] != got[i] {
			return nil, false
		}
	}
	return params, true
}

// permissionForOp maps a contract operation to the account permission that
// authorizes it. A custom account with commands.run but without the matching
// write permission cannot reach a write through the free-form console: the
// console is a way to type the operation, not a way around the permission.
func permissionForOp(op contract.Op) string {
	if op.Method == fiber.MethodGet {
		return accounts.PermCommandsRead
	}
	switch op.Name {
	case "server.create", "server.import":
		return accounts.PermServersCreate
	case "server.update", "server.start", "server.stop":
		return accounts.PermServersUpdate
	case "server.delete":
		return accounts.PermServersDelete
	}
	if strings.HasPrefix(op.Name, "client.") {
		return accounts.PermClientsManage
	}
	return ""
}

// visibleInstallations is the fleet as the principal may see it: every row for
// an unrestricted account, the named rows for a scoped one.
func (s *Server) visibleInstallations(principal accounts.Principal) []store.Installation {
	rows := s.store.Installations()
	if principal.AllInstallations() {
		return rows
	}
	out := make([]store.Installation, 0, len(rows))
	for _, row := range rows {
		if principal.CanAccessInstallation(row.ID) {
			out = append(out, row)
		}
	}
	return out
}

// scopeFlags fills the template's capability and permission flags once, so a
// page cannot offer a button the middleware would refuse.
func (s *Server) scopeFlags(data *view, principal accounts.Principal, row store.Installation) {
	command := canCommand(row)
	serverScope := command && hasScope(row.Scopes, contract.ScopeServers)
	clientScope := command && hasScope(row.Scopes, contract.ScopeClients)
	data.CanCommand = command
	data.Scopes = joinStrings(row.Scopes)

	data.CanServersCreate = serverScope && principal.Has(accounts.PermServersCreate)
	data.CanServersUpdate = serverScope && principal.Has(accounts.PermServersUpdate)
	data.CanServersDelete = serverScope && principal.Has(accounts.PermServersDelete)
	data.CanClientsManage = clientScope && principal.Has(accounts.PermClientsManage)
	data.CanCommandsRead = principal.Has(accounts.PermCommandsRead)
	data.CanCommandsRun = command && principal.Has(accounts.PermCommandsRun)
	data.CanRename = principal.Has(accounts.PermInstallationsRename)
	data.CanDeleteInstallation = principal.Has(accounts.PermInstallationsDelete)
	data.CanRotate = principal.Has(accounts.PermKeysIssue)
}

// fillCountsFor fills the sidebar/fleet figures for what this principal may
// see. An unrestricted fleet keeps the store's one-pass Counts; a scoped
// account gets counts over its own rows only, so the numbers cannot disclose
// installations outside its scope.
func (s *Server) fillCountsFor(data *view, principal *accounts.Principal) {
	now := float64(time.Now().Unix())
	if principal == nil || principal.AllInstallations() {
		counts := s.store.Counts(now)
		data.FleetCount = counts.Installations
		data.LiveCount = counts.Live
		data.KeyCount = counts.UsableKeys
		data.TotalServers = counts.Servers
		data.ActiveServers = counts.ActiveServers
		data.TotalClients = counts.Clients
		return
	}
	rows := s.visibleInstallations(*principal)
	live := 0
	for _, row := range rows {
		if status, _ := store.Staleness(row, now); status == "live" {
			live++
		}
		data.TotalServers += row.TotalServers
		data.ActiveServers += row.ActiveServers
		data.TotalClients += row.TotalClients
	}
	data.FleetCount = len(rows)
	data.LiveCount = live
	data.KeyCount = 0
}

// filterEventViews drops events that belong to installations outside a scoped
// account's reach. Events with no installation are fleet-wide (key issuance,
// sign-ins); a scoped account sees only the per-installation trail it owns.
func filterEventViews(views []eventView, principal accounts.Principal) []eventView {
	if principal.AllInstallations() {
		return views
	}
	out := make([]eventView, 0, len(views))
	for _, item := range views {
		if item.Installation != "" && principal.CanAccessInstallation(item.Installation) {
			out = append(out, item)
		}
	}
	return out
}
