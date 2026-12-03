package discovery

import (
	"context"
	"errors"
	"log/slog"
	"math/rand/v2"
	"net"
	"sync"
	"time"

	"golang.org/x/net/ipv4"
)

// ---- sender: writes packets to the group ----

type sender struct {
	conn   *net.UDPConn
	pc     *ipv4.PacketConn // nil unless the destination is multicast
	dst    *net.UDPAddr
	pkt    Packet
	ifaces func() ([]net.Interface, error)
	mu     sync.Mutex
}

// newSender resolves group (e.g. "239.255.0.1:9000") and opens a socket to send from.
func newSender(group string, pkt Packet) (*sender, error) {
	dst, err := net.ResolveUDPAddr("udp4", group)
	if err != nil {
		return nil, err
	}
	conn, err := net.ListenUDP("udp4", nil)
	if err != nil {
		return nil, err
	}
	s := &sender{conn: conn, dst: dst, pkt: pkt, ifaces: systemInterfaces}
	if dst.IP.IsMulticast() {
		s.pc = ipv4.NewPacketConn(conn)
		if err := s.pc.SetMulticastLoopback(true); err != nil {
			conn.Close()
			return nil, err
		}
	}
	return s, nil
}

// send encodes one packet of the given kind and writes it. To a multicast
// group it writes once per usable interface and succeeds if at least one write
// worked; with no usable interface it lets the OS choose.
func (s *sender) send(kind Kind) error {
	p := s.pkt
	p.Kind = kind

	b, err := p.Encode()
	if err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.pc == nil {
		_, err = s.conn.WriteToUDP(b, s.dst)
		return err
	}
	ifs, err := s.ifaces()
	if err != nil || len(ifs) == 0 {
		_, err = s.conn.WriteToUDP(b, s.dst)
		return err
	}
	var errs []error
	sent := false
	for i := range ifs {
		if err := s.pc.SetMulticastInterface(&ifs[i]); err != nil {
			slog.Debug("discovery: set multicast interface", "interface", ifs[i].Name, "err", err)
			errs = append(errs, err)
			continue
		}
		if _, err := s.pc.WriteTo(b, nil, s.dst); err != nil {
			slog.Debug("discovery: multicast write", "interface", ifs[i].Name, "err", err)
			errs = append(errs, err)
			continue
		}
		sent = true
	}
	if sent {
		return nil
	}
	return errors.Join(errs...)
}

func (s *sender) close() error {
	// close the connection
	return s.conn.Close()
}

// ---- announcer: periodic ANNOUNCE, BYE on exit ----

type announcer struct {
	s        *sender
	interval time.Duration
	kick     chan struct{} // buffered, size 1: "announce now"
}

func newAnnouncer(s *sender, interval time.Duration) *announcer {
	// make the kick channel with capacity 1
	return &announcer{
		s:        s,
		interval: interval,
		kick:     make(chan struct{}, 1),
	}
}

// requestNow asks run to announce immediately. Must never block.
func (a *announcer) requestNow() {
	// select with a send case and a default case
	select {
	case a.kick <- struct{}{}:
	default:
	}
}

// run announces now, then every interval (with jitter) until ctx is cancelled,
// then sends BYE.
func (a *announcer) run(ctx context.Context) {
	a.announce()
	timer := time.NewTimer(jitter(a.interval))
	defer timer.Stop()
	for {
		select {
		case <-timer.C:
			a.announce()
			timer.Reset(jitter(a.interval))
		case <-a.kick:
			a.announce()
		case <-ctx.Done():
			if err := a.s.send(KindBye); err != nil {
				slog.Debug("discovery: send bye", "err", err)
			}
			return
		}
	}
}

// announce sends one ANNOUNCE and logs (slog.Warn) if it fails.
func (a *announcer) announce() {
	if err := a.s.send(KindAnnounce); err != nil {
		slog.Warn("discovery: send announce", "err", err)
	}
}

// jitter returns d plus or minus up to 20%.
func jitter(d time.Duration) time.Duration {
	span := int64(d) / 5
	if span <= 0 {
		return d
	}
	return d + time.Duration(rand.Int64N(2*span+1)-span)
}
