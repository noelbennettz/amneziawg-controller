package store

import (
	"fmt"
	"strings"

	"amneziawg-controller/internal/accounts"
)

// AccountUpdate is one edit of a managed account. Nil fields stay as they are;
// a non-nil PasswordHash is already hashed by the server.
type AccountUpdate struct {
	Username        *string
	PasswordHash    *string
	Role            *string
	Permissions     *[]string
	InstallationIDs *[]string
	Disabled        *bool
}

// Accounts returns every managed account, in creation order, copied.
func (s *Store) Accounts() []accounts.User {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]accounts.User, len(s.data.Accounts))
	for i := range s.data.Accounts {
		out[i] = s.data.Accounts[i].Clone()
	}
	return out
}

// Account returns the managed account with this id.
func (s *Store) Account(id string) (accounts.User, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.data.Accounts {
		if s.data.Accounts[i].ID == id {
			return s.data.Accounts[i].Clone(), true
		}
	}
	return accounts.User{}, false
}

// AccountByName returns the managed account with this exact username. It is
// the login lookup; usernames are unique case-insensitively.
func (s *Store) AccountByName(username string) (accounts.User, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.data.Accounts {
		if s.data.Accounts[i].Username == username {
			return s.data.Accounts[i].Clone(), true
		}
	}
	return accounts.User{}, false
}

