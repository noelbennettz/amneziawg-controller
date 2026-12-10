package server

import "amneziawg-controller/internal/store"

// eventViews projects the ring for a page. An empty rowID means the whole
// fleet, which is what the Events page asks for; a row id filters to one box.
func (s *Server) eventViews(rowID string, limit int) []eventView {
	var events []store.Event
	if rowID == "" {
		events = s.store.Events(limit)
	} else {
		events = s.store.EventsFor(rowID, limit)
	}
	out := make([]eventView, 0, len(events))
	for _, event := range events {
		out = append(out, eventView{
			When:         event.At,
			Kind:         event.Kind,
			Tone:         toneOf(event.Kind),
			Installation: event.Installation,
			Actor:        event.Actor,
			Detail:       event.Detail,
			IP:           event.IP,
		})
	}
	return out
}
