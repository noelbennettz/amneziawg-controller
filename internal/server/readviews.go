package server

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html/template"
	"strings"

	"github.com/gofiber/fiber/v3"
	qrcode "github.com/skip2/go-qrcode"

	"amneziawg-controller/internal/contract"
	"amneziawg-controller/internal/store"
)

// readView is a read the panel offers by name. A named read is a GET of the
// installation's own API, queued as a command and shown when it comes back: the
// controller cannot call in, so every answer is one beat late, and the page says
// how late.
//
// The set is closed on purpose. The allow list is what a credential may reach;
// a page that could name any path would be a second, quieter gate.
//
// GET /api/instance is deliberately not here: the installation answers 403 unless
// its own pull switch is on, and a beat already *is* that document. The panel
// renders what it was told instead of asking for a copy it has.
type readView struct {
	Name  string // the name a form sends, and the half of the label
	Op    string // the entry in contract.Ops it reads
	Label string // the heading
	// Scope is what the card says the read costs: an installation without it
	// shows the card disabled rather than a button that fails.
	Scope string
}

var readViews = []readView{
	{"server-info", "server.info", "Server details", "servers"},
	{"server-config", "server.config", "Server config", "servers"},
	{"server-clients", "client.list", "Clients, as the box reports them", "clients"},
	{"client-config", "client.config", "Client .conf", "clients"},
	{"client-config-both", "client.configboth", "Both .conf files", "clients"},
	{"client-link", "client.link", "vpn:// link", "clients"},
	{"traffic", "traffic", "Traffic", "traffic"},
	{"system-status", "system.status", "System status", "diagnostics"},
	{"diagnostics", "system.diagnostics", "Diagnostics", "diagnostics"},
}

// The three pages ask for these, and nothing else does: a read that no page
// requests would be a route with no test and a name nobody clicks.
var (
	installationReadsUsed = []string{"traffic", "system-status", "diagnostics"}
	serverReadsUsed       = []string{"server-info", "server-config", "server-clients"}
	clientReadsUsed       = []string{"client-config", "client-config-both", "client-link"}
)

func readViewByName(name string) (readView, bool) {
	for _, view := range readViews {
		if view.Name == name {
			return view, true
		}
	}
	return readView{}, false
}

// readKey is the label a read is stored under. It carries the target, so two
// servers' details do not overwrite each other.
func readKey(name, sid, cid string) string {
	key := "view:" + name
	if sid != "" {
		key += ":" + sid
	}
	if cid != "" {
		key += ":" + cid
	}
	return key
}

// readResult is one read as a page shows it: the state of the command, how old
// the answer is, and the body ready to display.
type readResult struct {
	Name  string
	Label string
	Key   string
	Scope string
	State string
	// StateWord is the state a person reads, "done" for acked. It is a key of
	// the dictionary, so the template translates it.
	StateWord string
	// Tone is the badge tone the state is drawn in; wrapOne decides it, so every
	// card and the client reset path agree.
	Tone   string
	Status int
	Error  string
	Age    string
	Fresh  bool // a settled read with a body
	Text   string
	// HTML is the same text, escaped and marked safe: a body is shown inside a
	// <pre>, and html/template would otherwise turn every quote into &#34;.
	HTML      template.HTML
	Binary    bool
	CommandID string
	Truncated bool
	// QR is the client's .conf as an image the page embeds, and QRTooBig says
	// the config will not fit one. Only the client's own config gets either.
	QR       template.URL
	QRTooBig bool
	// Sid and Cid are the target the Refresh form must send back, empty for a
	// read that has none.
	Sid, Cid string
}

