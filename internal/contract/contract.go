// Package contract is this repository's copy of the wire protocol an
// installation speaks, and of the limits the installation enforces on the other
// side of it.
//
// Copied from noelbennettz/amneziawg-ui at commit f16f617 - web-ui/api/
// controller.go, web-ui/api/types.go and internal/config/controller.go - where
// ControllerAPIVersion is 4. Nothing here is imported from that module: the two
// repositories deploy independently, and a copy that can drift is what makes an
// underspecified contract visible. The conformance suite is what keeps the copy
// honest.
//
// When the installation bumps ControllerAPIVersion, this file is re-copied and
// the new commit is recorded above. That is the whole update procedure.
package contract

// APIVersion is the revision of the wire this file describes. A beat whose
// API version is above it is refused with 426 rather than guessed at.
const APIVersion = 4

// LowestCommandVersion is the oldest installation that reads work out of a
// reply. Revisions 1-2 answer the beat and ignore its body, so a command sent
// there would sit in the queue until it expired.
const LowestCommandVersion = 3

// Limits on the receiving side. The first ones are the installation's, and the
// controller has to reason about them together (see CONTRACT.md): a command is
// re-offered only inside the window in which the installation still remembers
// having run it.
const (
	// WaitCap is the longest a beat may be held. The installation asks for 25
	// and times the request out 15 s later.
	WaitCap = 25

	// ExecutedKeep and ExecutedTTL are how long an installation remembers the
	// ids it ran: 128 of them, for one hour.
	ExecutedKeep = 128
	ExecutedTTL  = 3600

	// CommandTimeout is the installation's ceiling on one command. A slower
	// request comes back as a result with Error set, not with a status.
	CommandTimeout = 30

	// ResultCap is the installation's ceiling on one result body; a longer
	// body arrives Truncated.
	ResultCap = 256 << 10

	// FastReply is what the installation counts as "answered at once". A reply
	// that comes back faster than this makes it fall back to its configured
	// interval, so an idle reply is held for at least this long.
	FastReply = 1

	// MinRetry and MaxRetry clamp RetryAfterSeconds.
	MinRetry = 5
	MaxRetry = 3600

	// BodyLimit is the controller's own cap on a beat, and it is smaller than
	// the installation's 4 MiB default on purpose.
	BodyLimit = 1 << 20

	// MinTokenLength is the shortest value the installation accepts in
	// WEB_UI_CONTROLLER_TOKEN. A join key or an issued credential shorter than
	// this stops the container at startup, which is why nothing this service
	// hands out may be shorter.
	MinTokenLength = 32
)

// SpeaksCommands reports whether an installation at this API version executes
// the work a reply carries.
func SpeaksCommands(apiVersion int) bool {
	return apiVersion >= LowestCommandVersion
}

// Scope names an installation uses for what a credential reaches. They are also
// this service's criterion for showing a button: a route outside these names
// cannot be reached by a command either.
const (
	ScopeInstance    = "instance"
	ScopeServers     = "servers"
	ScopeClients     = "clients"
	ScopeTraffic     = "traffic"
	ScopeDiagnostics = "diagnostics"
)
