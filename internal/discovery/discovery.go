// Package discovery announces this device on the LAN via UDP multicast and
// maintains a table of peers that expire after a TTL.
//
// Announcement: device_id, name, TCP port, certificate fingerprint.
// Discovery data is unauthenticated: it is a hint, never a source of trust.
//
// Milestone: M3. Plan: docs/plan/04-m3-discovery.md
package discovery

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"
)

const (
	DefaultGroup    = "239.255.0.1:9000"
	DefaultInterval = 2 * time.Second
)

type Config struct {
	DeviceID    string
	Name        string
	TCPPort     uint16 // required when Announce is true
	Fingerprint string
	Group       string        // default DefaultGroup
	Interval    time.Duration // default DefaultInterval
	TTL         time.Duration // default 3 x Interval
	Announce    bool          // false for `peers`/`send`
}

type Service struct {
	table     *Table
	sender    *sender
	announcer *announcer // nil when not announcing
	interval  time.Duration
	cancel    context.CancelFunc
	wg        sync.WaitGroup
	stopOnce  sync.Once
	stopErr   error
}

func Start(ctx context.Context, cfg Config) (*Service, error) {
	if cfg.Group == "" {
		cfg.Group = DefaultGroup
	}
	if cfg.Interval <= 0 {
		cfg.Interval = DefaultInterval
	}
	if cfg.TTL <= 0 {
		cfg.TTL = cfg.Interval * 3
	}

	if cfg.DeviceID == "" {
		return nil, errors.New("discovery: empty device id")
	}
	if cfg.Announce && cfg.TCPPort == 0 {
		return nil, errors.New("discovery: announcing requires a TCP port")
	}
	table := NewTable(cfg.TTL, nil)
	snd, err := newSender(cfg.Group, Packet{
		DeviceID:    cfg.DeviceID,
		Name:        cfg.Name,
		TCPPort:     cfg.TCPPort,
		Fingerprint: cfg.Fingerprint})
	if err != nil {
		return nil, fmt.Errorf("discovery: create sender: %w", err)
	}
	var ann *announcer
	var kick func()
	if cfg.Announce {
		ann = newAnnouncer(snd, cfg.Interval)
		kick = ann.requestNow
	}
	lis, err := newListener(cfg.Group, cfg.DeviceID, table, kick)
	if err != nil {
		snd.close()
		return nil, fmt.Errorf("discovery: create listener: %w", err)
	}
	ctx, cancel := context.WithCancel(ctx)
	s := &Service{
		table:     table,
		sender:    snd,
		announcer: ann,
		interval:  cfg.Interval,
		cancel:    cancel,
	}

	s.goRun(func() { lis.run(ctx) })
	if ann != nil {
		s.goRun(func() { ann.run(ctx) })
	}
	s.goRun(func() { s.sweep(ctx) })

	return s, nil
}

func (s *Service) goRun(f func()) {
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		f()
	}()
}

// sweep drops expired peers every interval until ctx is cancelled.
func (s *Service) sweep(ctx context.Context) {
	// ticker + select on ticker and ctx.Done(); log each expired peer at Debug
	t := time.NewTicker(s.interval)
	defer t.Stop()

	for {
		select {
		case <-t.C:
			for _, p := range s.table.Sweep() {
				slog.Debug("discovery: peer expired", "id", p.DeviceID, "name", p.Name)
			}
		case <-ctx.Done():
			return
		}
	}
}

// Stop shuts everything down. Safe to call twice.
func (s *Service) Stop() error {
	s.stopOnce.Do(func() {
		s.cancel()
		s.wg.Wait()
		s.stopErr = s.sender.close()
	})
	return s.stopErr
}

func (s *Service) Peers() []Peer {
	return s.table.Snapshot()
}

func (s *Service) Query() error {
	return s.sender.send(KindQuery)
}

// Collect sends a QUERY, waits, and returns the peers seen.
func (s *Service) Collect(ctx context.Context, wait time.Duration) ([]Peer, error) {
	// 1. s.Query()
	// 2. select on a timer(wait) and ctx.Done()
	// 3. return s.Peers() (with ctx.Err() if cancelled)
	if err := s.Query(); err != nil {
		return nil, err
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()

	select {
	case <-timer.C:
		return s.Peers(), nil
	case <-ctx.Done():
		return s.Peers(), ctx.Err()
	}
}
