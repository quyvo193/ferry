package discovery

import (
	"context"
	"log/slog"
	"math/rand/v2"
	"net"
	"time"
)

// ---- sender: writes packets to the group ----

type sender struct {
	conn *net.UDPConn
	pkt  Packet // template: ID, name, port, fingerprint. Kind is set per send.
}

// newSender resolves group (e.g. "239.255.0.1:9000") and dials it.
func newSender(group string, pkt Packet) (*sender, error) {
	addr, err := net.ResolveUDPAddr("udp4", group)
	if err != nil {
		return nil, err
	}
	conn, err := net.DialUDP("udp4", nil, addr)
	if err != nil {
		return nil, err
	}
	return &sender{conn: conn, pkt: pkt}, nil
}

// send encodes one packet of the given kind and writes it.
func (s *sender) send(kind Kind) error {
	p := s.pkt
	p.Kind = kind

	b, err := p.Encode()
	if err != nil {
		return err
	}
	_, err = s.conn.Write(b)
	if err != nil {
		return err
	}
	return nil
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
