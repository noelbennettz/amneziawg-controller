package main

// This file holds the one part of the settings that is a choice of how the
// panel is served rather than a value it uses: the TLS settings, their
// validation, and how they become a listener. It follows the installation's
// internal/config/tls.go, because an operator runs both and should not have to
// learn two sets of variable names.

import (
	"crypto/tls"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/gofiber/fiber/v3"
	"golang.org/x/crypto/acme/autocert"
)

// acmeCacheDirName is the directory under the data directory where an ACME
// deployment keeps what it obtained. It is on the volume on purpose: a cache on
// the container's scratch layer means a new certificate on every restart, which
// is how a deployment reaches Let's Encrypt's rate limits.
const acmeCacheDirName = "acme"

// tlsMode is how the panel is served.
type tlsMode int

const (
	// tlsOff is the default: plain HTTP, with a TLS proxy in front of it or a
	// firewall that keeps the port private.
	tlsOff tlsMode = iota
	// tlsCert is a certificate and key on disk, renewed by whatever put them
	// there (certbot, a corporate CA, an internal tool).
	tlsCert
	// tlsAcme is Let's Encrypt, obtained and renewed by the process itself
	// over TLS-ALPN-01 on this listener: no port 80, no proxy.
	tlsAcme
)

// tlsSettings is how the process terminates TLS itself, when it does.
type tlsSettings struct {
	Mode tlsMode

	// CertFile and KeyFile are the PEM certificate (chain) and its private
	// key; cert mode only.
	CertFile string
	KeyFile  string

	// Domain is the name the ACME certificate is issued for; acme only.
	Domain string

	// CacheDir is where an ACME deployment keeps what it obtained.
	CacheDir string

	// MinVersion is the oldest TLS version accepted, 1.2 or 1.3.
	MinVersion uint16
}

// tlsFromEnv reads the six variables. A value that cannot be parsed is an error
// naming the variable: a mistyped mode that silently served plain HTTP would
// look like a working deployment whose session cookie was never Secure.
//
// CONTROLLER_TLS_CERT and CONTROLLER_TLS_KEY alone - the two variables that
// predate the modes - still mean cert mode.
func tlsFromEnv(dataDir string) (tlsSettings, error) {
	mode, err := parseTLSMode(os.Getenv("CONTROLLER_TLS_MODE"))
	if err != nil {
		return tlsSettings{}, err
	}
	minVersion, err := parseTLSMinVersion(os.Getenv("CONTROLLER_TLS_MIN_VERSION"))
	if err != nil {
		return tlsSettings{}, err
	}

	t := tlsSettings{
		Mode:       mode,
		CertFile:   strings.TrimSpace(os.Getenv("CONTROLLER_TLS_CERT")),
		KeyFile:    strings.TrimSpace(os.Getenv("CONTROLLER_TLS_KEY")),
		Domain:     strings.ToLower(strings.TrimSpace(os.Getenv("CONTROLLER_TLS_DOMAIN"))),
		CacheDir:   strings.TrimSpace(os.Getenv("CONTROLLER_TLS_CACHE")),
		MinVersion: minVersion,
	}
	if t.CacheDir == "" {
		t.CacheDir = filepath.Join(dataDir, acmeCacheDirName)
	}
	if t.Mode == tlsOff && (t.CertFile != "" || t.KeyFile != "") {
		t.Mode = tlsCert
	}
	if (t.CertFile == "") != (t.KeyFile == "") {
		return tlsSettings{}, errors.New("CONTROLLER_TLS_CERT and CONTROLLER_TLS_KEY go together")
	}

	return t, nil
}

