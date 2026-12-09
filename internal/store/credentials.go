package store

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"strings"
)

// Credential prefixes. They are how an operator tells a join key from an issued
// credential at a glance, and how this service can say which of the two it was
// handed without storing either.
const (
	JoinKeyPrefix    = "awgj_"
	CredentialPrefix = "awgn_"
)

// tokenBytes is the entropy in a join key or an issued credential. 24 bytes is
// 192 bits, and the encoded length (32 characters) clears the installation's
// 32-character minimum in WEB_UI_CONTROLLER_TOKEN even before the prefix.
const tokenBytes = 24

// idBytes sizes this service's own row ids.
const idBytes = 12

// HashToken is what is stored, and what an inbound beat is looked up by. The
// plaintext of a credential exists in one memory and in one reply.
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// NewToken returns a fresh secret with the given prefix.
func NewToken(prefix string) string {
	return prefix + newRandom(tokenBytes)
}

// NewID returns a fresh row or command id.
func NewID() string { return newRandom(idBytes) }

// PrefixOf is the eight characters kept for recognition. It is inside the
// fixed part of every token, so it identifies the kind, not the secret.
func PrefixOf(token string) string {
	if len(token) <= 8 {
		return token
	}
	return token[:8]
}

// ConstantTimeEqual compares two strings without leaking where they differ.
func ConstantTimeEqual(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// IsJoinKey reports whether a presented value is shaped like a join key. Used
// only to pick which collection to search first; the hash lookup decides.
func IsJoinKey(token string) bool { return strings.HasPrefix(token, JoinKeyPrefix) }

func newRandom(n int) string {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		// crypto/rand does not fail on any platform this ships on; if it ever
		// does, a guessable credential is worse than a refusal to start.
		panic("store: no randomness: " + err.Error())
	}
	return base64.RawURLEncoding.EncodeToString(buf)
}
