package server

import (
	"fmt"
	"html"
	"html/template"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"

	"amneziawg-controller/internal/store"
)

// refreshSeconds is how long a page waits before reloading itself. Long enough
// not to flicker while an operator reads, short enough that a beat is never
// missed twice.
const refreshSeconds = 4

// refreshWindow is how long a page keeps reloading itself. Long enough for a beat
// or two, short enough that an unanswered command stops the page from moving.
const refreshWindow = 60

// refreshFor makes a page reload itself while work is in flight. A read is
// answered on the box's next beat, so an operator who pressed "Get .conf" would
// otherwise have to guess when to press reload - and guessing is not something a
// panel for a small team should ask of anybody.
//
// The anchor travels in ?at=, which a read's form carries, so a reload lands on
// the section the operator was looking at rather than at the top of the page.
func (s *Server) refreshFor(c fiber.Ctx, data *view, row store.Installation) {
	at := strings.Clone(c.Query("at"))
	data.Section = at

	pending := 0.0
	for _, cmd := range s.store.Commands(row.ID) {
		if cmd.State != store.StatePending && cmd.State != store.StateOffered {
			continue
		}
		if pending == 0 || cmd.CreatedAt < pending {
			pending = cmd.CreatedAt
		}
	}
	if pending == 0 {
		return
	}
	// A box that is off keeps its queue for as long as a command lives, which is
	// up to fifteen minutes. Reloading for that whole time would make the page
	// unusable for the operator sitting in front of it, so the self-reload is
	// for the first minute only: by then either the answer is here or the box is
	// not answering, and then the page holds still and says so.
	if age := float64(time.Now().Unix()) - pending; age > refreshWindow {
		return
	}
	url := c.OriginalURL()
	if at != "" {
		url += "#" + at
	}
	// The value is built here rather than in the template: html/template treats
	// a meta content attribute as a URL context and rejects the two branches.
	// Every part is constrained - a constant, an int, and the page's own URL
	// with its query escaped.
	data.Refresh = template.HTMLAttr(fmt.Sprintf(`http-equiv="refresh" content="%d; url=%s"`, refreshSeconds, html.EscapeString(url)))
}
