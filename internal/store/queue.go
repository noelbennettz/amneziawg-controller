package store

import (
	"errors"
	"sort"
	"strconv"
	"strings"

	"amneziawg-controller/internal/contract"
)

// Commands in flight and remembered: a settled command is kept for a day and
// then dropped, so the file does not grow one row per button press forever.
const (
	commandHistory     = 24 * 3600
	commandsPerRowKeep = 200
	// claimBatch is how many commands one reply carries. The installation runs
	// them in order and reports all of them on the next beat.
	claimBatch = 4
	// expiryFloor and expiryCeiling bound a command's life. The ceiling is
	// under the installation's one-hour memory of executed ids, so a re-offer
	// stays inside the window in which the box still remembers running it.
	expiryFloor   = 60
	expiryCeiling = 900
)

// QueueCommand adds one request to a row's queue and fills what the wire
// requires: an id to deduplicate on and an expiry. Both are omitempty on the
// wire, so a command missing either would be silently undeduplicated and would
// never expire.
//
// The strings are copied: an HTTP layer that hands out strings aliasing its
// request buffer would otherwise let the next request rewrite a queued command.
func (s *Store) QueueCommand(rowID, method, path, body, label, actor string) (Command, error) {
	method = strings.Clone(strings.ToUpper(strings.TrimSpace(method)))
	switch method {
	case "GET", "POST", "PUT", "DELETE":
	default:
		return Command{}, errors.New("a command is GET, POST, PUT or DELETE")
	}
	path = strings.Clone(strings.TrimSpace(path))
	if !strings.HasPrefix(path, "/api/") || strings.Contains(path, "..") || !safeCommandPath(path) {
		return Command{}, errors.New("a command path is a path of the installation's own API, starting /api/")
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	row, ok := s.data.Installations[rowID]
	if !ok {
		return Command{}, errors.New("no such installation")
	}
	now := s.clock()
	life := clampFloat(3*EffectiveInterval(*row), expiryFloor, expiryCeiling)
	cmd := &Command{
		ID:           NewID(),
		Installation: rowID,
		Method:       method,
		Path:         path,
		Body:         body,
		HasBody:      body != "",
		Label:        label,
		Actor:        actor,
		CreatedAt:    now,
		ExpiresAt:    now + life,
		State:        StatePending,
	}
	s.data.Commands[cmd.ID] = cmd
	s.touch()
	s.addEventLocked(Event{At: now, Kind: EventCommandQueued, Installation: rowID, Actor: actor, Detail: method + " " + path})
	return *cmd, nil
}

// safeCommandPath refuses query, fragment, backslash and control characters:
// the installation's route table matches a plain path, and anything that could
// end or rewrite that path is not one of its routes.
func safeCommandPath(path string) bool {
	for i := 0; i < len(path); i++ {
		c := path[i]
		if c <= 0x20 || c == 0x7f || c == '?' || c == '#' || c == '\\' {
			return false
		}
	}
	return true
}

// ClaimBatch hands a waiting beat the oldest commands of its row and marks them
// offered. They are not done until a result arrives: "offered" is not "acked",
// and the same id is offered again if the installation comes back without it.
func (s *Store) ClaimBatch(rowID string) []contract.ControllerCommand {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.clock()
	queue := make([]*Command, 0, 8)
	for _, cmd := range s.data.Commands {
		if cmd.Installation != rowID {
			continue
		}
		if cmd.State != StatePending && cmd.State != StateOffered {
			continue
		}
		if cmd.ExpiresAt > 0 && now > cmd.ExpiresAt {
			continue
		}
		queue = append(queue, cmd)
	}
	if len(queue) == 0 {
		return nil
	}
	sort.Slice(queue, func(i, j int) bool { return queue[i].CreatedAt < queue[j].CreatedAt })
	if len(queue) > claimBatch {
		queue = queue[:claimBatch]
	}

	out := make([]contract.ControllerCommand, 0, len(queue))
	for _, cmd := range queue {
		cmd.State = StateOffered
		cmd.Attempts++
		out = append(out, contract.ControllerCommand{
			ID:      cmd.ID,
			Method:  cmd.Method,
			Path:    cmd.Path,
			Body:    cmd.Body,
			Expires: cmd.ExpiresAt,
		})
	}
	s.touch()
	return out
}

// ApplyResults records what the installation reported. A result for an id that
// is already settled is ignored rather than applied twice, and a failure is an
// answer: it is never retried.
func (s *Store) ApplyResults(rowID string, results []contract.ControllerResult) []Command {
	if len(results) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.clock()
	applied := make([]Command, 0, len(results))
	for _, result := range results {
		cmd, ok := s.data.Commands[result.ID]
		if !ok || cmd.Installation != rowID {
			continue
		}
		switch cmd.State {
		case StateAcked, StateFailed, StateExpired:
			// Already settled: a duplicate of a reply that was taken.
			continue
		}
		cmd.Result = &Result{
			Status:      result.Status,
			Body:        result.Body,
			BodyPresent: result.Body != "",
			Truncated:   result.Truncated,
			Error:       result.Error,
			At:          now,
		}
		kind := EventCommandAcked
		detail := cmd.Method + " " + cmd.Path
		switch {
		case result.Error != "":
			cmd.State = StateFailed
			kind = EventCommandFailed
			detail += ": " + truncate(result.Error, 120)
		case result.Status >= 200 && result.Status < 300:
			cmd.State = StateAcked
			detail += ": " + strconv.Itoa(result.Status)
		default:
			cmd.State = StateFailed
			kind = EventCommandFailed
			detail += ": " + strconv.Itoa(result.Status)
		}
		s.addEventLocked(Event{At: now, Kind: kind, Installation: rowID, Detail: detail})
		applied = append(applied, *cmd)
	}
	if len(applied) > 0 {
		s.touch()
	}
	return applied
}

// ExpireSweep settles commands whose life ran out, so the queue stops offering
// work the installation would refuse anyway.
func (s *Store) ExpireSweep() int {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.clock()
	expired := 0
	for _, cmd := range s.data.Commands {
		if cmd.State != StatePending && cmd.State != StateOffered {
			continue
		}
		if cmd.ExpiresAt > 0 && now > cmd.ExpiresAt {
			cmd.State = StateExpired
			expired++
			s.addEventLocked(Event{At: now, Kind: EventCommandExpired, Installation: cmd.Installation, Detail: cmd.Method + " " + cmd.Path})
		}
	}
	if expired > 0 {
		s.touch()
	}
	return expired
}
