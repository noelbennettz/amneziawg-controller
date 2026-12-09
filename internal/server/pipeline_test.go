package server

import (
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"

	"amneziawg-controller/internal/contract"
	"amneziawg-controller/internal/harness"
	"amneziawg-controller/internal/registry"
	"amneziawg-controller/internal/store"
)

// transport sends a request straight into the application: no port, but the
// whole routing and middleware chain, which is what these tests are about.
type transport struct{ app *fiber.App }

func (t transport) RoundTrip(req *http.Request) (*http.Response, error) {
	return t.app.Test(req, fiber.TestConfig{Timeout: 40 * time.Second})
}

// newPanel builds a server over a temporary volume with a known password.
func newPanel(t *testing.T) (*Server, *store.Store, *registry.Registry, *http.Client) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(st.Close)

	hash, err := HashPassword("correct-horse-battery")
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	st.SetOperatorPassword("admin", hash)

	reg := registry.New(st)
	srv, err := New(Config{
		Version:    "test",
		User:       "admin",
		SessionKey: []byte("0123456789abcdef0123456789abcdef"),
		SessionTTL: time.Hour,
		EnrolUses:  1,
		EnrolHours: 24,
	}, st, reg)
	if err != nil {
		t.Fatalf("server: %v", err)
	}
	client := &http.Client{Transport: transport{app: srv.App()}, Timeout: 45 * time.Second}
	return srv, st, reg, client
}

// scriptedInstallation returns a harness pointed at the panel.
func scriptedInstallation(t *testing.T, client *http.Client, credential, instanceID string) *harness.Installation {
	t.Helper()
	inst := harness.New("http://panel/api/register", credential, instanceID)
	inst.Client = client
	return inst
}

func TestAnInstallationEnrolsAndThenBeatsWithItsOwnCredential(t *testing.T) {
	_, st, _, client := newPanel(t)

	issued, err := st.IssueJoinKeys(1, "edge", 1, 3600, "test")
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	box := scriptedInstallation(t, client, issued[0].Token, "i-1")

	work, status, err := box.Beat(0)
	if err != nil {
		t.Fatalf("enrolling beat: %v", err)
	}
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200 with a credential", status)
	}
	if work.Token == "" {
		t.Fatal("the enrolling reply carried no credential")
	}
	if len(work.Token) < contract.MinTokenLength {
		t.Errorf("the issued credential is %d characters; the installation refuses fewer than %d", len(work.Token), contract.MinTokenLength)
	}
	if work.RetryAfterSeconds == 0 {
		t.Error("the enrolling reply asked for no retry; the box would wait a whole interval before its first real beat")
	}
	if len(work.Commands) != 0 {
		t.Error("the enrolling reply carried commands")
	}

	work, status, err = box.Beat(0)
	if err != nil {
		t.Fatalf("second beat: %v", err)
	}
	if status != http.StatusNoContent || len(work.Commands) != 0 {
		t.Fatalf("second beat = %d with %d commands, want 204 and none", status, len(work.Commands))
	}

	rows := st.Installations()
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(rows))
	}
	if rows[0].LastSeen == 0 || rows[0].InstanceID != "i-1" {
		t.Errorf("row = %+v, want the first beat recorded", rows[0])
	}
}

func TestACredentialThatCannotBePlacedIsRefusedUniformly(t *testing.T) {
	_, _, _, client := newPanel(t)
	box := scriptedInstallation(t, client, "awgn_this-was-never-issued-anywhere-at-all", "i-9")

	if _, status, err := box.Beat(0); status != http.StatusUnauthorized {
		t.Fatalf("status = %d (%v), want 401", status, err)
	}
}

func TestATooNewContractIsRefused(t *testing.T) {
	_, st, _, client := newPanel(t)
	issued, _ := st.IssueJoinKeys(1, "edge", 1, 3600, "test")
	box := scriptedInstallation(t, client, issued[0].Token, "i-1")
	if _, _, err := box.Beat(0); err != nil {
		t.Fatalf("enrolling beat: %v", err)
	}
	before := st.Installations()[0]

	box.Document.APIVersion = contract.APIVersion + 1
	if _, status, _ := box.Beat(0); status != http.StatusUpgradeRequired {
		t.Fatalf("status = %d, want 426", status)
	}
	after := st.Installations()[0]
	if after.APIVersion != before.APIVersion || after.LastSeen != before.LastSeen {
		t.Error("a beat this build cannot speak wrote to the row")
	}
}

func TestARevokedInstallationIsRefusedOnItsNextBeat(t *testing.T) {
	_, st, _, client := newPanel(t)
	issued, _ := st.IssueJoinKeys(1, "edge", 1, 3600, "test")
	box := scriptedInstallation(t, client, issued[0].Token, "i-1")
	if _, _, err := box.Beat(0); err != nil {
		t.Fatalf("enrolling beat: %v", err)
	}

	row := st.Installations()[0]
	st.DeleteInstallation(row.ID, "test")
	if _, status, _ := box.Beat(0); status != http.StatusUnauthorized {
		t.Fatalf("status after revocation = %d, want 401", status)
	}
}
