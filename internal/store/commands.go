package store

// Command is one queued request. Its id is never regenerated: it is the
// installation's deduplication key, and a re-offer has to carry the same one.
type Command struct {
	ID           string `json:"id"`
	Installation string `json:"installation"`
	Method       string `json:"method"`
	Path         string `json:"path"`
	// Command request and result bodies carry tunnel configuration and private
	// keys. They stay in memory for the life of the process and are never
	// serialized into state.json; the has-body flags survive so a restart can
	// retire a command whose body it cannot replay.
	Body      string  `json:"-"`
	HasBody   bool    `json:"has_body,omitempty"`
	Label     string  `json:"label,omitempty"`
	Actor     string  `json:"actor,omitempty"`
	CreatedAt float64 `json:"created_at"`
	ExpiresAt float64 `json:"expires_at"`
	State     string  `json:"state"`
	Attempts  int     `json:"attempts"`
	Result    *Result `json:"result,omitempty"`
}

// Result is what came back from one command.
type Result struct {
	Status      int     `json:"status"`
	Body        string  `json:"-"`
	BodyPresent bool    `json:"body_present,omitempty"`
	Truncated   bool    `json:"truncated,omitempty"`
	Error       string  `json:"error,omitempty"`
	At          float64 `json:"at"`
}

// Command states. A command leaves pending exactly once, and a failed one is
// never retried: the installation ran it, and the failure is an answer.
const (
	StatePending = "pending"
	StateOffered = "offered"
	StateAcked   = "acked"
	StateFailed  = "failed"
	StateExpired = "expired"
)
