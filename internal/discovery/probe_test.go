package discovery

import (
	"fmt"
	"net"
	"os"
	"testing"
	"time"

	"golang.org/x/net/ipv4"
)

// TEMPORARY: checks whether this machine can loop multicast back to a listening
// socket at all, using nothing from ferry's discovery code. For the OS default
// and for each usable interface it opens two receivers on the same port (as two
// services in one process do), sends one packet, and reports what each receiver
// got. Results go to stderr, because t.Logf output is hidden for passing tests
// and CI doesn't run with -v. It never fails. Remove once the Windows CI
// failure is understood.
func TestRawMulticastProbe(t *testing.T) {
	const group = "239.255.0.77:9790"
	addr, err := net.ResolveUDPAddr("udp4", group)
	if err != nil {
		t.Fatal(err)
	}
	say := func(format string, args ...any) { fmt.Fprintf(os.Stderr, "PROBE "+format+"\n", args...) }

	read := func(c *net.UDPConn) string {
		c.SetReadDeadline(time.Now().Add(time.Second))
		buf := make([]byte, 64)
		n, src, err := c.ReadFromUDP(buf)
		if err != nil {
			return "NOTHING (" + err.Error() + ")"
		}
		return fmt.Sprintf("got %q from %s", buf[:n], src)
	}

	probe := func(label string, ifi *net.Interface) {
		rx1, err := net.ListenMulticastUDP("udp4", ifi, addr)
		if err != nil {
			say("%-24s listen rx1 failed: %v", label, err)
			return
		}
		defer rx1.Close()
		rx2, err := net.ListenMulticastUDP("udp4", ifi, addr)
		if err != nil {
			say("%-24s listen rx2 failed: %v", label, err)
			return
		}
		defer rx2.Close()

		tx, err := net.ListenUDP("udp4", nil)
		if err != nil {
			say("%-24s tx socket failed: %v", label, err)
			return
		}
		defer tx.Close()
		pc := ipv4.NewPacketConn(tx)
		if err := pc.SetMulticastLoopback(true); err != nil {
			say("%-24s SetMulticastLoopback: %v", label, err)
		}
		if ifi != nil {
			if err := pc.SetMulticastInterface(ifi); err != nil {
				say("%-24s SetMulticastInterface failed: %v", label, err)
				return
			}
		}
		if _, err := pc.WriteTo([]byte("ping"), nil, addr); err != nil {
			say("%-24s write failed: %v", label, err)
			return
		}
		say("%-24s rx1: %s | rx2: %s", label, read(rx1), read(rx2))
	}

	probe("os-default", nil)
	ifs, err := systemInterfaces()
	if err != nil {
		say("systemInterfaces: %v", err)
	}
	for i := range ifs {
		probe(ifs[i].Name, &ifs[i])
	}
}
