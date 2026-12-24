package server

import (
	"strings"

	"github.com/gofiber/fiber/v3"
)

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
	id := strings.Clone(c.Params("id"))
	if !s.store.Rename(id, name, principal.Username) {
		return fail(fiber.StatusNotFound, "no such installation")
	}
	return c.Redirect().Status(fiber.StatusSeeOther).To("/installations/" + id)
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
	if !s.store.DeleteInstallation(strings.Clone(c.Params("id")), principal.Username) {
		return fail(fiber.StatusNotFound, "no such installation")
	}
	return c.Redirect().Status(fiber.StatusSeeOther).To("/")
}
