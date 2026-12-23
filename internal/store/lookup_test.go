package store

import (
	"testing"
	"time"

	"amneziawg-controller/internal/contract"
)

func TestLatestCommandsByLabelReturnsNewestPerLabel(t *testing.T) {
	st := newStore(t)
	now := time.Unix(1_800_000_000, 0).UTC()
	st.SetClock(func() time.Time { return now })
	issued, _ := st.IssueJoinKeys(2, "edge", 1, 3600, "test")
	first := st.ApplyBeat(beatOf("i-1", contract.APIVersion), HashToken(issued[0].Token), "10.0.0.1")
	second := st.ApplyBeat(beatOf("i-2", contract.APIVersion), HashToken(issued[1].Token), "10.0.0.2")

	old, err := st.QueueCommand(first.RowID, "GET", "/api/traffic", "", "view:traffic", "test")
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Second)
	newer, err := st.QueueCommand(first.RowID, "GET", "/api/traffic", "", "view:traffic", "test")
	if err != nil {
		t.Fatal(err)
	}
	other, err := st.QueueCommand(second.RowID, "GET", "/api/traffic", "", "view:traffic", "test")
	if err != nil {
		t.Fatal(err)
	}

	got := st.LatestCommandsByLabel(first.RowID)
	if len(got) != 1 || got["view:traffic"].ID != newer.ID {
		t.Errorf("latest for first row = %+v, want %s (not %s or %s)", got, newer.ID, old.ID, other.ID)
	}
	if got := st.LatestCommandsByLabel("missing"); len(got) != 0 {
		t.Errorf("latest for an unknown row = %+v, want empty", got)
	}
}
