package store

// LatestByLabel returns the newest command of one row carrying a label, which is
// how a page finds the answer to the read it asked for. Label is the key: a
// view's label is stable ("view:server-info") and a fresh read replaces the one
// before it.
func (s *Store) LatestByLabel(rowID, label string) (Command, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var newest *Command
	for _, cmd := range s.data.Commands {
		if cmd.Installation != rowID || cmd.Label != label {
			continue
		}
		if newest == nil || cmd.CreatedAt > newest.CreatedAt {
			newest = cmd
		}
	}
	if newest == nil {
		return Command{}, false
	}
	return *newest, true
}
