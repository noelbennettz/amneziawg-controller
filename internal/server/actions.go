package server

import (
	"encoding/base64"
	"strings"

	"github.com/gofiber/fiber/v3"

	"amneziawg-controller/internal/contract"
	"amneziawg-controller/internal/store"
)

// queueCommand turns one form into one queued request. The route is checked
// against the scopes the installation reported before it is queued: a route the
// credential cannot reach would come back as a 403 in the result, and a queued
// command that cannot succeed is worse than a refused form.
func (s *Server) queueCommand(c fiber.Ctx) error {
	if _, ok := s.sessionUser(c); !ok {
		return c.Redirect().Status(fiber.StatusSeeOther).To("/login")
	}
	if err := s.checkCSRF(c); err != nil {
		return err
	}
	rowID := c.Params("id")
	row, ok := s.store.Installation(rowID)
	if !ok {
		return fail(fiber.StatusNotFound, "no such installation")
	}
	if !canCommand(row) {
		return fail(fiber.StatusConflict, "%s reports no command channel: its replies are not executed, or it speaks an older revision", row.Name)
	}

	path := strings.Clone(strings.TrimSpace(c.FormValue("path")))
	scope := scopeOf(path)
	if scope == "" {
		return fail(fiber.StatusBadRequest, "%q is not a route a command may reach", path)
	}
	if !hasScope(row.Scopes, scope) {
		return fail(fiber.StatusForbidden, "%s's credential does not reach %q (it has %s)", row.Name, scope, joinStrings(row.Scopes))
	}

	body := ""
	if raw := strings.TrimSpace(c.FormValue("body")); raw != "" {
		body = base64.StdEncoding.EncodeToString([]byte(raw))
	}
	// Every string that outlives the request is cloned first: fiber hands out
	// strings that alias the connection's buffer, and the next request on that
	// connection writes over it. A stored path that grew a tail from somebody
	// else's form was this bug.
	method := strings.Clone(c.FormValue("method"))
	label := strings.Clone(c.FormValue("label"))
	cmd, err := s.store.QueueCommand(rowID, method, path, body, label, s.cfg.User)
	if err != nil {
		return fail(fiber.StatusBadRequest, "%s", err.Error())
	}
	// Wake the beat waiting for this box, so the work leaves now rather than at
	// the end of the hold.
	s.reg.Notify(rowID)
	_ = cmd
	return c.Redirect().Status(fiber.StatusSeeOther).To("/installations/" + rowID)
}

// renameInstallation sets the name an operator recognises the box by.
func (s *Server) renameInstallation(c fiber.Ctx) error {
	if _, ok := s.sessionUser(c); !ok {
		return c.Redirect().Status(fiber.StatusSeeOther).To("/login")
	}
	if err := s.checkCSRF(c); err != nil {
		return err
	}
	name := strings.Clone(strings.TrimSpace(c.FormValue("name")))
	if name == "" {
		return fail(fiber.StatusBadRequest, "a name is not empty")
	}
	if !s.store.Rename(c.Params("id"), name, s.cfg.User) {
		return fail(fiber.StatusNotFound, "no such installation")
	}
	return c.Redirect().Status(fiber.StatusSeeOther).To("/installations/" + c.Params("id"))
}

// deleteInstallation is revocation: the row is dropped and the next beat is
// refused, with nothing to fall back to.
func (s *Server) deleteInstallation(c fiber.Ctx) error {
	if _, ok := s.sessionUser(c); !ok {
		return c.Redirect().Status(fiber.StatusSeeOther).To("/login")
	}
	if err := s.checkCSRF(c); err != nil {
		return err
	}
	if !s.store.DeleteInstallation(c.Params("id"), s.cfg.User) {
		return fail(fiber.StatusNotFound, "no such installation")
	}
	return c.Redirect().Status(fiber.StatusSeeOther).To("/")
}

// scopeOf names the credential area a path belongs to, from the installation's
// own route table: anything else is out of reach for a command too.
func scopeOf(path string) string {
	switch {
	case strings.Contains(path, "/clients"):
		return contract.ScopeClients
	case strings.HasPrefix(path, "/api/servers"):
		return contract.ScopeServers
	case strings.HasPrefix(path, "/api/instance"):
		return contract.ScopeInstance
	case strings.HasPrefix(path, "/api/traffic"):
		return contract.ScopeTraffic
	case strings.HasPrefix(path, "/api/system"):
		return contract.ScopeDiagnostics
	}
	return ""
}

var _ = store.StatePending
