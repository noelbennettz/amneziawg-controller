package store

// LatestCommandsByLabel returns the newest command per label for one row, in
// one locked pass. A page looks up several reads and every client's cards; one
// pass replaces a whole-store scan per card.
func (s *Store) LatestCommandsByLabel(rowID string) map[string]Command {
	s.mu.Lock()
	defer s.mu.Unlock()

	out := map[string]Command{}
	for _, cmd := range s.data.Commands {
		if cmd.Installation != rowID || cmd.Label == "" {
			continue
		}
		old, ok := out[cmd.Label]
		if !ok || cmd.CreatedAt > old.CreatedAt || (cmd.CreatedAt == old.CreatedAt && cmd.ID > old.ID) {
			out[cmd.Label] = *cmd
		}
	}
	return out
}
