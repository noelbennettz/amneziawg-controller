package server

import (
	"net/http"
	"testing"
	"time"

	"amneziawg-controller/internal/contract"
	"amneziawg-controller/internal/store"
)

func TestAQueuedCommandReachesTheBoxAndItsResultSettlesIt(t *testing.T) {
	_, st, reg, client := newPanel(t)
	issued, _ := st.IssueJoinKeys(1, "edge", 1, 3600, "test")
	box := scriptedInstallation(t, client, issued[0].Token, "i-1")
	box.Respond = func(method, path string, body []byte) (int, []byte) {
		return http.StatusOK, []byte(`{"status":"stopped"}`)
	}
	if _, _, err := box.Beat(0); err != nil {
		t.Fatalf("enrolling beat: %v", err)
	}
	box.Beat(0) // the beat that registers the waiter
	row := st.Installations()[0]

	// Hold a beat open the way a real installation does, and queue work while
	// it waits: the answer must carry the command, not an empty 204.
	type reply struct {
		work   *contract.ControllerWork
		status int
		err    error
	}
	held := make(chan reply, 1)
	go func() {
		work, status, err := box.Beat(contract.WaitCap)
		held <- reply{work, status, err}
	}()

	deadline := time.Now().Add(3 * time.Second)
	for reg.Count() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if reg.Count() == 0 {
		t.Fatal("the beat never registered a waiter")
	}

	if _, err := st.QueueCommand(row.ID, "POST", "/api/servers/s1/stop", "", "stop", "test"); err != nil {
		t.Fatalf("queue: %v", err)
	}
	reg.Notify(row.ID)

	var answer reply
	select {
	case answer = <-held:
	case <-time.After(5 * time.Second):
		t.Fatal("the held beat was not released by the queued command")
	}
	if answer.err != nil {
		t.Fatalf("held beat: %v", answer.err)
	}
	if len(answer.work.Commands) != 1 {
		t.Fatalf("the reply carried %d commands, want 1", len(answer.work.Commands))
	}
	command := answer.work.Commands[0]
	if command.ID == "" || command.Expires == 0 {
		t.Errorf("command = %+v, want an id and an expiry", command)
	}

	box.Run(answer.work.Commands)
	if len(box.Ran) != 1 {
		t.Fatalf("ran %d commands, want 1", len(box.Ran))
	}
	// A re-offer of the same id does not run twice: the installation answers
	// from its memory of the id.
	box.Run([]contract.ControllerCommand{command})
	if len(box.Ran) != 1 {
		t.Errorf("a re-offered command ran again: %v", box.Ran)
	}

	// The result goes out with the next beat and settles the command.
	if _, _, err := box.Beat(0); err != nil {
		t.Fatalf("result beat: %v", err)
	}
	commands := st.Commands(row.ID)
	if len(commands) != 1 || commands[0].State != store.StateAcked {
		t.Fatalf("commands = %+v, want one acked", commands)
	}
	if commands[0].Result == nil || commands[0].Result.Status != http.StatusOK {
		t.Errorf("result = %+v, want the handler's status", commands[0].Result)
	}
}

func TestASecondBeatReleasesTheFirstWithAShortRetry(t *testing.T) {
	_, st, reg, client := newPanel(t)
	issued, _ := st.IssueJoinKeys(1, "edge", 1, 3600, "test")
	first := scriptedInstallation(t, client, issued[0].Token, "i-1")
	if _, _, err := first.Beat(0); err != nil {
		t.Fatalf("enrolling beat: %v", err)
	}

	held := make(chan *contract.ControllerWork, 1)
	go func() {
		work, _, _ := first.Beat(contract.WaitCap)
		held <- work
	}()
	deadline := time.Now().Add(3 * time.Second)
	for reg.Count() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}

	// The same installation beats again, as a second process would after a
	// volume was copied.
	second := scriptedInstallation(t, client, first.EnvToken, "i-1")
	second.StoredToken, second.StoredFor = first.StoredToken, first.StoredFor
	work, status, err := second.Beat(0)
	if err != nil {
		t.Fatalf("second beat: %v", err)
	}
	if status != http.StatusNoContent {
		t.Errorf("second beat = %d, want 204 (it becomes the waiter)", status)
	}
	_ = work

	select {
	case released := <-held:
		if released == nil || released.RetryAfterSeconds == 0 {
			t.Errorf("the released beat = %+v, want a short retry so it does not idle a whole interval", released)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the first beat was never released")
	}
	_ = st
}
