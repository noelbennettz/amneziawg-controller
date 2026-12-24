package store

// EventsFor returns the ring filtered to one installation, newest first. A page
// about one box should not have to show what happened to another, and an
// operator reading "what happened here" is asking about one box.
func (s *Store) EventsFor(rowID string, limit int) []Event {
	s.mu.Lock()
	defer s.mu.Unlock()

	out := make([]Event, 0, limit)
	// s.data.Events is newest-first; keep that order and stop at limit.
	for i := 0; i < len(s.data.Events) && len(out) < limit; i++ {
		event := s.data.Events[i]
		if event.Installation != rowID {
			continue
		}
		out = append(out, event)
	}
	return out
}
