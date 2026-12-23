// Package accounts holds the controller panel's additional accounts beside the
// built-in first operator: roles, permissions, installation scope and the
// password-hash record kept in state.json. The first operator stays owned by
// the operator record (and cmd/awg-controller's CONTROLLER_PASSWORD handling)
// and is always a super administrator.
//
// Nothing here touches the disk or HTTP; internal/store persists these values
// and internal/server authenticates and authorizes with them.
package accounts

import (
	"errors"
	"strings"
)

// MaxAccounts bounds the additional accounts in one state document.
const MaxAccounts = 256

// MinPasswordLength is the floor for a password a person types for a managed
// account. It matches the first-run page and CONTROLLER_PASSWORD.
const MinPasswordLength = 12

// MaxPasswordLength refuses an oversized body before argon2id sees it.
const MaxPasswordLength = 4096

// Errors the HTTP layer maps to 400, 404 and 409.
var (
	ErrInvalid  = errors.New("invalid account")
	ErrConflict = errors.New("account conflict")
	ErrNotFound = errors.New("account not found")
)

// PrimaryUserID is the id the built-in first operator is reported under. A
// managed account may never carry it.
const PrimaryUserID = "primary"

// Roles.
const (
	// RoleSuperAdmin does everything the built-in first operator can,
	// including managing accounts, join keys and the events page.
	RoleSuperAdmin = "super_admin"
	// RoleFeature is a chosen set of permissions; Permissions carries them.
	RoleFeature = "feature"
	// RoleServerAdmin manages the fleet's installations, servers and clients
	// (rename, revoke, create/update/delete servers, manage clients and queue
	// commands), but not join keys, the events log or accounts.
	RoleServerAdmin = "server_admin"
	// RoleServerConfig edits and operates the servers of selected
	// installations only: update servers, manage clients and queue commands.
	// No creating/deleting servers or installations, no keys, events or
	// accounts.
	RoleServerConfig = "server_config"
	// RoleViewer reads the fleet, keys and events and asks named reads, but
	// changes nothing.
	RoleViewer = "viewer"
)

// Permissions. Each names one area of the controller's own surface; the
// installation's contract scopes are checked separately.
const (
	PermFleetView           = "fleet.view"
	PermInstallationsRename = "installations.rename"
	PermInstallationsDelete = "installations.delete"
	PermServersCreate       = "servers.create"
	PermServersUpdate       = "servers.update"
	PermServersDelete       = "servers.delete"
	PermClientsManage       = "clients.manage"
	PermCommandsRead        = "commands.read"
	// PermCommandsRun is retired: the raw request console was removed. It is
	// still accepted in stored accounts and normalised to PermCommandsRead.
	PermCommandsRun = "commands.run"
	PermKeysView    = "keys.view"
	PermKeysIssue   = "keys.issue"
	PermKeysRevoke  = "keys.revoke"
	PermEventsView  = "events.view"
	PermUsersManage = "users.manage"
)

var allPermissions = []string{
	PermFleetView,
	PermInstallationsRename,
	PermInstallationsDelete,
	PermServersCreate,
	PermServersUpdate,
	PermServersDelete,
	PermClientsManage,
	PermCommandsRead,
	PermKeysView,
	PermKeysIssue,
	PermKeysRevoke,
	PermEventsView,
	PermUsersManage,
}

var rolePresets = map[string][]string{
	RoleServerAdmin: {
		PermFleetView,
		PermInstallationsRename, PermInstallationsDelete,
		PermServersCreate, PermServersUpdate, PermServersDelete,
		PermClientsManage,
		PermCommandsRead,
	},
	RoleServerConfig: {
		PermFleetView,
		PermServersUpdate,
		PermClientsManage,
		PermCommandsRead,
	},
	RoleViewer: {
		PermFleetView,
		PermKeysView,
		PermEventsView,
		PermCommandsRead,
	},
}

// Roles lists every role in the order the page offers it.
var Roles = []string{RoleSuperAdmin, RoleFeature, RoleServerAdmin, RoleServerConfig, RoleViewer}

// AllPermissions returns the complete permission catalogue in order.
func AllPermissions() []string {
	out := make([]string, len(allPermissions))
	copy(out, allPermissions)
	return out
}

// ValidRole reports whether role is known.
func ValidRole(role string) bool {
	for _, r := range Roles {
		if r == role {
			return true
		}
	}
	return false
}

// ValidPermission reports whether p is in the catalogue.
func ValidPermission(p string) bool {
	for _, known := range allPermissions {
		if known == p {
			return true
		}
	}
	return false
}

