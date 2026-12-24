package store

import (
	"errors"
	"sort"
	"strconv"
)

// IssuedKey is a join key at the moment it is created: the only time its
// plaintext exists.
type IssuedKey struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	Token     string  `json:"token"`
	Prefix    string  `json:"prefix"`
	ExpiresAt float64 `json:"expires_at"`
	MaxUses   int     `json:"max_uses"`
}

// IssueJoinKeys creates count keys in one action, which is the point: a batch is
// enrolled from one table, not from N visits to one page.
//
// The label is what the installation will be called when it appears, and a batch
// gets numbered labels so the operator can tell the rows apart before the boxes
// have names.
func (s *Store) IssueJoinKeys(count int, label string, maxUses int, lifetimeSeconds float64, actor string) ([]IssuedKey, error) {
	if count < 1 || count > 100 {
		return nil, errors.New("a batch is between one and a hundred keys")
	}
	if label == "" {
		label = "key"
	}
	if maxUses < 1 {
		maxUses = 1
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.clock()
	issued := make([]IssuedKey, 0, count)
	for i := 1; i <= count; i++ {
		name := label
		if count > 1 {
			name = label + "-" + strconv.Itoa(i)
		}
		token := NewToken(JoinKeyPrefix)
		key := &JoinKey{
			ID:        NewID(),
			Name:      name,
			Hash:      HashToken(token),
			Prefix:    PrefixOf(token),
			CreatedAt: now,
			ExpiresAt: now + lifetimeSeconds,
			MaxUses:   maxUses,
		}
		s.data.JoinKeys[key.ID] = key
		issued = append(issued, IssuedKey{
			ID:        key.ID,
			Name:      key.Name,
			Token:     token,
			Prefix:    key.Prefix,
			ExpiresAt: key.ExpiresAt,
			MaxUses:   key.MaxUses,
		})
	}
	s.touch()
	s.addEventLocked(Event{
		At: now, Kind: EventJoinKeyIssued, Actor: actor,
		Detail: strconv.Itoa(count) + " key(s) labelled " + label,
	})
	return issued, nil
}

// IssueRotationKey issues one single-use key bound to the installation with
// instanceID. Unlike a batch join key it cannot enrol a different box, so a
// scoped account that may rotate its own installation cannot mint a fleet-wide
// key through that route.
func (s *Store) IssueRotationKey(instanceID, label string, lifetimeSeconds float64, actor string) (IssuedKey, error) {
	if instanceID == "" {
		return IssuedKey{}, errors.New("this installation has not reported an instance_id yet; issue a join key from Keys instead")
	}
	if label == "" {
		label = "key"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.clock()
	token := NewToken(JoinKeyPrefix)
	key := &JoinKey{
		ID:            NewID(),
		Name:          label,
		Hash:          HashToken(token),
		Prefix:        PrefixOf(token),
		CreatedAt:     now,
		ExpiresAt:     now + lifetimeSeconds,
		MaxUses:       1,
		BoundInstance: instanceID,
	}
	s.data.JoinKeys[key.ID] = key
	s.touch()
	s.addEventLocked(Event{
		At: now, Kind: EventJoinKeyIssued, Actor: actor,
		Detail: "1 key(s) labelled " + label,
	})
	return IssuedKey{
		ID: key.ID, Name: key.Name, Token: token, Prefix: key.Prefix,
		ExpiresAt: key.ExpiresAt, MaxUses: key.MaxUses,
	}, nil
}

// JoinKeys returns every key, newest first. Revoked keys stay in the list: the
// audit trail is why they are marked rather than deleted.
func (s *Store) JoinKeys() []JoinKey {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]JoinKey, 0, len(s.data.JoinKeys))
	for _, key := range s.data.JoinKeys {
		out = append(out, *key)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt > out[j].CreatedAt })
	return out
}

// RevokeJoinKey stops a key from enrolling anything further.
func (s *Store) RevokeJoinKey(id, actor string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	key, ok := s.data.JoinKeys[id]
	if !ok {
		return false
	}
	key.RevokedAt = s.clock()
	s.touch()
	s.addEventLocked(Event{At: key.RevokedAt, Kind: EventJoinKeyRevoked, Actor: actor, Detail: key.Name})
	return true
}

// redeemableKeyLocked finds a key that may still enrol, and answers whether it
// may enrol this instance_id specifically.
//
// A key is counted per newly bound instance_id, so the same box re-enrolling -
// a restored volume, a deliberate rotation - does not need a second use, and a
// key that has enrolled its box stays dead for every other box.
func (s *Store) redeemableKeyLocked(tokenHash, instanceID string) (string, *JoinKey, bool) {
	now := s.clock()
	for id, key := range s.data.JoinKeys {
		if key.Hash == "" || !ConstantTimeEqual(key.Hash, tokenHash) {
			continue
		}
		if key.RevokedAt > 0 || (key.ExpiresAt > 0 && now > key.ExpiresAt) {
			return "", nil, false
		}
		if key.BoundInstance != "" && key.BoundInstance != instanceID {
			return "", nil, false
		}
		for _, bound := range key.Installations {
			if bound == instanceID {
				return id, key, true
			}
		}
		if key.Uses < key.MaxUses {
			return id, key, true
		}
		return "", nil, false
	}
	return "", nil, false
}

// noteKeyUseLocked records that a key enrolled an instance. The caller holds the
// lock.
func (s *Store) noteKeyUseLocked(key *JoinKey, instanceID string) {
	for _, bound := range key.Installations {
		if bound == instanceID {
			return
		}
	}
	key.Installations = append(key.Installations, instanceID)
	key.Uses++
	s.touch()
}
