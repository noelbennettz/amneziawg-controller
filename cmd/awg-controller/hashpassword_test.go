package main

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"amneziawg-controller/internal/server"
)

// TestAPastedHashIsStoredAsGiven: the value `hash-password` prints goes into the
// compose file, and the start stores it byte for byte. Hashing a hash would
// leave a password nobody can type, and the panel has no other way in.
func TestAPastedHashIsStoredAsGiven(t *testing.T) {
	dir := t.TempDir()
	st := openStore(t, dir)
	defer st.Close()

	hash, err := server.HashPassword("a long enough password")
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	if _, err := quiet(t, func() error {
		return bootstrapPassword(st, settings{User: "admin", Password: hash})
	}); err != nil {
		t.Fatalf("bootstrap with a pasted hash: %v", err)
	}
	if got := st.Operator().PasswordHash; got != hash {
		t.Errorf("the pasted hash was not stored as given:\n got %s\nwant %s", got, hash)
	}
	ok, err := server.VerifyPassword(st.Operator().PasswordHash, "a long enough password")
	if err != nil || !ok {
		t.Errorf("the pasted hash does not verify against its plaintext (ok=%v, err=%v)", ok, err)
	}

	// The same value on the next start is not a change: it must not rewrite
	// the volume.
	before := st.Operator().UpdatedAt
	if _, err := quiet(t, func() error {
		return bootstrapPassword(st, settings{User: "admin", Password: hash})
	}); err != nil {
		t.Fatalf("second start: %v", err)
	}
	if st.Operator().UpdatedAt != before {
		t.Error("an unchanged pasted hash rewrote the operator row")
	}
}

// TestAPastedHashIsChecked: a string that only looks like a hash, one asking for
// more memory than the service will run, and a hash of the default password are
// all refused before anything is stored.
func TestAPastedHashIsChecked(t *testing.T) {
	valid, err := server.HashPassword("a long enough password")
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	parts := strings.Split(valid, "$")
	forge := func(version, params string) string {
		return "$argon2id$" + version + "$" + params + "$" + parts[4] + "$" + parts[5]
	}
	changeme, err := server.HashPassword("changeme")
	if err != nil {
		t.Fatalf("hash: %v", err)
	}

	for name, value := range map[string]string{
		"a truncated hash":                  "$argon2id$v=19$m=19456,t=2,p=1$onlythree",
		"a version this build does not run": forge("v=16", "m=19456,t=2,p=1"),
		"parameters above the ceiling":      forge("v=19", "m=999999999,t=2,p=1"),
		"a hash of changeme":                changeme,
	} {
		dir := t.TempDir()
		st := openStore(t, dir)
		_, err := quiet(t, func() error { return bootstrapPassword(st, settings{User: "admin", Password: value}) })
		st.Close()
		if err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

// TestHashPasswordPrintsAHashItTakes: the command and the start agree, which is
// the whole point of the pair.
func TestHashPasswordPrintsAHashItTakes(t *testing.T) {
	var out bytes.Buffer
	if err := hashPassword(strings.NewReader("a long enough password\n"), &out); err != nil {
		t.Fatalf("hash-password: %v", err)
	}
	hash := strings.SplitN(out.String(), "\n", 2)[0]
	if err := server.ValidHash(hash); err != nil {
		t.Fatalf("what hash-password printed is not a hash this service runs: %v", err)
	}
	ok, err := server.VerifyPassword(hash, "a long enough password")
	if err != nil || !ok {
		t.Errorf("the printed hash does not verify (ok=%v, err=%v)", ok, err)
	}
	if !strings.Contains(out.String(), "$$") {
		t.Error("the output does not warn about compose interpolating $")
	}

	for name, input := range map[string]string{"nothing": "", "a newline": "\n", "short": "short\n", "the default": "changeme\n"} {
		if err := hashPassword(strings.NewReader(input), io.Discard); err == nil {
			t.Errorf("%s was hashed", name)
		}
	}
}
