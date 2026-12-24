package server

import (
	"strings"

	"github.com/gofiber/fiber/v3"
)

// The panel is drawn in one of two schemes, and the switch in the top bar is a
// form rather than a script: the cookie is read while the page is rendered, so
// the first paint is already the scheme the operator left it in. A browser with
// no cookie gets the dark one, which is the installation panel's default too.
const (
	themeCookie = "awgc_theme"
	themeDark   = "dark"
	themeLight  = "light"
)

// themeOf is the scheme this request is drawn in.
func (s *Server) themeOf(c fiber.Ctx) string {
	if c.Cookies(themeCookie) == themeLight {
		return themeLight
	}
	return themeDark
}

// themeColor is the value the browser paints its own chrome with: the page
// colour of the scheme, which is what keeps the strip above a phone's viewport
// from flashing the other one.
func themeColor(theme string) string {
	if theme == themeLight {
		return "#fafafa"
	}
	return "#09090b"
}

// toggleTheme flips the cookie and returns the operator to the page the switch
// was on. It is a POST because it changes stored state, so it carries the CSRF
// token like every other form.
func (s *Server) toggleTheme(c fiber.Ctx) error {
	if err := s.checkCSRF(c); err != nil {
		return err
	}
	next := themeDark
	if s.themeOf(c) == themeDark {
		next = themeLight
	}
	c.Cookie(&fiber.Cookie{
		Name:     themeCookie,
		Value:    next,
		Path:     "/",
		MaxAge:   365 * 24 * 3600,
		HTTPOnly: true,
		Secure:   s.secure(c),
		SameSite: "Lax",
	})
	return c.Redirect().Status(fiber.StatusSeeOther).To(safeBack(formString(c, "back"), "/"))
}

// safeBack keeps a return path on this site. A form that carries its own
// destination is a redirect an attacker would otherwise get to choose: an
// absolute URL, a protocol-relative one or a control character a browser strips
// to one leaves the panel entirely.
func safeBack(raw, fallback string) string {
	if !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") || strings.Contains(raw, "\\") {
		return fallback
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < 0x20 || raw[i] == 0x7f {
			return fallback
		}
	}
	return raw
}
