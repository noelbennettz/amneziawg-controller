// Package registry decides which request is waiting for which installation.
//
// It holds no storage and renders nothing: one waiter per installation, at most.
// Two goroutines waiting on one queue can hand out the same command twice and
// strand a reply that can no longer be delivered, so a second beat releases the
// first waiter instead of joining it (DESIGN.md D8).
package registry

import (
	"sync"
	"time"

	"amneziawg-controller/internal/contract"
	"amneziawg-controller/internal/store"
)

// Registry is the waiter table.
type Registry struct {
	store *store.Store

	mu      sync.Mutex
	waiters map[string]*waiter
}

type waiter struct {
	released chan struct{}
	once     sync.Once
}

// New returns a registry over the given store.
func New(st *store.Store) *Registry {
	return &Registry{store: st, waiters: map[string]*waiter{}}
}

// Release tells any request currently waiting for this installation to answer
// now, because a newer beat has taken the queue over.
func (r *Registry) Release(rowID string) {
	r.mu.Lock()
	w, ok := r.waiters[rowID]
	r.mu.Unlock()
	if ok {
		w.release()
	}
}

// Notify wakes the waiter of an installation, so work queued by an operator is
// handed over now rather than at the end of the hold.
func (r *Registry) Notify(rowID string) { r.Release(rowID) }

// Wait hands the beat its work, holding the request until there is some, the
// installation goes away, or the wait runs out.
//
// The wait is capped at contract.WaitCap, and it never returns faster than
// contract.FastReply: an installation that is answered in milliseconds decides
// it is talking to a plain endpoint and drops back to its own interval, which
// would undo the long poll.
func (r *Registry) Wait(rowID string, waitSeconds int, clientGone <-chan struct{}) (commands []contract.ControllerCommand, released bool) {
	hold := waitSeconds
	if hold > contract.WaitCap {
		hold = contract.WaitCap
	}
	if hold < 0 {
		hold = 0
	}

	w := r.begin(rowID)
	defer r.end(rowID, w)

	start := time.Now()
	if work := r.store.ClaimBatch(rowID); len(work) > 0 {
		return work, false
	}

	deadline := time.NewTimer(time.Duration(hold) * time.Second)
	defer deadline.Stop()

	for {
		select {
		case <-w.released:
			// Woken on purpose (work was queued) or pushed aside by a newer
			// beat of the same installation. Claim first: if there is work it
			// goes out now, and only a wake-up with nothing to hand over asks
			// the installation to come back quickly instead of after a whole
			// interval.
			if work := r.store.ClaimBatch(rowID); len(work) > 0 {
				return work, false
			}
			return nil, true
		case <-clientGone:
			return nil, false
		case <-deadline.C:
			if elapsed := time.Since(start); elapsed < contract.FastReply*time.Second {
				time.Sleep(contract.FastReply*time.Second - elapsed)
			}
			return nil, false
		}
	}
}

// begin registers the request as the installation's waiter, releasing any
// previous one. The released request answers immediately.
func (r *Registry) begin(rowID string) *waiter {
	r.mu.Lock()
	defer r.mu.Unlock()
	if old, ok := r.waiters[rowID]; ok {
		old.release()
	}
	w := &waiter{released: make(chan struct{})}
	r.waiters[rowID] = w
	return w
}

func (r *Registry) end(rowID string, w *waiter) {
	r.mu.Lock()
	if r.waiters[rowID] == w {
		delete(r.waiters, rowID)
	}
	r.mu.Unlock()
}

// Count is how many installations have a request waiting right now.
func (r *Registry) Count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.waiters)
}

func (w *waiter) release() { w.once.Do(func() { close(w.released) }) }
