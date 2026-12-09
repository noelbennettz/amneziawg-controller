package store

import (
	"testing"
	"time"

	"amneziawg-controller/internal/contract"
)

func TestACommandGoesOutOnceAndSettlesOnce(t *testing.T) {
	st := newStore(t)
	issued, _ := st.IssueJoinKeys(1, "edge", 1, 3600, "test")
	enrolled := st.ApplyBeat(beatOf("i-1", contract.APIVersion), HashToken(issued[0].Token), "10.0.0.1")

	cmd, err := st.QueueCommand(enrolled.RowID, "POST", "/api/servers/s1/stop", "", "stop", "test")
	if err != nil {
		t.Fatalf("queue: %v", err)
	}
	if cmd.ID == "" || cmd.ExpiresAt == 0 {
		t.Fatalf("a queued command needs an id and an expiry: %+v", cmd)
	}

	work := st.ClaimBatch(enrolled.RowID)
	if len(work) != 1 || work[0].ID != cmd.ID {
		t.Fatalf("claim = %+v, want the queued command", work)
	}
	if work[0].Expires == 0 {
		t.Error("the command went out without an expiry; the installation would run it forever")
	}

	// Offered is not done: the same id is offered again when no result came back.
	if again := st.ClaimBatch(enrolled.RowID); len(again) != 1 || again[0].ID != cmd.ID {
		t.Errorf("re-offer = %+v, want the same id", again)
	}

	applied := st.ApplyResults(enrolled.RowID, []contract.ControllerResult{{ID: cmd.ID, Status: 200}})
	if len(applied) != 1 || applied[0].State != StateAcked {
		t.Fatalf("applied = %+v, want one acked", applied)
	}
	if dup := st.ApplyResults(enrolled.RowID, []contract.ControllerResult{{ID: cmd.ID, Status: 500}}); len(dup) != 0 {
		t.Errorf("a duplicate result was applied: %+v", dup)
	}
	if work := st.ClaimBatch(enrolled.RowID); len(work) != 0 {
		t.Errorf("a settled command was offered again: %+v", work)
	}
}

func TestAFailedCommandIsAnAnswerAndNotARetry(t *testing.T) {
	st := newStore(t)
	issued, _ := st.IssueJoinKeys(1, "edge", 1, 3600, "test")
	enrolled := st.ApplyBeat(beatOf("i-1", contract.APIVersion), HashToken(issued[0].Token), "10.0.0.1")
	cmd, _ := st.QueueCommand(enrolled.RowID, "POST", "/api/servers/s1/stop", "", "", "test")
	st.ClaimBatch(enrolled.RowID)

	applied := st.ApplyResults(enrolled.RowID, []contract.ControllerResult{{ID: cmd.ID, Error: "expired"}})
	if len(applied) != 1 || applied[0].State != StateFailed {
		t.Fatalf("applied = %+v, want one failed", applied)
	}
	if work := st.ClaimBatch(enrolled.RowID); len(work) != 0 {
		t.Errorf("a failed command was offered again: %+v", work)
	}
}

func TestAnExpiredCommandIsSettledAndNotOffered(t *testing.T) {
	st := newStore(t)
	now := time.Unix(1_800_000_000, 0)
	st.SetClock(func() time.Time { return now })

	issued, _ := st.IssueJoinKeys(1, "edge", 1, 3600, "test")
	enrolled := st.ApplyBeat(beatOf("i-1", contract.APIVersion), HashToken(issued[0].Token), "10.0.0.1")
	if _, err := st.QueueCommand(enrolled.RowID, "POST", "/api/servers/s1/stop", "", "", "test"); err != nil {
		t.Fatalf("queue: %v", err)
	}

	now = now.Add(2 * time.Hour)
	if swept := st.ExpireSweep(); swept != 1 {
		t.Errorf("swept = %d, want 1", swept)
	}
	if work := st.ClaimBatch(enrolled.RowID); len(work) != 0 {
		t.Errorf("an expired command was offered: %+v", work)
	}
}

func TestStalenessIsMeasuredFromArrival(t *testing.T) {
	now := float64(time.Unix(1_800_000_000, 0).Unix())
	row := Installation{LastSeen: now - 30, ObservedInterval: 60}
	if status, _ := Staleness(row, now); status != "live" {
		t.Errorf("30 s of silence against a 60 s interval = %q, want live", status)
	}
	row.LastSeen = now - 250
	if status, _ := Staleness(row, now); status != "stale" {
		t.Errorf("250 s = %q, want stale", status)
	}
	row.LastSeen = now - 4000
	if status, _ := Staleness(row, now); status != "silent" {
		t.Errorf("4000 s = %q, want silent", status)
	}
	if status, _ := Staleness(Installation{}, now); status != "silent" {
		t.Errorf("a row that never beat = %q, want silent", status)
	}
}

func TestACommandPathMustBeTheInstallationsAPI(t *testing.T) {
	st := newStore(t)
	issued, _ := st.IssueJoinKeys(1, "edge", 1, 3600, "test")
	enrolled := st.ApplyBeat(beatOf("i-1", contract.APIVersion), HashToken(issued[0].Token), "10.0.0.1")

	for _, bad := range []string{"../etc/passwd", "/status", "https://example.com/api/servers", ""} {
		if _, err := st.QueueCommand(enrolled.RowID, "POST", bad, "", "", "test"); err == nil {
			t.Errorf("path %q was accepted", bad)
		}
	}
	if _, err := st.QueueCommand(enrolled.RowID, "PATCH", "/api/servers", "", "", "test"); err == nil {
		t.Error("PATCH was accepted as a method")
	}
}

func TestTheEventsRingKeepsTheNewestAndNeverACredential(t *testing.T) {
	st := newStore(t)
	issued, _ := st.IssueJoinKeys(1, "edge", 1, 3600, "test")
	enrolled := st.ApplyBeat(beatOf("i-1", contract.APIVersion), HashToken(issued[0].Token), "10.0.0.1")

	events := st.Events(50)
	if len(events) != 2 {
		t.Fatalf("events = %d, want 2 (issued, enrolled)", len(events))
	}
	if events[0].Kind != EventEnrolled {
		t.Errorf("newest event = %q, want enrolled", events[0].Kind)
	}
	for _, event := range events {
		if event.Detail == issued[0].Token || event.Detail == enrolled.Token {
			t.Fatalf("an event carries a credential: %+v", event)
		}
	}
}
