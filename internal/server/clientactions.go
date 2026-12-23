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
	f := formFields{c}
	raw, err := buildAddClient(f)
	if err != nil {
		return err
	}
	name := fieldString(f, "name")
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
		raw, err := buildClientUpdate(formFields{c})
		if err != nil {
			return err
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
