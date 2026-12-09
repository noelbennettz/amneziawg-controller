package store

import "sort"

// Commands returns one row's commands, newest first.
func (s *Store) Commands(rowID string) []Command {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Command, 0, 8)
	for _, cmd := range s.data.Commands {
		if cmd.Installation == rowID {
			out = append(out, *cmd)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt > out[j].CreatedAt })
	if len(out) > commandsPerRowKeep {
		out = out[:commandsPerRowKeep]
	}
	return out
}

// Command returns one command.
func (s *Store) Command(id string) (Command, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cmd, ok := s.data.Commands[id]
	if !ok {
		return Command{}, false
	}
	return *cmd, true
}

// PruneCommands drops settled commands past the history window, then trims each
// row to its newest commandsPerRowKeep. It runs on the same tick as the expiry
// sweep.
func (s *Store) PruneCommands() {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.clock()
	byRow := map[string][]*Command{}
	for id, cmd := range s.data.Commands {
		settled := cmd.State == StateAcked || cmd.State == StateFailed || cmd.State == StateExpired
		if settled && now-cmd.CreatedAt > commandHistory {
			delete(s.data.Commands, id)
			continue
		}
		byRow[cmd.Installation] = append(byRow[cmd.Installation], cmd)
	}
	for _, cmds := range byRow {
		if len(cmds) <= commandsPerRowKeep {
			continue
		}
		sort.Slice(cmds, func(i, j int) bool { return cmds[i].CreatedAt > cmds[j].CreatedAt })
		for _, cmd := range cmds[commandsPerRowKeep:] {
			delete(s.data.Commands, cmd.ID)
		}
	}
	s.touch()
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