// PermissionsFor is the effective permission set of a role. RoleFeature uses
// the normalised custom list; every other role ignores it.
func PermissionsFor(role string, custom []string) []string {
	if role == RoleSuperAdmin {
		return AllPermissions()
	}
	if role == RoleFeature {
		return normalize(custom)
	}
	preset := rolePresets[role]
	out := make([]string, len(preset))
	copy(out, preset)
	return out
}

// normalize drops unknown and reserved permissions, adds the prerequisites a
// working page needs (every account can open the fleet, key actions imply
// seeing the keys page), and returns catalogue order.
func normalize(in []string) []string {
	set := make(map[string]bool, len(in))
	for _, p := range in {
		if p == PermCommandsRun {
			p = PermCommandsRead
		}
		if p == PermUsersManage || !ValidPermission(p) {
			continue
		}
		set[p] = true
	}
	if len(set) == 0 {
		return nil
	}
	// Every signed-in account lands on the fleet and every scoped action is
	// reached from it, so the account can read the fleet pages it is scoped
	// to. A keys action needs the page that offers it.
	set[PermFleetView] = true
	if set[PermKeysIssue] || set[PermKeysRevoke] {
		set[PermKeysView] = true
	}
	out := make([]string, 0, len(set))
	for _, p := range allPermissions {
		if set[p] && p != PermUsersManage {
			out = append(out, p)
		}
	}
	return out
}

// Principal is one authenticated identity. It is rebuilt from the current
// account on every request, so role, permission, scope and disable changes
// apply immediately.
type Principal struct {
	Username        string   `json:"username"`
	UserID          string   `json:"user_id,omitempty"`
	Role            string   `json:"role"`
	Permissions     []string `json:"permissions"`
	InstallationIDs []string `json:"installation_ids,omitempty"`
	Builtin         bool     `json:"builtin,omitempty"`
	SessionVersion  uint64   `json:"-"`
}

// AllInstallations reports whether the principal may reach every
// installation, including ones enrolled later.
func (p Principal) AllInstallations() bool { return len(p.InstallationIDs) == 0 }

// Has reports whether the principal carries permission p.
func (p Principal) Has(permission string) bool {
	for _, known := range p.Permissions {
		if known == permission {
			return true
		}
	}
	return false
}

// CanAccessInstallation reports whether the principal's scope includes id.
func (p Principal) CanAccessInstallation(id string) bool {
	if p.AllInstallations() {
		return true
	}
	for _, known := range p.InstallationIDs {
		if known == id {
			return true
		}
	}
	return false
}

// BuiltinPrincipal is the first operator: every permission, every
// installation, every global page.
func BuiltinPrincipal(username string) Principal {
	return Principal{
		Username:    username,
		UserID:      PrimaryUserID,
		Role:        RoleSuperAdmin,
		Permissions: AllPermissions(),
		Builtin:     true,
	}
}

// User is one managed account as stored in state.json.
type User struct {
	ID              string   `json:"id"`
	Username        string   `json:"username"`
	PasswordHash    string   `json:"password_hash"`
	Role            string   `json:"role"`
	Permissions     []string `json:"permissions,omitempty"`
	InstallationIDs []string `json:"installation_ids,omitempty"`
	Disabled        bool     `json:"disabled,omitempty"`
	SessionVersion  uint64   `json:"session_version,omitempty"`
	CreatedAt       float64  `json:"created_at"`
	UpdatedAt       float64  `json:"updated_at"`
}

// EffectivePermissions is the account's current permission set.
func (u *User) EffectivePermissions() []string {
	return PermissionsFor(u.Role, u.Permissions)
}

// Principal projects an account; the caller checks Disabled before using it.
func (u *User) Principal() Principal {
	ids := make([]string, len(u.InstallationIDs))
	copy(ids, u.InstallationIDs)
	return Principal{
		Username:        u.Username,
		UserID:          u.ID,
		Role:            u.Role,
		Permissions:     u.EffectivePermissions(),
		InstallationIDs: ids,
		SessionVersion:  u.SessionVersion,
	}
}

// Clone returns a copy that shares no slices with u.
func (u User) Clone() User {
	out := u
	out.Permissions = append([]string(nil), u.Permissions...)
	out.InstallationIDs = append([]string(nil), u.InstallationIDs...)
	return out
}

