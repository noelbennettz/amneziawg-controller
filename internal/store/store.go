package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"amneziawg-controller/internal/accounts"
)

// Store is the whole of the service's state: one JSON document, held in memory,
// written back by a debounced writer.
//
// The in-memory copy is authoritative. A flush failure - a read-only volume, a
// full disk - is logged once and serving continues, because refusing requests
// would take the fleet view down for a reason unrelated to the fleet.
type Store struct {
	mu   sync.Mutex
	path string
	data state
	now  func() time.Time

	dirty      bool
	lastErr    string
	started    bool
	stopWriter chan struct{}
	writerDone chan struct{}
}

// Open reads the document, or starts an empty one. A file it cannot parse is an
// error rather than a fresh start: silently discarding a fleet's rows would
// revoke every installation in it (DESIGN.md D5).
func Open(path string) (*Store, error) {
	s := &Store{
		path:       path,
		now:        time.Now,
		stopWriter: make(chan struct{}),
		writerDone: make(chan struct{}),
		data: state{
			Schema:        schemaVersion,
			Installations: map[string]*Installation{},
			InstanceIndex: map[string]string{},
			JoinKeys:      map[string]*JoinKey{},
			Commands:      map[string]*Command{},
		},
	}
	if path == "" {
		return s, nil
	}

	raw, err := os.ReadFile(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return s, nil
	case err != nil:
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	if err := json.Unmarshal(raw, &s.data); err != nil {
		return nil, fmt.Errorf("%s is not readable as state.json (%w); move it aside to start empty, at the cost of every installation's credential", path, err)
	}
	if s.data.Schema > schemaVersion {
		return nil, fmt.Errorf("%s was written by schema %d, this build speaks %d", path, s.data.Schema, schemaVersion)
	}
	if s.data.Operator.SessionVersion == 0 {
		s.data.Operator.SessionVersion = 1
	}
	// Bodies are memory-only now, so an existing document may still carry
	// them from an older build; one flush rewrites it without them.
	s.dirty = true
	// Accounts are validated rather than dropped: a bad role or scope in the
	// volume is a document to fix, not a reason to silently lock people out.
	generation, err := accounts.ValidateUsers(s.data.Accounts)
	if err != nil {
		return nil, fmt.Errorf("%s accounts: %w", path, err)
	}
	if generation > s.data.AccountGeneration {
		s.data.AccountGeneration = generation
	}
	s.data.Schema = schemaVersion
	if s.data.Installations == nil {
		s.data.Installations = map[string]*Installation{}
	}
	if s.data.JoinKeys == nil {
		s.data.JoinKeys = map[string]*JoinKey{}
	}
	if s.data.Commands == nil {
		s.data.Commands = map[string]*Command{}
	}
	// Older documents carried request and result bodies under the public
	// "body" keys. Recover just the fact that they existed so the loop below
	// can settle those commands instead of replaying an empty request.
	var legacy struct {
		Commands map[string]struct {
			Body   string `json:"body"`
			Result *struct {
				Body string `json:"body"`
			} `json:"result"`
		} `json:"commands"`
	}
	if json.Unmarshal(raw, &legacy) == nil {
		for id, old := range legacy.Commands {
			cmd := s.data.Commands[id]
			if cmd == nil {
				continue
			}
			if old.Body != "" {
				cmd.HasBody = true
			}
			if old.Result != nil && old.Result.Body != "" && cmd.Result != nil {
				cmd.Result.BodyPresent = true
			}
		}
	}
	// Bodies are memory-only, so a command whose body was to move across this
	// restart or whose result body was kept only in memory cannot be replayed
	// or downloaded honestly; settle it as expired rather than send an empty
	// body or show a stale answer.
	for _, cmd := range s.data.Commands {
		if (cmd.State == StatePending || cmd.State == StateOffered) && cmd.HasBody && cmd.Body == "" {
			cmd.State = StateExpired
			cmd.Result = &Result{Error: "the restart dropped the request body; queue the action again", At: s.clock()}
		}
		if cmd.Result != nil && cmd.Result.BodyPresent && cmd.Result.Body == "" {
			cmd.State = StateExpired
			cmd.Result = &Result{Status: cmd.Result.Status, Error: "the restart dropped the result body; read it again", At: cmd.Result.At}
		}
	}
	// The index is derived, so it is rebuilt rather than trusted.
	s.data.InstanceIndex = map[string]string{}
	for id, inst := range s.data.Installations {
		if inst.InstanceID != "" {
			s.data.InstanceIndex[inst.InstanceID] = id
		}
	}
	return s, nil
}

// SetClock replaces the time source. Tests use it; nothing else does.
func (s *Store) SetClock(now func() time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.now = now
}

// Start runs the debounced writer: at most one flush a second, and only when
// something changed.
func (s *Store) Start() {
	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return
	}
	s.started = true
	s.mu.Unlock()

	go func() {
		defer close(s.writerDone)
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-s.stopWriter:
				s.flush()
				return
			case <-ticker.C:
				s.flush()
			}
		}
	}()
}

// Close stops the writer and flushes what is left. A store that was never
// started is flushed once and returns: a test may hold one without a writer.
func (s *Store) Close() {
	s.mu.Lock()
	started := s.started
	s.mu.Unlock()
	if !started {
		s.flush()
		return
	}
	select {
	case <-s.stopWriter:
	default:
		close(s.stopWriter)
	}
	<-s.writerDone
}

// Sync flushes now, so a restart can be simulated without waiting for the
// ticker.
func (s *Store) Sync() { s.flush() }

// flush writes the document when it is dirty. The encode happens under the
// lock; the write does not, so a slow disk does not hold up a beat.
func (s *Store) flush() {
	s.mu.Lock()
	if !s.dirty || s.path == "" {
		s.mu.Unlock()
		return
	}
	raw, err := json.Marshal(&s.data)
	if err == nil {
		s.dirty = false
	}
	s.mu.Unlock()
	if err != nil {
		s.mu.Lock()
		s.addEventLocked(Event{At: s.clock(), Kind: EventStoreError, Detail: "encode: " + err.Error()})
		s.mu.Unlock()
		return
	}
	if err := writeFile(s.path, raw); err != nil {
		s.mu.Lock()
		s.dirty = true
		// One event per cause, not one per second: a read-only volume would
		// otherwise fill the ring with the same line.
		if cause := err.Error(); cause != s.lastErr {
			s.lastErr = cause
			s.addEventLocked(Event{At: s.clock(), Kind: EventStoreError, Detail: cause})
		}
		s.mu.Unlock()
	}
}

// writeFile is write-temp-and-rename, the same shape the installation uses: a
// reader of the volume never sees half a document.
func writeFile(path string, raw []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".state-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	// The file holds every credential's hash: 0600, like the rest of a volume
	// that is a credential store.
	_ = tmp.Chmod(0o600)
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}

// clock is the store's time in seconds. It keeps the fraction: commands and
// events created in the same second are ordered by it, and a whole-second value
// made "the newest" depend on map iteration order.
func (s *Store) clock() float64 { return float64(s.now().UnixNano()) / 1e9 }

// touch marks the document dirty; the caller holds the lock.
func (s *Store) touch() { s.dirty = true }
