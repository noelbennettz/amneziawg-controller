package server

import (
	"encoding/base64"
	"time"

	"github.com/gofiber/fiber/v3"

	"amneziawg-controller/internal/contract"
	"amneziawg-controller/internal/store"
)

// fleetPage is the fleet table: every installation, how it stands, and what it
// holds, all from the last beat.
func (s *Server) fleetPage(c fiber.Ctx) error {
	if _, ok := s.sessionUser(c); !ok {
		return c.Redirect().Status(fiber.StatusSeeOther).To("/login")
	}
	data := s.baseView(c)
	data.Title = "Fleet"
	data.Content = "fleet"
	for _, row := range s.store.Installations() {
		data.Rows = append(data.Rows, s.rowOf(row))
	}
	return c.Type("html").SendString(s.render(data))
}

// detailPage is one installation: its document, its inventory as of the last
// beat, and its commands.
func (s *Server) detailPage(c fiber.Ctx) error {
	if _, ok := s.sessionUser(c); !ok {
		return c.Redirect().Status(fiber.StatusSeeOther).To("/login")
	}
	row, ok := s.store.Installation(c.Params("id"))
	if !ok {
		return fail(fiber.StatusNotFound, "no such installation")
	}
	data := s.baseView(c)
	data.Title = row.Name
	data.Content = "detail"
	projected := s.rowOf(row)
	data.Row = &projected
	data.Servers = s.serverViews(row)
	data.Commands = s.commandViews(row.ID)
	data.CanCommand = canCommand(row)
	data.CanServers = data.CanCommand && hasScope(row.Scopes, contract.ScopeServers)
	data.CanClients = data.CanCommand && hasScope(row.Scopes, contract.ScopeClients)
	data.Scopes = joinStrings(row.Scopes)
	return c.Type("html").SendString(s.render(data))
}

// keysPage lists the join keys and the form that issues a batch. The plaintext
// of a key appears once, in the answer to the issue request: a reload issues a
// new batch rather than showing the old one again.
func (s *Server) keysPage(c fiber.Ctx) error {
	if _, ok := s.sessionUser(c); !ok {
		return c.Redirect().Status(fiber.StatusSeeOther).To("/login")
	}
	data := s.baseView(c)
	data.Title = "Join keys"
	data.Content = "keys"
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
	if _, ok := s.sessionUser(c); !ok {
		return c.Redirect().Status(fiber.StatusSeeOther).To("/login")
	}
	data := s.baseView(c)
	data.Title = "Events"
	data.Content = "events"
	for _, event := range s.store.Events(500) {
		data.Events = append(data.Events, eventView{
			When:         event.At,
			Kind:         event.Kind,
			Installation: event.Installation,
			Actor:        event.Actor,
			Detail:       event.Detail,
			IP:           event.IP,
		})
	}
	return c.Type("html").SendString(s.render(data))
}

// commandBody serves a result body - a client's .conf, a vpn:// link - as a
// download. It is the one place a config leaves this service, and it is never
// written to the volume.
func (s *Server) commandBody(c fiber.Ctx) error {
	if _, ok := s.sessionUser(c); !ok {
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

// apiInstallations is the fleet as JSON, for anything that is not a browser.
func (s *Server) apiInstallations(c fiber.Ctx) error {
	if _, ok := s.sessionUser(c); !ok {
		return fail(fiber.StatusUnauthorized, "sign in first")
	}
	rows := s.store.Installations()
	out := make([]fiber.Map, 0, len(rows))
	now := float64(time.Now().Unix())
	for _, row := range rows {
		status, age := store.Staleness(row, now)
		out = append(out, fiber.Map{
			"id":                row.ID,
			"name":              row.Name,
			"instance_id":       row.InstanceID,
			"token_prefix":      row.TokenPrefix,
			"api_version":       row.APIVersion,
			"version":           row.Version,
			"commit":            row.Commit,
			"mode":              row.Mode,
			"rpc":               row.RPC,
			"scopes":            row.Scopes,
			"total_servers":     row.TotalServers,
			"total_clients":     row.TotalClients,
			"active_servers":    row.ActiveServers,
			"status":            status,
			"last_seen":         row.LastSeen,
			"age_seconds":       age,
			"last_ip":           row.LastIP,
			"observed_interval": row.ObservedInterval,
			"conflict":          row.Conflict,
		})
	}
	return c.JSON(fiber.Map{"installations": out, "server_time": now})
}

// apiEvents is the ring as JSON.
func (s *Server) apiEvents(c fiber.Ctx) error {
	if _, ok := s.sessionUser(c); !ok {
		return fail(fiber.StatusUnauthorized, "sign in first")
	}
	return c.JSON(fiber.Map{"events": s.store.Events(500)})
}
