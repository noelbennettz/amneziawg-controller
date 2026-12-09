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

// formString reads one field. The string is cloned: fiber hands out views into
// the connection's buffer, and everything here outlives the request.
func formString(c fiber.Ctx, name string) string {
	return strings.Clone(strings.TrimSpace(c.FormValue(name)))
}

// formInt reads an integer, and says whether the field was filled at all.
func formInt(c fiber.Ctx, name string) (int, bool, error) {
	raw := formString(c, name)
	if raw == "" {
		return 0, false, nil
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		return 0, false, fail(fiber.StatusBadRequest, "%q is not a number", raw)
	}
	return value, true, nil
}

// formBool reads a three-state switch: "", "true" or "false". Empty means the
// operator did not choose, and the field is left out so the installation's own
// default decides - which is different from sending false.
func formBool(c fiber.Ctx, name string) (*bool, error) {
	switch raw := formString(c, name); raw {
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

// formBytes reads a size and a unit, because nobody types 53687091200.
func formBytes(c fiber.Ctx, name string) (uint64, bool, error) {
	raw := formString(c, name)
	if raw == "" {
		return 0, false, nil
	}
	value, err := strconv.ParseFloat(raw, 64)
	if err != nil || value < 0 {
		return 0, false, fail(fiber.StatusBadRequest, "%q is not a size", raw)
	}
	multiplier := 1.0
	switch strings.ToUpper(formString(c, name+"_unit")) {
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

// formTime reads a datetime-local into the RFC 3339 the installation wants. The
// browser sends a local time with no zone and the panel writes it as UTC: the
// alternative is guessing the box's timezone, and a client expiring an hour
// early is a support ticket nobody can reproduce.
func formTime(c fiber.Ctx, name string) (string, bool, error) {
	raw := formString(c, name)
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

// formISettings collects the optional I1-I5 packets, and says whether any was
// touched.
func formISettings(c fiber.Ctx) (map[string]string, bool) {
	settings := map[string]string{}
	for _, key := range []string{"i1", "i2", "i3", "i4", "i5"} {
		if value := formString(c, key); value != "" {
			settings[key] = value
		}
	}
	if len(settings) == 0 {
		return nil, false
	}
	return settings, true
}

// formList splits a comma-separated field, keeping the order and dropping
// blanks.
func formList(c fiber.Ctx, name string) []string {
	raw := formString(c, name)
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
