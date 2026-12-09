package server

import (
	"bytes"
	"html/template"
	"time"

	"github.com/gofiber/fiber/v3"

	"amneziawg-controller/internal/contract"
	"amneziawg-controller/internal/store"
)

// view is the data every page receives. One struct for all pages keeps the
// templates free of maps, and a field a page does not use costs nothing.
type view struct {
	Title   string
	Content string // the template to run inside the layout
	// Body is the rendered page, inserted into the layout. It is our own
	// template output, which is why it may be trusted as HTML.
	Body    template.HTML
	User    string
	CSRF    string
	Version string
	Flash   string
	Error   string
	Now     float64

	Rows []rowView

	Row        *rowView
	Servers    []serverView
	Commands   []commandView
	CanCommand bool
	CanServers bool
	CanClients bool
	Scopes     string

	Keys     []keyView
	Issued   []store.IssuedKey
	DefUses  int
	DefHours int
	Events   []eventView
}

// rowView is one line of the fleet table and the header of a detail page.
type rowView struct {
	ID         string
	Name       string
	Status     string
	Since      string
	Version    string
	Commit     string
	APIVersion int
	Mode       string
	Servers    int
	Clients    int
	Active     int
	LastSeen   float64
	LastIP     string
	Conflict   string
	Scopes     string
	Interval   string
}

// serverView is one server of the last inventory.
type serverView struct {
	ID       string
	Name     string
	Protocol string
	Status   string
	Endpoint string
	Subnet   string
	Clients  []clientView
}

// clientView is one client of the last inventory.
type clientView struct {
	ID           string
	Name         string
	Status       string
	ClientIP     string
	AllowedIPs   string
	TrafficUsed  uint64
	TrafficLimit uint64
	Suspended    bool
}

// commandView is one queued or settled command.
type commandView struct {
	ID        string
	Label     string
	Method    string
	Path      string
	State     string
	When      float64
	Attempts  int
	Status    int
	Error     string
	HasBody   bool
	Truncated bool
}

// keyView is one join key. The plaintext is never part of it.
type keyView struct {
	ID      string
	Name    string
	Prefix  string
	Created float64
	Expires float64
	Uses    int
	MaxUses int
	Revoked bool
	Expired bool
	Bound   int
}

// eventView is one line of the ring.
type eventView struct {
	When         float64
	Kind         string
	Installation string
	Actor        string
	Detail       string
	IP           string
}

// baseView is what every page has: who is looking, the CSRF token its forms
// need, and the build it is looking at.
func (s *Server) baseView(c fiber.Ctx) view {
	user, _ := s.sessionUser(c)
	return view{
		User:    user,
		CSRF:    s.csrfToken(c),
		Version: s.cfg.Version,
		Now:     float64(time.Now().Unix()),
	}
}

// render runs the page named in Content and puts it inside the layout.
func (s *Server) render(v view) string {
	var body bytes.Buffer
	if err := s.tmpl.ExecuteTemplate(&body, v.Content, v); err != nil {
		return "<!doctype html><title>render error</title><p>" + template.HTMLEscapeString(err.Error()) + "</p>"
	}
	v.Body = template.HTML(body.String()) // our own template output

	var page bytes.Buffer
	if err := s.tmpl.ExecuteTemplate(&page, "layout.html", v); err != nil {
		return "<!doctype html><title>render error</title><p>" + template.HTMLEscapeString(err.Error()) + "</p>"
	}
	return page.String()
}

// canCommand is the gate on every button: an installation that does not execute
// replies, or speaks a revision older than the command channel, gets a readable
// page and no buttons.
func canCommand(row store.Installation) bool {
	return row.RPC && contract.SpeaksCommands(row.APIVersion)
}
