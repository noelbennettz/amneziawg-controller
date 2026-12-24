package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"amneziawg-controller/internal/server"
	"amneziawg-controller/internal/store"
)

// quiet runs fn with os.Stdout captured, which is where a first start prints the
// link and where reset-password prints the password.
func quiet(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	old := os.Stdout
	os.Stdout = write
	runErr := fn()
	os.Stdout = old
	write.Close()
	out, _ := io.ReadAll(read)
	return string(out), runErr
}

func openStore(t *testing.T, dir string) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	return st
}

// TestAFirstStartMintsASetupLinkAndNoPassword: the panel never invents a
// password. With nothing in the environment and nothing in the volume it prints
// a one-time link, keeps only the digest, and leaves the first run pending.
func TestAFirstStartMintsASetupLinkAndNoPassword(t *testing.T) {
	dir := t.TempDir()
	st := openStore(t, dir)
	defer st.Close()

	out, err := quiet(t, func() error {
		return bootstrapPassword(st, settings{User: "admin"})
	})
	if err != nil {
		t.Fatalf("bootstrap: %v", err)
	}

	operator := st.Operator()
	if operator.PasswordHash != "" {
		t.Error("a first start stored a password")
	}
	if !st.SetupPending() {
		t.Fatal("a first start left no pending setup")
	}
	if !strings.Contains(out, "/setup?token=") {
		t.Errorf("the start printed no link:\n%s", out)
	}
	token := out[strings.Index(out, "/setup?token=")+len("/setup?token="):]
	token = strings.TrimSpace(strings.SplitN(token, "\n", 2)[0])
	if token == "" {
		t.Fatal("the link carries no token")
	}
	if strings.Contains(out, "\n password: ") {
		t.Errorf("the start printed something that looks like a password:\n%s", out)
	}

	// The digest in the volume is the token's, and the window is an hour.
	if got, want := operator.SetupTokenHash, store.HashToken(token); got != want {
		t.Errorf("the stored digest is not the token's")
	}
	if expires := time.Unix(int64(operator.SetupExpires), 0); expires.Before(time.Now().Add(50 * time.Minute)) {
		t.Errorf("the token expires at %s, which is less than an hour", expires)
	}
}

// TestAnEnvironmentPasswordBeatsAPendingSetup: a password in the environment is
// the operator's written intent; a leftover first run must not lock them out of
// the panel they have just configured.
func TestAnEnvironmentPasswordBeatsAPendingSetup(t *testing.T) {
	dir := t.TempDir()
	st := openStore(t, dir)
	defer st.Close()
	if _, err := quiet(t, func() error { return bootstrapPassword(st, settings{User: "admin"}) }); err != nil {
		t.Fatalf("first start: %v", err)
	}
	if !st.SetupPending() {
		t.Fatal("no pending setup to beat")
	}

	if _, err := quiet(t, func() error {
		return bootstrapPassword(st, settings{User: "admin", Password: "a long enough password"})
	}); err != nil {
		t.Fatalf("bootstrap with a password: %v", err)
	}
	operator := st.Operator()
	if st.SetupPending() {
		t.Error("the pending setup survived an environment password")
	}
	ok, err := server.VerifyPassword(operator.PasswordHash, "a long enough password")
	if err != nil || !ok {
		t.Errorf("the stored hash is not the environment's password (ok=%v, err=%v)", ok, err)
	}
}

func TestMalformedControllerUserIsRefused(t *testing.T) {
	for _, bad := range []string{"bad|name", "bad name", "v2|x", "a:b", strings.Repeat("a", 65)} {
		t.Setenv("CONTROLLER_USER", bad)
		if _, err := fromEnv(); err == nil || !strings.Contains(err.Error(), "CONTROLLER_USER") {
			t.Errorf("CONTROLLER_USER %q = %v, want a CONTROLLER_USER error", bad, err)
		}
	}
	t.Setenv("CONTROLLER_USER", "ops")
	cfg, err := fromEnv()
	if err != nil {
		t.Fatalf("valid CONTROLLER_USER: %v", err)
	}
	if cfg.User != "ops" {
		t.Errorf("cfg.User = %q, want ops", cfg.User)
	}
}

// TestTheEnvironmentPasswordFloor: the same floor the setup page applies.
func TestTheEnvironmentPasswordFloor(t *testing.T) {
	dir := t.TempDir()
	st := openStore(t, dir)
	defer st.Close()
	for _, password := range []string{"short", "changeme"} {
		if _, err := quiet(t, func() error {
			return bootstrapPassword(st, settings{User: "admin", Password: password})
		}); err == nil {
			t.Errorf("CONTROLLER_PASSWORD %q was accepted", password)
		}
	}
}

// TestResetPasswordIsTheWayBackIn: a generated password, printed once, and a new
// session key so every session ends. It refuses when the environment is set,
// because the next start would overwrite what it wrote.
func TestResetPasswordIsTheWayBackIn(t *testing.T) {
	dir := t.TempDir()
	st := openStore(t, dir)
	defer st.Close()
	if _, err := quiet(t, func() error {
		return bootstrapPassword(st, settings{User: "admin", Password: "the old long password"})
	}); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	// A started panel has a session key; the reset rotates it.
	if _, err := sessionKey(filepath.Join(dir, "secret.key")); err != nil {
		t.Fatalf("session key: %v", err)
	}
	before, err := os.ReadFile(filepath.Join(dir, "secret.key"))
	if err != nil {
		t.Fatalf("secret.key: %v", err)
	}
	st.Close()

	var out bytes.Buffer
	if err := resetPassword(settings{DataDir: dir}, &out); err != nil {
		t.Fatalf("reset: %v", err)
	}
	printed := strings.TrimSpace(strings.TrimPrefix(out.String(), "New operator password: "))
	printed = strings.SplitN(printed, "\n", 2)[0]
	if len(printed) < 12 {
		t.Errorf("the printed password is %q", printed)
	}

	after := openStore(t, dir)
	defer after.Close()
	ok, err := server.VerifyPassword(after.Operator().PasswordHash, printed)
	if err != nil || !ok {
		t.Errorf("the new password does not verify (ok=%v, err=%v)", ok, err)
	}
	if old, err := server.VerifyPassword(after.Operator().PasswordHash, "the old long password"); err == nil && old {
		t.Error("the old password still verifies")
	}
	if key, err := os.ReadFile(filepath.Join(dir, "secret.key")); err != nil || bytes.Equal(key, before) {
		t.Error("the session key was not rotated, so the old sessions still verify")
	}

	if err := resetPassword(settings{DataDir: dir, Password: "a long enough password"}, io.Discard); err == nil {
		t.Error("reset-password ran beside CONTROLLER_PASSWORD, which the next start would overwrite")
	}
}
