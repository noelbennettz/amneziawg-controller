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

	// The DNS list is what clients receive only while the box does not answer
	// DNS itself. The form hides the field in that case, but a hidden input is
	// still submitted, so the list is dropped here as well - the same rule the
	// installation's own panel applies.
	viaServer, err := formBool(c, "dns_via_server")
	if err != nil {
		return err
	}
	if viaServer != nil {
		b.set("dns_via_server", *viaServer)
	}
	if dns := formList(c, "dns"); len(dns) > 0 && (viaServer == nil || !*viaServer) {
		b.set("dns", dns)
	}
	obfuscation, err := formBool(c, "obfuscation")
	if err != nil {
		return err
	}
	if obfuscation != nil {
		b.set("obfuscation", *obfuscation)
	}
	// A custom set is honoured only beside an explicit "on": the create form
	// shows the block in that state alone, and a set the box would drop in
	// silence is not something an operator can see.
	if obfuscation != nil && *obfuscation {
		params, err := formObfuscation(c)
		if err != nil {
			return err
		}
		if params != nil {
			b.set("obfuscation_params", params)
		}
	}
	autoStart, err := formBool(c, "auto_start")
	if err != nil {
		return err
	}
	if autoStart != nil {
		b.set("auto_start", *autoStart)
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
		viaServer, err := formBool(c, "dns_via_server")
		if err != nil {
			return err
		}
		if viaServer != nil {
			b.set("dns_via_server", *viaServer)
		}
		dns := formList(c, "dns")
		clearDNS := formString(c, "dns_clear") != ""
		if clearDNS && len(dns) > 0 {
			return fail(fiber.StatusBadRequest, "give a DNS list or clear the stored one, not both")
		}
		if clearDNS {
			if viaServer != nil && !*viaServer {
				return fail(fiber.StatusBadRequest, "a server that does not answer DNS itself needs a DNS list: give one, or leave the clear switch off")
			}
			b.set("dns", []string{})
		} else if len(dns) > 0 {
			// The list is stored even while the server answers DNS itself; the
			// installation keeps it for the moment the switch turns off.
			b.set("dns", dns)
		}
		autoStart, err := formBool(c, "auto_start")
		if err != nil {
			return err
		}
		if autoStart != nil {
			b.set("auto_start", *autoStart)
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
