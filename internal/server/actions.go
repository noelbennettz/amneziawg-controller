package server

import (
	"strings"

	"github.com/gofiber/fiber/v3"

	"amneziawg-controller/internal/contract"
)

// queueCommand turns one form into one queued request. The route is checked
// against the scopes the installation reported before it is queued: a route the
// credential cannot reach would come back as a 403 in the result, and a queued
// command that cannot succeed is worse than a refused form.
func (s *Server) queueCommand(c fiber.Ctx) error {
	principal, ok := s.principal(c)
	if !ok {
		return c.Redirect().Status(fiber.StatusSeeOther).To("/login")
	}
	if err := s.checkCSRF(c); err != nil {
		return err
	}
	rowID := strings.Clone(c.Params("id"))
	row, ok := s.store.Installation(rowID)
	if !ok {
		return fail(fiber.StatusNotFound, "no such installation")
	}
	if !canCommand(row) {
		return fail(fiber.StatusConflict, "%s reports no command channel: its replies are not executed, or it speaks an older revision", row.Name)
	}

	path := strings.Clone(strings.TrimSpace(c.FormValue("path")))
	method := strings.ToUpper(strings.Clone(c.FormValue("method")))
	// The scope comes from the installation's own allow list, matched against
	// the concrete path: a route that is not in that table is not reachable by a
	// command, whatever its shape looks like. The console is a way to type the
	// operation, not a way around the account's permission for it.
	op, known := contract.OpForRoute(method, path)
	if !known {
		return fail(fiber.StatusBadRequest, "%s %q is not a route a controller credential reaches; CONTRACT.md lists the ones that are", method, path)
	}
	if !hasScope(row.Scopes, op.Scope) {
		return fail(fiber.StatusForbidden, "%s's credential does not reach %q (it has %s)", row.Name, op.Scope, joinStrings(row.Scopes))
	}
	need := permissionForOp(op)
	if need == "" || !principal.Has(need) {
		return fail(fiber.StatusForbidden, "this account may not run %s through the request console", op.Label)
	}

	body := ""
	if raw := strings.TrimSpace(c.FormValue("body")); raw != "" {
		body = base64Encode(raw)
	}
	// Every string that outlives the request is cloned first: fiber hands out
	// strings that alias the connection's buffer, and the next request on that
	// connection writes over it.
	label := strings.Clone(c.FormValue("label"))
	if _, err := s.store.QueueCommand(rowID, method, path, body, label, principal.Username); err != nil {
		return fail(fiber.StatusBadRequest, "%s", err.Error())
	}
	// Wake the beat waiting for this box, so the work leaves now rather than at
	// the end of the hold.
	s.reg.Notify(rowID)
	return c.Redirect().Status(fiber.StatusSeeOther).To("/installations/" + rowID + "/advanced")
}

// renameInstallation sets the name an operator recognises the box by.
func (s *Server) renameInstallation(c fiber.Ctx) error {
	principal, ok := s.principal(c)
	if !ok {
		return c.Redirect().Status(fiber.StatusSeeOther).To("/login")
	}
	if err := s.checkCSRF(c); err != nil {
		return err
	}
	name := strings.Clone(strings.TrimSpace(c.FormValue("name")))
	if name == "" {
		return fail(fiber.StatusBadRequest, "a name is not empty")
	}
	if !s.store.Rename(c.Params("id"), name, principal.Username) {
		return fail(fiber.StatusNotFound, "no such installation")
	}
	return c.Redirect().Status(fiber.StatusSeeOther).To("/installations/" + c.Params("id"))
}

// deleteInstallation is revocation: the row is dropped and the next beat is
// refused, with nothing to fall back to.
func (s *Server) deleteInstallation(c fiber.Ctx) error {
	principal, ok := s.principal(c)
	if !ok {
		return c.Redirect().Status(fiber.StatusSeeOther).To("/login")
	}
	if err := s.checkCSRF(c); err != nil {
		return err
	}
	if !s.store.DeleteInstallation(c.Params("id"), principal.Username) {
		return fail(fiber.StatusNotFound, "no such installation")
	}
	return c.Redirect().Status(fiber.StatusSeeOther).To("/")
}

// The free-form console takes any request, and the installation's own allow
// list decides whether it is reachable: a route outside it is refused before it
// is queued, which is the same answer the installation would give a moment
// later, minus the round trip.
