package server

import (
	"encoding/base64"
	"time"

	"github.com/gofiber/fiber/v3"
)

// fleetPage is the fleet table: every installation, how it stands, and what it
// holds, all from the last beat.
func (s *Server) fleetPage(c fiber.Ctx) error {
	principal, ok := s.principal(c)
	if !ok {
		return c.Redirect().Status(fiber.StatusSeeOther).To("/login")
	}
	data := s.baseView(c)
	data.Title = s.text(data.Lang, "Fleet")
	data.Content = "fleet"
	data.Nav = "fleet"
	for _, row := range s.visibleInstallations(principal) {
		data.Rows = append(data.Rows, s.rowOf(row))
	}
	return c.Type("html").SendString(s.render(data))
}

// keysPage lists the join keys and the form that issues a batch. The plaintext
// of a key appears once, in the answer to the issue request: a reload issues a
// new batch rather than showing the old one again.
func (s *Server) keysPage(c fiber.Ctx) error {
	if _, ok := s.principal(c); !ok {
		return c.Redirect().Status(fiber.StatusSeeOther).To("/login")
	}
	data := s.baseView(c)
	data.Title = s.text(data.Lang, "Join keys")
	data.Content = "keys"
	data.Nav = "keys"
	data.DefUses = s.cfg.EnrolUses
	data.DefHours = s.cfg.EnrolHours
	now := float64(time.Now().Unix())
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
			Expired: key.ExpiresAt > 0 && now > key.ExpiresAt,
			Bound:   len(key.Installations),
		})
	}
	return c.Type("html").SendString(s.render(data))
}

// eventsPage is the audit trail, newest first.
func (s *Server) eventsPage(c fiber.Ctx) error {
	principal, ok := s.principal(c)
	if !ok {
		return c.Redirect().Status(fiber.StatusSeeOther).To("/login")
	}
	data := s.baseView(c)
	data.Title = s.text(data.Lang, "Events")
	data.Content = "events"
	data.Nav = "events"
	data.Events = filterEventViews(s.eventViews("", 500), principal)
	return c.Type("html").SendString(s.render(data))
}

// commandBody serves a result body - a client's .conf, a vpn:// link - as a
// download. It is the one place a config leaves this service, and it is never
// written to the volume.
func (s *Server) commandBody(c fiber.Ctx) error {
	if _, ok := s.principal(c); !ok {
		return c.Redirect().Status(fiber.StatusSeeOther).To("/login")
	}
	cmd, ok := s.store.Command(c.Params("id"))
	if !ok || cmd.Result == nil || cmd.Result.Body == "" {
		return fail(fiber.StatusNotFound, "that command has no body")
	}
	body, err := base64.StdEncoding.DecodeString(cmd.Result.Body)
	if err != nil {
		return fail(fiber.StatusInternalServerError, "the stored body is not base64")
	}
	name := cmd.Label
	if name == "" {
		name = cmd.ID
	}
	c.Set("Content-Disposition", `attachment; filename="`+sanitiseFilename(name)+`"`)
	return c.Type("txt").Send(body)
}
