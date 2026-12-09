package contract

// InstanceInfo is what GET /api/instance answers on a pull-mode installation.
// A push-mode beat is this struct flattened, plus the fields of ControllerBeat.
type InstanceInfo struct {
	InstanceID string `json:"instance_id"`
	APIVersion int    `json:"api_version"`
	Version    string `json:"version"`
	Commit     string `json:"commit"`

	TotalServers  int `json:"total_servers"`
	TotalClients  int `json:"total_clients"`
	ActiveServers int `json:"active_servers"`
	// UptimeSeconds is how long the installation's process has run.
	UptimeSeconds float64 `json:"uptime_seconds"`
	// Timestamp is the installation's own clock when the document was
	// composed. Informational: staleness is measured on arrival.
	Timestamp float64 `json:"timestamp"`

	Capabilities []string           `json:"capabilities"`
	Controller   InstanceController `json:"controller"`
	// Inventory rides only on a beat - a panel that can call in reads
	// /api/servers instead - and nowhere in it is a private key, a preshared
	// key or a config.
	Inventory *InstanceInventory `json:"inventory,omitempty"`
}

// InstanceController is the management half of the document: which switch is
// on, whether the token is accepted inbound, and how much of the API a command
// may reach.
type InstanceController struct {
	Enabled   bool   `json:"enabled"`
	Mode      string `json:"mode"`
	TokenAuth bool   `json:"token_auth"`
	// Heartbeat says push mode is on, not that the beats repeat: an
	// installation with WEB_UI_CONTROLLER_HEARTBEAT_SECONDS=0 still reports
	// true here. Staleness is therefore measured from arrival times.
	Heartbeat bool `json:"heartbeat"`
	// RPC says the reply to a beat may carry work.
	RPC    bool     `json:"rpc"`
	Scopes []string `json:"scopes"`
}

// InstanceInventory is one installation's servers and clients as a beat carries
// them.
type InstanceInventory struct {
	Servers []InventoryServer `json:"servers"`
}

// InventoryServer is one server in a beat.
type InventoryServer struct {
	ID           string            `json:"id"`
	Name         string            `json:"name"`
	Protocol     string            `json:"protocol"`
	Status       string            `json:"status"`
	PublicIP     string            `json:"public_ip"`
	Endpoint     string            `json:"endpoint"`
	Port         int               `json:"port"`
	Subnet       string            `json:"subnet"`
	ClientsCount int               `json:"clients_count"`
	Clients      []InventoryClient `json:"clients"`
}

// InventoryClient is one client in a beat: identity, state, counters, expiry -
// never a key.
type InventoryClient struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Status        string   `json:"status"`
	ClientIP      string   `json:"client_ip"`
	AllowedIPs    string   `json:"allowed_ips"`
	CreatedAt     float64  `json:"created_at"`
	TrafficUsed   uint64   `json:"traffic_used"`
	TrafficLimit  uint64   `json:"traffic_limit"`
	SuspendAt     *float64 `json:"suspend_at,omitempty"`
	SuspendReason string   `json:"suspend_reason,omitempty"`
	Imported      bool     `json:"imported,omitempty"`
}

// ControllerBeat is the body of POST /api/register: the instance document,
// flattened, plus the answers to the last reply and how long the installation is
// willing to wait.
type ControllerBeat struct {
	InstanceInfo
	WaitSeconds int                `json:"wait_seconds,omitempty"`
	Results     []ControllerResult `json:"results,omitempty"`
}

// ControllerResult is what one command amounted to. Error is set when the
// request never ran; a request that ran and failed reports its status.
type ControllerResult struct {
	ID        string `json:"id"`
	Status    int    `json:"status"`
	Body      string `json:"body,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
	Error     string `json:"error,omitempty"`
}

// ControllerWork is the reply to a beat.
type ControllerWork struct {
	// Token is a credential, and it appears only in the reply to the enrolling
	// beat: a later reply carrying one would replace the stored credential
	// without anybody asking.
	Token    string              `json:"token,omitempty"`
	Commands []ControllerCommand `json:"commands,omitempty"`
	// RetryAfterSeconds overrides the installation's interval for the next
	// beat. The installation clamps it to [MinRetry, MaxRetry].
	RetryAfterSeconds int `json:"retry_after_seconds,omitempty"`
}

// ControllerCommand is one request for the installation to make against
// itself. The id is what makes a repeated delivery harmless: the installation
// runs an id once. Both ID and Expires are omitempty on the wire, so a command
// without them is silently undeduplicated and never expires - the store fills
// both before a command can be queued.
type ControllerCommand struct {
	ID      string  `json:"id"`
	Method  string  `json:"method"`
	Path    string  `json:"path"`
	Body    string  `json:"body,omitempty"`
	Expires float64 `json:"expires,omitempty"`
}
