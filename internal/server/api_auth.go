package server

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"

	"amneziawg-controller/internal/accounts"
	"amneziawg-controller/internal/store"
)

const csrfHeader = "X-CSRF-Token"

// basicCacheEntry is a recently verified Basic credential. A managed account
// edit bumps SessionVersion, so a cached principal stops matching immediately;
// the built-in operator's password is fixed for the process lifetime.
type basicCacheEntry struct {
	principal accounts.Principal
	expires   time.Time
}

const basicCacheTTL = 2 * time.Minute

func basicCredentials(header string) (user, pass string, ok bool) {
	if len(header) > 8192 {
		return "", "", false
	}
	parts := strings.SplitN(strings.TrimSpace(header), " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Basic") {
		return "", "", false
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(parts[1]))
	if err != nil {
		return "", "", false
	}
	user, pass, ok = strings.Cut(string(raw), ":")
	return user, pass, ok
}

func basicCacheKey(user, pass string) string {
	sum := sha256.Sum256([]byte(user + "\x00" + pass))
	return hex.EncodeToString(sum[:])
}

func (s *Server) cachedBasicPrincipal(key string) (accounts.Principal, bool) {
	s.basicMu.Lock()
	entry, ok := s.basicCache[key]
	s.basicMu.Unlock()
	if !ok || time.Now().After(entry.expires) {
		return accounts.Principal{}, false
	}
	p := entry.principal
	if p.Builtin {
		operator := s.store.Operator()
		if !strings.EqualFold(p.Username, s.userName()) || p.SessionVersion != operator.SessionVersion {
			return accounts.Principal{}, false
		}
		return p, true
	}
	user, ok := s.store.Account(p.UserID)
	if !ok || user.Disabled || user.SessionVersion != p.SessionVersion {
		return accounts.Principal{}, false
	}
	return user.Principal(), true
}

func (s *Server) cacheBasicPrincipal(key string, p accounts.Principal) {
	s.basicMu.Lock()
	defer s.basicMu.Unlock()
	if len(s.basicCache) > 256 {
		s.basicCache = map[string]basicCacheEntry{}
	}
	s.basicCache[key] = basicCacheEntry{principal: p, expires: time.Now().Add(basicCacheTTL)}
}

// basicPrincipal verifies an Authorization: Basic header against the built-in
// operator or a managed account. The per-source login budget applies; the
// credential cache only stores a hash of the presented pair.
func (s *Server) basicPrincipal(c fiber.Ctx) (accounts.Principal, error) {
	user, pass, ok := basicCredentials(c.Get(fiber.HeaderAuthorization))
	if !ok {
		return accounts.Principal{}, fail(fiber.StatusUnauthorized, "authentication required")
	}
	key := basicCacheKey(user, pass)
	if principal, ok := s.cachedBasicPrincipal(key); ok {
		return principal, nil
	}
	source := s.clientIP(c)
	budget := loginBudgetKey(source, user)
	sourceBudget := sourceBudgetKey(source)
	if !s.limiter.allowed(budget) || !s.sourceLimiter.allowed(sourceBudget) {
		return accounts.Principal{}, fail(fiber.StatusUnauthorized, "authentication required")
	}
	principal, ok := s.verifyLogin(user, pass)
	if !ok {
		s.limiter.failed(budget)
		s.sourceLimiter.failed(sourceBudget)
		s.throttledEvent(source, store.Event{Kind: store.EventLoginFailed, IP: source})
		return accounts.Principal{}, fail(fiber.StatusUnauthorized, "authentication required")
	}
	s.limiter.succeeded(budget)
	s.cacheBasicPrincipal(key, principal)
	return principal, nil
}

// authorizeAPI authenticates an API or MCP request: an Authorization: Basic
// header (CSRF-exempt) or the session cookie, whose non-GET requests must also
// echo the CSRF cookie in X-CSRF-Token. It then applies the centralized route
// table's access rule. /mcp lets any authenticated account in; each tool checks
// its own route permission inside the tool call, like the installation panel.
func (s *Server) authorizeAPI(c fiber.Ctx) error {
	var principal accounts.Principal
	viaBasic := false
	if c.Get(fiber.HeaderAuthorization) != "" {
		p, err := s.basicPrincipal(c)
		if err != nil {
			return err
		}
		principal = p
		viaBasic = true
	} else if p, ok := s.sessionPrincipal(c); ok {
		principal = p
	} else {
		return fail(fiber.StatusUnauthorized, "authentication required")
	}
	c.Locals(principalLocalKey, principal)

	if !viaBasic {
		switch c.Method() {
		case fiber.MethodGet, fiber.MethodHead, fiber.MethodOptions:
		default:
			want := c.Cookies(s.csrfCookieName(c))
			got := c.Get(csrfHeader)
			if want == "" || got == "" || subtle.ConstantTimeCompare([]byte(want), []byte(got)) != 1 {
				return fail(fiber.StatusForbidden, "missing or invalid CSRF token")
			}
		}
	}
	if c.Path() == "/mcp" {
		return c.Next()
	}
	route, params, ok := matchAPIRoute(c.Method(), c.Path())
	if !ok {
		// The route table registers the API routes, so this is normally a
		// Fiber 404; returning Next preserves that answer and its error shape.
		return c.Next()
	}
	if route.Access.Permission != "" && !principal.Has(route.Access.Permission) {
		return fail(fiber.StatusForbidden, "this account may not call %s %s", c.Method(), c.Path())
	}
	if route.Access.AllInstallations && !principal.AllInstallations() {
		return fail(fiber.StatusForbidden, "this account is limited to selected installations and may not call %s %s", c.Method(), c.Path())
	}
	if route.Access.Scoped {
		id := params["id"]
		if !principal.CanAccessInstallation(id) {
			return fail(fiber.StatusForbidden, "this account may not access installation %s", id)
		}
	}
	if route.Access.CommandScoped {
		if cmd, found := s.store.Command(params["id"]); found && !principal.CanAccessInstallation(cmd.Installation) {
			return fail(fiber.StatusForbidden, "this account may not access that command's installation")
		}
	}
	return c.Next()
}

// matchAPIRoute finds the declared route and its path parameters.
func matchAPIRoute(method, path string) (apiRoute, map[string]string, bool) {
	if method == fiber.MethodHead {
		method = fiber.MethodGet
	}
	for _, route := range apiRoutes() {
		if route.Method != method {
			continue
		}
		params, ok := pathParams(route.Pattern, path)
		if ok {
			return route, params, true
		}
	}
	return apiRoute{}, nil, false
}
