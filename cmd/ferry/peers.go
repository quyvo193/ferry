package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"time"

	"github.com/quyvo193/ferry/internal/config"
	"github.com/quyvo193/ferry/internal/discovery"
	"github.com/quyvo193/ferry/internal/identity"
)

// runPeers listens for discovery announcements for a short time and prints
// the devices it found.
func runPeers(args []string) error {
	fs := flag.NewFlagSet("peers", flag.ContinueOnError)
	wait := fs.Duration("wait", 3*time.Second, "how long to listen for devices")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if *wait <= 0 {
		return fmt.Errorf("invalid wait %s", *wait)
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %v", fs.Args())
	}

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
	defer svc.Stop()

	peers, err := svc.Collect(context.Background(), *wait)
	if err != nil {
		return err
	}
	// print peers
	if len(peers) == 0 {
		fmt.Println("no devices found")
		return nil
	}
	for _, p := range peers {
		fmt.Printf("%-20s %-16s %s\n", p.Name, p.DeviceID, p.Addr)
	}
	return nil
}
