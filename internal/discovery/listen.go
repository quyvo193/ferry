package discovery

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"time"

	"golang.org/x/net/ipv4"
)

type listener struct {
	conn  *net.UDPConn
	self  string // our own device ID
	table *Table
	kick  func() // asks the announcer to send now; nil for query-only clients
}

// newListener opens the discovery socket and joins the multicast group on every
// usable interface (see usableInterfaces). The first interface is joined by
// ListenMulticastUDP, which also sets address reuse so listen and peers can
// share the port; the rest are joined by joinGroups, where a failure is only
// logged. If no interface qualifies, or the first one refuses, it falls back to
// letting the OS choose.
func newListener(group, self string, table *Table, kick func()) (*listener, error) {
	addr, err := net.ResolveUDPAddr("udp4", group)
	if err != nil {
		return nil, err
	}
	ifs, err := systemInterfaces()
	if err != nil {
		slog.Warn("discovery: failed to list interfaces", "err", err)
		ifs = nil // let OS pick the interface
	}

	var first *net.Interface
	if len(ifs) > 0 {
		first = &ifs[0]
	}
	conn, err := net.ListenMulticastUDP("udp4", first, addr)
	if err != nil && first != nil {
		conn, err = net.ListenMulticastUDP("udp4", nil, addr)
		ifs = nil
	}
	if err != nil {
		return nil, err
	}
	var names []string
	if len(ifs) > 0 {
		names = append(names, ifs[0].Name)
	}
	if len(ifs) > 1 {
		names = append(names, joinGroups(conn, ifs[1:], addr.IP)...)
	}
	slog.Debug("discovery: joined group", "interfaces", names)
	return &listener{conn: conn, self: self, table: table, kick: kick}, nil
}

// run reads packets until ctx is cancelled.
func (l *listener) run(ctx context.Context) {
	stop := context.AfterFunc(ctx, func() { l.conn.Close() })
	defer stop()

	buf := make([]byte, MaxPacketSize+1)
	for {
		n, src, err := l.conn.ReadFromUDP(buf)
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return
			}
			slog.Warn("discovery: read", "err", err)
			time.Sleep(100 * time.Millisecond)
			continue
		}
		slog.Debug("discovery: recv", "from", src, "bytes", n)
		p, err := Decode(buf[:n])
		if err != nil {
			slog.Debug("discovery: drop packet", "from", src, "err", err)
			continue
		}
		l.handle(src.AddrPort().Addr().Unmap(), p)
	}
}

// handle applies one decoded packet. It touches no sockets, so it can be tested directly.
func (l *listener) handle(srcIP netip.Addr, p Packet) {
	if p.DeviceID == l.self {
		return
	}
	switch p.Kind {
	case KindAnnounce:
		if p.TCPPort == 0 {
			return
		}
		l.table.Upsert(Peer{
			DeviceID:    p.DeviceID,
			Name:        p.Name,
			Addr:        net.TCPAddrFromAddrPort(netip.AddrPortFrom(srcIP, p.TCPPort)),
			Fingerprint: p.Fingerprint,
		})
	case KindQuery:
		if l.kick != nil {
			l.kick()
		}
	case KindBye:
		l.table.Remove(p.DeviceID)
	}

}

// joinGroups joins the multicast group on each interface and returns the names
// of those that succeeded. Failures are logged and skipped: the listener already
// works if the first join did.
func joinGroups(conn *net.UDPConn, ifs []net.Interface, group net.IP) []string {
	pc := ipv4.NewPacketConn(conn)
	var joined []string
	for i := range ifs {
		err := pc.JoinGroup(&ifs[i], &net.UDPAddr{IP: group})
		if err != nil {
			slog.Debug("discovery: failed to join group", "interface", ifs[i].Name, "err", err)
			continue
		}
		joined = append(joined, ifs[i].Name)
	}
	return joined
}
