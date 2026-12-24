package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"amneziawg-controller/internal/contract"
)

// Command request and result bodies carry tunnel private keys; only state.json
// metadata may be persisted, never the body itself.
func TestCommandBodiesStayInMemoryOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	st, err := Open(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()

	issued, err := st.IssueJoinKeys(1, "box", 1, 3600, "admin")
	if err != nil {
		t.Fatalf("issue key: %v", err)
	}
	beat := contract.ControllerBeat{InstanceInfo: contract.InstanceInfo{
		InstanceID: "i1", APIVersion: contract.APIVersion,
	}}
	res := st.ApplyBeat(beat, HashToken(issued[0].Token), "127.0.0.1")
	if res.Outcome != BeatEnrolled {
		t.Fatalf("beat outcome = %v", res.Outcome)
	}
	requestBody := "UFJJVkFURV9LRVk9cmVxdWVzdA=="
	resultBody := "UFJJVkFURV9LRVk9cmVzdWx0"
	cmd, err := st.QueueCommand(res.RowID, "POST", "/api/servers/import", requestBody, "import-server", "admin")
	if err != nil {
		t.Fatalf("queue: %v", err)
	}
	st.ApplyResults(res.RowID, []contract.ControllerResult{{ID: cmd.ID, Status: 200, Body: resultBody}})

	inMemory, ok := st.Command(cmd.ID)
	if !ok || inMemory.Body != requestBody || inMemory.Result == nil || inMemory.Result.Body != resultBody {
		t.Fatalf("bodies are not available in memory: %+v", inMemory)
	}

	st.Sync()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read state: %v", err)
	}
	if strings.Contains(string(raw), requestBody) || strings.Contains(string(raw), resultBody) {
		t.Fatalf("state.json persisted a command body:\n%s", raw)
	}

	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer reopened.Close()
	cmd2, ok := reopened.Command(cmd.ID)
	if !ok {
		t.Fatal("command metadata was not persisted")
	}
	if cmd2.Body != "" || cmd2.Result == nil || cmd2.Result.Body != "" {
		t.Errorf("reopened command = %+v, want metadata without bodies", cmd2)
	}
	if cmd2.State != StateExpired {
		t.Errorf("reopened command state = %q, want expired because its result body was not persisted", cmd2.State)
	}

	// A request body that was queued but not yet run must not be re-offered
	// with an empty body after a restart.
	pending, err := st.QueueCommand(res.RowID, "POST", "/api/servers", requestBody, "create-server", "admin")
	if err != nil {
		t.Fatalf("queue pending: %v", err)
	}
	st.Sync()
	third, err := Open(path)
	if err != nil {
		t.Fatalf("reopen pending: %v", err)
	}
	defer third.Close()
	got, ok := third.Command(pending.ID)
	if !ok {
		t.Fatal("pending command metadata was not persisted")
	}
	if got.State != StateExpired {
		t.Errorf("pending command with dropped body state = %q, want expired", got.State)
	}
	if work := third.ClaimBatch(res.RowID); len(work) != 0 {
		t.Errorf("a body-less replay was offered after restart: %+v", work)
	}
}

// A state file from an older build may still carry body fields; opening it
// schedules one rewrite that removes them.
func TestLegacyBodyFieldsAreScrubbedOnOpen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	legacy := `{"schema":2,"operator":{},"installations":{},"instance_index":{},"join_keys":{},"commands":{"c1":{"id":"c1","installation":"r1","method":"GET","path":"/api/servers","body":"T0xEX0JPRFk=","state":"acked","result":{"status":200,"body":"T0xEX1JFU1VMVA==","at":1}}},"events":[]}`
	if err := os.WriteFile(path, []byte(legacy), 0o600); err != nil {
		t.Fatalf("write legacy: %v", err)
	}
	st, err := Open(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()
	st.Sync()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if strings.Contains(string(raw), "T0xEX0JPRFk=") || strings.Contains(string(raw), "T0xEX1JFU1VMVA==") {
		t.Errorf("legacy bodies survived the rewrite:\n%s", raw)
	}
}
