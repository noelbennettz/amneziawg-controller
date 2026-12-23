package server

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v3"

	"amneziawg-controller/internal/accounts"
)

// Every contract operation has one declared surface in this panel: a form, a
// named read, or explicitly not offered. The map is the single list a new route
// is checked against, and it also owns the operation's permission and the JSON
// parameters the centralized API accepts. The HTML forms and the /api/* + /mcp
// endpoints both build their request bodies with forms.go, so the two surfaces
// cannot drift apart.
const (
	surfaceForm       = "form"
	surfaceRead       = "read"
	surfaceNotOffered = "not-offered"
)

// apiParam describes one parameter an API operation or MCP tool accepts.
type apiParam struct {
	Name        string
	Type        string // string, integer, number, boolean, stringlist
	Description string
	Required    bool
	Flag        bool // a checkbox: true means presence, false means omit
	Enum        []string
}

func apiP(name, typ, desc string, required bool) apiParam {
	return apiParam{Name: name, Type: typ, Description: desc, Required: required}
}

func apiFlag(name, desc string) apiParam {
	return apiParam{Name: name, Type: "boolean", Description: desc, Flag: true}
}

var apiObfuscationNumbers = []apiParam{
	apiP("jc", "integer", "Jc: junk packets (0-65535)", false),
	apiP("jmin", "integer", "Jmin: minimum junk size in bytes", false),
	apiP("jmax", "integer", "Jmax: maximum junk size in bytes", false),
	apiP("s1", "integer", "S1: first padding size", false),
	apiP("s2", "integer", "S2: second padding size", false),
	apiP("s3", "integer", "S3: third padding size", false),
	apiP("s4", "integer", "S4: fourth padding size", false),
	apiP("h1", "integer", "H1: first header value", false),
	apiP("h2", "integer", "H2: second header value", false),
	apiP("h3", "integer", "H3: third header value", false),
	apiP("h4", "integer", "H4: fourth header value", false),
}

var apiObfuscationTunings = []apiParam{
	apiP("content_padding_addition", "string", "Client-side ContentPaddingAddition, a number or a-b range", false),
	apiP("rekey_after_time", "string", "Client-side RekeyAfterTime, a number or a-b range", false),
	apiP("rekey_timeout", "string", "Client-side RekeyTimeout, a number or a-b range", false),
	apiP("reject_after_time", "string", "Client-side RejectAfterTime, a number or a-b range", false),
	apiP("keepalive_timeout", "string", "Client-side KeepaliveTimeout, a number or a-b range", false),
	apiP("max_handshake_attempts", "string", "Client-side MaxHandshakeAttempts, a number or a-b range", false),
	apiP("persistent_keepalive", "string", "Client-side PersistentKeepalive, a number or a-b range", false),
}

var apiISettingParam = apiP("i_settings", "stringmap", "Map of i1..i5 to AmneziaWG signature-packet values", false)

var apiServerCreateParams = append(append(append(append([]apiParam{
	apiP("name", "string", "Server name", true),
	apiP("port", "integer", "Listen port, omitted lets the box choose", false),
	apiP("subnet", "string", "IPv4 tunnel subnet, e.g. 10.0.0.0/24", false),
	apiP("subnet_v6", "string", "Optional IPv6 ULA /64 subnet", false),
	apiP("mtu", "integer", "Tunnel MTU, omitted lets the box choose", false),
	apiP("endpoint", "string", "Host clients dial, omitted lets the box detect it", false),
	apiP("dns_via_server", "boolean", "true: the server answers DNS itself; false: use the dns list", false),
	apiP("dns", "stringlist", "Custom DNS list, used when dns_via_server is false", false),
	apiP("obfuscation", "boolean", "true: custom obfuscation set; false: off; omit: installation default", false),
}, apiObfuscationNumbers...), []apiParam{
	apiFlag("random_trailers", "Use random trailers (3.1) with the custom set"),
	apiFlag("disable_cookies", "Disable cookies (3.1) with the custom set"),
}...), apiObfuscationTunings...), []apiParam{
	apiP("auto_start", "boolean", "Start the server immediately; omit follows installation default", false),
}...)

var apiServerUpdateParams = []apiParam{
	apiP("endpoint", "string", "Host clients dial; empty keeps it", false),
	apiFlag("endpoint_clear", "Clear the custom endpoint so the box follows the detected address"),
	apiP("mtu", "integer", "New MTU; the interface must be down", false),
	apiP("dns", "stringlist", "Stored DNS list; can be set while the server answers DNS itself", false),
	apiFlag("dns_clear", "Clear the stored DNS list"),
	apiP("dns_via_server", "boolean", "true: the server answers DNS itself; false: clients use the stored list", false),
	apiP("auto_start", "boolean", "Start with the box", false),
}

