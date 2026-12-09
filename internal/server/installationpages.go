package server

import (
	"github.com/gofiber/fiber/v3"

	"amneziawg-controller/internal/contract"
	"amneziawg-controller/internal/store"
)

// installationPage is one installation: what its last beat said, the readers
// that ask it more, and every command it has been given.
func (s *Server) installationPage(c fiber.Ctx) error {
	if _, ok := s.sessionUser(c); !ok {
		return c.Redirect().Status(fiber.StatusSeeOther).To("/login")
	}
	row, ok := s.store.Installation(c.Params("id"))
	if !ok {
		return fail(fiber.StatusNotFound, "no such installation")
	}
	data := s.baseView(c)
	data.Title = row.Name
	data.Content = "installation"
	data.Nav = "fleet"
	ctx := cardCtx{RowID: row.ID, CSRF: data.CSRF, Back: "/installations/" + row.ID}
	projected := s.rowOf(row)
	data.BarNote, data.BarNoteTag = projected.Status, projected.Status
	data.Row = &projected
	data.Instance = s.instanceOf(row)
	data.Servers = s.serverViews(row, ctx)
	data.Reads = ctx.at("advanced").wrap(s.installationReads(row))
	data.Commands = s.commandViews(row.ID)
	data.Activity = data.Commands
	data.Events = s.eventViews(row.ID, 50)
	s.fillScopeFlags(&data, row)
	s.refreshFor(c, &data, row)
	return c.Type("html").SendString(s.render(data))
}

// serverPage is one server of one installation. What it is, is what the last
// beat said; everything else is a reader the operator can fire, because the
// panel cannot call in and a page cannot wait for an answer it does not have.
func (s *Server) serverPage(c fiber.Ctx) error {
	if _, ok := s.sessionUser(c); !ok {
		return c.Redirect().Status(fiber.StatusSeeOther).To("/login")
	}
	row, ok := s.store.Installation(c.Params("id"))
	if !ok {
		return fail(fiber.StatusNotFound, "no such installation")
	}
	sid := c.Params("sid")
	data := s.baseView(c)
	back := serverBack(row.ID, sid)
	ctx := cardCtx{RowID: row.ID, CSRF: data.CSRF, Back: back}
	detail, reads := s.serverDetail(row, sid, ctx)
	data.Title = detail.Name
	data.Content = "server"
	data.Nav = "fleet"
	projected := s.rowOf(row)
	data.BarNote, data.BarNoteTag = projected.Status, projected.Status
	data.Row = &projected
	data.Server = detail
	data.ServerReads = ctx.at("advanced").wrap(reads)
	data.Commands = s.commandViews(row.ID)
	data.Activity = data.Commands
	s.fillScopeFlags(&data, row)
	s.refreshFor(c, &data, row)
	return c.Type("html").SendString(s.render(data))
}

// fillScopeFlags answers, once, what this credential reaches: every form and
// every card asks these instead of repeating the lookup.
func (s *Server) fillScopeFlags(data *view, row store.Installation) {
	data.CanCommand = canCommand(row)
	data.CanInstance = data.CanCommand && hasScope(row.Scopes, contract.ScopeInstance)
	data.CanServers = data.CanCommand && hasScope(row.Scopes, contract.ScopeServers)
	data.CanClients = data.CanCommand && hasScope(row.Scopes, contract.ScopeClients)
	data.CanTraffic = data.CanCommand && hasScope(row.Scopes, contract.ScopeTraffic)
	data.CanDiagnostics = data.CanCommand && hasScope(row.Scopes, contract.ScopeDiagnostics)
	data.Scopes = joinStrings(row.Scopes)
}
