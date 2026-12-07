package discovery

import (
	"maps"
	"net/netip"
	"testing"
	"time"
)

// step is one packet arriving from one source IP.
type step struct {
	src string
	p   Packet
}

func announce(id, name string, port uint16) Packet {
	return Packet{Kind: KindAnnounce, DeviceID: id, Name: name, TCPPort: port}
}

func TestHandle(t *testing.T) {
	tests := []struct {
		name          string
		steps         []step
		wantPeers     map[string]string // device ID -> "ip:port"
		wantAnnounces int
	}{
		{
			name:      "announce adds a peer at source ip plus packet port",
			steps:     []step{{"192.168.1.5", announce("abc", "laptop", 9000)}},
			wantPeers: map[string]string{"abc": "192.168.1.5:9000"},
		},
		{
			name:      "ipv6 source",
			steps:     []step{{"fe80::1", announce("abc", "laptop", 9000)}},
			wantPeers: map[string]string{"abc": "[fe80::1]:9000"},
		},
		{
			name:      "own announce is ignored",
			steps:     []step{{"192.168.1.5", announce("me", "mine", 9000)}},
			wantPeers: map[string]string{},
		},
		{
			name:      "announce with port zero is ignored",
			steps:     []step{{"192.168.1.5", announce("abc", "laptop", 0)}},
			wantPeers: map[string]string{},
		},
		{
			name: "repeat announce updates in place, no duplicate",
			steps: []step{
				{"192.168.1.5", announce("abc", "laptop", 9000)},
				{"192.168.1.8", announce("abc", "renamed", 9100)},
			},
			wantPeers: map[string]string{"abc": "192.168.1.8:9100"},
		},
		{
			name: "two devices are tracked separately",
			steps: []step{
				{"192.168.1.5", announce("abc", "laptop", 9000)},
				{"192.168.1.6", announce("def", "phone", 9001)},
			},
			wantPeers: map[string]string{"abc": "192.168.1.5:9000", "def": "192.168.1.6:9001"},
		},
		{
			name:          "query triggers an announce and adds no peer",
			steps:         []step{{"192.168.1.5", Packet{Kind: KindQuery, DeviceID: "abc"}}},
			wantPeers:     map[string]string{},
			wantAnnounces: 1,
		},
		{
			name:      "own query does not trigger an announce",
			steps:     []step{{"192.168.1.5", Packet{Kind: KindQuery, DeviceID: "me"}}},
			wantPeers: map[string]string{},
		},
		{
			name: "bye removes the peer",
			steps: []step{
				{"192.168.1.5", announce("abc", "laptop", 9000)},
				{"192.168.1.6", announce("def", "phone", 9001)},
				{"192.168.1.5", Packet{Kind: KindBye, DeviceID: "abc"}},
			},
			wantPeers: map[string]string{"def": "192.168.1.6:9001"},
		},
		{
			name:      "bye for an unknown device is harmless",
			steps:     []step{{"192.168.1.5", Packet{Kind: KindBye, DeviceID: "ghost"}}},
			wantPeers: map[string]string{},
		},
		{
			name:      "unknown kind is ignored",
			steps:     []step{{"192.168.1.5", Packet{Kind: Kind(9), DeviceID: "abc", TCPPort: 9000}}},
			wantPeers: map[string]string{},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			announces := 0
			l := &listener{
				self:        "me",
				table:       NewTable(time.Minute, nil),
				announceNow: func() { announces++ },
			}

			for _, s := range tc.steps {
				l.handle(netip.MustParseAddr(s.src), s.p)
			}

			got := map[string]string{}
			for _, p := range l.table.Snapshot() {
				got[p.DeviceID] = p.Addr.String()
			}
			if !maps.Equal(got, tc.wantPeers) {
				t.Fatalf("peers = %v, want %v", got, tc.wantPeers)
			}
			if announces != tc.wantAnnounces {
				t.Fatalf("announces = %d, want %d", announces, tc.wantAnnounces)
			}
		})
	}
}

func TestHandleStoresNameAndFingerprint(t *testing.T) {
	l := &listener{self: "me", table: NewTable(time.Minute, nil)}
	p := Packet{Kind: KindAnnounce, DeviceID: "abc", Name: "laptop", TCPPort: 9000, Fingerprint: "fp123"}

	l.handle(netip.MustParseAddr("192.168.1.5"), p)

	got := l.table.Snapshot()
	if len(got) != 1 || got[0].Name != "laptop" || got[0].Fingerprint != "fp123" {
		t.Fatalf("peer = %+v", got)
	}
}

// A query-only client (like `ferry peers`) has no announcer to trigger.
func TestHandleQueryWithNilKick(t *testing.T) {
	l := &listener{self: "me", table: NewTable(time.Minute, nil)} // announceNow is nil

	l.handle(netip.MustParseAddr("192.168.1.5"), Packet{Kind: KindQuery, DeviceID: "abc"})
}
