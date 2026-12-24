package main

import (
	"bufio"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	"amneziawg-controller/internal/accounts"
	"amneziawg-controller/internal/server"
	"amneziawg-controller/internal/store"
)

// fromEnv reads the environment. A malformed value is an error, not a default:
// a mistyped CONTROLLER_TRUST_PROXY that silently fell back to false would look
// like a working deployment whose throttle counts the proxy's address.
func fromEnv() (settings, error) {
	cfg := settings{
		Port:       8443,
		DataDir:    "/var/lib/awg-controller",
		User:       strings.TrimSpace(os.Getenv("CONTROLLER_USER")),
		Password:   os.Getenv("CONTROLLER_PASSWORD"),
		SessionTTL: 12 * time.Hour,
		EnrolUses:  1,
		EnrolHours: 24,
	}

	if v := strings.TrimSpace(os.Getenv("CONTROLLER_PORT")); v != "" {
		port, err := strconv.Atoi(v)
		if err != nil || port < 1 || port > 65535 {
			return cfg, fmt.Errorf("CONTROLLER_PORT is not a port: %q", v)
		}
		cfg.Port = port
	}
	if v := strings.TrimSpace(os.Getenv("CONTROLLER_DATA_DIR")); v != "" {
		cfg.DataDir = v
	}
	if v := strings.TrimSpace(os.Getenv("CONTROLLER_USER")); v != "" {
		cfg.User = v
	}
	if cfg.User != "" {
		if err := accounts.ValidateUsername(cfg.User); err != nil {
			return cfg, fmt.Errorf("CONTROLLER_USER: %w", err)
		}
	}

	var err error
	if cfg.SessionTTL, err = hours("CONTROLLER_SESSION_HOURS", "12", 1, 720); err != nil {
		return cfg, err
	}
	if cfg.EnrolUses, err = intInRange("CONTROLLER_ENROL_DEFAULT_USES", "1", 1, 20); err != nil {
		return cfg, err
	}
	if cfg.EnrolHours, err = intInRange("CONTROLLER_ENROL_HOURS", "24", 1, 720); err != nil {
		return cfg, err
	}
	if cfg.TrustProxy, err = boolean("CONTROLLER_TRUST_PROXY"); err != nil {
		return cfg, err
	}
	if cfg.Insecure, err = boolean("CONTROLLER_INSECURE_HTTP"); err != nil {
		return cfg, err
	}
	if cfg.SecureCookie, err = boolean("CONTROLLER_SECURE_COOKIE"); err != nil {
		return cfg, err
	}

	// The TLS settings are read after the data directory, because an ACME
	// deployment caches its certificate under it. Validation creates that
	// directory; it is the one side effect of reading the environment.
	if cfg.TLS, err = tlsFromEnv(cfg.DataDir); err != nil {
		return cfg, err
	}
	if err := cfg.TLS.validate(); err != nil {
		return cfg, err
	}
	if cfg.Insecure && cfg.TLS.Mode != tlsOff {
		return cfg, errors.New("CONTROLLER_INSECURE_HTTP is for a deployment with no TLS in-process: remove it, or set CONTROLLER_TLS_MODE=off")
	}
	return cfg, nil
}

// The first-run model is the installation's: a panel with no password is closed
// except for one link, minted at startup, printed once and good for an hour. The
// alternative - invent a password and print it - puts a working credential in a
// log that outlives the container.
const (
	minPasswordLength = 12
	defaultUserName   = "admin"
	setupTokenTTL     = time.Hour
)

// bootstrapPassword brings the operator's credential to what the environment
// says, on every start. It never invents a password.
func bootstrapPassword(st *store.Store, cfg settings) error {
	operator := st.Operator()

	if cfg.Password != "" {
		hash, preHashed, err := operatorHash(cfg.Password)
		if err != nil {
			return err
		}
		if operator.PasswordHash != "" {
			if operator.PasswordHash == hash {
				// The volume already is what the environment says. A leftover
				// first run must not lock the operator out of the panel they
				// have just configured.
				if st.SetupPending() {
					st.ClearSetup()
					st.Sync()
				}
				return nil
			}
			if ok, err := server.VerifyPassword(operator.PasswordHash, cfg.Password); err == nil && ok {
				if st.SetupPending() {
					st.ClearSetup()
					st.Sync()
				}
				return nil
			}
		}
		// A name chosen on the first-run page survives an environment that
		// does not name one.
		name := cfg.User
		if name == "" {
			name = operator.User
		}
		if name == "" {
			name = defaultUserName
		}
		st.SetOperatorPassword(name, hash)
		st.Sync()
		if preHashed {
			log.Printf("the operator password was taken from CONTROLLER_PASSWORD as a hash and stored exactly as given")
		} else {
			log.Printf("the operator password was taken from CONTROLLER_PASSWORD and stored as a hash")
		}
		return nil
	}

	if operator.PasswordHash != "" {
		if st.SetupPending() {
			st.ClearSetup()
			st.Sync()
		}
		return nil
	}

	// No password anywhere: mint the link that finishes this start.
	token, err := randomToken()
	if err != nil {
		return err
	}
	expires := time.Now().Add(setupTokenTTL)
	st.BeginSetup(hashToken(token), float64(expires.Unix()))
	st.Sync()
	announceSetup(os.Stdout, cfg.User, token, expires)
	return nil
}

