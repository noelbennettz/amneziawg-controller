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

	Row *rowView
	// Instance is the document the last beat carried.
	Instance instanceView
	Servers  []serverView
	// Server is the page of one server, and ServerReads the answers it shows.
	Server      *serverDetailView
	ServerReads []readCard
	// Reads are the installation-level answers on the installation page.
	Reads    []readCard
	Commands []commandView
	// Nav says which section the bar highlights, and BarNote is the pill the bar
	// carries - the same shape the installation's own bar puts there.
	Nav        string
	BarNote    string
	BarNoteTag string
	CanCommand bool
	CanServers bool
	CanClients bool
	Scopes     string
	// CanScopes answers "may this credential reach this area", for a card that
	// shows its button only when the answer is yes.
	CanInstance    bool
	CanTraffic     bool
	CanDiagnostics bool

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

// instanceView is the instance document as a beat carried it. The panel does not
// ask for it: a beat *is* that document, and the installation answers 403 to
// GET /api/instance unless its own pull switch is on. What the operator needs to
// know about the box is here, from what it last said.
type instanceView struct {
	InstanceID    string
	APIVersion    int
	Version       string
	Commit        string
	Mode          string
	RPC           bool
	TokenAuth     bool
	Heartbeat     bool
	Scopes        string
	Capabilities  int
	UptimeSeconds float64
	Observed      string
	Requested     int
	Totals        string
}

// serverView is one server of the last inventory, as a card on the
// installation page.
type serverView struct {
	ID       string
	Name     string
	Protocol string
	Status   string
	Endpoint string
	Subnet   string
	PublicIP string
	Port     int
	Clients  []clientView
	Reads    []readResult
	Active   bool
}

// serverDetailView is the page of one server: what the last beat said about it,
// which is the only thing the panel can show without asking, plus the readers
// that ask.
type serverDetailView struct {
	ID           string
	Name         string
	Protocol     string
	Status       string
	Endpoint     string
	Subnet       string
	PublicIP     string
	Port         int
	ClientsCount int
	Clients      []clientView
	Known        bool // present in the last beat's inventory
	Active       bool // running, per the last beat
}

// readCard is one read with the context its two forms need: the row the fetch
// goes to, the token it must carry, and the page it returns to. It embeds the
// result, so a template reads {{.Label}} and {{.RowID}} from the same value.
type readCard struct {
	readResult
	RowID string
	CSRF  string
	Back  string
}

// cardCtx is what every read on a page is wrapped with.
type cardCtx struct {
	RowID string
	CSRF  string
	Back  string
}

// wrap turns results into cards for one page.
func (c cardCtx) wrap(reads []readResult) []readCard {
	out := make([]readCard, 0, len(reads))
	for _, read := range reads {
		out = append(out, readCard{readResult: read, RowID: c.RowID, CSRF: c.CSRF, Back: c.Back})
	}
	return out
}

// clientView is one client of the last inventory, with the answers its own
// buttons produced.
type clientView struct {
	ID           string
	Name         string
	Status       string
	ClientIP     string
	AllowedIPs   string
	TrafficUsed  uint64
	TrafficLimit uint64
	Suspended    bool
	Imported     bool
	SuspendAt    float64
	CreatedAt    float64
	Reads        []readCard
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
