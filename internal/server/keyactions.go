package server

import (
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v3"

	"amneziawg-controller/internal/accounts"
	"amneziawg-controller/internal/store"
)

// rotateInstallation issues a single-use key for one box. The credential itself
// is replaced when that key is used, because the controller cannot speak to an
// installation to hand it one (DESIGN.md D4).
func (s *Server) rotateInstallation(c fiber.Ctx) error {
	principal, ok := s.principal(c)
	if !ok {
		return c.Redirect().Status(fiber.StatusSeeOther).To("/login")
	}
	if err := s.checkCSRF(c); err != nil {
		return err
	}
	row, ok := s.store.Installation(c.Params("id"))
	if !ok {
		return fail(fiber.StatusNotFound, "no such installation")
	}
	if row.InstanceID == "" {
		return fail(fiber.StatusBadRequest, "this installation has not reported an instance_id yet; issue a join key from Keys instead")
	}
	issued, err := s.store.IssueRotationKey(row.InstanceID, row.Name, float64(s.cfg.EnrolHours)*3600, principal.Username)
	if err != nil {
		return fail(fiber.StatusBadRequest, "%s", err.Error())
	}
	return s.renderKeys(c, []store.IssuedKey{issued}, "Put this key in "+row.Name+"'s WEB_UI_CONTROLLER_TOKEN and restart it. Its old credential keeps working until the new key is used, and stops working the moment it is.")
}

// issueKeys creates a batch in one action, which is the whole point: a batch is
// enrolled from one table rather than from N visits to one page.
func (s *Server) issueKeys(c fiber.Ctx) error {
	principal, ok := s.principal(c)
	if !ok {
		return c.Redirect().Status(fiber.StatusSeeOther).To("/login")
	}
	if err := s.checkCSRF(c); err != nil {
		return err
	}
	count, _ := strconv.Atoi(strings.TrimSpace(c.FormValue("count")))
	uses, _ := strconv.Atoi(strings.TrimSpace(c.FormValue("uses")))
	hours, _ := strconv.Atoi(strings.TrimSpace(c.FormValue("hours")))
	if count == 0 {
		count = 1
	}
	if uses == 0 {
		uses = s.cfg.EnrolUses
	}
	if hours == 0 {
		hours = s.cfg.EnrolHours
	}
	// The label outlives the request: clone it away from the connection's
	// buffer before it becomes an installation's name.
	label := strings.Clone(strings.TrimSpace(c.FormValue("label")))
	issued, err := s.store.IssueJoinKeys(count, label, uses, float64(hours)*3600, principal.Username)
	if err != nil {
		return fail(fiber.StatusBadRequest, "%s", err.Error())
	}
	return s.renderKeys(c, issued, "")
}

// revokeKey stops a key from enrolling anything further. The row stays in the
// list, marked: the audit trail is why it is not deleted.
func (s *Server) revokeKey(c fiber.Ctx) error {
	principal, ok := s.principal(c)
	if !ok {
		return c.Redirect().Status(fiber.StatusSeeOther).To("/login")
	}
	if err := s.checkCSRF(c); err != nil {
		return err
	}
	if !s.store.RevokeJoinKey(c.Params("id"), principal.Username) {
		return fail(fiber.StatusNotFound, "no such key")
	}
	return c.Redirect().Status(fiber.StatusSeeOther).To("/keys")
}

// renderKeys answers with the keys page, optionally carrying the plaintext of
// keys that were just issued. This response is the only place that plaintext
// appears: a reload re-posts the form and issues a new batch rather than
// showing the old one again.
func (s *Server) renderKeys(c fiber.Ctx, issued []store.IssuedKey, flash string) error {
	data := s.baseView(c)
	data.Title = s.text(data.Lang, "Join keys")
	data.Content = "keys"
	data.DefUses = s.cfg.EnrolUses
	data.DefHours = s.cfg.EnrolHours
	data.Issued = issued
	data.Flash = flash
	if principal, ok := s.principal(c); ok && principal.AllInstallations() && principal.Has(accounts.PermKeysView) {
		for _, key := range s.store.JoinKeys() {
			data.Keys = append(data.Keys, keyView{
				ID:      key.ID,
				Name:    key.Name,
				Prefix:  key.Prefix,
				Created: key.CreatedAt,
				Expires: key.ExpiresAt,
				Uses:    key.Uses,
				MaxUses: key.MaxUses,
				Revoked: key.RevokedAt > 0,
				Bound:   len(key.Installations),
			})
		}
	}
	return c.Type("html").SendString(s.render(data))
}
