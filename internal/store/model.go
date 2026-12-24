// Package store owns the one JSON document this service keeps: installations,
// join keys, commands and the events ring. It reads the file at start, holds it
// in memory, and writes it back debounced, so a beat never waits on a disk.
package store

import (
	"amneziawg-controller/internal/accounts"
	"amneziawg-controller/internal/contract"
)

// schemaVersion is the shape of state.json. A file written by a newer build is
// refused rather than half-read: the volume is a credential store, and guessing
// at a schema is how a fleet gets locked out of its own panel.
//
//	1 - the original document: the built-in operator, installations, join
//	    keys, commands and events.
//	2 - accounts carries the additional operators beside the built-in one,
//	    and account_generation is the monotonic session-version counter.
const schemaVersion = 2

// eventRing is how many events are kept. It answers "who stopped that server
// yesterday" and is far from history; when it stops being enough, that is the
// signal for a real store.
const eventRing = 5000

// state is the file. Everything is keyed by id, and the sizes are tens of
// installations and a few hundred commands.
type state struct {
	Schema            int                      `json:"schema"`
	Operator          Operator                 `json:"operator"`
	Accounts          []accounts.User          `json:"accounts,omitempty"`
	AccountGeneration uint64                   `json:"account_generation,omitempty"`
	Installations     map[string]*Installation `json:"installations"`
	InstanceIndex     map[string]string        `json:"instance_index"`
	JoinKeys          map[string]*JoinKey      `json:"join_keys"`
	Commands          map[string]*Command      `json:"commands"`
	Events            []Event                  `json:"events"`
}

// Operator is the one login this service has. The password is a PHC string; the
// plaintext never reaches this package.
//
// A first start has no password: SetupTokenHash holds the digest of a token
// minted at startup and printed to the log once, and while it is there the panel
// serves the setup page and nothing else. Only the digest is kept, because the
// file sits on the volume and a copy of it must not be a way in.
type Operator struct {
	User           string  `json:"user"`
	PasswordHash   string  `json:"password_hash"`
	SessionVersion uint64  `json:"session_version,omitempty"`
	UpdatedAt      float64 `json:"updated_at"`
	SetupExpires   float64 `json:"setup_expires,omitempty"`
	SetupTokenHash string  `json:"setup_token_sha256,omitempty"`
}

// Installation is one enrolled box, as the last beat described it.
type Installation struct {
	ID   string `json:"id"`   // this service's row id, stable across rotation
	Name string `json:"name"` // from the join key's label, editable

	InstanceID  string  `json:"instance_id"`
	TokenHash   string  `json:"token_hash"`
	TokenPrefix string  `json:"token_prefix"`
	EnrolledVia string  `json:"enrolled_via,omitempty"`
	EnrolledAt  float64 `json:"enrolled_at"`

	APIVersion   int      `json:"api_version"`
	Version      string   `json:"version"`
	Commit       string   `json:"commit"`
	Mode         string   `json:"mode"`
	RPC          bool     `json:"rpc"`
	TokenAuth    bool     `json:"token_auth"`
	Heartbeat    bool     `json:"heartbeat"`
	Scopes       []string `json:"scopes"`
	Capabilities []string `json:"capabilities"`

	// LastSeen is the controller's clock when the last beat arrived. A box's
	// own clock is not something this service can verify, and staleness is a
	// statement about arrival.
	LastSeen   float64 `json:"last_seen"`
	ReportedAt float64 `json:"reported_at"`
	Uptime     float64 `json:"uptime"`
	LastIP     string  `json:"last_ip"`

	// ObservedInterval is the measured gap between the last two beats. The
	// contract carries no heartbeat interval, so this is measured rather than
	// read - and staleness and command expiry are sized by it.
	ObservedInterval float64 `json:"observed_interval"`
	// RequestedRetry is the retry_after_seconds this service last asked for.
	RequestedRetry int `json:"requested_retry"`

	TotalServers  int                         `json:"total_servers"`
	TotalClients  int                         `json:"total_clients"`
	ActiveServers int                         `json:"active_servers"`
	Inventory     *contract.InstanceInventory `json:"inventory,omitempty"`

	// Conflict is set when a beat cannot be placed: the same credential with a
	// different instance_id, or an instance_id already bound to another row. A
	// human resolves it; nothing here guesses.
	Conflict string `json:"conflict,omitempty"`
}

// JoinKey is one enrolment secret.
type JoinKey struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	Hash      string  `json:"hash"`
	Prefix    string  `json:"prefix"`
	CreatedAt float64 `json:"created_at"`
	ExpiresAt float64 `json:"expires_at"`
	MaxUses   int     `json:"max_uses"`
	Uses      int     `json:"uses"`
	// BoundInstance, when set, is the installation this key may enrol or
	// rotate. It keeps a rotation key issued from a scoped installation from
	// becoming a fleet-wide join key.
	BoundInstance string  `json:"bound_instance,omitempty"`
	RevokedAt     float64 `json:"revoked_at,omitempty"`
	// Installations names the instance_ids this key enrolled. Use counting is
	// per newly bound instance_id, so the same box re-enrolling from a restored
	// volume does not burn a second use - and a used key stays dead for
	// everybody else.
	Installations []string `json:"installations,omitempty"`
}