// ValidateUsername checks a login name: 1-64 characters, no whitespace or
// colon (the session payload separates with a colon-free format, and a space is
// what a copy-paste adds), no control characters and no "|" (the legacy
// payload separator; managed cookies encode the name, but keeping names
// portable avoids surprises). The built-in operator's historical validator is
// the same rule without the "|" check for names already configured.
func ValidateUsername(name string) error {
	switch {
	case name == "":
		return errors.New("a username is required")
	case len(name) > 64:
		return errors.New("a username is at most 64 characters")
	case strings.ContainsAny(name, " :|\t\r\n"):
		return errors.New("a username carries no spaces, colon or vertical bar")
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return errors.New("a username cannot contain control characters")
		}
	}
	return nil
}

// ValidatePassword checks a password chosen for a managed account.
func ValidatePassword(password string) error {
	switch {
	case len(password) < MinPasswordLength:
		return errors.New("the password must be at least 12 characters")
	case len(password) > MaxPasswordLength:
		return errors.New("the password is too long")
	case strings.EqualFold(password, "changeme"):
		return errors.New(`"changeme" is refused; choose another password`)
	}
	return nil
}

// ValidateStored checks one account as it comes back from state.json.
func ValidateStored(u *User) error {
	if u.ID == "" || u.ID == PrimaryUserID {
		return errors.New("missing or reserved id")
	}
	if err := ValidateUsername(u.Username); err != nil {
		return err
	}
	if u.PasswordHash == "" {
		return errors.New("missing password hash")
	}
	if !ValidRole(u.Role) {
		return errors.New("unknown role " + u.Role)
	}
	if u.SessionVersion == 0 {
		u.SessionVersion = 1
	}
	switch u.Role {
	case RoleSuperAdmin:
		u.Permissions = nil
		u.InstallationIDs = nil
	case RoleFeature:
		perms, err := ValidateCustomPermissions(u.Permissions)
		if err != nil {
			return err
		}
		u.Permissions = perms
	default:
		u.Permissions = nil
	}
	return ValidateScope(u.Role, u.InstallationIDs)
}

// ValidateUsers checks the whole account list and returns its highest session
// version, which is the persisted generation floor.
func ValidateUsers(users []User) (uint64, error) {
	if len(users) > MaxAccounts {
		return 0, errors.New("too many accounts")
	}
	seenName := make(map[string]bool, len(users))
	seenID := make(map[string]bool, len(users))
	var generation uint64
	for i := range users {
		u := &users[i]
		if err := ValidateStored(u); err != nil {
			return 0, err
		}
		if u.SessionVersion > generation {
			generation = u.SessionVersion
		}
		key := strings.ToLower(u.Username)
		if seenName[key] {
			return 0, errors.New("duplicate username " + u.Username)
		}
		seenName[key] = true
		if seenID[u.ID] {
			return 0, errors.New("duplicate account id")
		}
		seenID[u.ID] = true
	}
	return generation, nil
}

// ValidateCustomPermissions checks the permissions stored for a feature
// account: at least one, no unknown name and never users.manage (handing that
// out would let a custom account create a super administrator).
func ValidateCustomPermissions(in []string) ([]string, error) {
	if len(in) == 0 {
		return nil, errors.New("choose at least one permission for a custom account")
	}
	seen := make(map[string]bool, len(in))
	for _, p := range in {
		if p == PermUsersManage {
			return nil, errors.New("managing accounts is reserved for super administrators")
		}
		if p == PermCommandsRun {
			p = PermCommandsRead
		}
		if !ValidPermission(p) {
			return nil, errors.New("unknown permission " + p)
		}
		seen[p] = true
	}
	clean := make([]string, 0, len(seen))
	for _, p := range allPermissions {
		if seen[p] {
			clean = append(clean, p)
		}
	}
	return normalize(clean), nil
}

// ValidateScope checks the installation ids. Any role except super_admin may
// be restricted; selected-server-configuration accounts must name at least one
// installation.
func ValidateScope(role string, ids []string) error {
	if role == RoleSuperAdmin {
		return nil
	}
	if role == RoleServerConfig && len(ids) == 0 {
		return errors.New("a selected-server-configurations account needs at least one installation")
	}
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if id == "" || strings.ContainsAny(id, " \t\r\n|") {
			return errors.New("installation ids cannot be empty or contain whitespace")
		}
		if seen[id] {
			return errors.New("installation " + id + " is listed twice")
		}
		seen[id] = true
	}
	return nil
}

// CleanIDs trims and de-duplicates installation ids for a request. Shape
// validation is ValidateScope's job after cleaning.
func CleanIDs(ids []string) []string {
	if len(ids) == 0 {
		return nil
	}
	out := make([]string, 0, len(ids))
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
