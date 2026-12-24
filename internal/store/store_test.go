package store

import (
	"path/filepath"
	"testing"
	"time"

	"amneziawg-controller/internal/contract"
)

// beatOf builds the smallest beat that names an installation.
func beatOf(instanceID string, apiVersion int) contract.ControllerBeat {
	return contract.ControllerBeat{
		InstanceInfo: contract.InstanceInfo{
			InstanceID: instanceID,
			APIVersion: apiVersion,
			Version:    "test",
			Controller: contract.InstanceController{
				Mode:      "push",
				Heartbeat: true,
				RPC:       true,
				Scopes:    []string{"instance", "servers", "clients"},
			},
		},
	}
}

func newStore(t *testing.T) *Store {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(st.Close)
	return st
}

func TestStateSurvivesARestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")

	st, err := Open(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	issued, err := st.IssueJoinKeys(1, "edge", 1, 3600, "test")
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	result := st.ApplyBeat(beatOf("i-1", contract.APIVersion), HashToken(issued[0].Token), "10.0.0.1")
	if result.Outcome != BeatEnrolled {
		t.Fatalf("outcome = %v, want enrolled", result.Outcome)
	}
	st.Sync()
	st.Close()

	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer reopened.Close()

	rows := reopened.Installations()
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(rows))
	}
	row := rows[0]
	if row.TokenHash != HashToken(result.Token) {
		t.Error("the credential did not survive the restart")
	}
	if row.InstanceID != "i-1" || row.Name != "edge" {
		t.Errorf("row = %+v, want instance i-1 named edge", row)
	}
	if again := reopened.ApplyBeat(beatOf("i-1", contract.APIVersion), HashToken(result.Token), "10.0.0.1"); again.Outcome != BeatAccepted {
		t.Errorf("the issued credential was not accepted after a restart: %v", again.Outcome)
	}
	if _, ok := reopened.Installation(row.ID); !ok {
		t.Error("the row is not addressable by id after the restart")
	}
}

func TestAJoinKeyIsSingleUsePerInstance(t *testing.T) {
	st := newStore(t)
	issued, err := st.IssueJoinKeys(1, "batch", 1, 3600, "test")
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	hash := HashToken(issued[0].Token)

	if got := st.ApplyBeat(beatOf("i-1", contract.APIVersion), hash, "10.0.0.1"); got.Outcome != BeatEnrolled {
		t.Fatalf("first use: %v, want enrolled", got.Outcome)
	}
	if got := st.ApplyBeat(beatOf("i-2", contract.APIVersion), hash, "10.0.0.2"); got.Outcome != BeatRefused {
		t.Errorf("a second box with a used key: %v, want refused", got.Outcome)
	}
	// The same box again is a rotation, not a second use: its volume may have
	// been restored, and a key that has enrolled its box stays usable for it.
	if got := st.ApplyBeat(beatOf("i-1", contract.APIVersion), hash, "10.0.0.1"); got.Outcome != BeatEnrolled {
		t.Errorf("the same box re-enrolling: %v, want enrolled", got.Outcome)
	}
	if rows := st.Installations(); len(rows) != 1 {
		t.Errorf("rows = %d, want 1: a rotation must not append a row", len(rows))
	}
}

func TestRotationKeyIsBoundToItsInstance(t *testing.T) {
	st := newStore(t)
	bound, err := st.IssueRotationKey("inst-a", "edge", 3600, "test")
	if err != nil {
		t.Fatalf("issue rotation key: %v", err)
	}
	if got := st.ApplyBeat(beatOf("inst-b", contract.APIVersion), HashToken(bound.Token), "10.0.0.2"); got.Outcome != BeatRefused {
		t.Errorf("a rotation key for inst-a enrolled inst-b: %v, want refused", got.Outcome)
	}
	if got := st.ApplyBeat(beatOf("inst-a", contract.APIVersion), HashToken(bound.Token), "10.0.0.1"); got.Outcome != BeatEnrolled {
		t.Errorf("a rotation key for inst-a did not enrol inst-a: %v, want enrolled", got.Outcome)
	}
	if _, err := st.IssueRotationKey("", "edge", 3600, "test"); err == nil {
		t.Error("a rotation key without an instance_id was accepted")
	}
}

func TestAnExpiredKeyEnrolsNothing(t *testing.T) {
	st := newStore(t)
	now := time.Unix(1_800_000_000, 0)
	st.SetClock(func() time.Time { return now })
	issued, err := st.IssueJoinKeys(1, "old", 1, 60, "test")
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	now = now.Add(2 * time.Minute)
	if got := st.ApplyBeat(beatOf("i-1", contract.APIVersion), HashToken(issued[0].Token), "10.0.0.1"); got.Outcome != BeatRefused {
		t.Errorf("expired key: %v, want refused", got.Outcome)
	}
}

func TestACredentialIsRefusedAfterItsRowIsDeleted(t *testing.T) {
	st := newStore(t)
	issued, _ := st.IssueJoinKeys(1, "edge", 1, 3600, "test")
	enrolled := st.ApplyBeat(beatOf("i-1", contract.APIVersion), HashToken(issued[0].Token), "10.0.0.1")
	hash := HashToken(enrolled.Token)

	row, ok := st.Installation(enrolled.RowID)
	if !ok {
		t.Fatal("the row is missing")
	}
	if !st.DeleteInstallation(row.ID, "test") {
		t.Fatal("delete failed")
	}
	if got := st.ApplyBeat(beatOf("i-1", contract.APIVersion), hash, "10.0.0.1"); got.Outcome != BeatRefused {
		t.Errorf("a deleted row's next beat: %v, want refused", got.Outcome)
	}
}

func TestATooNewContractIsRefusedAndTheRowIsUntouched(t *testing.T) {
	st := newStore(t)
	issued, _ := st.IssueJoinKeys(1, "edge", 1, 3600, "test")
	enrolled := st.ApplyBeat(beatOf("i-1", contract.APIVersion), HashToken(issued[0].Token), "10.0.0.1")
	before, _ := st.Installation(enrolled.RowID)

	if got := st.ApplyBeat(beatOf("i-1", contract.APIVersion+1), HashToken(enrolled.Token), "10.9.9.9"); got.Outcome != BeatContractTooNew {
		t.Fatalf("outcome = %v, want contract-too-new", got.Outcome)
	}
	after, _ := st.Installation(enrolled.RowID)
	if after.LastIP != before.LastIP || after.LastSeen != before.LastSeen {
		t.Errorf("the row was written by a beat it could not read: %+v -> %+v", before, after)
	}
}

func TestADifferentInstanceIDOnAKnownCredentialIsAConflict(t *testing.T) {
	st := newStore(t)
	issued, _ := st.IssueJoinKeys(1, "edge", 1, 3600, "test")
	enrolled := st.ApplyBeat(beatOf("i-1", contract.APIVersion), HashToken(issued[0].Token), "10.0.0.1")

	if got := st.ApplyBeat(beatOf("i-2", contract.APIVersion), HashToken(enrolled.Token), "10.0.0.9"); got.Outcome != BeatConflict {
		t.Fatalf("outcome = %v, want conflict", got.Outcome)
	}
	row, _ := st.Installation(enrolled.RowID)
	if row.Conflict == "" {
		t.Error("the row was not marked")
	}
	if row.InstanceID != "i-1" {
		t.Errorf("instance_id = %q, want the original", row.InstanceID)
	}
}
