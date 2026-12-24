package server

import (
	"crypto/subtle"
	"errors"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"

	"amneziawg-controller/internal/accounts"
	"amneziawg-controller/internal/contract"
	"amneziawg-controller/internal/store"
)

// contractAPIVersion is what /status reports: the revision of the wire this
// build speaks.
const contractAPIVersion = contract.APIVersion

// status is the health check and the one endpoint that answers without a
// session. It names counts and never a credential.
func (s *Server) status(c fiber.Ctx) error {
	rows := s.store.Installations()
	live := 0
	for _, row := range rows {
		if staleness, _ := store.Staleness(row, float64(time.Now().Unix())); staleness == "live" {
			live++
		}
	}
	return c.JSON(fiber.Map{
		"status":         "ok",
		"version":        s.cfg.Version,
		"commit":         s.cfg.Commit,
		"build_time":     s.cfg.BuildTime,
		"uptime_seconds": time.Since(s.started).Seconds(),
		"installations":  len(rows),
		"live":           live,
		"waiting":        s.reg.Count(),
		"api_version":    contractAPIVersion,
		"server_time":    time.Now().Unix(),
	})
}

// stylesheet and icon are the two static files. They are routes rather than a
// directory, so the whole of the panel's front end is embedded with no build
// step and nothing to list.
func (s *Server) stylesheet(c fiber.Ctx) error {
	return s.staticFile(c, "views/app.css", "text/css; charset=utf-8")
}

func (s *Server) icon(c fiber.Ctx) error {
	return s.staticFile(c, "views/icon.svg", "image/svg+xml")
}

func (s *Server) staticFile(c fiber.Ctx, name, contentType string) error {
	body, err := viewFS.ReadFile(name)
	if err != nil {
		return fail(fiber.StatusNotFound, "not found")
	}
	c.Set("Cache-Control", "public, max-age=3600")
	// Set rather than Type: Type resolves an extension through the mime table, and
	// a full type such as image/svg+xml falls through it to octet-stream.
	c.Set("Content-Type", contentType)
	return c.Send(body)
}

// loginPage is the way in.
func (s *Server) loginPage(c fiber.Ctx) error {
	if s.pendingSetup() {
		// There is no password to log in with yet: the first-run page is the
		// only thing that can finish this installation.
		return c.Redirect().Status(fiber.StatusSeeOther).To(setupPath)
	}
	if _, ok := s.sessionPrincipal(c); ok {
		return c.Redirect().Status(fiber.StatusSeeOther).To("/")
	}
	data := s.baseView(c)
	data.Title = s.text(data.Lang, "Sign in")
	data.Content = "login"
	if c.Query("changed") == "1" {
		data.Flash = s.text(data.Lang, "Password changed. Sign in again with the new password.")
	}
	return c.Type("html").SendString(s.render(data))
}

// loginSubmit checks one password. The answer is the same whether the user name
// or the password was wrong, and the budget is per source address.
func (s *Server) loginSubmit(c fiber.Ctx) error {
	source := s.clientIP(c)
	if err := s.checkCSRF(c); err != nil {
		return err
	}
	data := s.baseView(c)
	data.Title = "Sign in"
	data.Content = "login"
	user := strings.Clone(c.FormValue("user"))
	budget := loginBudgetKey(source, user)
	sourceBudget := sourceBudgetKey(source)

	if !s.limiter.allowed(budget) || !s.sourceLimiter.allowed(sourceBudget) {
		s.throttledEvent(source, store.Event{Kind: store.EventLoginFailed, IP: source, Detail: "blocked by the login budget"})
		data.Error = "Too many attempts from this address. Try again later."
		return c.Status(fiber.StatusTooManyRequests).Type("html").SendString(s.render(data))
	}

	principal, ok := s.verifyLogin(user, c.FormValue("password"))
	if !ok {
		s.limiter.failed(budget)
		s.sourceLimiter.failed(sourceBudget)
		s.throttledEvent(source, store.Event{Kind: store.EventLoginFailed, IP: source})
		data.Error = "Wrong user name or password."
		return c.Status(fiber.StatusUnauthorized).Type("html").SendString(s.render(data))
	}

	s.limiter.succeeded(budget)
	s.issueSession(c, principal)
	s.store.AddEvent(store.Event{Kind: store.EventLogin, Actor: principal.Username, IP: source})
	return c.Redirect().Status(fiber.StatusSeeOther).To("/")
}

// logout drops the cookie and advances the account's session version, so a
// copied cookie stops verifying everywhere.
func (s *Server) logout(c fiber.Ctx) error {
	if err := s.checkCSRF(c); err != nil {
		return err
	}
	if principal, ok := s.sessionPrincipal(c); ok {
		if principal.Builtin {
			s.store.EndOperatorSessions()
		} else if _, err := s.store.UpdateAccount(principal.UserID, store.AccountUpdate{}, principal.Username); err != nil && !errors.Is(err, accounts.ErrNotFound) {
			return err
		}
	}
	s.clearSession(c)
	return c.Redirect().Status(fiber.StatusSeeOther).To("/login")
}

// subtleEqual compares two strings in constant time.
func subtleEqual(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// sanitiseFilename keeps a download name to characters a header may carry.
func sanitiseFilename(name string) string {
	out := make([]rune, 0, len(name))
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			out = append(out, r)
		default:
			out = append(out, '_')
		}
	}
	if len(out) == 0 {
		return "download"
	}
	return string(out)
}
