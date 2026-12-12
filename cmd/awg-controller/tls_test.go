package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
)

// tlsEnvNames is every variable tlsFromEnv reads; a test clears all of them
// before setting the two or three it is about.
var tlsEnvNames = []string{
	"CONTROLLER_TLS_MODE", "CONTROLLER_TLS_CERT", "CONTROLLER_TLS_KEY",
	"CONTROLLER_TLS_DOMAIN", "CONTROLLER_TLS_CACHE", "CONTROLLER_TLS_MIN_VERSION",
}

func clearTLSEnv(t *testing.T) {
	t.Helper()
	for _, name := range tlsEnvNames {
		t.Setenv(name, "")
	}
}

// writePairAt writes a self-signed certificate and key over the given paths,
// with the serial as its identity: a test can tell one renewal from another by
// reading it back.
func writePairAt(t *testing.T, certPath, keyPath string, serial int64) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(serial),
		Subject:      pkix.Name{CommonName: "localhost"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		DNSNames:     []string{"localhost"},
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("create certificate: %v", err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatalf("marshal key: %v", err)
	}
	if err := os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatalf("write certificate: %v", err)
	}
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		t.Fatalf("write key: %v", err)
	}
}

func writePair(t *testing.T, dir string, serial int64) (certPath, keyPath string) {
	t.Helper()
	certPath = filepath.Join(dir, fmt.Sprintf("cert-%d.pem", serial))
	keyPath = filepath.Join(dir, fmt.Sprintf("key-%d.pem", serial))
	writePairAt(t, certPath, keyPath, serial)
	return certPath, keyPath
}

// loadTLS is the read-then-validate pair of a start, which is what every
// refusal test is about.
func loadTLS(t *testing.T, dataDir string) (tlsSettings, error) {
	t.Helper()
	s, err := tlsFromEnv(dataDir)
	if err != nil {
		return s, err
	}
	return s, s.validate()
}

func TestTLSModesFromTheEnvironment(t *testing.T) {
	dataDir := t.TempDir()
	certPath, keyPath := writePair(t, t.TempDir(), 1)

	cases := []struct {
		name string
		env  map[string]string
		want tlsMode
	}{
		{"nothing is off", nil, tlsOff},
		{"off", map[string]string{"CONTROLLER_TLS_MODE": "off"}, tlsOff},
		{"letsencrypt is acme", map[string]string{
			"CONTROLLER_TLS_MODE": "letsencrypt", "CONTROLLER_TLS_DOMAIN": "Panel.Example.com",
		}, tlsAcme},
		{"a pair with no mode is cert", map[string]string{
			"CONTROLLER_TLS_CERT": certPath, "CONTROLLER_TLS_KEY": keyPath,
		}, tlsCert},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clearTLSEnv(t)
			for name, value := range tc.env {
				t.Setenv(name, value)
			}
			got, err := tlsFromEnv(dataDir)
			if err != nil {
				t.Fatalf("tlsFromEnv: %v", err)
			}
			if got.Mode != tc.want {
				t.Errorf("mode is %d, want %d", got.Mode, tc.want)
			}
			if want := filepath.Join(dataDir, acmeCacheDirName); got.CacheDir != want {
				t.Errorf("the cache is %q, want %q", got.CacheDir, want)
			}
		})
	}

	clearTLSEnv(t)
	t.Setenv("CONTROLLER_TLS_DOMAIN", "Panel.Example.com")
	got, err := tlsFromEnv(dataDir)
	if err != nil {
		t.Fatalf("tlsFromEnv: %v", err)
	}
	if got.Domain != "panel.example.com" {
		t.Errorf("the domain is %q, want it lower-cased", got.Domain)
	}
}

func TestTLSRefusals(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		want string
	}{
		{"an unknown mode", map[string]string{"CONTROLLER_TLS_MODE": "stunnel"}, "not off, cert or acme"},
		{"a version this build will not speak", map[string]string{"CONTROLLER_TLS_MIN_VERSION": "1.1"}, "1.2 or 1.3"},
		{"half a pair", map[string]string{"CONTROLLER_TLS_CERT": "/tmp/cert.pem"}, "go together"},
		{"cert mode with no pair", map[string]string{"CONTROLLER_TLS_MODE": "cert"}, "needs CONTROLLER_TLS_CERT"},
		{"acme with no name", map[string]string{"CONTROLLER_TLS_MODE": "acme"}, "CONTROLLER_TLS_DOMAIN"},
		{"acme with a URL as the name", map[string]string{
			"CONTROLLER_TLS_MODE": "acme", "CONTROLLER_TLS_DOMAIN": "https://panel.example.com",
		}, "not a host name"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clearTLSEnv(t)
			for name, value := range tc.env {
				t.Setenv(name, value)
			}
			_, err := loadTLS(t, t.TempDir())
			if err == nil {
				t.Fatalf("%q was accepted", tc.name)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("the refusal is %q, want it to name %q", err, tc.want)
			}
		})
	}
}