// validate refuses a configuration that cannot work, before the listener is
// opened rather than on the first client hello.
//
// The ACME cache directory is created here: a deployment that cannot write its
// certificate next to its state has nothing to gain from starting first and
// failing at renewal time.
func (t tlsSettings) validate() error {
	if t.MinVersion != tls.VersionTLS12 && t.MinVersion != tls.VersionTLS13 {
		return errors.New("CONTROLLER_TLS_MIN_VERSION must be 1.2 or 1.3")
	}

	switch t.Mode {
	case tlsOff:
		return nil
	case tlsCert:
		if t.CertFile == "" || t.KeyFile == "" {
			return errors.New("CONTROLLER_TLS_MODE=cert needs CONTROLLER_TLS_CERT and CONTROLLER_TLS_KEY")
		}
		for _, path := range []string{t.CertFile, t.KeyFile} {
			if _, err := os.Stat(path); err != nil {
				return fmt.Errorf("CONTROLLER_TLS_MODE=cert: %w", err)
			}
		}
		if _, err := tls.LoadX509KeyPair(t.CertFile, t.KeyFile); err != nil {
			return fmt.Errorf("CONTROLLER_TLS_MODE=cert: %w", err)
		}
		return nil
	case tlsAcme:
		if t.Domain == "" {
			return errors.New("CONTROLLER_TLS_MODE=acme needs CONTROLLER_TLS_DOMAIN")
		}
		if strings.ContainsAny(t.Domain, " /:") {
			return fmt.Errorf("CONTROLLER_TLS_DOMAIN %q is not a host name", t.Domain)
		}
		if err := os.MkdirAll(t.CacheDir, 0o700); err != nil {
			return fmt.Errorf("CONTROLLER_TLS_CACHE: %w", err)
		}
		return nil
	default:
		return fmt.Errorf("CONTROLLER_TLS_MODE %d is not off, cert or acme", int(t.Mode))
	}
}

// describe is the line the panel prints at startup, or "" when there is nothing
// to say because it is serving plain HTTP.
func (t tlsSettings) describe() string {
	switch t.Mode {
	case tlsCert:
		return fmt.Sprintf("certificate %s, minimum version %s", t.CertFile, tlsVersion(t.MinVersion))
	case tlsAcme:
		return fmt.Sprintf("Let's Encrypt for %s over TLS-ALPN-01, cached in %s, minimum version %s",
			t.Domain, t.CacheDir, tlsVersion(t.MinVersion))
	}

	return ""
}

// tlsListenConfig is how the process is served.
//
// ListenerNetwork is the dual-stack "tcp". Fiber's default is "tcp4", which
// leaves every IPv6 client of a public name - the AAAA record an ACME
// deployment always has - unable to connect, however the host publishes the
// port. "tcp" binds [::] with v6only off, so one listener answers both
// families, and falls back to 0.0.0.0 on a kernel with no IPv6 at all.
func tlsListenConfig(t tlsSettings) fiber.ListenConfig {
	cfg := fiber.ListenConfig{
		ListenerNetwork:       fiber.NetworkTCP,
		DisableStartupMessage: true,
	}

	switch t.Mode {
	case tlsCert:
		// Fiber loads the pair itself; the loader in certloader.go is what
		// makes a renewed certificate take effect without restarting the
		// container.
		cfg.CertFile, cfg.CertKeyFile = t.CertFile, t.KeyFile
		cfg.TLSMinVersion = t.MinVersion
		cfg.TLSConfigFunc = newCertLoader(t.CertFile, t.KeyFile).install
	case tlsAcme:
		// TLS-ALPN-01 on this listener: Let's Encrypt answers on the
		// handshake, so no port 80 and no proxy is involved. The cache is on
		// the volume, so a restart does not request a new certificate.
		cfg.AutoCertManager = &autocert.Manager{
			Prompt:     autocert.AcceptTOS,
			HostPolicy: autocert.HostWhitelist(t.Domain),
			Cache:      autocert.DirCache(t.CacheDir),
		}
		cfg.TLSMinVersion = t.MinVersion
	}

	return cfg
}

func tlsVersion(v uint16) string {
	if v == tls.VersionTLS13 {
		return "1.3"
	}

	return "1.2"
}

func parseTLSMode(raw string) (tlsMode, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "off", "none", "false", "0":
		return tlsOff, nil
	case "cert", "custom":
		return tlsCert, nil
	case "acme", "letsencrypt":
		return tlsAcme, nil
	}

	return tlsOff, fmt.Errorf("CONTROLLER_TLS_MODE %q is not off, cert or acme", raw)
}

func parseTLSMinVersion(raw string) (uint16, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "1.2", "tls1.2":
		return tls.VersionTLS12, nil
	case "1.3", "tls1.3":
		return tls.VersionTLS13, nil
	}

	return 0, fmt.Errorf("CONTROLLER_TLS_MIN_VERSION %q is not 1.2 or 1.3", raw)
}
