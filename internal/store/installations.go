package store

import (
	"strconv"

	"amneziawg-controller/internal/contract"
)

// Outcome is what became of one beat.
type Outcome int

const (
	// BeatAccepted is a known credential: the row was updated.
	BeatAccepted Outcome = iota
	// BeatEnrolled is a join key: a credential was issued and is in
	// BeatResult.Token, which is the only place it ever appears.
	BeatEnrolled
	// BeatRefused is a credential this service cannot place: unknown, expired,
	// revoked, exhausted, or dropped with its row.
	BeatRefused
	// BeatContractTooNew is an installation speaking a revision above
	// contract.APIVersion. Nothing of its document is written.
	BeatContractTooNew
	// BeatConflict is an identity mismatch. The row is marked, not rewritten.
	BeatConflict
)

// BeatResult is the store's answer to ApplyBeat.
type BeatResult struct {
	Outcome Outcome
	RowID   string
	Name    string
	// Token is the plaintext issued credential, set only for BeatEnrolled.
	Token string
	// Reason is for the event detail; it never holds a credential.
	Reason string
}

// ApplyBeat places one beat: it decides identity, refuses what it cannot place,
// and rewrites the row as a snapshot.
//
// A beat is a snapshot, never a patch: counts, mode, scopes, inventory, uptime
// and the reported timestamp are replaced wholesale. Only a credential is
// special - it is issued once, in the reply to the enrolling beat.
func (s *Store) ApplyBeat(beat contract.ControllerBeat, tokenHash, ip string) BeatResult {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.clock()

	if rowID, ok := s.rowByHashLocked(tokenHash); ok {
		row := s.data.Installations[rowID]
		// The contract first, and before anything is written: an installation
		// above the revision we speak may have redefined any field of the
		// document.
		if beat.APIVersion > contract.APIVersion {
			return BeatResult{
				Outcome: BeatContractTooNew,
				RowID:   rowID,
				Name:    row.Name,
				Reason:  "api_version " + strconv.Itoa(beat.APIVersion) + " is above " + strconv.Itoa(contract.APIVersion),
			}
		}
		if row.InstanceID != "" && beat.InstanceID != "" && row.InstanceID != beat.InstanceID {
			row.Conflict = "credential of " + row.InstanceID + " presented by " + beat.InstanceID
			s.touch()
			s.addEventLocked(Event{At: now, Kind: EventConflict, Installation: rowID, Detail: row.Conflict, IP: ip})
			return BeatResult{Outcome: BeatConflict, RowID: rowID, Name: row.Name, Reason: row.Conflict}
		}
		s.applyLocked(row, beat, ip, now)
		return BeatResult{Outcome: BeatAccepted, RowID: rowID, Name: row.Name}
	}

	keyID, key, ok := s.redeemableKeyLocked(tokenHash, beat.InstanceID)
	if !ok {
		// No event here: the server throttles refusals per source, and a box
		// with a revoked credential beats forever.
		return BeatResult{Outcome: BeatRefused, Reason: "unplaced credential"}
	}
	if beat.APIVersion > contract.APIVersion {
		return BeatResult{
			Outcome: BeatContractTooNew,
			Reason:  "api_version " + strconv.Itoa(beat.APIVersion) + " is above " + strconv.Itoa(contract.APIVersion),
		}
	}

	// A join key for an instance_id that already has a row is a rotation: the
	// row is reused and its credential replaced, so one box never grows a second
	// entry - which is what "rotation replaces, not appends" means.
	rowID, known := s.data.InstanceIndex[beat.InstanceID]
	if !known {
		rowID = NewID()
		s.data.Installations[rowID] = &Installation{ID: rowID, Name: key.Name, EnrolledAt: now}
		s.data.InstanceIndex[beat.InstanceID] = rowID
	}
	row := s.data.Installations[rowID]

	token := NewToken(CredentialPrefix)
	row.TokenHash = HashToken(token)
	row.TokenPrefix = PrefixOf(token)
	row.EnrolledVia = keyID
	row.EnrolledAt = now
	row.Conflict = ""
	name := row.Name
	s.applyLocked(row, beat, ip, now)
	// The name is the operator's by now: a rotation does not undo a rename.
	row.Name = name

	s.noteKeyUseLocked(key, beat.InstanceID)
	if known {
		s.addEventLocked(Event{At: now, Kind: EventRotated, Installation: rowID, Detail: "re-enrolled with key " + key.Name, IP: ip})
	} else {
		s.addEventLocked(Event{At: now, Kind: EventEnrolled, Installation: rowID, Actor: key.Name, Detail: "enrolled from " + ip, IP: ip})
	}
	return BeatResult{Outcome: BeatEnrolled, RowID: rowID, Name: row.Name, Token: token}
}

// applyLocked rewrites the reported half of a row. The caller holds the lock.
func (s *Store) applyLocked(row *Installation, beat contract.ControllerBeat, ip string, now float64) {
	if row.LastSeen > 0 {
		if gap := now - row.LastSeen; gap > 0 && gap < 86400 {
			if row.ObservedInterval == 0 {
				row.ObservedInterval = gap
			} else {
				row.ObservedInterval = (row.ObservedInterval + gap) / 2
			}
		}
	}
	row.InstanceID = beat.InstanceID
	row.APIVersion = beat.APIVersion
	row.Version = beat.Version
	row.Commit = beat.Commit
	row.Mode = beat.Controller.Mode
	row.RPC = beat.Controller.RPC
	row.TokenAuth = beat.Controller.TokenAuth
	row.Heartbeat = beat.Controller.Heartbeat
	row.Scopes = append([]string(nil), beat.Controller.Scopes...)
	row.Capabilities = append([]string(nil), beat.Capabilities...)
	row.TotalServers = beat.TotalServers
	row.TotalClients = beat.TotalClients
	row.ActiveServers = beat.ActiveServers
	row.Uptime = beat.UptimeSeconds
	row.ReportedAt = beat.Timestamp
	row.Inventory = beat.Inventory
	row.LastSeen = now
	row.LastIP = ip
	s.touch()
}

// rowByHashLocked finds the row a credential belongs to. The lookup is by hash,
// so the credential itself is never compared, stored or logged.
func (s *Store) rowByHashLocked(tokenHash string) (string, bool) {
	for id, row := range s.data.Installations {
		if row.TokenHash != "" && ConstantTimeEqual(row.TokenHash, tokenHash) {
			return id, true
		}
	}
	return "", false
}
