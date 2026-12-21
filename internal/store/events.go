package store

// Event is one line of the audit trail. It never carries a credential, a
// session value or a config body.
type Event struct {
	At           float64 `json:"at"`
	Kind         string  `json:"kind"`
	Installation string  `json:"installation,omitempty"`
	Actor        string  `json:"actor,omitempty"`
	Detail       string  `json:"detail,omitempty"`
	IP           string  `json:"ip,omitempty"`
}

// Event kinds.
const (
	EventEnrolled       = "enrolled"
	EventBeatRefused    = "beat-refused"
	EventContractTooNew = "contract-too-new"
	EventConflict       = "conflict"
	EventCommandQueued  = "command-queued"
	EventCommandAcked   = "command-acked"
	EventCommandFailed  = "command-failed"
	EventCommandExpired = "command-expired"
	EventJoinKeyIssued  = "join-key-issued"
	EventJoinKeyRevoked = "join-key-revoked"
	EventLogin          = "login"
	EventSetup          = "setup"
	EventLoginFailed    = "login-failed"
	EventRevoked        = "revoked"
	EventRotated        = "rotated"
	EventRenamed        = "renamed"
	EventStoreError     = "store-error"
	EventAccountCreated = "account-created"
	EventAccountUpdated = "account-updated"
	EventAccountDeleted = "account-deleted"
)
