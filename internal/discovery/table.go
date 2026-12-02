package discovery

import (
	"cmp"
	"net"
	"slices"
	"sync"
	"time"
)

type Peer struct {
	DeviceID    string
	Name        string
	Addr        *net.TCPAddr // packet source IP + advertised TCP port; treat as immutable
	Fingerprint string
	LastSeen    time.Time
}

type Clock func() time.Time

type Table struct {
	mu    sync.RWMutex
	ttl   time.Duration
	now   Clock
	peers map[string]Peer
}

func NewTable(ttl time.Duration, now Clock) *Table {
	if now == nil {
		now = time.Now
	}
	return &Table{
		ttl:   ttl,
		now:   now,
		peers: make(map[string]Peer),
	}
}

func (t *Table) Upsert(p Peer) {
	t.mu.Lock()
	defer t.mu.Unlock()

	p.LastSeen = t.now()
	t.peers[p.DeviceID] = p
}

func (t *Table) expired(p Peer, now time.Time) bool {
	return now.Sub(p.LastSeen) > t.ttl
}

func sortPeers(ps []Peer) {
	slices.SortFunc(ps, func(a, b Peer) int {
		if c := cmp.Compare(a.Name, b.Name); c != 0 {
			return c
		}
		return cmp.Compare(a.DeviceID, b.DeviceID)
	})
}

func (t *Table) Remove(deviceID string) {
	t.mu.Lock()
	defer t.mu.Unlock()

	delete(t.peers, deviceID)
}

func (t *Table) Sweep() []Peer {
	t.mu.Lock()
	defer t.mu.Unlock()

	now := t.now()
	var removed []Peer
	for id, p := range t.peers {
		if t.expired(p, now) {
			removed = append(removed, p)
			delete(t.peers, id)
		}
	}
	sortPeers(removed)
	return removed
}

func (t *Table) Snapshot() []Peer {
	t.mu.RLock()
	defer t.mu.RUnlock()

	now := t.now()
	out := make([]Peer, 0, len(t.peers))
	for _, p := range t.peers {
		if !t.expired(p, now) {
			out = append(out, p)
		}
	}
	sortPeers(out)
	return out
}
