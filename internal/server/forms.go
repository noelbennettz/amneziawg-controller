package server

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
)

// Command bodies are built as JSON from the fields an operator actually filled.
// A field left empty is left out of the object, and the installation's own
// "nil means leave it alone" semantics then apply: a form cannot accidentally
// clear an endpoint because an input was blank.
type body map[string]any

func (b body) set(key string, value any) { b[key] = value }

// put adds a string only when it has something in it.
func (b body) put(key, value string) {
	if value != "" {
		b[key] = value
	}
}

// json renders the object, or "" when nothing was set: a command with no body
// is what the installation expects for a POST that carries no payload.
func (b body) json() (string, error) {
	if len(b) == 0 {
		return "", nil
	}
	raw, err := json.Marshal(b)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// fieldSource is how both an HTML form and an AI operation hand values to the
// one body builder. The form adapter reads the request without changing the
// established form semantics; the JSON adapter normalises the API parameters
// to the same field names before it gets here.
type fieldSource interface {
	get(name string) string
}

type formFields struct{ c fiber.Ctx }

func (f formFields) get(name string) string { return strings.Clone(f.c.FormValue(name)) }

type mapFields map[string]string

func (m mapFields) get(name string) string { return m[name] }

// fieldString reads one field. The string is cloned at the form boundary:
// fiber hands out views into the connection's buffer, and everything here
// outlives the request.
func fieldString(f fieldSource, name string) string {
	return strings.TrimSpace(f.get(name))
}

// fieldInt reads an integer, and says whether the field was filled at all.
func fieldInt(f fieldSource, name string) (int, bool, error) {
	raw := fieldString(f, name)
	if raw == "" {
		return 0, false, nil
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		return 0, false, fail(fiber.StatusBadRequest, "%q is not a number", raw)
	}
	return value, true, nil
}

// fieldBool reads a three-state switch: "", "true" or "false". Empty means the
// operator did not choose, and the field is left out so the installation's own
// default decides - which is different from sending false.
func fieldBool(f fieldSource, name string) (*bool, error) {
	switch raw := fieldString(f, name); raw {
	case "":
		return nil, nil
	case "true", "on", "1":
		value := true
		return &value, nil
	case "false", "off", "0":
		value := false
		return &value, nil
	default:
		return nil, fail(fiber.StatusBadRequest, "%q is not a yes or a no", raw)
	}
}

// fieldBytes reads a size and a unit, because nobody types 53687091200.
func fieldBytes(f fieldSource, name string) (uint64, bool, error) {
	raw := fieldString(f, name)
	if raw == "" {
		return 0, false, nil
	}
	value, err := strconv.ParseFloat(raw, 64)
	if err != nil || value < 0 {
		return 0, false, fail(fiber.StatusBadRequest, "%q is not a size", raw)
	}
	multiplier := 1.0
	switch strings.ToUpper(fieldString(f, name+"_unit")) {
	case "", "B":
	case "KB":
		multiplier = 1 << 10
	case "MB":
		multiplier = 1 << 20
	case "GB":
		multiplier = 1 << 30
	case "TB":
		multiplier = 1 << 40
	default:
		return 0, false, fail(fiber.StatusBadRequest, "a size is in B, KB, MB, GB or TB")
	}
	return uint64(value * multiplier), true, nil
}

// fieldTime reads a datetime-local into the RFC 3339 the installation wants. The
// browser sends a local time with no zone and the panel writes it as UTC: the
// alternative is guessing the box's timezone, and a client expiring an hour
// early is a support ticket nobody can reproduce.
func fieldTime(f fieldSource, name string) (string, bool, error) {
	raw := fieldString(f, name)
	if raw == "" {
		return "", false, nil
	}
	switch len(raw) {
	case 10: // 2006-01-02
		raw += "T00:00:00Z"
	case 16: // 2006-01-02T15:04
		raw += ":00Z"
	case 19: // 2006-01-02T15:04:05
		raw += "Z"
	}
	parsed, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return "", false, fail(fiber.StatusBadRequest, "%q is not a date and time", raw)
	}
	return parsed.UTC().Format(time.RFC3339), true, nil
}

