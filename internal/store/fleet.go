package store

import "sort"

// FleetCounts is one locked pass over the fleet: the figures the sidebar and the
// fleet page show, without copying a row. A page that does not draw the table
// should not pay for the table's snapshot - at a thousand installations that is
// most of the page's cost.
type FleetCounts struct {
	Installations int
	Live          int
	Servers       int
	ActiveServers int
	Clients       int
	UsableKeys    int
}

// Counts answers those figures in one pass. Standing is measured exactly the way
// the table measures it, so "3 live" above a table with three live rows is one
// answer and not two.
func (s *Store) Counts(now float64) FleetCounts {
	s.mu.Lock()
	defer s.mu.Unlock()

	var out FleetCounts
	for _, row := range s.data.Installations {
		out.Installations++
		out.Servers += row.TotalServers
		out.ActiveServers += row.ActiveServers
		out.Clients += row.TotalClients
		if status, _ := Staleness(*row, now); status == "live" {
			out.Live++
		}
	}
	for _, key := range s.data.JoinKeys {
		if key.RevokedAt != 0 || key.Uses >= key.MaxUses {
			continue
		}
		if key.ExpiresAt > 0 && now > key.ExpiresAt {
			continue
		}
		out.UsableKeys++
	}
	return out
}

// Installations returns every row, ordered by name then id so the fleet table
// does not move under the operator's cursor.
func (s *Store) Installations() []Installation {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Installation, 0, len(s.data.Installations))
	for _, row := range s.data.Installations {
		out = append(out, *row)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// Installation returns one row.
func (s *Store) Installation(id string) (Installation, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	row, ok := s.data.Installations[id]
	if !ok {
		return Installation{}, false
	}
	return *row, true
}

// Rename sets a row's name. The name is the operator's, so no later beat
// overwrites it.
func (s *Store) Rename(id, name, actor string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	row, ok := s.data.Installations[id]
	if !ok {
		return false
	}
	row.Name = name
	s.touch()
	s.addEventLocked(Event{At: s.clock(), Kind: EventRenamed, Installation: id, Actor: actor, Detail: name})
	return true
}

// DeleteInstallation revokes: the row is dropped, so the next beat is refused
// and the installation has nowhere to fall back to (DESIGN.md D5).
func (s *Store) DeleteInstallation(id, actor string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	row, ok := s.data.Installations[id]
	if !ok {
		return false
	}
	delete(s.data.InstanceIndex, row.InstanceID)
	delete(s.data.Installations, id)
	for cid, cmd := range s.data.Commands {
		if cmd.Installation == id {
			delete(s.data.Commands, cid)
		}
	}
	s.touch()
	s.addEventLocked(Event{At: s.clock(), Kind: EventRevoked, Installation: id, Actor: actor, Detail: row.Name})
	return true
}

// EffectiveInterval is the gap this service expects between two beats of a row:
// what it measured, else what it asked for, else a minute - the installation's
// own default. Staleness and command expiry are sized by it, because the wire
// carries no interval to read.
func EffectiveInterval(row Installation) float64 {
	switch {
	case row.ObservedInterval > 0:
		return clampFloat(row.ObservedInterval, 5, 300)
	case row.RequestedRetry > 0:
		return clampFloat(float64(row.RequestedRetry), 5, 300)
	}
	return 60
}

// Staleness names how a row stands, from arrival times only:
//
//	live    heard from within two expected intervals
//	stale   up to five
//	silent  beyond that, or never heard from since enrolment
//
// The contract's controller.heartbeat flag cannot be used for this: it reports
// that push mode is on, which stays true for an installation whose reports are
// off (CONTRACT.md, "heartbeat").
func Staleness(row Installation, now float64) (string, float64) {
	if row.LastSeen == 0 {
		return "silent", 0
	}
	since := now - row.LastSeen
	interval := EffectiveInterval(row)
	switch {
	case since <= 2*interval+10:
		return "live", since
	case since <= 5*interval+30:
		return "stale", since
	default:
		return "silent", since
	}
}

func clampFloat(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
