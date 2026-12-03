package discovery

import (
	"context"
	"testing"
	"time"
)

// Real multicast on a private test group, two services in one process.
func TestServicesSeeEachOther(t *testing.T) {
	const group = "239.255.0.77:9777"
	ctx := context.Background()

	a, err := Start(ctx, Config{DeviceID: "aaa", Name: "alpha", TCPPort: 9000, Group: group,
		Interval: 200 * time.Millisecond, Announce: true})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Stop()

	b, err := Start(ctx, Config{DeviceID: "bbb", Group: group, Interval: 200 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Stop()

	if err := b.Query(); err != nil {
		t.Fatal(err)
	}
	var peers []Peer
	found := time.Now().Add(5 * time.Second)
	for time.Now().Before(found) {
		if peers = b.Peers(); len(peers) > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(peers) != 1 || peers[0].DeviceID != "aaa" || peers[0].Name != "alpha" || peers[0].Addr.Port != 9000 {
		t.Fatalf("peers = %+v", peers)
	}
	t.Logf("b sees %s at %s", peers[0].Name, peers[0].Addr)

	if err := a.Stop(); err != nil { // BYE
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for len(b.Peers()) != 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if n := len(b.Peers()); n != 0 {
		t.Fatalf("peer still listed after BYE: %d", n)
	}
}

func TestStartValidation(t *testing.T) {
	ctx := context.Background()
	if _, err := Start(ctx, Config{Announce: true, TCPPort: 9000}); err == nil {
		t.Fatal("empty device id should fail")
	}
	if _, err := Start(ctx, Config{DeviceID: "x", Announce: true}); err == nil {
		t.Fatal("announce without port should fail")
	}
}

func TestStopIsIdempotent(t *testing.T) {
	s, err := Start(context.Background(), Config{DeviceID: "x", Group: "239.255.0.77:9778"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Stop(); err != nil {
		t.Fatal(err)
	}
	if err := s.Stop(); err != nil {
		t.Fatal(err)
	}
}
