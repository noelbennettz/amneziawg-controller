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
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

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
	TLS          tlsSettings
	TrustProxy   bool
	SecureCookie bool
	Insecure     bool
	EnrolUses    int
	EnrolHours   int
}

func main() {
	log.SetFlags(log.LstdFlags | log.LUTC)
	log.SetPrefix("awg-controller: ")

	command := ""
	if len(os.Args) > 1 {
		command = strings.TrimSpace(os.Args[1])
	}

	cfg, err := fromEnv()
	if err != nil {
		log.Fatalf("configuration: %v", err)
	}

	switch command {
	case "":
		err = run(cfg)
	case "hash-password":
		err = hashPassword(os.Stdin, os.Stdout)
	case "reset-password":
		err = resetPassword(cfg, os.Stdout)
	case "healthcheck":
		err = healthcheck(os.Stdout, cfg)
	case "help", "-h", "--help":
		usage(os.Stdout)
		return
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", command)
		usage(os.Stderr)
		os.Exit(2)
	}
	if err != nil {
		log.Fatalf("%v", err)
	}
}

// usage lists the commands and what they are for.
func usage(w io.Writer) {
	fmt.Fprintf(w, "Usage: %s [command]\n\n", filepath.Base(os.Args[0]))
	fmt.Fprintln(w, "Without a command it starts the panel and serves the web UI.")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Commands:")
	fmt.Fprintln(w, "  hash-password    read a password from stdin, print its argon2id hash: put that")
	fmt.Fprintln(w, "                   in CONTROLLER_PASSWORD (every $ becomes $$ in compose) and the")
	fmt.Fprintln(w, "                   plaintext never reaches the file or `docker inspect`")
	fmt.Fprintln(w, "  reset-password   replace the operator password with a generated one, print it,")
	fmt.Fprintln(w, "                   and end every session. Stop the panel first: a running one")
	fmt.Fprintln(w, "                   holds its copy of state.json and would write over this.")
	fmt.Fprintln(w, "  healthcheck      ask this panel's /status over loopback, https when it serves")
	fmt.Fprintln(w, "                   TLS; exit 1 when it does not answer. The image's health")
	fmt.Fprintln(w, "                   check is this command")
	fmt.Fprintln(w, "  help             print this")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "The first start writes no password: it prints a one-time /setup?token= link")
	fmt.Fprintln(w, "instead, and the panel answers nothing but /status and that page until an")
	fmt.Fprintln(w, "operator chooses one. CONTROLLER_PASSWORD in the environment is the other way,")
	fmt.Fprintln(w, "and it beats both the link and a generated one.")
}

// resetPassword is the way back in when the password is gone: a generated one,
// printed once, and a new session key so every session the old password issued
// ends. It refuses when CONTROLLER_PASSWORD is set, because the environment
// would overwrite the hash on the next start and the operator would be told a
// password that does not work.
func resetPassword(cfg settings, out io.Writer) error {
	if cfg.Password != "" {
		return errors.New("CONTROLLER_PASSWORD is set in this environment, and the environment beats the stored hash: remove it and restart, or set the password you want there")
	}
	dir := cfg.DataDir
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("data directory %s: %w", dir, err)
	}
	st, err := store.Open(filepath.Join(dir, "state.json"))
	if err != nil {
		return err
	}
	st.Start()
	defer st.Close()

	password, err := randomPassword()
	if err != nil {
		return err
	}
	hash, err := server.HashPassword(password)
	if err != nil {
		return err
	}
	st.ResetPassword(hash)
	st.Sync()
	if err := rotateSessionKey(filepath.Join(dir, "secret.key")); err != nil {
		return err
	}

	operator := st.Operator()
	name := operator.User
	if cfg.User != "" {
		name = cfg.User
	}
	if name == "" {
		name = defaultUserName
	}
	fmt.Fprintf(out, "New operator password: %s\n", password)
	fmt.Fprintf(out, "Stored as an argon2id hash in %s, and every session is ended.\n", filepath.Join(dir, "state.json"))
	fmt.Fprintf(out, "Login name: %s\n", name)
	fmt.Fprintln(out, "Start the panel again to use it.")
	return nil
}

// rotateSessionKey replaces the cookie signing key. Every session signed with
// the old one stops verifying, which is what "end every session" means for a
// key that lives on the volume.
func rotateSessionKey(path string) error {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return err
	}
	if err := os.WriteFile(path, []byte(base64.RawURLEncoding.EncodeToString(key)+"\n"), 0o600); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

// run is main without the exit codes, so a test could drive it.
func run(cfg settings) error {
	if cfg.TLS.Mode == tlsOff && !cfg.Insecure {
		return errors.New("no TLS: set CONTROLLER_TLS_MODE=acme with CONTROLLER_TLS_DOMAIN, give it CONTROLLER_TLS_CERT and CONTROLLER_TLS_KEY, or set CONTROLLER_INSECURE_HTTP=true for a deployment behind a proxy that terminates TLS")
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
		SecureCookies: cfg.SecureCookie || cfg.TLS.Mode != tlsOff,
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
	if described := cfg.TLS.describe(); described != "" {
		tls = described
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
	listen := tlsListenConfig(cfg.TLS)
	listen.GracefulContext = ctx
	return srv.App().Listen(addr, listen)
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
