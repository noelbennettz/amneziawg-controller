package server

import (
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"testing"

	"amneziawg-controller/internal/contract"
	"amneziawg-controller/internal/store"
)

// seedFleet enrols n installations straight into the store: a benchmark that
// beat them in over HTTP would measure the harness, not the page.
func seedFleet(tb testing.TB, st *store.Store, n int) []store.Installation {
	tb.Helper()
	for i := 0; i < n; i++ {
		keys, err := st.IssueJoinKeys(1, fmt.Sprintf("box-%03d", i), 1, 3600, "bench")
		if err != nil {
			tb.Fatalf("issue: %v", err)
		}
		beat := contract.ControllerBeat{InstanceInfo: contract.InstanceInfo{
			InstanceID: fmt.Sprintf("inst-%03d", i),
			APIVersion: contract.APIVersion,
			Version:    "bench", Commit: "bench", UptimeSeconds: 3600,
			Controller: contract.InstanceController{
				Mode: "push", RPC: true,
				Scopes: []string{"instance", "servers", "clients", "traffic", "diagnostics"},
			},
			Inventory: &contract.InstanceInventory{Servers: []contract.InventoryServer{{
				ID: "s1", Name: "hk-01", Protocol: "amneziawg", Status: "running",
				Subnet: "10.0.0.0/24", Port: 51820, Clients: []contract.InventoryClient{
					{ID: "c1", Name: "laptop", Status: "active", ClientIP: "10.0.0.2", AllowedIPs: "0.0.0.0/0"},
					{ID: "c2", Name: "phone", Status: "active", ClientIP: "10.0.0.3", AllowedIPs: "0.0.0.0/0"},
				},
			}}},
		}}
		if got := st.ApplyBeat(beat, store.HashToken(keys[0].Token), "192.0.2.1"); got.Outcome != store.BeatEnrolled {
			tb.Fatalf("enrol %d: %+v", i, got)
		}
	}
	rows := st.Installations()
	if len(rows) != n {
		tb.Fatalf("%d rows after seeding %d", len(rows), n)
	}
	return rows
}

// BenchmarkPages is the panel's cost per page at a fleet of 10, 100 and 1000
// installations, measured through the router rather than around it.
func BenchmarkPages(b *testing.B) {
	for _, n := range []int{10, 100, 1000} {
		b.Run(fmt.Sprintf("fleet/%d", n), func(b *testing.B) { benchPage(b, n, "") })
		b.Run(fmt.Sprintf("keys/%d", n), func(b *testing.B) { benchPage(b, n, "/keys") })
		b.Run(fmt.Sprintf("installation/%d", n), func(b *testing.B) { benchPage(b, n, "/installation") })
		b.Run(fmt.Sprintf("server-clients/%d", n), func(b *testing.B) { benchServerClients(b, n) })
	}
}

// benchServerClients measures the page with the most read cards and a row
// holding a full queue: it is where repeated per-card command lookups used to
// cost one whole-store scan each.
func benchServerClients(b *testing.B, n int) {
	_, st, _, raw := newPanel(b)
	rows := seedFleet(b, st, n)
	rowID := rows[0].ID
	for i := 0; i < 200; i++ {
		label := "view:client-config:s1:c1"
		if i%3 == 1 {
			label = "view:client-config-both:s1:c1"
		} else if i%3 == 2 {
			label = "view:client-link:s1:c1"
		}
		if _, err := st.QueueCommand(rowID, "GET", "/api/servers/s1/clients/c1/config", "", label, "bench"); err != nil {
			b.Fatalf("queue %d: %v", i, err)
		}
	}
	path := "/installations/" + rowID + "/servers/s1/clients"
	client, jar := browser(b, raw)
	signIn(b, client, jar)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		resp, err := client.Get("http://panel" + path)
		if err != nil {
			b.Fatalf("GET %s: %v", path, err)
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			b.Fatalf("GET %s = %d", path, resp.StatusCode)
		}
	}
}

func benchPage(b *testing.B, n int, path string) {
	_, st, _, raw := newPanel(b)
	rows := seedFleet(b, st, n)
	if path == "/installation" {
		path = "/installations/" + rows[0].ID
	}
	client, jar := browser(b, raw)
	signIn(b, client, jar)
	if _, err := cookiejar.New(nil); err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		resp, err := client.Get("http://panel" + path)
		if err != nil {
			b.Fatalf("GET %s: %v", path, err)
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			b.Fatalf("GET %s = %d", path, resp.StatusCode)
		}
	}
}

// TestTheSidebarCountsMatchTheTable is the invariant the count optimisation
// rests on: one pass over the store answers the figures, and it has to answer
// the same question the table does.
func TestTheSidebarCountsMatchTheTable(t *testing.T) {
	_, st, _, raw := newPanel(t)
	seedFleet(t, st, 3)
	client, jar := browser(t, raw)
	signIn(t, client, jar)

	resp, err := client.Get("http://panel/")
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(body), `class="value">3<`) {
		t.Errorf("the fleet page does not report three installations")
	}

	token := basicAuth("admin", "correct-horse-battery")
	status, payload, _ := apiCall(t, apiTestClient(raw), http.MethodGet, "/api/installations", token, nil)
	if status != http.StatusOK {
		t.Fatalf("GET /api/installations = %d: %s", status, payload)
	}
	if got := strings.Count(string(payload), `"instance_id"`); got != 3 {
		t.Errorf("/api/installations lists %d rows, want 3", got)
	}
}
