package server

import (
	"encoding/base64"
	"strings"

	"github.com/gofiber/fiber/v3"

	"amneziawg-controller/internal/store"
)

// base64Encode is how a command body travels: the wire carries bytes, and a JSON
// object is bytes like any other.
func base64Encode(raw string) string {
	return base64.StdEncoding.EncodeToString([]byte(raw))
}

// base64Decode is the same in reverse, for the places that read a body back:
// a page showing an answer, and a test asserting on one.
func base64Decode(encoded string) ([]byte, error) {
	return base64.StdEncoding.DecodeString(encoded)
}

// serverName finds the name the last beat gave a server, so a command's label
// says "hk-01" rather than an id nobody recognises.
func (s *Server) serverName(row store.Installation, sid string) string {
	if row.Inventory != nil {
		for _, server := range row.Inventory.Servers {
			if server.ID == sid && server.Name != "" {
				return server.Name
			}
		}
	}
	return sid
}

// createServer queues POST /api/servers. The obfuscation set is left out unless
// the operator filled the whole custom block: the installation generates it
// otherwise, and a panel that invented Jc and H1 values would be writing tunnel
// parameters it has no business choosing.
func (s *Server) createServer(c fiber.Ctx) error {
	row, err := s.guarded(c)
	if err != nil {
		return err
	}
	name := formString(c, "name")
	if name == "" {
		return fail(fiber.StatusBadRequest, "a server needs a name")
	}
	params, err := formObfuscation(c)
	if err != nil {
		return err
	}
	b := body{}
	b.put("name", name)
	if value, ok, err := formInt(c, "port"); err != nil {
		return err
	} else if ok {
		b.set("port", value)
	}
	if value, ok, err := formInt(c, "mtu"); err != nil {
		return err
	} else if ok {
		b.set("mtu", value)
	}
	b.put("subnet", formString(c, "subnet"))
	b.put("subnet_v6", formString(c, "subnet_v6"))
	b.put("endpoint", formString(c, "endpoint"))
	if dns := formList(c, "dns"); len(dns) > 0 {
		b.set("dns", dns)
	}
	for _, key := range []string{"dns_via_server", "obfuscation", "auto_start"} {
		value, err := formBool(c, key)
		if err != nil {
			return err
		}
		if value != nil {
			b.set(key, *value)
		}
	}
	if params != nil {
		// A set only takes effect while obfuscation is on. Sending it beside
		// "off" would be a form the installation drops in silence, which is
		// the kind of thing an operator discovers a week later.
		if off, ok := b["obfuscation"].(bool); ok && !off {
			return fail(fiber.StatusBadRequest, "a custom obfuscation set needs obfuscation on")
		}
		b.set("obfuscation_params", params)
		b.set("obfuscation", true)
	}
	raw, err := b.json()
	if err != nil {
		return fail(fiber.StatusBadRequest, "%s", err.Error())
	}
	if _, err := s.queueOp(c, row, "server.create", "", "", raw, "create-server-"+name); err != nil {
		return err
	}
	return c.Redirect().Status(fiber.StatusSeeOther).To("/installations/" + row.ID + "/instance")
}

// importServer queues POST /api/servers/import with a .conf an operator pasted.
func (s *Server) importServer(c fiber.Ctx) error {
	row, err := s.guarded(c)
	if err != nil {
		return err
	}
	config := strings.Clone(c.FormValue("config"))
	if strings.TrimSpace(config) == "" {
		return fail(fiber.StatusBadRequest, "an import needs the .conf itself")
	}
	b := body{}
	b.put("name", formString(c, "name"))
	b.set("config", config)
	if value, err := formBool(c, "auto_start"); err != nil {
		return err
	} else if value != nil {
		b.set("auto_start", *value)
	}
	raw, err := b.json()
	if err != nil {
		return fail(fiber.StatusBadRequest, "%s", err.Error())
	}
	if _, err := s.queueOp(c, row, "server.import", "", "", raw, "import-server"); err != nil {
		return err
	}
	return c.Redirect().Status(fiber.StatusSeeOther).To("/installations/" + row.ID + "/instance")
}

// serverAction is one route for start, stop, delete and update: the form says
// which, the allow list decides what that means.
func (s *Server) serverAction(c fiber.Ctx) error {
	row, err := s.guarded(c)
	if err != nil {
		return err
	}
	sid := sidOf(c)
	back := serverBack(row.ID, sid)
	action := strings.Clone(c.Params("action"))

	switch action {
	case "start", "stop":
		if _, err := s.queueOp(c, row, "server."+action, sid, "", "", action+"-"+s.serverName(row, sid)); err != nil {
			return err
		}
		return c.Redirect().Status(fiber.StatusSeeOther).To(back)

	case "delete":
		// Deleting a server invalidates every config it handed out, and the
		// installation cannot undo it. Typing the name is the gate a dialog
		// would otherwise be, and it works with scripting off.
		name := s.serverName(row, sid)
		if formString(c, "confirm") != name {
			return fail(fiber.StatusBadRequest, "type the server's name to confirm the deletion")
		}
		if _, err := s.queueOp(c, row, "server.delete", sid, "", "", "delete-"+name); err != nil {
			return err
		}
		return c.Redirect().Status(fiber.StatusSeeOther).To("/installations/" + row.ID)

	case "update":
		b := body{}
		endpoint := formString(c, "endpoint")
		switch {
		case formString(c, "endpoint_clear") != "":
			b.set("endpoint", "")
		case endpoint != "":
			b.set("endpoint", endpoint)
		}
		if value, ok, err := formInt(c, "mtu"); err != nil {
			return err
		} else if ok {
			b.set("mtu", value)
		}
		if dns := formList(c, "dns"); len(dns) > 0 {
			b.set("dns", dns)
		}
		for _, key := range []string{"dns_via_server", "auto_start"} {
			value, err := formBool(c, key)
			if err != nil {
				return err
			}
			if value != nil {
				b.set(key, *value)
			}
		}
		if len(b) == 0 {
			return fail(fiber.StatusBadRequest, "nothing to change: fill one field of the server's settings")
		}
		raw, err := b.json()
		if err != nil {
			return fail(fiber.StatusBadRequest, "%s", err.Error())
		}
		if _, err := s.queueOp(c, row, "server.update", sid, "", raw, "update-"+s.serverName(row, sid)); err != nil {
			return err
		}
		return c.Redirect().Status(fiber.StatusSeeOther).To(serverPagePath(row.ID, sid, "settings"))

	default:
		return fail(fiber.StatusNotFound, "%q is not a server action", action)
	}
}
