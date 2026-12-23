package server

import (
	"html"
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

func TestTheServerPagesEachShowOneSection(t *testing.T) {
	_, st, _, raw := newPanel(t)
	client, jar := browser(t, raw)
	signIn(t, client, jar)
	rowID, sid, cid := enrolledBox(t, st, raw)
	base := "http://panel/installations/" + rowID + "/servers/" + sid

	// Every page of one server carries its own heading, and only its own.
	pages := []struct {
		path string
		want []string
		deny []string
	}{
		{"/", []string{"hk-01", "10.0.0.0/24", "Clients"}, []string{"laptop", "Delete this server"}},
		{"/clients", []string{"laptop", "10.0.0.2", cid}, []string{"Delete this server"}},
		{"/settings", []string{"Endpoint", "MTU", "Start with the box"}, nil},
		{"/diagnostics", []string{"Server details", "Server config"}, []string{"Delete this server"}},
		{"/danger", []string{"Delete this server", "Type the server's name"}, []string{"laptop"}},
	}

	for _, page := range pages {
		resp, err := client.Get(base + page.path)
		if err != nil {
			t.Fatalf("GET %s: %v", page.path, err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s = %d, want 200: %s", page.path, resp.StatusCode, body)
		}
		// The body is read as text, not as source: a sentence that goes through the
		// dictionary is escaped like any other, so an apostrophe arrives as &#39;.
		text := html.UnescapeString(string(body))
		if strings.Contains(text, "render error") {
			t.Errorf("%s failed to render: %s", page.path, text)
		}
		for _, want := range page.want {
			if !strings.Contains(strings.ToLower(text), strings.ToLower(want)) {
				t.Errorf("%s does not show %q", page.path, want)
			}
		}
		for _, deny := range page.deny {
			if strings.Contains(text, deny) {
				t.Errorf("%s shows %q, which belongs to another page", page.path, deny)
			}
		}
	}
}