var apiClientAddParams = []apiParam{
	apiP("name", "string", "Client name", true),
	apiP("allowed_ips", "string", "Allowed IPs, e.g. 0.0.0.0/0, ::/0", false),
	apiP("traffic_limit", "number", "Quota; omit for no quota", false),
	{Name: "traffic_limit_unit", Type: "string", Description: "Quota unit", Enum: []string{"B", "KB", "MB", "GB", "TB"}},
	apiP("suspend_at", "string", "Expiry as RFC 3339 or YYYY-MM-DDTHH:MM (UTC)", false),
	apiFlag("apply_i_settings", "Apply the I1-I5 custom signature packets"),
	apiISettingParam,
}

var apiClientUpdateParams = []apiParam{
	apiP("allowed_ips", "string", "New allowed IPs; blank keeps it", false),
	apiP("traffic_limit", "number", "New quota; omit keeps it", false),
	{Name: "traffic_limit_unit", Type: "string", Description: "Quota unit", Enum: []string{"B", "KB", "MB", "GB", "TB"}},
	apiP("suspend_at", "string", "New expiry as RFC 3339 or YYYY-MM-DDTHH:MM (UTC)", false),
	apiFlag("suspend_clear", "Remove the expiry"),
	apiFlag("limit_clear", "Remove the quota"),
	apiFlag("traffic_reset", "Reset the traffic counter"),
	apiFlag("apply_i_settings", "Apply the I1-I5 custom signature packets"),
	apiFlag("clear_i_settings", "Clear the I-settings set"),
	apiISettingParam,
}

// operationSpec is the complete design of one operation: how the UI exposes
// it, who may call it, and the typed parameters the centralized API accepts.
type operationSpec struct {
	Kind        string
	Reason      string
	Permission  string
	Params      []apiParam
	Tool        string // MCP tool name; empty means REST only
	Destructive bool
}

var operationSpecs = map[string]operationSpec{
	"instance.info": {Kind: surfaceNotOffered, Reason: "a beat already carries the instance document, and GET /api/instance is refused unless the box's own pull switch is on", Permission: accounts.PermCommandsRead},

	"server.list": {Kind: surfaceNotOffered, Reason: "the beat inventory carries the server list", Permission: accounts.PermCommandsRead, Tool: "list_servers"},

	"server.create":          {Kind: surfaceForm, Permission: accounts.PermServersCreate, Params: apiServerCreateParams, Tool: "create_server"},
	"server.import":          {Kind: surfaceForm, Permission: accounts.PermServersCreate, Params: []apiParam{apiP("name", "string", "Name for the imported server; empty uses the config header", false), apiP("config", "string", "The .conf text itself", true), apiP("auto_start", "boolean", "Start the imported server immediately; omit follows installation default", false)}, Tool: "import_server"},
	"server.update":          {Kind: surfaceForm, Permission: accounts.PermServersUpdate, Params: apiServerUpdateParams, Tool: "update_server"},
	"server.delete":          {Kind: surfaceForm, Permission: accounts.PermServersDelete, Params: []apiParam{apiP("confirm", "string", "Must equal the server's current name", true)}, Tool: "delete_server", Destructive: true},
	"server.start":           {Kind: surfaceForm, Permission: accounts.PermServersUpdate, Tool: "start_server"},
	"server.stop":            {Kind: surfaceForm, Permission: accounts.PermServersUpdate, Tool: "stop_server", Destructive: true},
	"server.info":            {Kind: surfaceRead, Permission: accounts.PermCommandsRead, Tool: "get_server"},
	"server.config":          {Kind: surfaceRead, Permission: accounts.PermCommandsRead, Tool: "get_server_config"},
	"server.config.download": {Kind: surfaceNotOffered, Reason: "the server-config answer already downloads from its read card", Permission: accounts.PermCommandsRead},

	"clients.all":         {Kind: surfaceNotOffered, Reason: "the beat inventory carries every client", Permission: accounts.PermCommandsRead, Tool: "list_clients"},
	"client.list":         {Kind: surfaceRead, Permission: accounts.PermCommandsRead, Tool: "list_server_clients"},
	"client.add":          {Kind: surfaceForm, Permission: accounts.PermClientsManage, Params: apiClientAddParams, Tool: "add_client"},
	"client.update":       {Kind: surfaceForm, Permission: accounts.PermClientsManage, Params: apiClientUpdateParams, Tool: "update_client"},
	"client.delete":       {Kind: surfaceForm, Permission: accounts.PermClientsManage, Tool: "delete_client", Destructive: true},
	"client.allowedips":   {Kind: surfaceNotOffered, Reason: "the client editor's single PUT carries allowed_ips", Permission: accounts.PermClientsManage, Params: []apiParam{apiP("allowed_ips", "string", "Comma-separated CIDRs; empty means the full-tunnel default", true)}, Tool: "update_client_allowed_ips"},
	"client.isettings":    {Kind: surfaceNotOffered, Reason: "the client editor's single PUT carries apply_i_settings and i_settings", Permission: accounts.PermClientsManage, Params: []apiParam{apiFlag("apply_i_settings", "Apply the i_settings map instead of the server defaults"), apiISettingParam}, Tool: "update_client_i_settings"},
	"client.config":       {Kind: surfaceRead, Permission: accounts.PermCommandsRead},
	"client.configboth":   {Kind: surfaceRead, Permission: accounts.PermCommandsRead, Tool: "get_client_config"},
	"client.link":         {Kind: surfaceRead, Permission: accounts.PermCommandsRead, Tool: "get_client_link"},
	"client.suspend":      {Kind: surfaceForm, Permission: accounts.PermClientsManage, Tool: "suspend_client", Destructive: true},
	"client.activate":     {Kind: surfaceForm, Permission: accounts.PermClientsManage, Tool: "activate_client"},
	"client.resettraffic": {Kind: surfaceNotOffered, Reason: "the client editor's single PUT takes the counter reset", Permission: accounts.PermClientsManage, Tool: "reset_client_traffic"},
	"client.suspendtime":  {Kind: surfaceNotOffered, Reason: "the client editor's single PUT carries suspend_at", Permission: accounts.PermClientsManage, Params: []apiParam{apiP("suspend_at", "string", "RFC 3339 expiry time, or an empty string to clear it", true)}, Tool: "set_client_suspend_time"},

	"traffic":            {Kind: surfaceRead, Permission: accounts.PermCommandsRead, Tool: "get_traffic"},
	"system.status":      {Kind: surfaceRead, Permission: accounts.PermCommandsRead, Tool: "get_system_status"},
	"system.diagnostics": {Kind: surfaceRead, Permission: accounts.PermCommandsRead, Tool: "get_diagnostics"},
}

