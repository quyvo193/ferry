package discovery

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"time"
)

type listener struct {
	conn  *net.UDPConn
	self  string // our own device ID
	table *Table
	kick  func() // asks the announcer to send now; nil for query-only clients
}

// newListener joins the multicast group and returns a listener.
func newListener(group, self string, table *Table, kick func()) (*listener, error) {
	addr, err := net.ResolveUDPAddr("udp4", group)
	if err != nil {
		return nil, err
	}
	conn, err := net.ListenMulticastUDP("udp4", nil, addr)
	if err != nil {
		return nil, err
	}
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

func (l *listener) close() error {
	return l.conn.Close()
}
