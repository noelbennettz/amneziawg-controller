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

	// Theme is the scheme this page is drawn in and ThemeColor what the browser
	// paints its own chrome with; Path is the page's URL, so the switch in the
	// top bar can come back to it. All three come from a cookie, which is what
	// keeps the first paint right without a script.
	Theme      string
	ThemeColor string
	Path       string

	// The numbers the sidebar and the fleet page carry. They are filled from the
	// store in baseView, so a page cannot forget one.
	FleetCount    int // installations enrolled
	LiveCount     int // of those, heard from inside two of their intervals
	KeyCount      int // join keys that can still be used
	TotalServers  int
	ActiveServers int
	TotalClients  int

	Rows []rowView

	Row *rowView
	// Instance is the document the last beat carried.
	Instance instanceView
	Servers  []serverView
	// Server is the page of one server, and ServerReads the answers it shows.
	Server      *serverDetailView
	ServerReads []readCard
	// Reads are the installation-level answers on the installation page.
	Reads []readCard
	// Nav says which section of the bar is the current page.
	Nav string
	// Refresh, when set, is a whole <meta http-equiv=refresh> attribute list: the
	// page reloads itself while work is in flight, because a read is answered on
	// the box's next beat and an operator should not have to guess when to
	// reload. It is one string rather than parts because html/template will not
	// accept a URL inside an attribute in one branch and nothing in another.
	Refresh template.HTMLAttr
	// Activity is what this installation was asked to do, in words.
	Activity []commandView
	// Section is the page of the object being shown, and Sections is the row of
	// links that reaches the others.
	Section    string
	Sections   []sectionLink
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
	Tone       string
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
	InstanceID string
	APIVersion int
	Version    string
	Commit     string
	Mode       string
	Scopes     string
	UptimeAge  float64
}

// serverView is one server of the last inventory, as a card on the
// installation page.
type serverView struct {
	ID       string
	Name     string
	Protocol string
	Status   string
	Tone     string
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
	Tone         string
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
		out = append(out, c.wrapOne(read))
	}
	return out
}

// clientView is one client of the last inventory, with the answers its own
// buttons produced.
type clientView struct {
	ID           string
	Name         string
	Status       string
	Tone         string
	ClientIP     string
	AllowedIPs   string
	TrafficUsed  uint64
	TrafficLimit uint64
	Suspended    bool
	SuspendAt    float64
	// The three answers a client has, named rather than listed: the .conf is the
	// one an ordinary operator wants, and it should be a button, not a search
	// through a set of cards.
	Config readCard
	Link   readCard
}

// commandView is one queued or settled command, as the activity list shows it:
// a sentence about what was asked, a state word, and when. The method and path
// are kept for the advanced section, where an operator who wants them looks.
type commandView struct {
	ID        string
	Label     string
	Method    string
	Path      string
	State     string
	StateWord string
	Tone      string
	Sentence  string
	When      float64
	Attempts  int
	Status    int
	Error     string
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
	Tone         string
	Installation string
	Actor        string
	Detail       string
	IP           string
}

// baseView is what every page has: who is looking, the CSRF token its forms
// need, the build it is looking at, the scheme it is drawn in, and the numbers
// the sidebar carries.
func (s *Server) baseView(c fiber.Ctx) view {
	user, _ := s.sessionUser(c)
	theme := s.themeOf(c)
	data := view{
		User:       user,
		CSRF:       s.csrfToken(c),
		Version:    s.cfg.Version,
		Theme:      theme,
		ThemeColor: themeColor(theme),
		Path:       c.Path(),
	}
	// Counted here rather than in each page: a nav with a number missing is a
	// page that lied, and there is exactly one place to keep honest.
	s.fillCounts(&data)
	return data
}

// fillCounts fills the fleet's figures from the store, in one pass. Standing is
// measured the same way the table measures it, so "3 live" above a table showing
// three live rows is one answer, not two.
func (s *Server) fillCounts(data *view) {
	now := float64(time.Now().Unix())
	for _, row := range s.store.Installations() {
		data.FleetCount++
		data.TotalServers += row.TotalServers
		data.ActiveServers += row.ActiveServers
		data.TotalClients += row.TotalClients
		if status, _ := store.Staleness(row, now); status == "live" {
			data.LiveCount++
		}
	}
	for _, key := range s.store.JoinKeys() {
		if key.RevokedAt != 0 || key.Uses >= key.MaxUses {
			continue
		}
		if key.ExpiresAt > 0 && now > key.ExpiresAt {
			continue
		}
		data.KeyCount++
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