func TestCertModeNeedsAPairThatLoads(t *testing.T) {
	dir := t.TempDir()
	certPath := filepath.Join(dir, "cert.pem")
	keyPath := filepath.Join(dir, "key.pem")
	for _, path := range []string{certPath, keyPath} {
		if err := os.WriteFile(path, []byte("half a PEM"), 0o600); err != nil {
			t.Fatalf("write: %v", err)
		}
	}

	clearTLSEnv(t)
	t.Setenv("CONTROLLER_TLS_MODE", "cert")
	t.Setenv("CONTROLLER_TLS_CERT", certPath)
	t.Setenv("CONTROLLER_TLS_KEY", keyPath)
	if _, err := loadTLS(t, t.TempDir()); err == nil {
		t.Fatal("a pair that does not load was accepted")
	}

	writePairAt(t, certPath, keyPath, 1)
	if _, err := loadTLS(t, t.TempDir()); err != nil {
		t.Fatalf("a valid pair was refused: %v", err)
	}
}

func TestTheAcmeCacheIsCreatedOnTheVolume(t *testing.T) {
	dataDir := t.TempDir()
	clearTLSEnv(t)
	t.Setenv("CONTROLLER_TLS_MODE", "acme")
	t.Setenv("CONTROLLER_TLS_DOMAIN", "panel.example.com")

	if _, err := loadTLS(t, dataDir); err != nil {
		t.Fatalf("validate: %v", err)
	}
	info, err := os.Stat(filepath.Join(dataDir, acmeCacheDirName))
	if err != nil {
		t.Fatalf("the default cache directory was not created: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o700 {
		t.Errorf("the cache directory is %04o, want 0700", perm)
	}

	custom := filepath.Join(t.TempDir(), "certs")
	t.Setenv("CONTROLLER_TLS_CACHE", custom)
	got, err := loadTLS(t, dataDir)
	if err != nil {
		t.Fatalf("validate with a custom cache: %v", err)
	}
	if got.CacheDir != custom {
		t.Errorf("the cache is %q, want %q", got.CacheDir, custom)
	}
	if _, err := os.Stat(custom); err != nil {
		t.Errorf("the custom cache directory was not created: %v", err)
	}
}

func TestListenConfigMapsTheTLSModes(t *testing.T) {
	off := tlsListenConfig(tlsSettings{Mode: tlsOff, MinVersion: tls.VersionTLS12})
	if off.AutoCertManager != nil || off.CertFile != "" || off.CertKeyFile != "" || off.TLSConfigFunc != nil {
		t.Error("off mode set TLS fields on the listener")
	}
	if off.ListenerNetwork != fiber.NetworkTCP {
		t.Errorf("the listener network is %q, want the dual-stack %q", off.ListenerNetwork, fiber.NetworkTCP)
	}

	certPath, keyPath := writePair(t, t.TempDir(), 1)
	cert := tlsListenConfig(tlsSettings{
		Mode: tlsCert, CertFile: certPath, KeyFile: keyPath, MinVersion: tls.VersionTLS13,
	})
	if cert.CertFile != certPath || cert.CertKeyFile != keyPath {
		t.Errorf("cert mode maps %q/%q", cert.CertFile, cert.CertKeyFile)
	}
	if cert.TLSMinVersion != tls.VersionTLS13 {
		t.Errorf("the minimum version is %x, want 1.3", cert.TLSMinVersion)
	}
	if cert.TLSConfigFunc == nil {
		t.Fatal("cert mode installs no certificate loader")
	}
	tlsConfig := &tls.Config{}
	cert.TLSConfigFunc(tlsConfig)
	if tlsConfig.GetCertificate == nil {
		t.Error("the loader was not installed as the certificate source")
	}

	acme := tlsListenConfig(tlsSettings{
		Mode: tlsAcme, Domain: "panel.example.com", CacheDir: t.TempDir(), MinVersion: tls.VersionTLS12,
	})
	if acme.AutoCertManager == nil {
		t.Fatal("acme mode builds no ACME manager")
	}
	ctx := context.Background()
	if err := acme.AutoCertManager.HostPolicy(ctx, "panel.example.com"); err != nil {
		t.Errorf("the panel's own name is refused: %v", err)
	}
	if err := acme.AutoCertManager.HostPolicy(ctx, "other.example.com"); err == nil {
		t.Error("a name the certificate is not for is allowed")
	}
	if acme.AutoCertManager.Cache == nil {
		t.Error("acme mode carries no certificate cache")
	}
}

// TestTheCertificateLoaderFollowsARenewal: a certificate replaced on disk takes
// effect on the next handshake, and a half-written one keeps the certificate
// already loaded.
func TestTheCertificateLoaderFollowsARenewal(t *testing.T) {
	certPath, keyPath := writePair(t, t.TempDir(), 1)
	loader := newCertLoader(certPath, keyPath)

	serial := func() int64 {
		t.Helper()
		cert, err := loader.forClient(nil)
		if err != nil {
			t.Fatalf("forClient: %v", err)
		}
		parsed, err := x509.ParseCertificate(cert.Certificate[0])
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		return parsed.SerialNumber.Int64()
	}

	if got := serial(); got != 1 {
		t.Fatalf("the loader serves serial %d, want 1", got)
	}

	writePairAt(t, certPath, keyPath, 2)
	later := time.Now().Add(2 * time.Second)
	for _, path := range []string{certPath, keyPath} {
		if err := os.Chtimes(path, later, later); err != nil {
			t.Fatalf("chtimes: %v", err)
		}
	}
	if got := serial(); got != 2 {
		t.Fatalf("the loader serves serial %d after the renewal, want 2", got)
	}

	if err := os.WriteFile(certPath, []byte("half a PEM"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := os.Chtimes(certPath, later.Add(time.Second), later.Add(time.Second)); err != nil {
		t.Fatalf("chtimes: %v", err)
	}
	if got := serial(); got != 2 {
		t.Errorf("a half-written renewal replaced the working certificate (serial %d)", got)
	}
}

func portOf(t *testing.T, raw string) int {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse %q: %v", raw, err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatalf("port of %q: %v", raw, err)
	}
	return port
}

func TestHealthcheckSpeaksTheSchemeItServes(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != healthcheckPath {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, "ok")
	})

	plain := httptest.NewServer(handler)
	defer plain.Close()
	var out bytes.Buffer
	if err := healthcheck(&out, settings{Port: portOf(t, plain.URL), TLS: tlsSettings{Mode: tlsOff}}); err != nil {
		t.Fatalf("healthcheck over http: %v", err)
	}
	if !strings.HasPrefix(out.String(), "http://127.0.0.1:") {
		t.Errorf("the check spoke %q, want http over loopback", out.String())
	}

	secure := httptest.NewTLSServer(handler)
	defer secure.Close()
	out.Reset()
	// An ACME check carries the certificate's own name as SNI: autocert answers
	// nothing without one.
	if err := healthcheck(&out, settings{
		Port: portOf(t, secure.URL),
		TLS:  tlsSettings{Mode: tlsAcme, Domain: "example.com"},
	}); err != nil {
		t.Fatalf("healthcheck over https: %v", err)
	}
	if !strings.HasPrefix(out.String(), "https://127.0.0.1:") {
		t.Errorf("the check spoke %q, want https over loopback", out.String())
	}
	if !strings.HasSuffix(out.String(), ": ok") {
		t.Errorf("the check did not report the body: %q", out.String())
	}
}