// readResultOf builds the card for one read: the newest command under its label,
// decoded and prettified, or the empty state that offers to ask.
func (s *Server) readResultOf(row store.Installation, view readView, sid, cid string, now float64, latest map[string]store.Command) readResult {
	key := readKey(view.Name, sid, cid)
	out := readResult{Name: view.Name, Label: view.Label, Key: key, Scope: view.Scope, Sid: sid, Cid: cid}
	cmd, ok := latest[key]
	if !ok {
		return out
	}
	out.State = cmd.State
	out.StateWord = stateWord(cmd.State)
	out.CommandID = cmd.ID
	out.Age = since(now - cmd.CreatedAt)
	if cmd.Result == nil {
		return out
	}
	out.Status = cmd.Result.Status
	out.Error = cmd.Result.Error
	out.Truncated = cmd.Result.Truncated
	out.Age = since(now - cmd.Result.At)
	out.CommandID = cmd.ID
	if cmd.Result.Body == "" {
		return out
	}
	raw, err := base64.StdEncoding.DecodeString(cmd.Result.Body)
	if err != nil {
		out.Error = "the stored body is not base64"
		return out
	}
	if bytes.IndexByte(raw, 0) >= 0 {
		out.Binary = true
		out.Fresh = true
		return out
	}
	text := prettyBody(raw)
	out.HTML = template.HTML(escapeBody(text)) // escaped first, then marked safe
	out.Fresh = true
	if view.Name == "client-config" {
		out.QR, out.QRTooBig = configQR(text)
	}
	return out
}

// qrMaxPayload is the most a byte-mode QR code carries (version 40, error
// correction L): the installation's own panel uses the same ceiling, and past
// it a scanner gets nothing. A config that does not fit is not drawn at all -
// a half code is worse than a sentence.
const qrMaxPayload = 2953

// configQR renders a client's .conf as a PNG the page embeds as a data URI.
// The image is what a phone scans; the .conf stays downloadable for the sizes
// the format cannot hold.
func configQR(config string) (template.URL, bool) {
	if len(config) > qrMaxPayload {
		return "", true
	}
	image, err := qrcode.Encode(config, qrcode.Medium, 240)
	if err != nil {
		return "", true
	}
	return template.URL("data:image/png;base64," + base64.StdEncoding.EncodeToString(image)), false
}

// prettyBody indents JSON so a page shows something a person can read, and
// leaves anything else - a .conf, a vpn:// link, a log - exactly as it came.
func prettyBody(raw []byte) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return ""
	}
	if json.Valid(trimmed) {
		var buf bytes.Buffer
		if err := json.Indent(&buf, trimmed, "", "  "); err == nil {
			return buf.String()
		}
	}
	const cap = 64 << 10
	if len(raw) > cap {
		return string(raw[:cap]) + fmt.Sprintf("\n… %d bytes more; download the body for all of it", len(raw)-cap)
	}
	return string(raw)
}

// fetchRead queues one named read and returns the operator to the page that
// asked. It is a POST because it changes the queue, not because it changes the
// installation.
func (s *Server) fetchRead(c fiber.Ctx) error {
	row, err := s.guarded(c)
	if err != nil {
		return err
	}
	name := formString(c, "view")
	view, ok := readViewByName(name)
	if !ok {
		return fail(fiber.StatusBadRequest, "%q is not a read this panel offers", name)
	}
	sid, cid := formString(c, "sid"), formString(c, "cid")
	op, ok := contract.OpByName(view.Op)
	if !ok {
		return fail(fiber.StatusInternalServerError, "the read %q has no route", name)
	}
	if op.HasServer() && sid == "" {
		return fail(fiber.StatusBadRequest, "%s needs a server", view.Label)
	}
	if op.HasClient() && cid == "" {
		return fail(fiber.StatusBadRequest, "%s needs a client", view.Label)
	}
	if _, err := s.queueOp(c, row, view.Op, sid, cid, "", readKey(name, sid, cid)); err != nil {
		return err
	}
	back := safeBack(formString(c, "back"), "/installations/"+row.ID)
	return c.Redirect().Status(fiber.StatusSeeOther).To(back)
}

// escapeBody makes a body safe for a <pre> without touching its quotes: a
// config, a link and a JSON answer are read by a person, and &#34; around every
// key would be noise. The three characters that can open a tag are the three
// that matter, and & is replaced first so the others are not double-escaped.
var bodyEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

func escapeBody(text string) string { return bodyEscaper.Replace(text) }
