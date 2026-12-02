package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/netip"
	"time"

	"github.com/quyvo193/ferry/internal/config"
	"github.com/quyvo193/ferry/internal/discovery"
	"github.com/quyvo193/ferry/internal/identity"
	"github.com/quyvo193/ferry/internal/transfer"
)

// runSend sends one or more files/folders to a peer.
//
// TODO(M2): build an OFFER from files/folders and stream them with hashing.
func runSend(args []string) error {
	fs := flag.NewFlagSet("send", flag.ContinueOnError)
	buf := fs.Int("buf", 0, "copy buffer size in bytes (0 = io.Copy default, uses sendfile when possible)")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 2 {
		return fmt.Errorf("usage: ferry send [-buf N] <peer|ip:port> <file>")
	}
	if *buf < 0 {
		return fmt.Errorf("invalid buffer size %d", *buf)
	}

	target, path := fs.Arg(0), fs.Arg(1)
	addr := target
	// not ip:port, so resolve the name or ID via discovery
	if _, err := netip.ParseAddrPort(addr); err != nil {
		id, err := identity.LoadOrCreateID()
		if err != nil {
			return err
		}
		name, err := config.DeviceName("")
		if err != nil {
			return err
		}
		svc, err := discovery.Start(context.Background(), discovery.Config{
			DeviceID: id, Name: name, Announce: false,
		})
		if err != nil {
			return err
		}

		peers, err := svc.Collect(context.Background(), 2*time.Second)
		svc.Stop()
		if err != nil {
			return err
		}
		addr, err = discovery.Resolve(target, peers)
		if errors.Is(err, discovery.ErrNotFound) {
			return fmt.Errorf("no device matching %q found (try `ferry peers`)", target)
		}
		if err != nil {
			return err
		}
	}

	s := &transfer.Sender{BufSize: *buf}
	return s.Send(addr, path)
}
