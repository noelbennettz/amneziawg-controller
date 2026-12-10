package store

import (
	"fmt"
	"testing"

	"amneziawg-controller/internal/contract"
)

// seedRows fills a store with n enrolled rows and n keys, which is what a fleet
// of that size looks like in memory.
func seedRows(tb testing.TB, st *Store, n int) {
	tb.Helper()
	for i := 0; i < n; i++ {
		keys, err := st.IssueJoinKeys(1, fmt.Sprintf("box-%03d", i), 1, 3600, "bench")
		if err != nil {
			tb.Fatalf("issue: %v", err)
		}
		beat := contract.ControllerBeat{InstanceInfo: contract.InstanceInfo{
			InstanceID: fmt.Sprintf("inst-%03d", i),
			APIVersion: contract.APIVersion,
			Version:    "bench", Commit: "bench",
			TotalServers: 1, TotalClients: 2, ActiveServers: 1,
			Controller: contract.InstanceController{
				Mode: "push", RPC: true,
				Scopes: []string{"instance", "servers", "clients", "traffic", "diagnostics"},
			},
		}}
		if got := st.ApplyBeat(beat, HashToken(keys[0].Token), "192.0.2.1"); got.Outcome != BeatEnrolled {
			tb.Fatalf("enrol %d: %+v", i, got)
		}
	}
}

// BenchmarkCounts is the figure pass every page makes: one lock, no copies.
func BenchmarkCounts(b *testing.B) {
	st, err := Open(b.TempDir() + "/state.json")
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	seedRows(b, st, 1000)
	now := float64(1_800_000_000)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if counts := st.Counts(now); counts.Installations != 1000 {
			b.Fatalf("counted %d rows", counts.Installations)
		}
	}
}

// BenchmarkSnapshot is what the same pass cost before it existed: a copy of the
// whole fleet, sorted, plus a copy of every key.
func BenchmarkSnapshot(b *testing.B) {
	st, err := Open(b.TempDir() + "/state.json")
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	seedRows(b, st, 1000)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rows := st.Installations()
		keys := st.JoinKeys()
		if len(rows) != 1000 || len(keys) != 1000 {
			b.Fatalf("%d rows, %d keys", len(rows), len(keys))
		}
	}
}
