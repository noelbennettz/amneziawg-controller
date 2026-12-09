package server

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html/template"
	"net/url"
	"strings"

	"github.com/gofiber/fiber/v3"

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
	{"servers", "server.list", "Servers, as the box reports them", "servers"},
	{"server-info", "server.info", "Server details", "servers"},
	{"server-config", "server.config", "Server config", "servers"},
	{"server-clients", "client.list", "Clients, as the box reports them", "clients"},
	{"client-config", "client.config", "Client .conf", "clients"},
	{"client-config-both", "client.configboth", "Both .conf files", "clients"},
	{"client-link", "client.link", "vpn:// link", "clients"},
	{"all-clients", "clients.all", "Every client on the box", "clients"},
	{"traffic", "traffic", "Traffic", "traffic"},
	{"system-status", "system.status", "System status", "diagnostics"},
	{"diagnostics", "system.diagnostics", "Diagnostics", "diagnostics"},
}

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
	Name   string
	Label  string
	Key    string
	Scope  string
	State  string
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
	// Sid and Cid are the target the Refresh form must send back, empty for a
	// read that has none.
	Sid, Cid string
}

// readResultOf builds the card for one read: the newest command under its label,
// decoded and prettified, or the empty state that offers to ask.
func (s *Server) readResultOf(row store.Installation, view readView, sid, cid string, now float64) readResult {
	key := readKey(view.Name, sid, cid)
	out := readResult{Name: view.Name, Label: view.Label, Key: key, Scope: view.Scope, Sid: sid, Cid: cid}
	cmd, ok := s.store.LatestByLabel(row.ID, key)
	if !ok {
		return out
	}
	out.State = cmd.State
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
	out.Text = prettyBody(raw)
	out.HTML = template.HTML(escapeBody(out.Text)) // escaped first, then marked safe
	out.Fresh = true
	return out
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
	back := formString(c, "back")
	if !strings.HasPrefix(back, "/") || strings.HasPrefix(back, "//") {
		back = "/installations/" + row.ID
	}
	// The section the operator was in travels with the redirect, so the page's
	// own auto-reload comes back to it rather than to the top.
	if at := formString(c, "at"); at != "" {
		back += "?at=" + url.QueryEscape(at)
	}
	return c.Redirect().Status(fiber.StatusSeeOther).To(back)
}

// escapeBody makes a body safe for a <pre> without touching its quotes: a
// config, a link and a JSON answer are read by a person, and &#34; around every
// key would be noise. The three characters that can open a tag are the three
// that matter, and & is replaced first so the others are not double-escaped.
var bodyEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

func escapeBody(text string) string { return bodyEscaper.Replace(text) }