func operationSpecOf(name string) (operationSpec, bool) {
	spec, ok := operationSpecs[name]
	return spec, ok
}

func apiParamProperty(p apiParam) map[string]any {
	prop := map[string]any{"description": p.Description}
	switch p.Type {
	case "integer", "number", "boolean", "string":
		prop["type"] = p.Type
	case "stringlist":
		prop["type"] = "array"
		prop["items"] = map[string]any{"type": "string"}
	case "stringmap":
		prop["type"] = "object"
		prop["additionalProperties"] = map[string]any{"type": "string"}
	}
	if len(p.Enum) > 0 {
		prop["enum"] = p.Enum
	}
	return prop
}

func apiJSONSchemaFor(ps []apiParam) map[string]any {
	props := map[string]any{}
	required := make([]string, 0)
	for _, p := range ps {
		props[p.Name] = apiParamProperty(p)
		if p.Required {
			required = append(required, p.Name)
		}
	}
	out := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		out["required"] = required
	}
	return out
}

// normalizeAPIParams turns JSON parameters into the same field names the HTML
// forms send. Unknown fields are refused, so a typo fails before a command is
// queued instead of being silently dropped.
func normalizeAPIParams(raw map[string]any, specs []apiParam) (mapFields, error) {
	allowed := make(map[string]apiParam, len(specs))
	for _, spec := range specs {
		allowed[spec.Name] = spec
	}
	out := mapFields{}
	for name, value := range raw {
		spec, ok := allowed[name]
		if !ok {
			return nil, fail(fiber.StatusBadRequest, "unknown parameter %q for this operation", name)
		}
		if value == nil {
			continue
		}
		switch v := value.(type) {
		case string:
			if spec.Type == "boolean" {
				switch strings.ToLower(strings.TrimSpace(v)) {
				case "true", "1", "yes", "on":
					if spec.Flag {
						out[name] = "1"
					} else {
						out[name] = "true"
					}
				case "false", "0", "no", "off":
					if !spec.Flag {
						out[name] = "false"
					}
				case "":
				default:
					return nil, fail(fiber.StatusBadRequest, "%q is not a true or false", name)
				}
				continue
			}
			out[name] = v
		case map[string]any:
			if spec.Type != "stringmap" {
				return nil, fail(fiber.StatusBadRequest, "%q must be a scalar value", name)
			}
			for key, item := range v {
				switch key {
				case "i1", "i2", "i3", "i4", "i5":
				default:
					return nil, fail(fiber.StatusBadRequest, "%q must contain only i1..i5", name)
				}
				text, ok := item.(string)
				if !ok {
					return nil, fail(fiber.StatusBadRequest, "%s.%s must be a string", name, key)
				}
				if text != "" {
					out[key] = text
				}
			}
		case bool:
			if spec.Flag {
				if v {
					out[name] = "1"
				}
			} else {
				out[name] = strconv.FormatBool(v)
			}
		case json.Number:
			out[name] = v.String()
		case float64:
			out[name] = strconv.FormatFloat(v, 'f', -1, 64)
		case []any:
			parts := make([]string, 0, len(v))
			for _, item := range v {
				switch item.(type) {
				case string, json.Number, float64, bool:
					parts = append(parts, strings.TrimSpace(fmt.Sprint(item)))
				default:
					return nil, fail(fiber.StatusBadRequest, "%q must be a list of values", name)
				}
			}
			if len(parts) > 0 {
				out[name] = strings.Join(parts, ", ")
			}
		default:
			return nil, fail(fiber.StatusBadRequest, "%q must be a string, number, boolean or list", name)
		}
	}
	return out, nil
}
