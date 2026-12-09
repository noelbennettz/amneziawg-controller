package server

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"amneziawg-controller/internal/contract"
	"amneziawg-controller/internal/store"
)

// enrolledBox enrols one installation carrying an inventory, and returns its row
// id and the client a page can act on.
func enrolledBox(t *testing.T, st *store.Store, client *http.Client) (rowID, sid, cid string) {
	t.Helper()
	issued, err := st.IssueJoinKeys(1, "edge", 1, 3600, "test")
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	box := scriptedInstallation(t, client, issued[0].Token, "i-1")
	box.Document.Inventory = &contract.InstanceInventory{
		Servers: []contract.InventoryServer{{
			ID: "s1", Name: "hk-01", Protocol: "amneziawg", Status: "running",
			PublicIP: "203.0.113.9", Endpoint: "vpn.example.com", Port: 51820,
			Subnet: "10.0.0.0/24", ClientsCount: 1,
			Clients: []contract.InventoryClient{{
				ID: "c1", Name: "laptop", Status: "active", ClientIP: "10.0.0.2",
				AllowedIPs: "0.0.0.0/0,::/0", TrafficUsed: 1 << 20, TrafficLimit: 1 << 30,
			}},
		}},
	}
	if _, _, err := box.Beat(0); err != nil {
		t.Fatalf("enrolling beat: %v", err)
	}
	row := st.Installations()[0]
	return row.ID, "s1", "c1"
}

// postForm posts to a page action and returns the status.
func postForm(t *testing.T, client *http.Client, path string, form url.Values) int {
	t.Helper()
	resp, err := client.PostForm("http://panel"+path, form)
	if err != nil {
		t.Fatalf("POST %s: %v", path, err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	return resp.StatusCode
}

// commandsOf returns the commands of one row, newest first.
func commandsOf(st *store.Store, rowID string) []store.Command {
	return st.Commands(rowID)
}

func TestTheServerPageRendersTheInventoryItHas(t *testing.T) {
	_, st, _, raw := newPanel(t)
	client, jar := browser(t, raw)
	signIn(t, client, jar)
	rowID, sid, _ := enrolledBox(t, st, raw)

	resp, err := client.Get("http://panel/installations/" + rowID + "/servers/" + sid)
	if err != nil {
		t.Fatalf("GET the server page: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("server page = %d, want 200: %s", resp.StatusCode, body)
	}
	page := string(body)
	for _, want := range []string{"hk-01", "laptop", "Summary", "Clients", "Settings", "Advanced", "Danger", "10.0.0.2"} {
		if !strings.Contains(page, want) {
			t.Errorf("the server page does not show %q", want)
		}
	}
	if strings.Contains(page, "render error") {
		t.Errorf("the page failed to render: %s", page)
	}
	// The readers live in Advanced, not below the content: a page about one
	// server should end with its danger section, not with a console.
	advanced := strings.Index(page, `id="advanced"`)
	danger := strings.Index(page, `id="danger"`)
	if advanced < 0 || danger < 0 || advanced > danger {
		t.Errorf("Advanced does not come before Danger")
	}
	// A client's own .conf is fetched from its card, and that is where it
	// belongs; what must not appear above Advanced is the set of readers about
	// the server itself.
	if strings.Contains(page[:advanced], `id="read-server-`) {
		t.Error("a server reader appears above the Advanced section")
	}
}
