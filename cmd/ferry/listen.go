package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"strconv"

	"github.com/quyvo193/ferry/internal/config"
	"github.com/quyvo193/ferry/internal/discovery"
	"github.com/quyvo193/ferry/internal/identity"
	"github.com/quyvo193/ferry/internal/transfer"
)

// runListen listens for incoming connections and receives files from peers.
// It also announces this device on the LAN so senders can find it by name.
//
// TODO(M4): wrap the listener in TLS and prompt the user to accept offers.
func runListen(args []string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	fs := flag.NewFlagSet("listen", flag.ContinueOnError)

	port := fs.Int("port", 6767, "TCP port")
	dir := fs.String("dir", ".", "directory to receive files")
	discard := fs.Bool("discard", false, "read incoming data and throw it away (network-only benchmark)")
	buf := fs.Int("buf", 0, "copy buffer size in bytes (0 = io.Copy default)")
	nameFlag := fs.String("name", "", "device name shown to other devices (default: hostname)")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}

	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %v", fs.Args())
	}

	if *port < 1 || *port > 65535 {
		return fmt.Errorf("invalid port %d", *port)
	}

	if *buf < 0 {
		return fmt.Errorf("invalid buffer size %d", *buf)
	}

	if err := os.MkdirAll(*dir, 0o755); err != nil {
		return err
	}

	ln, err := net.Listen("tcp", net.JoinHostPort("", strconv.Itoa(*port)))
	if err != nil {
		return err
	}
	defer ln.Close()

	go func() {
		<-ctx.Done()
		ln.Close()
	}()

	id, err := identity.LoadOrCreateID()
	if err != nil {
		return err
	}
	name, err := config.DeviceName(*nameFlag)
	if err != nil {
		return err
	}

	svc, err := discovery.Start(ctx, discovery.Config{
		DeviceID: id, Name: name, TCPPort: uint16(*port), Announce: true,
	})
	if err != nil {
		return err
	}
	defer svc.Stop()

	slog.Info("listening on", "port", *port, "dir", *dir, "discard", *discard, "buf", *buf)

	r := &transfer.Receiver{Dir: *dir, Discard: *discard, BufSize: *buf}
	err = r.Serve(ln)
	slog.Info("shutting down")
	return err
}
