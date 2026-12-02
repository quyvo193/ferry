package discovery

import (
	"slices"
	"testing"
	"time"
)

func newTestTable(ttl time.Duration) (*Table, *time.Time) {
	now := time.Unix(1000, 0)
	return NewTable(ttl, func() time.Time { return now }), &now
}

func TestSnapshotSorted(t *testing.T) {
	tbl, _ := newTestTable(6 * time.Second)
	tbl.Upsert(Peer{DeviceID: "3", Name: "charlie"})
	tbl.Upsert(Peer{DeviceID: "2", Name: "alice"})
	tbl.Upsert(Peer{DeviceID: "1", Name: "alice"})

	got := tbl.Snapshot()
	var ids []string
	for _, p := range got {
		ids = append(ids, p.DeviceID)
	}
	if !slices.Equal(ids, []string{"1", "2", "3"}) {
		t.Fatalf("order = %v", ids)
	}
}

func TestSnapshotIsACopy(t *testing.T) {
	tbl, _ := newTestTable(6 * time.Second)
	tbl.Upsert(Peer{DeviceID: "a", Name: "x"})

	s := tbl.Snapshot()
	s[0].Name = "hacked"

	if tbl.Snapshot()[0].Name != "x" {
		t.Fatal("snapshot shares memory with the table")
	}
}

func TestExpiryBoundary(t *testing.T) {
	tbl, now := newTestTable(6 * time.Second)
	tbl.Upsert(Peer{DeviceID: "a", Name: "x"})

	*now = now.Add(6 * time.Second) // exactly ttl: still alive
	if len(tbl.Snapshot()) != 1 || len(tbl.Sweep()) != 0 {
		t.Fatal("peer at exactly ttl must survive")
	}

	*now = now.Add(time.Nanosecond) // just past ttl: gone
	if len(tbl.Snapshot()) != 0 {
		t.Fatal("snapshot must hide expired peers")
	}
	if removed := tbl.Sweep(); len(removed) != 1 || removed[0].DeviceID != "a" {
		t.Fatalf("sweep removed %+v", removed)
	}
}

func TestRefreshKeepsPeerAlive(t *testing.T) {
	tbl, now := newTestTable(6 * time.Second)
	tbl.Upsert(Peer{DeviceID: "a", Name: "x"})

	*now = now.Add(5 * time.Second)
	tbl.Upsert(Peer{DeviceID: "a", Name: "x"}) // refresh
	*now = now.Add(5 * time.Second)            // 10 s since first, 5 s since refresh

	if len(tbl.Sweep()) != 0 || len(tbl.Snapshot()) != 1 {
		t.Fatal("refreshed peer must survive")
	}
}

func TestRemove(t *testing.T) {
	tbl, _ := newTestTable(6 * time.Second)
	tbl.Upsert(Peer{DeviceID: "a", Name: "x"})

	tbl.Remove("a")
	tbl.Remove("never-seen") // must not panic

	if len(tbl.Snapshot()) != 0 {
		t.Fatal("peer should be gone after Remove")
	}
}