// CreateAccount adds a managed account and advances the session generation.
// The password hash is supplied by the caller, already validated as a hash.
func (s *Store) CreateAccount(username, passwordHash, role string, permissions, installationIDs []string, disabled bool, actor string) (accounts.User, error) {
	if err := accounts.ValidateUsername(username); err != nil {
		return accounts.User{}, fmt.Errorf("%w: %s", accounts.ErrInvalid, err)
	}
	if passwordHash == "" {
		return accounts.User{}, fmt.Errorf("%w: a password is required", accounts.ErrInvalid)
	}
	if !accounts.ValidRole(role) {
		return accounts.User{}, fmt.Errorf("%w: unknown role %q", accounts.ErrInvalid, role)
	}
	perms, err := validatePermissions(role, permissions)
	if err != nil {
		return accounts.User{}, err
	}
	ids := accounts.CleanIDs(installationIDs)
	if role == accounts.RoleSuperAdmin {
		ids = nil
	}
	if err := accounts.ValidateScope(role, ids); err != nil {
		return accounts.User{}, fmt.Errorf("%w: %s", accounts.ErrInvalid, err)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.data.Accounts) >= accounts.MaxAccounts {
		return accounts.User{}, fmt.Errorf("%w: the panel holds at most %d additional accounts", accounts.ErrInvalid, accounts.MaxAccounts)
	}
	if s.usernameTakenLocked(username, -1) {
		return accounts.User{}, fmt.Errorf("%w: the username %q is already taken", accounts.ErrConflict, username)
	}
	now := s.clock()
	version := s.data.AccountGeneration + 1
	u := accounts.User{
		ID:              NewID(),
		Username:        username,
		PasswordHash:    passwordHash,
		Role:            role,
		Permissions:     perms,
		InstallationIDs: ids,
		Disabled:        disabled,
		SessionVersion:  version,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	copyForValidate := u.Clone()
	if err := accounts.ValidateStored(&copyForValidate); err != nil {
		return accounts.User{}, fmt.Errorf("%w: %s", accounts.ErrInvalid, err)
	}
	s.data.Accounts = append(s.data.Accounts, u)
	s.data.AccountGeneration = version
	s.touch()
	s.addEventLocked(Event{At: now, Kind: EventAccountCreated, Actor: actor, Detail: username + " (" + role + ")"})
	return u.Clone(), nil
}

// UpdateAccount edits one managed account and advances the session generation,
// so every cookie that account held stops verifying from the next request.
func (s *Store) UpdateAccount(id string, in AccountUpdate, actor string) (accounts.User, error) {
	if id == accounts.PrimaryUserID {
		return accounts.User{}, fmt.Errorf("%w: the built-in operator is changed with CONTROLLER_PASSWORD or reset-password", accounts.ErrInvalid)
	}
	if in.PasswordHash != nil && *in.PasswordHash == "" {
		return accounts.User{}, fmt.Errorf("%w: the password hash cannot be empty", accounts.ErrInvalid)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	idx := -1
	for i := range s.data.Accounts {
		if s.data.Accounts[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return accounts.User{}, accounts.ErrNotFound
	}
	u := s.data.Accounts[idx].Clone()
	if in.Username != nil {
		if err := accounts.ValidateUsername(*in.Username); err != nil {
			return accounts.User{}, fmt.Errorf("%w: %s", accounts.ErrInvalid, err)
		}
		if s.usernameTakenLocked(*in.Username, idx) {
			return accounts.User{}, fmt.Errorf("%w: the username %q is already taken", accounts.ErrConflict, *in.Username)
		}
		u.Username = *in.Username
	}
	if in.Role != nil {
		if !accounts.ValidRole(*in.Role) {
			return accounts.User{}, fmt.Errorf("%w: unknown role %q", accounts.ErrInvalid, *in.Role)
		}
		u.Role = *in.Role
		if u.Role != accounts.RoleFeature {
			u.Permissions = nil
		}
	}
	if in.Permissions != nil || u.Role == accounts.RoleFeature {
		raw := u.Permissions
		if in.Permissions != nil {
			raw = *in.Permissions
		}
		perms, err := validatePermissions(u.Role, raw)
		if err != nil {
			return accounts.User{}, err
		}
		u.Permissions = perms
	} else {
		u.Permissions = nil
	}
	if in.InstallationIDs != nil {
		u.InstallationIDs = accounts.CleanIDs(*in.InstallationIDs)
	}
	if u.Role == accounts.RoleSuperAdmin {
		u.InstallationIDs = nil
	}
	if err := accounts.ValidateScope(u.Role, u.InstallationIDs); err != nil {
		return accounts.User{}, fmt.Errorf("%w: %s", accounts.ErrInvalid, err)
	}
	if in.Disabled != nil {
		u.Disabled = *in.Disabled
	}
	if in.PasswordHash != nil {
		u.PasswordHash = *in.PasswordHash
	}
	version := s.data.AccountGeneration + 1
	u.SessionVersion = version
	u.UpdatedAt = s.clock()
	copyForValidate := u.Clone()
	if err := accounts.ValidateStored(&copyForValidate); err != nil {
		return accounts.User{}, fmt.Errorf("%w: %s", accounts.ErrInvalid, err)
	}
	s.data.Accounts[idx] = u
	s.data.AccountGeneration = version
	s.touch()
	s.addEventLocked(Event{At: u.UpdatedAt, Kind: EventAccountUpdated, Actor: actor, Detail: u.Username + " (" + u.Role + ")"})
	return u.Clone(), nil
}

// DeleteAccount removes one managed account. Its cookies stop verifying at
// once because the next request can no longer find it.
func (s *Store) DeleteAccount(id, actor string) error {
	if id == accounts.PrimaryUserID {
		return fmt.Errorf("%w: the built-in operator cannot be deleted", accounts.ErrInvalid)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := -1
	for i := range s.data.Accounts {
		if s.data.Accounts[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return accounts.ErrNotFound
	}
	name := s.data.Accounts[idx].Username
	s.data.Accounts = append(s.data.Accounts[:idx], s.data.Accounts[idx+1:]...)
	s.touch()
	s.addEventLocked(Event{At: s.clock(), Kind: EventAccountDeleted, Actor: actor, Detail: name})
	return nil
}

func validatePermissions(role string, in []string) ([]string, error) {
	if role != accounts.RoleFeature {
		return nil, nil
	}
	perms, err := accounts.ValidateCustomPermissions(in)
	if err != nil {
		return nil, fmt.Errorf("%w: %s", accounts.ErrInvalid, err)
	}
	return perms, nil
}

func (s *Store) usernameTakenLocked(name string, except int) bool {
	for i := range s.data.Accounts {
		if i != except && strings.EqualFold(s.data.Accounts[i].Username, name) {
			return true
		}
	}
	return false
}
