package server

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"
)

// Password parameters: RFC 9106's second recommended option, which is what the
// ecosystem settled on. A fleet panel that hashes cheaply is a fleet panel that
// has been attacked.
const (
	argonMemory  = 19 * 1024 // KiB
	argonTime    = 2
	argonThreads = 1
	argonSaltLen = 16
	argonKeyLen  = 32

	// Ceilings on a hash read back from the volume: a stored string can be
	// attacker-supplied, and a hash that asks for 4 GiB must be refused rather
	// than run.
	maxArgonMemory  = 256 * 1024
	maxArgonTime    = 10
	maxArgonThreads = 8
)

// HashPassword returns a PHC argon2id string.
func HashPassword(password string) (string, error) {
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, argonMemory, argonTime, argonThreads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key)), nil
}

// verifyPassword is the one path to argon2id verification inside a request. A
// small semaphore bounds how many 19 MiB derivations can run at once, so a burst
// of concurrent login attempts cannot exhaust memory while the limiter catches
// up.
func (s *Server) verifyPassword(stored, password string) (bool, error) {
	if s.verifySem != nil {
		s.verifySem <- struct{}{}
		defer func() { <-s.verifySem }()
	}
	return VerifyPassword(stored, password)
}

// VerifyPassword checks a password against a stored PHC string, refusing a hash
// whose parameters exceed the ceilings above.
func VerifyPassword(stored, password string) (bool, error) {
	memory, iterations, threads, salt, want, err := parseHash(stored)
	if err != nil {
		return false, err
	}
	got := argon2.IDKey([]byte(password), salt, iterations, memory, threads, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

// ValidHash reports whether encoded is a hash this service will run: the same
// parse and the same ceilings, without a password to try. CONTROLLER_PASSWORD
// may carry a hash made elsewhere, and that string is attacker-supplied in the
// same sense a stored one is - argon2id allocates what the parameters ask for.
func ValidHash(encoded string) error {
	_, _, _, _, _, err := parseHash(encoded)
	return err
}

// parseHash reads "$argon2id$v=19$m=...,t=...,p=...$<salt>$<key>".
func parseHash(stored string) (uint32, uint32, uint8, []byte, []byte, error) {
	parts := strings.Split(stored, "$")
	// ["", "argon2id", "v=19", "m=..,t=..,p=..", salt, key]
	if len(parts) != 6 || parts[1] != "argon2id" {
		return 0, 0, 0, nil, nil, errors.New("not an argon2id hash")
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return 0, 0, 0, nil, nil, errors.New("argon2 version")
	}
	var memory, iterations uint32
	var threads uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memory, &iterations, &threads); err != nil {
		return 0, 0, 0, nil, nil, errors.New("argon2 parameters")
	}
	if memory > maxArgonMemory || iterations > maxArgonTime || threads > maxArgonThreads || threads == 0 || memory == 0 {
		return 0, 0, 0, nil, nil, errors.New("argon2 parameters above the ceiling this service will run")
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(salt) == 0 {
		return 0, 0, 0, nil, nil, errors.New("argon2 salt")
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(want) == 0 {
		return 0, 0, 0, nil, nil, errors.New("argon2 key")
	}
	return memory, iterations, threads, salt, want, nil
}
