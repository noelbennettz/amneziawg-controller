// Command awg-controller is the whole service: one process, one volume, one
// port. It holds no tunnel keys - the identity of each installation, a hash of
// its credential, and the commands still in flight.
package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/gofiber/fiber/v3"

	"amneziawg-controller/internal/registry"
	"amneziawg-controller/internal/server"
	"amneziawg-controller/internal/store"
)

// Injected by the linker; see the Dockerfile and the Makefile.
var (
	Version   = "dev"
	Commit    = "unknown"
	BuildTime = "unknown"
)

// settings is the environment, read once and validated before anything starts.
// A value that changes what the service trusts - TLS, a proxy - is refused if
// malformed rather than ignored.
type settings struct {
	Port         int
	DataDir      string
	User         string
	Password     string
	SessionTTL   time.Duration
	TLSCert      string
	TLSKey       string
	TrustProxy   bool
	SecureCookie bool
	Insecure     bool
	EnrolUses    int
	EnrolHours   int
}

func main() {
	log.SetFlags(log.LstdFlags | log.LUTC)
	log.SetPrefix("awg-controller: ")

	cfg, err := fromEnv()
	if err != nil {
		log.Fatalf("configuration: %v", err)
	}
	if err := run(cfg); err != nil {
		log.Fatalf("%v", err)
	}
}

// run is main without the exit codes, so a test could drive it.
func run(cfg settings) error {
	if cfg.TLSCert == "" && cfg.TLSKey == "" && !cfg.Insecure {
		return errors.New("no TLS: set CONTROLLER_TLS_CERT and CONTROLLER_TLS_KEY, or CONTROLLER_INSECURE_HTTP=true for a deployment behind a proxy that terminates TLS")
	}

	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		return fmt.Errorf("data directory %s: %w", cfg.DataDir, err)
	}

	st, err := store.Open(filepath.Join(cfg.DataDir, "state.json"))
	if err != nil {
		return err
	}
	st.Start()
	defer st.Close()

	key, err := sessionKey(filepath.Join(cfg.DataDir, "secret.key"))
	if err != nil {
		return err
	}
	if err := bootstrapPassword(st, cfg); err != nil {
		return err
	}

	reg := registry.New(st)
	srv, err := server.New(server.Config{
		Version:       Version,
		Commit:        Commit,
		BuildTime:     BuildTime,
		User:          cfg.User,
		SessionKey:    key,
		SessionTTL:    cfg.SessionTTL,
		SecureCookies: cfg.SecureCookie || (cfg.TLSCert != "" && cfg.TLSKey != ""),
		TrustProxy:    cfg.TrustProxy,
		EnrolUses:     cfg.EnrolUses,
		EnrolHours:    cfg.EnrolHours,
	}, st, reg)
	if err != nil {
		return err
	}

	// The sweeps: a command past its expiry is settled rather than offered
	// again, and the history is trimmed. Once every 30 s is well under the
	// shortest life a command can have.
	sweep := make(chan struct{})
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-sweep:
				return
			case <-ticker.C:
				st.ExpireSweep()
				st.PruneCommands()
			}
		}
	}()
	defer close(sweep)

	tls := "off (TLS is terminated in front of this process)"
	if cfg.TLSCert != "" && cfg.TLSKey != "" {
		tls = "on (" + cfg.TLSCert + ")"
	}
	log.Printf("version %s commit %s built %s", Version, Commit, BuildTime)
	log.Printf("listening on :%d, data in %s, TLS %s", cfg.Port, cfg.DataDir, tls)
	log.Printf("installations %d, join keys %d, waiting %d, api_version %d",
		len(st.Installations()), len(st.JoinKeys()), reg.Count(), 4)
	if cfg.Insecure {
		log.Printf("CONTROLLER_INSECURE_HTTP is on: the session cookie is not marked Secure unless the proxy says the request came over https")
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	addr := ":" + strconv.Itoa(cfg.Port)
	return srv.App().Listen(addr, fiber.ListenConfig{
		GracefulContext:       ctx,
		CertFile:              cfg.TLSCert,
		CertKeyFile:           cfg.TLSKey,
		DisableStartupMessage: true,
	})
}

// sessionKey reads or creates the cookie signing key. It is 0600 and it is the
// only thing tying a session to this volume: losing it logs operators out.
func sessionKey(path string) ([]byte, error) {
	raw, err := os.ReadFile(path)
	switch {
	case err == nil:
		key, decodeErr := base64.RawURLEncoding.DecodeString(strings.TrimSpace(string(raw)))
		if decodeErr != nil || len(key) < 32 {
			return nil, fmt.Errorf("%s is not a 32-byte key; delete it to start a new one, at the cost of every session", path)
		}
		return key, nil
	case !errors.Is(err, os.ErrNotExist):
		return nil, fmt.Errorf("read %s: %w", path, err)
	}

	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, []byte(base64.RawURLEncoding.EncodeToString(key)+"\n"), 0o600); err != nil {
		return nil, fmt.Errorf("write %s: %w", path, err)
	}
	return key, nil
}
