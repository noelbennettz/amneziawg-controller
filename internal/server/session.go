package server

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gofiber/fiber/v3"
)

// Cookie names. The session payload is the user and an expiry; there is no
// server-side session table, so a restart keeps operators logged in and losing
// secret.key logs them out.
const (
	sessionCookie = "awgc_session"
	csrfCookie    = "awgc_csrf"
)

// issueSession writes the signed session cookie.
func (s *Server) issueSession(c fiber.Ctx, user string) {
	expiry := time.Now().Add(s.cfg.SessionTTL).Unix()
	payload := user + "|" + strconv.FormatInt(expiry, 10)
	c.Cookie(&fiber.Cookie{
		Name:     sessionCookie,
		Value:    s.sign(payload),
		Path:     "/",
		MaxAge:   int(s.cfg.SessionTTL.Seconds()),
		HTTPOnly: true,
		Secure:   s.secure(c),
		SameSite: "Lax",
	})
}

// sessionUser returns the logged-in operator, if the cookie is ours and current.
func (s *Server) sessionUser(c fiber.Ctx) (string, bool) {
	value := c.Cookies(sessionCookie)
	if value == "" {
		return "", false
	}
	payload, ok := s.unsign(value)
	if !ok {
		return "", false
	}
	user, expiryText, ok := strings.Cut(payload, "|")
	if !ok {
		return "", false
	}
	expiry, err := strconv.ParseInt(expiryText, 10, 64)
	if err != nil || time.Now().Unix() > expiry {
		return "", false
	}
	if subtle.ConstantTimeCompare([]byte(user), []byte(s.userName())) != 1 {
		return "", false
	}
	return user, true
}

func (s *Server) clearSession(c fiber.Ctx) {
	c.ClearCookie(sessionCookie, csrfCookie)
}

// sign returns base64(payload).base64(hmac). The comparison on the way back is
// constant time, so a forged cookie leaks nothing about the key.
func (s *Server) sign(payload string) string {
	mac := hmac.New(sha256.New, s.cfg.SessionKey)
	mac.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString([]byte(payload)) + "." +
		base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (s *Server) unsign(value string) (string, bool) {
	encoded, signature, ok := strings.Cut(value, ".")
	if !ok {
		return "", false
	}
	payload, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return "", false
	}
	want, err := base64.RawURLEncoding.DecodeString(signature)
	if err != nil {
		return "", false
	}
	mac := hmac.New(sha256.New, s.cfg.SessionKey)
	mac.Write(payload)
	if !hmac.Equal(mac.Sum(nil), want) {
		return "", false
	}
	return string(payload), true
}

// csrfToken reads the double-submit cookie, creating it when this is the first
// page a browser sees. The value never reaches a log.
func (s *Server) csrfToken(c fiber.Ctx) string {
	if token := c.Cookies(csrfCookie); token != "" {
		return token
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return ""
	}
	token := base64.RawURLEncoding.EncodeToString(buf)
	c.Cookie(&fiber.Cookie{
		Name:     csrfCookie,
		Value:    token,
		Path:     "/",
		HTTPOnly: true,
		Secure:   s.secure(c),
		SameSite: "Strict",
	})
	return token
}

// checkCSRF is the guard on every state-changing form. The beat is exempt: it
// carries no cookie and needs none.
func (s *Server) checkCSRF(c fiber.Ctx) error {
	want := c.Cookies(csrfCookie)
	got := c.FormValue("csrf")
	if want == "" || got == "" || subtle.ConstantTimeCompare([]byte(want), []byte(got)) != 1 {
		return fail(fiber.StatusForbidden, "that form was not sent by this panel; reload the page and try again")
	}
	return nil
}

// limiter is a per-source failure budget for the login form: five wrong
// passwords from one address inside the window block that address until the
// window passes.
type limiter struct {
	mu      sync.Mutex
	fails   int
	window  time.Duration
	entries map[string]*budget
	now     func() time.Time
}

type budget struct {
	count int
	until time.Time
}

func newLimiter(fails int, window time.Duration) *limiter {
	return &limiter{fails: fails, window: window, entries: map[string]*budget{}, now: time.Now}
}

// allowed reports whether this address may try a password now.
func (l *limiter) allowed(source string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	entry, ok := l.entries[source]
	if !ok {
		return true
	}
	return l.now().After(entry.until) || entry.count < l.fails
}

// failed records one wrong password.
func (l *limiter) failed(source string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.entries) > 10000 {
		// A coarse bound: a botnet with ten thousand addresses is past what
		// this budget can do, and the map must not grow without one.
		l.entries = map[string]*budget{}
	}
	entry, ok := l.entries[source]
	if !ok || l.now().After(entry.until) {
		entry = &budget{}
		l.entries[source] = entry
	}
	entry.count++
	entry.until = l.now().Add(l.window)
}

// succeeded forgets an address's failures.
func (l *limiter) succeeded(source string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.entries, source)
}
