package store

// Operator returns the row's login, or an empty one on a first start.
func (s *Store) Operator() Operator {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.data.Operator
}

// SetOperatorPassword stores the argon2id string and closes any pending first
// run. The plaintext never reaches this package.
func (s *Store) SetOperatorPassword(user, hash string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.Operator.User = user
	s.data.Operator.PasswordHash = hash
	s.data.Operator.SessionVersion++
	s.data.Operator.SetupExpires = 0
	s.data.Operator.SetupTokenHash = ""
	s.data.Operator.UpdatedAt = s.clock()
	s.touch()
}

// EndOperatorSessions advances the operator's session version so every signed
// cookie issued for the built-in login stops verifying.
func (s *Store) EndOperatorSessions() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.Operator.SessionVersion++
	s.data.Operator.UpdatedAt = s.clock()
	s.touch()
}

// SetupPending reports whether the first run is unfinished: no password, and a
// token to finish it. The token's own window is checked by the server, which
// holds the clock it is compared with.
func (s *Store) SetupPending() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.data.Operator.PasswordHash == "" && s.data.Operator.SetupTokenHash != ""
}

// BeginSetup records a fresh setup token's digest and window. A second call
// replaces the first: two links that both work are two ways in.
func (s *Store) BeginSetup(tokenHash string, expires float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.Operator.SetupTokenHash = tokenHash
	s.data.Operator.SetupExpires = expires
	s.data.Operator.UpdatedAt = s.clock()
	s.touch()
}

// CompleteSetup stores the password chosen on the first-run page, with the name
// chosen beside it when nobody configured one, and closes the window.
func (s *Store) CompleteSetup(user, hash string) {
	s.SetOperatorPassword(user, hash)
}

// ClearSetup drops a pending first run without setting a password: an
// environment password that an operator spelled out beats a leftover first run,
// and a reset-password replaces the credential it was waiting for.
func (s *Store) ClearSetup() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.Operator.SetupTokenHash = ""
	s.data.Operator.SetupExpires = 0
	s.data.Operator.UpdatedAt = s.clock()
	s.touch()
}

// ResetPassword replaces the stored hash, keeping the name, and closes any
// pending first run. It is what the reset-password command calls.
func (s *Store) ResetPassword(hash string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.Operator.PasswordHash = hash
	s.data.Operator.SessionVersion++
	s.data.Operator.SetupTokenHash = ""
	s.data.Operator.SetupExpires = 0
	s.data.Operator.UpdatedAt = s.clock()
	s.touch()
}
