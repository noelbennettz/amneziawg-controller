// Package server is the HTTP half: the operator's pages, the JSON the pages do
// not cover, and the one route the installations post to.
package server

import (
	"embed"
	"fmt"
	"html/template"
	"sync"
	"time"

	"amneziawg-controller/internal/i18n"
	"amneziawg-controller/internal/registry"
	"amneziawg-controller/internal/store"
)

//go:embed views/*.html views/app.css views/icon.svg
var viewFS embed.FS

// Config is everything the server needs from the environment.
type Config struct {
	// Version, Commit and BuildTime are the build's identity, shown in the
	// footer and in /status.
	Version   string
	Commit    string
	BuildTime string

	// User is the operator's login name.
	User string
	// SessionKey signs the session cookie. Losing it logs operators out.
	SessionKey []byte
	// SessionTTL is how long a login lasts.
	SessionTTL time.Duration
	// SecureCookies is set when every answer travels over TLS, in-process or
	// through a reverse proxy that says so.
	SecureCookies bool
	// TrustProxy reads the client address from X-Forwarded-For.
	TrustProxy bool

	// EnrolUses and EnrolHours are the defaults a new join key gets.
	EnrolUses  int
	EnrolHours int
}

// Server holds what every handler needs.
type Server struct {
	cfg   Config
	store *store.Store
	reg   *registry.Registry
	// tmpls is one parsed template set per language. A template's funcs are
	// bound when it is parsed, so the language a page is drawn in is a property
	// of the set rather than an argument to the render.
	tmpls   map[string]*template.Template
	catalog *i18n.Catalog

	started time.Time
	limiter *limiter
	// sourceLimiter caps all failed sign-ins from one address, so trying a
	// different username each time cannot buy an unlimited stream of argon2id
	// derivations.
	sourceLimiter *limiter
	// verifySem bounds concurrent argon2id verifications; each allocates 19 MiB.
	verifySem chan struct{}
	// dummyHash is verified for an unknown username so the derivation cost
	// matches a known managed account regardless of the operator's hash params.
	dummyHash string
	// refusals throttles the beat-refused event per source: a revoked box
	// beats forever, and one event per beat would fill the ring.
	refusals *throttle
	// basicCache memoises recently verified HTTP Basic credentials so a script
	// or MCP client polling the API does not pay argon2id on every request.
	basicMu    sync.Mutex
	basicCache map[string]basicCacheEntry
}

// New builds the server. It fails rather than starting with a template it
// cannot parse or a dictionary it cannot read: a panel that can only serve an
// error page has nothing to offer.
func New(cfg Config, st *store.Store, reg *registry.Registry) (*Server, error) {
	catalog, err := i18n.Shipped()
	if err != nil {
		return nil, fmt.Errorf("translations: %w", err)
	}
	dummyHash, err := HashPassword("controller-dummy-password")
	if err != nil {
		return nil, fmt.Errorf("dummy hash: %w", err)
	}
	tmpls := make(map[string]*template.Template, len(i18n.Languages))
	for _, lang := range i18n.Languages {
		funcs := templateFuncs()
		funcs["t"] = func(key string) string { return catalog.T(lang, key) }
		funcs["tn"] = func(key string, n int) string { return catalog.Count(lang, key, n) }
		parsed, err := template.New("layout").Funcs(funcs).ParseFS(viewFS, "views/*.html")
		if err != nil {
			return nil, fmt.Errorf("parse views (%s): %w", lang, err)
		}
		tmpls[lang] = parsed
	}
	return &Server{
		cfg:           cfg,
		store:         st,
		reg:           reg,
		tmpls:         tmpls,
		catalog:       catalog,
		started:       time.Now(),
		limiter:       newLimiter(5, 15*time.Minute),
		sourceLimiter: newLimiter(30, 15*time.Minute),
		verifySem:     make(chan struct{}, 4),
		dummyHash:     dummyHash,
		refusals:      &throttle{last: map[string]time.Time{}},
		basicCache:    map[string]basicCacheEntry{},
	}, nil
}
