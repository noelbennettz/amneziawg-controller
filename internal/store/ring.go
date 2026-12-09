package store

// AddEvent appends one line to the ring.
func (s *Store) AddEvent(event Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.addEventLocked(event)
}

// Events returns the newest events, first first.
func (s *Store) Events(limit int) []Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	if limit <= 0 || limit > len(s.data.Events) {
		limit = len(s.data.Events)
	}
	out := make([]Event, limit)
	copy(out, s.data.Events[:limit])
	return out
}

// addEventLocked prepends an event and trims the ring. The caller holds the
// lock.
func (s *Store) addEventLocked(event Event) {
	if event.At == 0 {
		event.At = s.clock()
	}
	s.data.Events = append([]Event{event}, s.data.Events...)
	if len(s.data.Events) > eventRing {
		s.data.Events = s.data.Events[:eventRing]
	}
	s.touch()
}
