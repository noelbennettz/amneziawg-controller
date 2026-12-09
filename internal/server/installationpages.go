package server

import (
	"github.com/gofiber/fiber/v3"

	"amneziawg-controller/internal/contract"
	"amneziawg-controller/internal/store"
)

// The installation and the server are each a set of pages, not one long scroll:
// the summary answers "is it healthy", the instance "what does it hold", the
// activity "what was asked", the advanced "what does the API say", and the
// danger "how do I get rid of it". Each is a route, so a link can point at one,
// the back button works, and the screen shows one thing at a time.

// installationSections are the pages under one installation.
var installationSections = []string{"summary", "instance", "activity", "advanced", "danger"}

// serverSections are the pages under one server.
var serverSections = []string{"summary", "clients", "settings", "advanced", "danger"}

// installationPage builds the handler for one section of one installation.
func (s *Server) installationPage(section string) fiber.Handler {
	return func(c fiber.Ctx) error {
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
		data.Section = section
		data.Sections = sectionLinks("/installations/"+row.ID, installationSections, section)

		projected := s.rowOf(row)
		data.Row = &projected
		ctx := cardCtx{RowID: row.ID, CSRF: data.CSRF, Back: "/installations/" + row.ID + "/advanced"}
		s.fillScopeFlags(&data, row)

		// The document itself is cheap and two pages show a fact from it, so it is
		// always projected rather than only where the whole card is drawn.
		data.Instance = s.instanceOf(row)

		switch section {
		case "instance":
			data.Servers = s.serverViews(row, ctx)
		case "activity":
			data.Activity = s.activityViews(row.ID)
			data.Events = s.eventViews(row.ID, 50)
		case "advanced":
			data.Reads = ctx.wrap(s.installationReads(row))
		case "danger":
			// nothing beyond the row itself
		}
		s.refreshFor(c, &data, row)
		return c.Type("html").SendString(s.render(data))
	}
}

// serverPage builds the handler for one section of one server.
func (s *Server) serverPage(section string) fiber.Handler {
	return func(c fiber.Ctx) error {
		if _, ok := s.sessionUser(c); !ok {
			return c.Redirect().Status(fiber.StatusSeeOther).To("/login")
		}
		row, ok := s.store.Installation(c.Params("id"))
		if !ok {
			return fail(fiber.StatusNotFound, "no such installation")
		}
		sid := c.Params("sid")
		base := serverBack(row.ID, sid)
		ctx := cardCtx{RowID: row.ID, CSRF: s.csrfToken(c), Back: base + "/advanced"}
		detail, reads := s.serverDetail(row, sid, ctx)

		data := s.baseView(c)
		data.Title = detail.Name
		data.Content = "server"
		data.Nav = "fleet"
		data.Section = section
		data.Sections = sectionLinks(base, serverSections, section)
		projected := s.rowOf(row)
		data.Row = &projected
		data.Server = detail
		s.fillScopeFlags(&data, row)

		if section == "advanced" {
			data.ServerReads = ctx.wrap(reads)
		}
		s.refreshFor(c, &data, row)
		return c.Type("html").SendString(s.render(data))
	}
}

// sectionLinks is the sub-navigation of one object: a link per page, with the
// current one marked.
type sectionLink struct {
	Name   string
	Href   string
	Active bool
}

func sectionLinks(base string, sections []string, current string) []sectionLink {
	out := make([]sectionLink, 0, len(sections))
	for _, name := range sections {
		href := base
		if name != sections[0] {
			href = base + "/" + name
		}
		out = append(out, sectionLink{Name: title(name), Href: href, Active: name == current})
	}
	return out
}

// title is the label of a section in the sub-navigation.
func title(name string) string {
	switch name {
	case "summary":
		return "Summary"
	case "instance":
		return "Instance"
	case "activity":
		return "Activity"
	case "advanced":
		return "Advanced"
	case "danger":
		return "Danger"
	case "clients":
		return "Clients"
	case "settings":
		return "Settings"
	}
	return name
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
