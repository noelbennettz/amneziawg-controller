package contract

import "strings"

// Op is one route of the installation's API that a controller credential may
// reach. The table below is copied from the installation's own allow list
// (internal/httpapi/instance.go, controllerRoutes) and is the whole of what a
// command may ask for - so the panel's buttons, its scope checks and its
// documentation cannot disagree about what is possible.
//
// The patterns are spelled the way the installation spells them, ":id" and
// ":clientId" included, so this file can be read side by side with that one.
type Op struct {
	// Name is the stable id the pages and handlers use, "server.start".
	Name string
	// Method and Pattern are the request.
	Method  string
	Pattern string
	// Scope is the area the installation reports; a command outside the scopes
	// an installation reported is refused before it is queued.
	Scope string
	// Label is what a button or a heading says.
	Label string
}

// Ops is the allow list. Everything the controller can do is here.
//
// What is deliberately absent is as important: the installation's own settings,
// its audit log, its IP refresh and backup/restore are outside every scope, by
// a decision recorded in that repository. A controller credential is a second
// administrator for the tunnels, not for the installation, and this table
// inherits that boundary rather than working around it.
var Ops = []Op{
	{"instance.info", "GET", "/api/instance", "instance", "Instance document"},

	{"server.list", "GET", "/api/servers", "servers", "Servers"},
	{"server.create", "POST", "/api/servers", "servers", "Create a server"},
	{"server.import", "POST", "/api/servers/import", "servers", "Import a server"},
	{"server.update", "PUT", "/api/servers/:id", "servers", "Change the server"},
	{"server.delete", "DELETE", "/api/servers/:id", "servers", "Delete the server"},
	{"server.start", "POST", "/api/servers/:id/start", "servers", "Start"},
	{"server.stop", "POST", "/api/servers/:id/stop", "servers", "Stop"},
	{"server.info", "GET", "/api/servers/:id/info", "servers", "Server details"},
	{"server.config", "GET", "/api/servers/:id/config", "servers", "Server config"},
	{"server.config.download", "GET", "/api/servers/:id/config/download", "servers", "Download the server config"},

	{"clients.all", "GET", "/api/clients", "clients", "Every client"},
	{"client.list", "GET", "/api/servers/:id/clients", "clients", "Clients"},
	{"client.add", "POST", "/api/servers/:id/clients", "clients", "Add a client"},
	{"client.update", "PUT", "/api/servers/:id/clients/:clientId", "clients", "Change the client"},
	{"client.delete", "DELETE", "/api/servers/:id/clients/:clientId", "clients", "Delete the client"},
	{"client.allowedips", "PUT", "/api/servers/:id/clients/:clientId/allowed-ips", "clients", "Change the allowed IPs"},
	{"client.isettings", "PUT", "/api/servers/:id/clients/:clientId/i-settings", "clients", "Change the I-settings"},
	{"client.config", "GET", "/api/servers/:id/clients/:clientId/config", "clients", "The client .conf"},
	{"client.configboth", "GET", "/api/servers/:id/clients/:clientId/config-both", "clients", "Both .conf files"},
	{"client.link", "GET", "/api/servers/:id/clients/:clientId/link", "clients", "The vpn:// link"},
	{"client.suspend", "POST", "/api/servers/:id/clients/:clientId/suspend", "clients", "Suspend"},
	{"client.activate", "POST", "/api/servers/:id/clients/:clientId/activate", "clients", "Activate"},
	{"client.resettraffic", "POST", "/api/servers/:id/clients/:clientId/reset-traffic", "clients", "Reset the counter"},
	{"client.suspendtime", "PUT", "/api/servers/:id/clients/:clientId/suspend-time", "clients", "Change the expiry"},

	{"traffic", "GET", "/api/traffic", "traffic", "Traffic"},

	{"system.status", "GET", "/api/system/status", "diagnostics", "System status"},
	{"system.diagnostics", "GET", "/api/system/diagnostics", "diagnostics", "Diagnostics"},
}

// OpByName finds one entry of the table.
func OpByName(name string) (Op, bool) {
	for _, op := range Ops {
		if op.Name == name {
			return op, true
		}
	}
	return Op{}, false
}

// Path builds the request path for one server and, when the route has one, one
// client. An empty sid or cid on a route that needs it is a programming error,
// and the caller checks HasServer and HasClient before it gets here.
func (o Op) Path(sid, cid string) string {
	path := strings.ReplaceAll(o.Pattern, ":clientId", cid)
	return strings.ReplaceAll(path, ":id", sid)
}

// HasServer and HasClient say whether the route takes an id, so a handler knows
// what to require of its own parameters.
func (o Op) HasServer() bool { return strings.Contains(o.Pattern, ":id") }
func (o Op) HasClient() bool { return strings.Contains(o.Pattern, ":clientId") }
func (o Op) IsRead() bool    { return o.Method == "GET" }
func (o Op) HasBody() bool   { return o.Method != "GET" }

// ScopeOfPath answers with the area a concrete request belongs to, or "" when
// the installation's allow list does not contain it at all. A command outside
// that list would come back as a 403 from the installation, so it is refused
// before it is queued - the same table, checked at the same boundary.
func ScopeOfPath(method, path string) string {
	for _, op := range Ops {
		if op.Method != method {
			continue
		}
		if patternMatches(op.Pattern, path) {
			return op.Scope
		}
	}
	return ""
}

// patternMatches compares a route with a path segment by segment, treating a
// ":name" segment as one segment of anything. A trailing slash is ignored.
func patternMatches(pattern, path string) bool {
	want := strings.Split(strings.Trim(pattern, "/"), "/")
	got := strings.Split(strings.Trim(path, "/"), "/")
	if len(want) != len(got) {
		return false
	}
	for i := range want {
		if strings.HasPrefix(want[i], ":") {
			if got[i] == "" {
				return false
			}
			continue
		}
		if want[i] != got[i] {
			return false
		}
	}
	return true
}
