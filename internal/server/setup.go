package server

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"

	"amneziawg-controller/internal/store"
)

// The first-run page: the model is the installation's. A panel with no operator
// password answers nothing but its health, the files this page needs and the
// page itself, and the only way in is a token minted at startup, printed once
// and good for an hour. A password invented by a server and written to a log
// would be a working credential in a log that outlives the container.
const setupPath = "/setup"

// MinPasswordLength is the floor for a password a person types: on this page,
// and for CONTROLLER_PASSWORD, which is checked where it is read.
const MinPasswordLength = 12

// setupTokenTTL is how long the printed link stays usable. It is measured from
// the moment it is printed, and every start prints a new one: an expired token
// costs a restart rather than a lockout, and a restart is what an operator who
// lost the link was going to do anyway.
const setupTokenTTL = time.Hour

// pendingSetup is the state the gate, the login page and the setup page ask.
func (s *Server) pendingSetup() bool { return s.store.SetupPending() }

// setupTokenValid reports whether token is the one in force and inside its
// window. Only the digest is on the volume, so a copy of state.json is not a way
// in.
func (s *Server) setupTokenValid(token string) bool {
	operator := s.store.Operator()
	if token == "" || operator.SetupTokenHash == "" {
		return false
	}
	if float64(time.Now().Unix()) > operator.SetupExpires {
		return false
	}
	sum := sha256.Sum256([]byte(token))
	return subtle.ConstantTimeCompare([]byte(hex.EncodeToString(sum[:])), []byte(operator.SetupTokenHash)) == 1
}

// setupAllowed is what a panel with no password still answers: its health, the
// stylesheet and icon the page needs, the page itself - and the one route an
// installation uses. A box enrols into a panel whose operator has not finished
// the first run; that route carries a credential of its own and nothing that
// belongs to the operator.
func setupAllowed(path string) bool {
	switch path {
	case "/status", setupPath, "/static/app.css", "/static/icon.svg", "/favicon.ico", "/api/register":
		return true
	}
	return false
}

// showSetup serves the first-run page. A token that does not verify - missing,
// mistyped, from an earlier start, or past its window - is not a 500: the page
// says where the current one is.
func (s *Server) showSetup(c fiber.Ctx) error {
	if !s.pendingSetup() {
		return c.Redirect().Status(fiber.StatusSeeOther).To("/login")
	}
	data := s.setupView(c)
	token := c.Query("token")
	if !s.setupTokenValid(token) {
		data.SetupExpired = true
		return c.Status(fiber.StatusForbidden).Type("html").SendString(s.render(data))
	}
	data.SetupToken = token
	return c.Type("html").SendString(s.render(data))
}

// submitSetup stores the password the operator chose, with the name beside it
// when nobody configured one, and closes the window. The token is checked again
// here: the form carries it, so the page cannot be posted without one, and a
// token that expires while the form is open stops working.
//
// It is the one write reachable without a session, so a wrong token counts
// against the address exactly as a wrong password does.
func (s *Server) submitSetup(c fiber.Ctx) error {
	if !s.pendingSetup() {
		return c.Redirect().Status(fiber.StatusSeeOther).To("/login")
	}
	source := s.clientIP(c)
	data := s.setupView(c)

	if !s.limiter.allowed(source) {
		s.store.AddEvent(store.Event{Kind: store.EventLoginFailed, IP: source, Detail: "setup blocked by the login budget"})
		data.SetupProblem = s.text(data.Lang, "Too many failed attempts. Try again later.")
		return c.Status(fiber.StatusTooManyRequests).Type("html").SendString(s.render(data))
	}
	if err := s.checkCSRF(c); err != nil {
		data.SetupExpired = true
		return c.Status(fiber.StatusForbidden).Type("html").SendString(s.render(data))
	}

	token := c.FormValue("token")
	if !s.setupTokenValid(token) {
		s.limiter.failed(source)
		s.store.AddEvent(store.Event{Kind: store.EventLoginFailed, IP: source, Detail: "setup token refused"})
		data.SetupExpired = true
		return c.Status(fiber.StatusForbidden).Type("html").SendString(s.render(data))
	}
	data.SetupToken = token

	name := s.cfg.User
	if data.ChooseUser {
		// What was typed comes back with the form: the name is half of the
		// credential being created, and retyping it after a password typo is
		// a wasted step.
		typed := strings.Clone(strings.TrimSpace(c.FormValue("user")))
		data.SetupName = typed
		if err := validOperatorName(typed); err != nil {
			data.SetupProblem = s.text(data.Lang, "Use 1 to 64 characters, with no spaces or colon.")
			return c.Status(fiber.StatusBadRequest).Type("html").SendString(s.render(data))
		}
		name = typed
	}

	password := strings.Clone(c.FormValue("password"))
	switch {
	case len(password) < MinPasswordLength:
		data.SetupProblem = s.text(data.Lang, "Use at least 12 characters.")
		return c.Status(fiber.StatusBadRequest).Type("html").SendString(s.render(data))
	case strings.EqualFold(password, "changeme"):
		data.SetupProblem = s.text(data.Lang, "A password of changeme is refused: choose another one.")
		return c.Status(fiber.StatusBadRequest).Type("html").SendString(s.render(data))
	case password != c.FormValue("confirm"):
		data.SetupProblem = s.text(data.Lang, "The two entries do not match.")
		return c.Status(fiber.StatusBadRequest).Type("html").SendString(s.render(data))
	}

	hash, err := HashPassword(password)
	if err != nil {
		return err
	}
	s.store.CompleteSetup(name, hash)
	s.limiter.succeeded(source)
	s.store.AddEvent(store.Event{Kind: store.EventSetup, Actor: name, IP: source})
	return c.Redirect().Status(fiber.StatusSeeOther).To("/login")
}

// setupView is the page's data in the language of the request. The token and the
// CSRF cookie are the handler's to fill in.
func (s *Server) setupView(c fiber.Ctx) view {
	data := s.baseView(c)
	data.Title = s.text(data.Lang, "First start")
	data.Content = "setup"
	// The name is this page's to set only when nobody configured one: with
	// CONTROLLER_USER in the environment the field is not offered, and what
	// arrives instead is ignored.
	data.ChooseUser = s.cfg.User == ""
	return data
}

// validOperatorName checks a name typed on the first-run page: 1 to 64
// characters, no spaces, no colon. The colon separates the session payload and
// the space is what a copy-paste adds.
func validOperatorName(name string) error {
	switch {
	case name == "":
		return fail(fiber.StatusBadRequest, "a name is required")
	case len(name) > 64:
		return fail(fiber.StatusBadRequest, "a name is at most 64 characters")
	case strings.ContainsAny(name, " :"):
		return fail(fiber.StatusBadRequest, "a name carries no spaces or colon")
	}
	return nil
}
