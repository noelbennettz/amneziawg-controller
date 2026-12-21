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

	"amneziawg-controller/internal/accounts"
)

// Cookie names. The session payload is the user and an expiry; there is no
// server-side session table, so a restart keeps operators logged in and losing
// secret.key logs them out.
const (
	sessionCookie = "awgc_session"
	csrfCookie    = "awgc_csrf"
)

// principalLocalKey is where the authorization middleware leaves the signed-in
// account for handlers and templates to read.
const principalLocalKey = "auth.principal"

// sessionV2 prefixes a managed account's session payload. The built-in
// operator keeps the historical user|expiry shape so cookies issued before
// accounts existed still verify.
const sessionV2 = "v2|"

// issueSession writes the signed session cookie for the authenticated
// principal. The built-in operator keeps the legacy payload; a managed
// account's payload carries its encoded username, expiry, session version and
// account id, so an edit, disable, delete or recreated username cannot inherit
// an old cookie.
func (s *Server) issueSession(c fiber.Ctx, principal accounts.Principal) {
	expiry := strconv.FormatInt(time.Now().Add(s.cfg.SessionTTL).Unix(), 10)
	payload := principal.Username + "|" + expiry
	if !principal.Builtin {
		payload = sessionV2 +
			base64.RawURLEncoding.EncodeToString([]byte(principal.Username)) + "|" +
			expiry + "|" + strconv.FormatUint(principal.SessionVersion, 10) + "|" + principal.UserID
	}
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

// sessionPrincipal reads the session cookie without requiring the
// authorization middleware. Public pages (login, setup, logout) use it to ask
// whether a browser is already signed in; everything else reads the principal
// the middleware attached.
func (s *Server) sessionPrincipal(c fiber.Ctx) (accounts.Principal, bool) {
	value := c.Cookies(sessionCookie)
	if value == "" {
		return accounts.Principal{}, false
	}
	payload, ok := s.unsign(value)
	if !ok {
		return accounts.Principal{}, false
	}
	if strings.HasPrefix(payload, sessionV2) {
		parts := strings.Split(payload, "|")
		if len(parts) == 5 {
			nameBytes, nameErr := base64.RawURLEncoding.DecodeString(parts[1])
			expiry, expiryErr := strconv.ParseInt(parts[2], 10, 64)
			version, versionErr := strconv.ParseUint(parts[3], 10, 64)
			if nameErr == nil && expiryErr == nil && versionErr == nil {
				if time.Now().Unix() > expiry {
					return accounts.Principal{}, false
				}
				account, ok := s.store.AccountByName(string(nameBytes))
				if !ok || account.ID != parts[4] || account.Disabled || account.SessionVersion != version {
					return accounts.Principal{}, false
				}
				return account.Principal(), true
			}
		}
		// A built-in operator whose own name starts with "v2|" keeps the
		// legacy payload and falls through below.
	}

	user, expiryText, ok := strings.Cut(payload, "|")
	if !ok {
		return accounts.Principal{}, false
	}
	expiry, err := strconv.ParseInt(expiryText, 10, 64)
	if err != nil || time.Now().Unix() > expiry {
		return accounts.Principal{}, false
	}
	if subtle.ConstantTimeCompare([]byte(user), []byte(s.userName())) != 1 {
		return accounts.Principal{}, false
	}
	return accounts.BuiltinPrincipal(user), true
}

// principal returns the account the authorization middleware attached. Every
// guarded handler runs after it; public pages call sessionPrincipal instead.
func (s *Server) principal(c fiber.Ctx) (accounts.Principal, bool) {
	p, ok := c.Locals(principalLocalKey).(accounts.Principal)
	return p, ok
}

// actor is who an audit event or a queued command should name.
func (s *Server) actor(c fiber.Ctx) string {
	if p, ok := s.principal(c); ok {
		return p.Username
	}
	return s.userName()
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
