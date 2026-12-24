package server

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"

	"amneziawg-controller/internal/contract"
)

// App returns the fiber application with every route and the middleware that
// applies to all of them.
func (s *Server) App() *fiber.App {
	app := fiber.New(fiber.Config{
		AppName:     "awg-controller",
		BodyLimit:   contract.BodyLimit,
		ReadTimeout: 30 * time.Second,
		// No write timeout: a beat is deliberately held, and the registry's own
		// cap is what bounds it.
		WriteTimeout: 0,
		ErrorHandler: s.errorHandler,
	})

	// The headers every answer carries. There is no inline script anywhere in
	// this service, so script-src is 'none' - a per-response nonce would allow
	// strictly more than this does.
	app.Use(func(c fiber.Ctx) error {
		c.Set("X-Frame-Options", "DENY")
		c.Set("X-Content-Type-Options", "nosniff")
		c.Set("Referrer-Policy", "no-referrer")
		c.Set("Content-Security-Policy",
			"default-src 'none'; style-src 'self'; img-src 'self' data:; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
		// Authenticated pages and config downloads carry addresses and tunnel
		// configs; the static assets override this with their own cache rule.
		c.Set("Cache-Control", "no-store")
		if s.secure(c) {
			c.Set("Strict-Transport-Security", "max-age=31536000")
		}
		// A panel with no operator password is closed except for its health,
		// the setup page and the route an installation enrols on. A navigation
		// goes to the page that finishes the first run; a request for data is
		// told what is missing.
		if s.pendingSetup() && !setupAllowed(c.Path()) {
			if strings.HasPrefix(c.Path(), "/api/") || c.Path() == "/mcp" {
				return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
					"error": "the panel has no operator password yet: open " + setupPath + " with the token printed at startup",
				})
			}
			return c.Redirect().Status(fiber.StatusSeeOther).To(setupPath)
		}
		return c.Next()
	})
	// Every route past the first-run gate is authenticated and authorized here
	// before its handler runs. Public routes (health, static files, sign-in,
	// sign-out, theme, first run, enrolment) are skipped inside; a handler
	// never repeats the permission decision.
	app.Use(s.authorize)

	app.Get("/status", s.status)
	app.Get("/static/app.css", s.stylesheet)
	app.Get("/static/icon.svg", s.icon)

	app.Get(setupPath, s.showSetup)
	app.Post(setupPath, s.submitSetup)

	app.Get("/login", s.loginPage)
	app.Post("/login", s.loginSubmit)
	app.Post("/logout", s.logout)
	app.Post("/theme", s.toggleTheme)

	// The one route an installation reaches. It is not unauthenticated: it
	// carries a credential, and it is the only route without a session.
	app.Post("/api/register", s.register)

	app.Get("/", s.fleetPage)
	// One installation is five pages, and one server is five more: a link can
	// point at "the activity of edge-1", and the screen shows one thing at a
	// time. The first section owns the bare path.
	for _, section := range installationSections {
		path := "/installations/:id"
		if section != "summary" {
			path += "/" + section
		}
		app.Get(path, s.installationPage(section))
	}
	for _, section := range serverSections {
		path := "/installations/:id/servers/:sid"
		if section != "summary" {
			path += "/" + section
		}
		app.Get(path, s.serverPage(section))
	}
	// Old links to the former Advanced section land on Diagnostics.
	app.Get("/installations/:id/advanced", s.legacyAdvanced)
	app.Get("/installations/:id/servers/:sid/advanced", s.legacyAdvanced)
	app.Get("/keys", s.keysPage)
	app.Get("/events", s.eventsPage)
	app.Get("/commands/:id/body", s.commandBody)

	// Accounts: super administrators manage the table; every managed account
	// can change its own password.
	app.Get("/users", s.usersPage)
	app.Post("/users", s.createUser)
	app.Post("/users/:id", s.updateUser)
	app.Post("/users/:id/delete", s.deleteUser)
	app.Get("/account", s.accountPage)
	app.Post("/account/password", s.changeOwnPassword)

	// Every JSON API route is registered from the single table in
	// api_routes.go: the same table drives authorization and the MCP tools.
	for _, route := range apiRoutes() {
		route := route
		app.Add([]string{route.Method}, route.Pattern, func(c fiber.Ctx) error {
			return route.Handler(s, c)
		})
	}
	app.Post("/mcp", s.apiMCP)
	app.Get("/mcp", s.mcpMethodNotAllowed)
	app.Delete("/mcp", s.mcpMethodNotAllowed)

	// Every action the installation's own API allows, as a form. One route per
	// area, the form names the operation: adding a route to the allow list is a
	// change to contract.Ops and nothing else.
	app.Post("/installations/:id/fetch", s.fetchRead)
	app.Post("/installations/:id/servers", s.createServer)
	app.Post("/installations/:id/servers/import", s.importServer)
	app.Post("/installations/:id/servers/:sid/clients", s.addClient)
	app.Post("/installations/:id/servers/:sid/clients/:cid/:action", s.clientAction)
	app.Post("/installations/:id/servers/:sid/:action", s.serverAction)

	app.Post("/installations/:id/rename", s.renameInstallation)
	app.Post("/installations/:id/rotate", s.rotateInstallation)
	app.Post("/installations/:id/delete", s.deleteInstallation)
	app.Post("/keys/new", s.issueKeys)
	app.Post("/keys/:id/revoke", s.revokeKey)

	return app
}

