package discovery

import (
	"context"
	"net"
	"testing"
	"time"
)

func TestJitterBounds(t *testing.T) {
	d := 2 * time.Second
	for i := 0; i < 10000; i++ {
		if j := jitter(d); j < d*8/10 || j > d*12/10 {
			t.Fatalf("jitter(%v) = %v, outside ±20%%", d, j)
		}
	}
	if jitter(0) != 0 {
		t.Fatal("jitter(0) must be 0")
	}
}

// readPacket reads and decodes one packet, failing the test after 2 s.
func readPacket(t *testing.T, c *net.UDPConn) Packet {
	t.Helper()
	c.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, MaxPacketSize+1)
	n, _, err := c.ReadFromUDP(buf)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	p, err := Decode(buf[:n])
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	return p
}

// newTestAnnouncer points the sender at a plain loopback socket, so no
// multicast is involved.
func newTestAnnouncer(t *testing.T, interval time.Duration) (*announcer, *net.UDPConn) {
	t.Helper()
	rx, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rx.Close() })

	s, err := newSender(rx.LocalAddr().String(), Packet{DeviceID: "abc123", Name: "laptop", TCPPort: 9000})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.close() })
	return newAnnouncer(s, interval), rx
}

func TestAnnouncerSendsImmediatelyRepeatsAndSaysBye(t *testing.T) {
	a, rx := newTestAnnouncer(t, 50*time.Millisecond)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { a.run(ctx); close(done) }()

	first := readPacket(t, rx)
	if first.Kind != KindAnnounce || first.DeviceID != "abc123" || first.TCPPort != 9000 {
		t.Fatalf("first packet = %+v", first)
	}
	if second := readPacket(t, rx); second.Kind != KindAnnounce {
		t.Fatalf("second packet = %+v, want a repeat announce", second)
	}

	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("run did not return after cancel")
	}

	// Announcements may still be queued ahead of the BYE; read until it shows up.
	for {
		if readPacket(t, rx).Kind == KindBye {
			return
		}
	}
}

func TestAnnouncerRequestNow(t *testing.T) {
	a, rx := newTestAnnouncer(t, time.Hour) // timer will never fire during the test

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go a.run(ctx)

	readPacket(t, rx) // the immediate announce
	a.announceNow()
	if p := readPacket(t, rx); p.Kind != KindAnnounce {
		t.Fatalf("got %+v, want an announce triggered by announceNow", p)
	}
}
