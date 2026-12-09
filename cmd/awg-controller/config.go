package main

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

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
		User:       "admin",
		Password:   os.Getenv("CONTROLLER_PASSWORD"),
		SessionTTL: 12 * time.Hour,
		TLSCert:    strings.TrimSpace(os.Getenv("CONTROLLER_TLS_CERT")),
		TLSKey:     strings.TrimSpace(os.Getenv("CONTROLLER_TLS_KEY")),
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

	if (cfg.TLSCert == "") != (cfg.TLSKey == "") {
		return cfg, errors.New("CONTROLLER_TLS_CERT and CONTROLLER_TLS_KEY go together")
	}
	return cfg, nil
}

// bootstrapPassword makes the operator's password true on every start: the
// environment is the written intent, the hash in the volume is what it amounts
// to. A generated password is printed once, on the start that generated it.
func bootstrapPassword(st *store.Store, cfg settings) error {
	operator := st.Operator()

	if cfg.Password == "" {
		if operator.PasswordHash != "" {
			return nil
		}
		generated, err := randomPassword()
		if err != nil {
			return err
		}
		hash, err := server.HashPassword(generated)
		if err != nil {
			return err
		}
		st.SetOperatorPassword(cfg.User, hash)
		st.Sync()
		log.Printf("==============================================================================")
		log.Printf(" no CONTROLLER_PASSWORD was set, so this start generated one")
		log.Printf(" user:     %s", cfg.User)
		log.Printf(" password: %s", generated)
		log.Printf(" It is stored as an argon2id hash and will not be shown again. To change it,")
		log.Printf(" set CONTROLLER_PASSWORD and restart.")
		log.Printf("==============================================================================")
		return nil
	}

	if len(cfg.Password) < 12 {
		return fmt.Errorf("CONTROLLER_PASSWORD is %d characters; this panel guards every installation in the fleet, so twelve is the floor", len(cfg.Password))
	}
	if strings.EqualFold(cfg.Password, "changeme") {
		return errors.New("CONTROLLER_PASSWORD is the default password of every tutorial; choose another one")
	}
	if operator.PasswordHash != "" {
		if ok, err := server.VerifyPassword(operator.PasswordHash, cfg.Password); err == nil && ok {
			return nil
		}
	}
	hash, err := server.HashPassword(cfg.Password)
	if err != nil {
		return err
	}
	st.SetOperatorPassword(cfg.User, hash)
	st.Sync()
	log.Printf("the operator password was taken from CONTROLLER_PASSWORD and stored as a hash")
	return nil
}

// randomPassword is 24 characters of base64url: 144 bits, short enough to type
// from a screen and long enough that nobody guesses it.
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