// errorHandler maps one place of failure to one status code. A handler never
// picks a status for something it did not decide on.
func (s *Server) errorHandler(c fiber.Ctx, err error) error {
	status := fiber.StatusInternalServerError
	var httpErr *httpError
	if errors.As(err, &httpErr) {
		status = httpErr.status
	}
	var fiberErr *fiber.Error
	if status == fiber.StatusInternalServerError && errors.As(err, &fiberErr) {
		status = fiberErr.Code
	}
	if status == fiber.StatusInternalServerError {
		// An unexpected failure is logged in full and answered without its
		// text: it may quote a body or an address.
		log.Printf("%s %s: %v", c.Method(), c.Path(), err)
	}

	if c.Path() == "/api/register" {
		return c.Status(status).JSON(fiber.Map{"error": http.StatusText(status)})
	}
	if strings.HasPrefix(c.Path(), "/api/") || c.Path() == "/mcp" {
		message := http.StatusText(status)
		if httpErr != nil {
			message = httpErr.msg
		}
		return c.Status(status).JSON(fiber.Map{"error": message})
	}
	data := s.baseView(c)
	data.Title = http.StatusText(status)
	data.Content = "error"
	data.Error = fmt.Sprintf("%d %s", status, http.StatusText(status))
	if httpErr != nil {
		data.Flash = httpErr.msg
	}
	return c.Status(status).Type("html").SendString(s.render(data))
}

// httpError is a failure a handler decided on: the status is chosen at the
// place that knows why, and the message is shown to the operator.
type httpError struct {
	status int
	msg    string
}

func (e *httpError) Error() string { return e.msg }

func fail(status int, format string, args ...any) error {
	return &httpError{status: status, msg: fmt.Sprintf(format, args...)}
}

// secure reports whether the answer travels over TLS, in-process or through a
// proxy that says so.
func (s *Server) secure(c fiber.Ctx) bool {
	if s.cfg.SecureCookies {
		return true
	}
	if s.cfg.TrustProxy {
		return strings.EqualFold(lastForwardedValue(c.Get("X-Forwarded-Proto")), "https")
	}
	return c.Protocol() == "https"
}

// clientIP is the address a throttle counts and an event names. It is the peer
// address unless a proxy in front is trusted, in which case the last forwarded
// hop is - the value the trusted proxy appended, not a client-supplied leftmost
// entry - otherwise every installation looks like the proxy and the throttle
// becomes a way to evade itself.
//
// The result is cloned: fiber and fasthttp hand out strings that alias the
// connection's buffer, and an address stored in a row or an event must own its
// bytes.
func (s *Server) clientIP(c fiber.Ctx) string {
	if s.cfg.TrustProxy {
		if forwarded := lastForwardedValue(c.Get("X-Forwarded-For")); forwarded != "" {
			return boundClientIP(forwarded)
		}
	}
	return boundClientIP(c.IP())
}

// lastForwardedValue takes the rightmost non-empty hop. A proxy appends the
// address it saw, so the last entry is the one it vouches for; the leftmost
// entries can be supplied by the client.
func lastForwardedValue(header string) string {
	parts := strings.Split(header, ",")
	for i := len(parts) - 1; i >= 0; i-- {
		if value := strings.TrimSpace(parts[i]); value != "" {
			return value
		}
	}
	return ""
}

// boundClientIP keeps a forwarded or peer address to a sane length: a spoofed
// X-Forwarded-For must not be able to make event rows or limiter keys huge.
func boundClientIP(ip string) string {
	ip = strings.Clone(ip)
	if len(ip) > 64 {
		ip = ip[:64]
	}
	return ip
}
