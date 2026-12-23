package server

import (
	"strings"

	"github.com/gofiber/fiber/v3"

	"amneziawg-controller/internal/store"
)

// addClient queues POST /api/servers/:id/clients. The quota and the expiry are
// optional, and an empty field is left out so the installation keeps its own
// default instead of receiving a zero.
func (s *Server) addClient(c fiber.Ctx) error {
	row, err := s.guarded(c)
	if err != nil {
		return err
	}
	sid := sidOf(c)
	name := formString(c, "name")
	if name == "" {
		return fail(fiber.StatusBadRequest, "a client needs a name")
	}
	b := body{}
	b.put("name", name)
	b.put("allowed_ips", formString(c, "allowed_ips"))
	if limit, ok, err := formBytes(c, "traffic_limit"); err != nil {
		return err
	} else if ok {
		b.set("traffic_limit", limit)
	}
	if at, ok, err := formTime(c, "suspend_at"); err != nil {
		return err
	} else if ok {
		b.set("suspend_at", at)
	}
	// The I-settings block is shown only beside its switch, and a hidden input
	// is still submitted: the switch decides, and an empty set is how the
	// installation is told to turn the whole set off.
	if formString(c, "apply_i_settings") != "" {
		settings, _ := formISettings(c)
		if settings == nil {
			settings = map[string]string{}
		}
		b.set("apply_i_settings", true)
		b.set("i_settings", settings)
	}
	raw, err := b.json()
	if err != nil {
		return fail(fiber.StatusBadRequest, "%s", err.Error())
	}
	if _, err := s.queueOp(c, row, "client.add", sid, "", raw, "add-client-"+name); err != nil {
		return err
	}
	return c.Redirect().Status(fiber.StatusSeeOther).To(serverPagePath(row.ID, sid, "clients"))
}

// clientAction is one route for everything that happens to a client. The form
// says which; each branch builds only the body its own request takes.
func (s *Server) clientAction(c fiber.Ctx) error {
	row, err := s.guarded(c)
	if err != nil {
		return err
	}
	sid, cid := sidOf(c), cidOf(c)
	back := serverPagePath(row.ID, sid, "clients")
	action := strings.Clone(c.Params("action"))
	name := s.clientName(row, sid, cid)

	switch action {
	case "suspend", "activate", "delete":
		op := map[string]string{
			"suspend":  "client.suspend",
			"activate": "client.activate",
			"delete":   "client.delete",
		}[action]
		if _, err := s.queueOp(c, row, op, sid, cid, "", action+"-"+name); err != nil {
			return err
		}
		return c.Redirect().Status(fiber.StatusSeeOther).To(back)

	case "update":
		b := body{}
		b.put("allowed_ips", formString(c, "allowed_ips"))
		switch {
		case formString(c, "suspend_clear") != "":
			b.set("suspend_at", "")
		default:
			if at, ok, err := formTime(c, "suspend_at"); err != nil {
				return err
			} else if ok {
				b.set("suspend_at", at)
			}
		}
		switch {
		case formString(c, "limit_clear") != "":
			b.set("traffic_limit", 0)
		default:
			if limit, ok, err := formBytes(c, "traffic_limit"); err != nil {
				return err
			} else if ok {
				b.set("traffic_limit", limit)
			}
		}
		if formString(c, "traffic_reset") != "" {
			b.set("traffic_used", 0)
		}
		apply := formString(c, "apply_i_settings") != ""
		clear := formString(c, "clear_i_settings") != ""
		if apply && clear {
			return fail(fiber.StatusBadRequest, "tick either apply I-settings or clear I-settings, not both")
		}
		switch {
		case clear:
			b.set("apply_i_settings", true)
			b.set("i_settings", map[string]string{})
		case apply:
			settings, ok := formISettings(c)
			if !ok {
				return fail(fiber.StatusBadRequest, "fill at least one of I1-I5, or tick clear I-settings")
			}
			b.set("apply_i_settings", true)
			b.set("i_settings", settings)
		}
		if len(b) == 0 {
			return fail(fiber.StatusBadRequest, "nothing to change: fill one field of the client's settings")
		}
		raw, err := b.json()
		if err != nil {
			return fail(fiber.StatusBadRequest, "%s", err.Error())
		}
		if _, err := s.queueOp(c, row, "client.update", sid, cid, raw, "update-"+name); err != nil {
			return err
		}
		return c.Redirect().Status(fiber.StatusSeeOther).To(back)

	default:
		return fail(fiber.StatusNotFound, "%q is not a client action", action)
	}
}

// clientName finds the name the last beat gave a client, so a label reads
// "suspend-laptop" rather than one hex id next to another.
func (s *Server) clientName(row store.Installation, sid, cid string) string {
	if row.Inventory != nil {
		for _, server := range row.Inventory.Servers {
			if server.ID != sid {
				continue
			}
			for _, client := range server.Clients {
				if client.ID == cid && client.Name != "" {
					return client.Name
				}
			}
		}
	}
	return cid
}
