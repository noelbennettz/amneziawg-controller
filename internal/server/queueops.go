package server

import (
	"strings"

	"github.com/gofiber/fiber/v3"

	"amneziawg-controller/internal/contract"
	"amneziawg-controller/internal/store"
)

// queueOp is the one place a command is built for a page's button: it looks the
// route up in the installation's allow list, checks the scope the installation
// reported, and queues it. Every action in the panel goes through here, so a new
// page cannot forget the gate.
func (s *Server) queueOp(c fiber.Ctx, row store.Installation, opName, sid, cid, rawBody, label string) (store.Command, error) {
	op, ok := contract.OpByName(opName)
	if !ok {
		return store.Command{}, fail(fiber.StatusBadRequest, "%q is not an operation this panel knows", opName)
	}
	if !op.HasBody() {
		rawBody = ""
	}
	if op.HasServer() && sid == "" {
		return store.Command{}, fail(fiber.StatusBadRequest, "%s needs a server", op.Label)
	}
	if op.HasClient() && cid == "" {
		return store.Command{}, fail(fiber.StatusBadRequest, "%s needs a client", op.Label)
	}
	if !hasScope(row.Scopes, op.Scope) {
		return store.Command{}, fail(fiber.StatusForbidden,
			"%s's credential does not reach %q (it has %s)", row.Name, op.Scope, joinStrings(row.Scopes))
	}
	path := op.Path(sid, cid)
	if rawBody != "" {
		rawBody = base64Encode(rawBody)
	}
	cmd, err := s.store.QueueCommand(row.ID, op.Method, path, rawBody, label, s.cfg.User)
	if err != nil {
		return store.Command{}, fail(fiber.StatusBadRequest, "%s", err.Error())
	}
	s.reg.Notify(row.ID)
	return cmd, nil
}

// guarded wraps the three checks every page action makes: a session, the CSRF
// token, and an installation that takes work at all.
func (s *Server) guarded(c fiber.Ctx) (store.Installation, error) {
	if _, ok := s.sessionUser(c); !ok {
		return store.Installation{}, fail(fiber.StatusUnauthorized, "sign in first")
	}
	if err := s.checkCSRF(c); err != nil {
		return store.Installation{}, err
	}
	row, ok := s.store.Installation(c.Params("id"))
	if !ok {
		return store.Installation{}, fail(fiber.StatusNotFound, "no such installation")
	}
	if !canCommand(row) {
		return store.Installation{}, fail(fiber.StatusConflict,
			"%s takes no work: its replies are not executed, or it speaks an older revision", row.Name)
	}
	return row, nil
}

// queueAndReturn queues one action and sends the operator back to the page it
// came from. The evidence is on that page: the command's state, then its result
// on the next beat.
func (s *Server) queueAndReturn(c fiber.Ctx, opName, sid, cid, rawBody, label, back string) error {
	row, err := s.guarded(c)
	if err != nil {
		return err
	}
	if _, err := s.queueOp(c, row, opName, sid, cid, rawBody, label); err != nil {
		return err
	}
	return c.Redirect().Status(fiber.StatusSeeOther).To(back)
}

// serverBack is the page a server action returns to.
func serverBack(rowID, sid string) string {
	return "/installations/" + rowID + "/servers/" + sid
}

// sidOf and cidOf read the two ids a route may carry. They are clones for the
// same reason every other string here is.
func sidOf(c fiber.Ctx) string { return strings.Clone(c.Params("sid")) }
func cidOf(c fiber.Ctx) string { return strings.Clone(c.Params("cid")) }
