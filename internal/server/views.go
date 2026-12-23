package server

import (
	"bytes"
	"html/template"

	"github.com/gofiber/fiber/v3"

	"amneziawg-controller/internal/accounts"
	"amneziawg-controller/internal/contract"
	"amneziawg-controller/internal/i18n"
	"amneziawg-controller/internal/store"
)

// view is the data every page receives. One struct for all pages keeps the
// templates free of maps, and a field a page does not use costs nothing.
type view struct {
	// Title and Lang: the page's own name, and the language it is drawn in.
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
	// Lang is the language this page is drawn in, resolved from the request's
	// Accept-Language header, and set on <html lang>.
	Lang string

	// Theme is the scheme this page is drawn in and ThemeColor what the browser
	// paints its own chrome with; Path is the page's URL and ThemeBack where the
	// switch returns to. All of them come from the request, which is what keeps
	// the first paint right without a script. ThemeBack exists because the
	// first-run page's URL carries the token: a switch that dropped it would
	// answer with the expired-link page.
	Theme      string
	ThemeColor string
	Path       string
	ThemeBack  string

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
	// Work is the small status strip at the top of an installation or server
	// page: the newest commands that are still in flight or just settled.
	Work []commandView
	// Section is the page of the object being shown, and Sections is the row of
	// links that reaches the others.
	Section  string
	Sections []sectionLink
	// OpenClient is the client whose More panel is open on the clients page.
	// It travels in ?open= so the page's own auto-refresh keeps it open.
	OpenClient string
	CanCommand bool
	Scopes     string

	// Permission flags for the signed-in account. A template checks these
	// instead of guessing from the role, and the middleware enforces the same
	// permission on the route a button posts to.
	CanKeysView           bool
	CanKeysIssue          bool
	CanKeysRevoke         bool
	CanEventsView         bool
	CanUsersManage        bool
	CanChangePassword     bool
	CanServersCreate      bool
	CanServersUpdate      bool
	CanServersDelete      bool
	CanClientsManage      bool
	CanCommandsRead       bool
	CanRename             bool
	CanDeleteInstallation bool
	CanRotate             bool

	// Accounts is the Users page table (the built-in operator first), with
	// the target-panel forms for the managed rows.
	Accounts         []accountView
	NewAccountForm   accountForm
	EditAccountForms []accountForm

	// The first-run page: the token in the link, what is wrong with what was
	// posted, and whether this start lets the operator name themselves.
	SetupToken   string
	SetupExpired bool
	ChooseUser   bool
	SetupName    string
	SetupProblem string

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
	// Fetch says whether the card draws the form that asks for the read. A
	// client's Config is asked for by the row's own button, so the card in its
	// disclosure only shows the answer.
	Fetch bool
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
	Both   readCard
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
	theme := s.themeOf(c)
	lang := s.catalog.Resolve(c.Get(fiber.HeaderAcceptLanguage))
	data := view{
		CSRF:       s.csrfToken(c),
		Version:    s.cfg.Version,
		Theme:      theme,
		ThemeColor: themeColor(theme),
		Path:       c.Path(),
		ThemeBack:  c.Path(),
		Lang:       lang,
	}
	principal, ok := s.principal(c)
	if !ok {
		principal, ok = s.sessionPrincipal(c)
	}
	if ok {
		data.User = principal.Username
		s.fillPermissionFlags(&data, principal)
		s.fillCountsFor(&data, &principal)
	} else {
		// Public pages do not draw the sidebar, but tests and the shared
		// layout still render from a zero view; keep the historical counts.
		s.fillCountsFor(&data, nil)
	}
	return data
}

// fillPermissionFlags is the one place a permission becomes a template flag.
func (s *Server) fillPermissionFlags(data *view, principal accounts.Principal) {
	data.CanKeysView = principal.AllInstallations() && principal.Has(accounts.PermKeysView)
	data.CanKeysIssue = principal.AllInstallations() && principal.Has(accounts.PermKeysIssue)
	data.CanKeysRevoke = principal.AllInstallations() && principal.Has(accounts.PermKeysRevoke)
	data.CanEventsView = principal.Has(accounts.PermEventsView)
	data.CanUsersManage = principal.Has(accounts.PermUsersManage)
	data.CanChangePassword = !principal.Builtin
	data.CanCommandsRead = principal.Has(accounts.PermCommandsRead)
}

// userName is the login name in force: what the environment configures, else the
// name chosen on the first-run page, else the default. It is read on every call
// because a restart may have changed the environment under a stored name.
func (s *Server) userName() string {
	if s.cfg.User != "" {
		return s.cfg.User
	}
	if user := s.store.Operator().User; user != "" {
		return user
	}
	return "admin"
}

// text is one sentence in a page's language. A page whose title is a box's own
// name sets Title directly instead: a name is not a key, and a server called
// "Settings" must not be drawn as one.
func (s *Server) text(lang, key string) string {
	return s.catalog.T(lang, key)
}

// render runs the page named in Content and puts it inside the layout.
//
// There is one parsed set of templates per language: a template's funcs cannot
// be changed after it is parsed, so the language is not something the render can
// pass in - it is something the template set was parsed with.
func (s *Server) render(v view) string {
	tmpl := s.tmpls[v.Lang]
	if tmpl == nil {
		tmpl = s.tmpls[i18n.Default]
	}

	var body bytes.Buffer
	if err := tmpl.ExecuteTemplate(&body, v.Content, v); err != nil {
		return "<!doctype html><title>render error</title><p>" + template.HTMLEscapeString(err.Error()) + "</p>"
	}
	v.Body = template.HTML(body.String()) // our own template output

	var page bytes.Buffer
	if err := tmpl.ExecuteTemplate(&page, "layout.html", v); err != nil {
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
