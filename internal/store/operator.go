package store

// Operator returns the row's login, or an empty one on a first start.
func (s *Store) Operator() Operator {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.data.Operator
}

// SetOperatorPassword stores the argon2id string. The plaintext never reaches
// this package.
func (s *Store) SetOperatorPassword(user, hash string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.Operator.User = user
	s.data.Operator.PasswordHash = hash
	s.data.Operator.UpdatedAt = s.clock()
	s.touch()
}