// fieldISettings collects the optional I1-I5 packets, and says whether any was
// touched.
func fieldISettings(f fieldSource) (map[string]string, bool) {
	settings := map[string]string{}
	for _, key := range []string{"i1", "i2", "i3", "i4", "i5"} {
		if value := fieldString(f, key); value != "" {
			settings[key] = value
		}
	}
	if len(settings) == 0 {
		return nil, false
	}
	return settings, true
}

// fieldList splits a comma-separated field, keeping the order and dropping
// blanks.
func fieldList(f fieldSource, name string) []string {
	raw := fieldString(f, name)
	if raw == "" {
		return nil
	}
	out := make([]string, 0, 4)
	for _, part := range strings.Split(raw, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

// fieldFlag reads a checkbox: a box that is ticked sends something, and an
// unticked one sends nothing at all. That is a false the caller has to decide
// on, not a field that was left out.
func fieldFlag(f fieldSource, name string) bool { return f.get(name) != "" }

// The custom obfuscation set a server can be created with, as the create form
// names it. The right-hand side is the installation's own JSON, so a set typed
// here is validated there by the rules that form uses - with one check on this
// side first: an incomplete set is refused before it is queued, because the
// installation's answer would name a number the operator never touched.
//
// An empty form means "the installation generates the set", which stays the
// default and the safer choice: its generator rolls four separate paddings and a
// fresh header protection key, and a panel that invented them would be writing
// tunnel parameters it has no business choosing.
var (
	obfuscationNumbers = []struct{ field, key string }{
		{"jc", "Jc"},
		{"jmin", "Jmin"},
		{"jmax", "Jmax"},
		{"s1", "S1"},
		{"s2", "S2"},
		{"s3", "S3"},
		{"s4", "S4"},
		{"h1", "H1"},
		{"h2", "H2"},
		{"h3", "H3"},
		{"h4", "H4"},
	}
	// The 3.x knobs that may be a number or an "a-b" range, which is why they
	// travel as strings the installation parses itself.
	obfuscationTunings = []struct{ field, key string }{
		{"content_padding_addition", "ContentPaddingAddition"},
		{"rekey_after_time", "RekeyAfterTime"},
		{"rekey_timeout", "RekeyTimeout"},
		{"reject_after_time", "RejectAfterTime"},
		{"keepalive_timeout", "KeepaliveTimeout"},
		{"max_handshake_attempts", "MaxHandshakeAttempts"},
		{"persistent_keepalive", "PersistentKeepalive"},
	}
)

// fieldObfuscation reads the optional custom set: nil when the whole block is
// empty, a complete parameter object when it is not. The two 3.x switches go
// with a set because the JSON's zero value is false, and a ticked box means the
// behaviour the generator would have produced.
func fieldObfuscation(f fieldSource) (map[string]any, error) {
	params := map[string]any{}
	for _, number := range obfuscationNumbers {
		value, ok, err := fieldInt(f, number.field)
		if err != nil {
			return nil, err
		}
		if ok {
			params[number.key] = value
		}
	}
	for _, tuning := range obfuscationTunings {
		if value := fieldString(f, tuning.field); value != "" {
			params[tuning.key] = value
		}
	}
	if len(params) == 0 {
		return nil, nil
	}

	missing := make([]string, 0, len(obfuscationNumbers))
	for _, number := range obfuscationNumbers {
		if _, ok := params[number.key]; !ok {
			missing = append(missing, number.key)
		}
	}
	if len(missing) > 0 {
		return nil, fail(fiber.StatusBadRequest,
			"a custom obfuscation set needs every number: %s is empty. Fill them all, or leave them all empty and let the box generate the set",
			strings.Join(missing, ", "))
	}
	params["RandomTrailers"] = fieldFlag(f, "random_trailers")
	params["DisableCookies"] = fieldFlag(f, "disable_cookies")
	return params, nil
}

// formString adapts the request to the shared field source for the handlers
// that still read one field directly (names and confirmations).
func formString(c fiber.Ctx, name string) string { return fieldString(formFields{c}, name) }

// The five body builders below are shared by the HTML handlers and the AI JSON
// API. Keeping validation and body construction here is what makes the two
// surfaces agree on every optional/clear/default rule.

// buildCreateServer queues POST /api/servers. The obfuscation set is left out
// unless the operator filled the whole custom block: the installation generates
// it otherwise, and a panel that invented Jc and H1 values would be writing
// tunnel parameters it has no business choosing.
func buildCreateServer(f fieldSource) (string, error) {
	name := fieldString(f, "name")
	if name == "" {
		return "", fail(fiber.StatusBadRequest, "a server needs a name")
	}
	b := body{}
	b.put("name", name)
	if value, ok, err := fieldInt(f, "port"); err != nil {
		return "", err
	} else if ok {
		b.set("port", value)
	}
	if value, ok, err := fieldInt(f, "mtu"); err != nil {
		return "", err
	} else if ok {
		b.set("mtu", value)
	}
	b.put("subnet", fieldString(f, "subnet"))
	b.put("subnet_v6", fieldString(f, "subnet_v6"))
	b.put("endpoint", fieldString(f, "endpoint"))

	// The DNS list is what clients receive only while the box does not answer
	// DNS itself. The form hides the field in that case, but a hidden input is
	// still submitted, so the list is dropped here as well - the same rule the
	// installation's own panel applies.
	viaServer, err := fieldBool(f, "dns_via_server")
	if err != nil {
		return "", err
	}
	if viaServer != nil {
		b.set("dns_via_server", *viaServer)
	}
	if dns := fieldList(f, "dns"); len(dns) > 0 && (viaServer == nil || !*viaServer) {
		b.set("dns", dns)
	}
	obfuscation, err := fieldBool(f, "obfuscation")
	if err != nil {
		return "", err
	}
	if obfuscation != nil {
		b.set("obfuscation", *obfuscation)
	}
	// A custom set is honoured only beside an explicit "on": the create form
	// shows the block in that state alone, and a set the box would drop in
	// silence is not something an operator can see.
	if obfuscation != nil && *obfuscation {
		params, err := fieldObfuscation(f)
		if err != nil {
			return "", err
		}
		if params != nil {
			b.set("obfuscation_params", params)
		}
	}
	autoStart, err := fieldBool(f, "auto_start")
	if err != nil {
		return "", err
	}
	if autoStart != nil {
		b.set("auto_start", *autoStart)
	}
	raw, err := b.json()
	if err != nil {
		return "", fail(fiber.StatusBadRequest, "%s", err.Error())
	}
	return raw, nil
}

// buildImportServer queues POST /api/servers/import with a .conf an operator
// pasted.
func buildImportServer(f fieldSource) (string, error) {
	config := f.get("config")
	if strings.TrimSpace(config) == "" {
		return "", fail(fiber.StatusBadRequest, "an import needs the .conf itself")
	}
	b := body{}
	b.put("name", fieldString(f, "name"))
	b.set("config", config)
	if value, err := fieldBool(f, "auto_start"); err != nil {
		return "", err
	} else if value != nil {
		b.set("auto_start", *value)
	}
	raw, err := b.json()
	if err != nil {
		return "", fail(fiber.StatusBadRequest, "%s", err.Error())
	}
	return raw, nil
}

// buildServerUpdate queues PUT /api/servers/{id}.
func buildServerUpdate(f fieldSource) (string, error) {
	b := body{}
	endpoint := fieldString(f, "endpoint")
	switch {
	case fieldString(f, "endpoint_clear") != "":
		b.set("endpoint", "")
	case endpoint != "":
		b.set("endpoint", endpoint)
	}
	if value, ok, err := fieldInt(f, "mtu"); err != nil {
		return "", err
	} else if ok {
		b.set("mtu", value)
	}
	viaServer, err := fieldBool(f, "dns_via_server")
	if err != nil {
		return "", err
	}
	if viaServer != nil {
		b.set("dns_via_server", *viaServer)
	}
	dns := fieldList(f, "dns")
	clearDNS := fieldString(f, "dns_clear") != ""
	if clearDNS && len(dns) > 0 {
		return "", fail(fiber.StatusBadRequest, "give a DNS list or clear the stored one, not both")
	}
	if clearDNS {
		if viaServer != nil && !*viaServer {
			return "", fail(fiber.StatusBadRequest, "a server that does not answer DNS itself needs a DNS list: give one, or leave the clear switch off")
		}
		b.set("dns", []string{})
	} else if len(dns) > 0 {
		// The list is stored even while the server answers DNS itself; the
		// installation keeps it for the moment the switch turns off.
		b.set("dns", dns)
	}
	autoStart, err := fieldBool(f, "auto_start")
	if err != nil {
		return "", err
	}
	if autoStart != nil {
		b.set("auto_start", *autoStart)
	}
	if len(b) == 0 {
		return "", fail(fiber.StatusBadRequest, "nothing to change: fill one field of the server's settings")
	}
	raw, err := b.json()
	if err != nil {
		return "", fail(fiber.StatusBadRequest, "%s", err.Error())
	}
	return raw, nil
}

// buildAddClient queues POST /api/servers/{id}/clients. The quota and the
// expiry are optional, and an empty field is left out so the installation keeps
// its own default instead of receiving a zero.
func buildAddClient(f fieldSource) (string, error) {
	name := fieldString(f, "name")
	if name == "" {
		return "", fail(fiber.StatusBadRequest, "a client needs a name")
	}
	b := body{}
	b.put("name", name)
	b.put("allowed_ips", fieldString(f, "allowed_ips"))
	if limit, ok, err := fieldBytes(f, "traffic_limit"); err != nil {
		return "", err
	} else if ok {
		b.set("traffic_limit", limit)
	}
	if at, ok, err := fieldTime(f, "suspend_at"); err != nil {
		return "", err
	} else if ok {
		b.set("suspend_at", at)
	}
	// The I-settings block is shown only beside its switch, and a hidden input
	// is still submitted: the switch decides, and an empty set is how the
	// installation is told to turn the whole set off.
	if fieldString(f, "apply_i_settings") != "" {
		settings, _ := fieldISettings(f)
		if settings == nil {
			settings = map[string]string{}
		}
		b.set("apply_i_settings", true)
		b.set("i_settings", settings)
	}
	raw, err := b.json()
	if err != nil {
		return "", fail(fiber.StatusBadRequest, "%s", err.Error())
	}
	return raw, nil
}

// buildClientUpdate queues PUT /api/servers/{id}/clients/{clientId}.
func buildClientUpdate(f fieldSource) (string, error) {
	b := body{}
	b.put("allowed_ips", fieldString(f, "allowed_ips"))
	switch {
	case fieldString(f, "suspend_clear") != "":
		b.set("suspend_at", "")
	default:
		if at, ok, err := fieldTime(f, "suspend_at"); err != nil {
			return "", err
		} else if ok {
			b.set("suspend_at", at)
		}
	}
	switch {
	case fieldString(f, "limit_clear") != "":
		b.set("traffic_limit", 0)
	default:
		if limit, ok, err := fieldBytes(f, "traffic_limit"); err != nil {
			return "", err
		} else if ok {
			b.set("traffic_limit", limit)
		}
	}
	if fieldString(f, "traffic_reset") != "" {
		b.set("traffic_used", 0)
	}
	apply := fieldString(f, "apply_i_settings") != ""
	clear := fieldString(f, "clear_i_settings") != ""
	if apply && clear {
		return "", fail(fiber.StatusBadRequest, "tick either apply I-settings or clear I-settings, not both")
	}
	switch {
	case clear:
		b.set("apply_i_settings", true)
		b.set("i_settings", map[string]string{})
	case apply:
		settings, ok := fieldISettings(f)
		if !ok {
			return "", fail(fiber.StatusBadRequest, "fill at least one of I1-I5, or tick clear I-settings")
		}
		b.set("apply_i_settings", true)
		b.set("i_settings", settings)
	}
	if len(b) == 0 {
		return "", fail(fiber.StatusBadRequest, "nothing to change: fill one field of the client's settings")
	}
	raw, err := b.json()
	if err != nil {
		return "", fail(fiber.StatusBadRequest, "%s", err.Error())
	}
	return raw, nil
}