// announceSetup tells the operator how to finish a first start. The token is
// printed once, expires in an hour, and is replaced - never extended - by the
// next start, so a log that outlives the process holds a link that has stopped
// working rather than a password that has not.
func announceSetup(w io.Writer, user, token string, expires time.Time) {
	line := "================================================================================"
	fmt.Fprintln(w)
	fmt.Fprintln(w, line)
	fmt.Fprintln(w, " first start: no operator password yet")
	fmt.Fprintln(w, line)
	if user != "" {
		fmt.Fprintf(w, " user:  %s\n", user)
	} else {
		fmt.Fprintln(w, " user:  none configured - choose one on the page below")
	}
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, " open this on the panel's own address and choose a password:")
	fmt.Fprintf(w, "   /setup?token=%s\n", token)
	fmt.Fprintln(w, "")
	fmt.Fprintf(w, " the link works once and expires at %s (one hour).\n", expires.UTC().Format("2006-01-02 15:04 UTC"))
	fmt.Fprintln(w, " restarting the container prints a new one; only the token's")
	fmt.Fprintln(w, " digest is stored, and the password you choose is kept as an")
	fmt.Fprintln(w, " argon2id hash in state.json on the volume.")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, " to set it without the page, put CONTROLLER_PASSWORD in the")
	fmt.Fprintln(w, " environment and restart: an environment password beats this link.")
	fmt.Fprintln(w, line)
	fmt.Fprintln(w)
}

// operatorHash is what CONTROLLER_PASSWORD amounts to. A value that looks like
// an argon2id hash is taken as one - that is what `hash-password` prints, and
// pasting it keeps the plaintext out of the compose file and out of
// `docker inspect` - and anything else is a plaintext this start hashes.
//
// A pasted hash is checked before it is trusted: it comes from a file, it is
// verified on every login, and a hash asking for 4 GiB must be refused rather
// than run.
func operatorHash(value string) (string, bool, error) {
	if strings.HasPrefix(value, "$argon2id$") {
		if err := server.ValidHash(value); err != nil {
			return "", true, fmt.Errorf("CONTROLLER_PASSWORD looks like an argon2id hash but is not one this service will run (%v); make it with `hash-password`", err)
		}
		if ok, _ := server.VerifyPassword(value, "changeme"); ok {
			return "", true, errors.New(`CONTROLLER_PASSWORD is a hash of "changeme", the default password of every tutorial; choose another one`)
		}
		return value, true, nil
	}
	if len(value) < minPasswordLength {
		return "", false, fmt.Errorf("CONTROLLER_PASSWORD is %d characters; this panel guards every installation in the fleet, so twelve is the floor", len(value))
	}
	if strings.EqualFold(value, "changeme") {
		return "", false, errors.New("CONTROLLER_PASSWORD is the default password of every tutorial; choose another one")
	}
	hash, err := server.HashPassword(value)
	return hash, false, err
}

// hashPassword prints the argon2id hash of a password read from stdin, which is
// what a compose file carries instead of the plaintext. The password is read
// from stdin and never from an argument: an argument is in the shell history and
// in the process list of every machine the command ran on.
func hashPassword(r io.Reader, w io.Writer) error {
	password, err := readPassword(r)
	if err != nil {
		return err
	}
	hash, err := server.HashPassword(password)
	if err != nil {
		return err
	}
	fmt.Fprintln(w, hash)
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Put it in the compose file as the value of CONTROLLER_PASSWORD. A `$` in a")
	fmt.Fprintln(w, "compose file is an interpolation, so every one of them is written as `$$`.")
	return nil
}

// readPassword is one line of stdin, without its newline: a trailing newline is
// what a shell hands over and not part of what the operator typed.
func readPassword(r io.Reader) (string, error) {
	line, err := bufio.NewReader(r).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	line = strings.TrimRight(line, "\r\n")
	if line == "" {
		return "", errors.New("no password on stdin: pipe one in, e.g. `printf '%s' 'twelve characters' | <container> hash-password`")
	}
	if len(line) < minPasswordLength {
		return "", fmt.Errorf("that password is %d characters; twelve is the floor", len(line))
	}
	if strings.EqualFold(line, "changeme") {
		return "", errors.New(`"changeme" is the default password of every tutorial; choose another one`)
	}
	return line, nil
}

// randomToken is 32 bytes of base64url: a link nobody can guess, short enough to
// copy out of a log by hand.
func randomToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// hashToken is what the volume holds: a fast hash is enough, because the token
// itself is 256 bits of randomness.
func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// randomPassword is 24 characters of base64url: 144 bits, short enough to type
// from a screen and long enough that nobody guesses it. It is what
// reset-password prints, and nothing else.
func randomPassword() (string, error) {
	buf := make([]byte, 18)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func boolean(name string) (bool, error) {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return false, nil
	}
	value, err := strconv.ParseBool(raw)
	if err != nil {
		return false, fmt.Errorf("%s is not a boolean: %q", name, raw)
	}
	return value, nil
}

func intInRange(name, fallback string, lo, hi int) (int, error) {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		raw = fallback
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < lo || value > hi {
		return 0, fmt.Errorf("%s is not a number between %d and %d: %q", name, lo, hi, raw)
	}
	return value, nil
}

func hours(name, fallback string, lo, hi int) (time.Duration, error) {
	value, err := intInRange(name, fallback, lo, hi)
	if err != nil {
		return 0, err
	}
	return time.Duration(value) * time.Hour, nil
}