func TestHealthcheckFailsWhenThePanelDoesNotAnswer(t *testing.T) {
	refusing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer refusing.Close()

	err := healthcheck(io.Discard, settings{Port: portOf(t, refusing.URL), TLS: tlsSettings{Mode: tlsOff}})
	if err == nil || !strings.Contains(err.Error(), "503") {
		t.Fatalf("a 503 was reported as %v", err)
	}
}

// TestFromEnvTakesAPairAsCertMode: the two variables that predate the modes keep
// meaning what they meant.
func TestFromEnvTakesAPairAsCertMode(t *testing.T) {
	clearTLSEnv(t)
	certPath, keyPath := writePair(t, t.TempDir(), 1)
	t.Setenv("CONTROLLER_DATA_DIR", t.TempDir())
	t.Setenv("CONTROLLER_TLS_CERT", certPath)
	t.Setenv("CONTROLLER_TLS_KEY", keyPath)

	cfg, err := fromEnv()
	if err != nil {
		t.Fatalf("fromEnv: %v", err)
	}
	if cfg.TLS.Mode != tlsCert || cfg.TLS.CertFile != certPath || cfg.TLS.KeyFile != keyPath {
		t.Errorf("fromEnv read %+v, want cert mode with the pair", cfg.TLS)
	}
}

func TestFromEnvRefusesAModeBesideTheInsecureSwitch(t *testing.T) {
	clearTLSEnv(t)
	t.Setenv("CONTROLLER_DATA_DIR", t.TempDir())
	t.Setenv("CONTROLLER_TLS_MODE", "acme")
	t.Setenv("CONTROLLER_TLS_DOMAIN", "panel.example.com")
	t.Setenv("CONTROLLER_INSECURE_HTTP", "true")

	_, err := fromEnv()
	if err == nil || !strings.Contains(err.Error(), "CONTROLLER_INSECURE_HTTP") {
		t.Fatalf("a TLS mode beside the insecure switch was accepted: %v", err)
	}
}
