package discovery

import (
	"context"
	"log/slog"
	"net"
	"os"
	"testing"
	"time"
)

// requireMulticast checks that this machine can send to the multicast group.
// Hosted CI runners are VMs where the OS-chosen interface often can't send
// multicast ("write: broken pipe"). On CI the test is skipped; on a developer
// machine it fails, so a real problem isn't hidden.
func requireMulticast(t *testing.T, group string) {
	t.Helper()
	s, err := newSender(group, Packet{DeviceID: "probe"})
	if err == nil {
		defer s.close()
		err = s.send(KindQuery)
	}
	if err == nil {
		return
	}
	if os.Getenv("CI") != "" {
		t.Skipf("multicast not available on this runner: %v", err)
	}
	t.Fatalf("multicast not available: %v", err)
}

// Real multicast on a private test group, two services in one process.
func TestServicesSeeEachOther(t *testing.T) {
	const group = "239.255.0.77:9777"
	requireMulticast(t, group)

	// TEMPORARY diagnostics for the Windows CI failure: show join and send
	// details, and dump the interfaces on failure. Remove once it passes.
	old := slog.SetLogLoggerLevel(slog.LevelDebug)
	defer slog.SetLogLoggerLevel(old)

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
		all, _ := net.Interfaces()
		for _, ifi := range all {
			as, _ := ifi.Addrs()
			t.Logf("iface %-24s idx=%d flags=%v addrs=%v", ifi.Name, ifi.Index, ifi.Flags, as)
		}
		usable, _ := systemInterfaces()
		for _, ifi := range usable {
			t.Logf("usable: %s (idx %d)", ifi.Name, ifi.Index)
		}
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

func TestCollectSurvivesQueryFailure(t *testing.T) {
	s, err := Start(context.Background(), Config{DeviceID: "x", Group: "239.255.0.77:9779"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Stop()

	s.sender.close() // makes every later send fail

	if _, err := s.Collect(context.Background(), 100*time.Millisecond); err != nil {
		t.Fatalf("Collect should not fail when the query can't be sent: %v", err)
	}
}
