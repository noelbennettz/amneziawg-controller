package store

import "testing"

func TestEventsForReturnsNewestFirstAndRespectsLimit(t *testing.T) {
	st := newStore(t)
	for _, detail := range []string{"first", "second", "third"} {
		st.AddEvent(Event{Kind: "test", Installation: "row-a", Detail: detail})
	}
	st.AddEvent(Event{Kind: "test", Installation: "row-b", Detail: "other"})
	events := st.EventsFor("row-a", 2)
	if len(events) != 2 {
		t.Fatalf("EventsFor = %d events, want 2", len(events))
	}
	if events[0].Detail != "third" || events[1].Detail != "second" {
		t.Errorf("EventsFor = [%s, %s], want newest first [third, second]", events[0].Detail, events[1].Detail)
	}
}
