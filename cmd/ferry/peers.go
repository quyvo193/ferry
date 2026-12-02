package main

import (
	"context"
	"fmt"
	"time"

	"github.com/quyvo193/ferry/internal/config"
	"github.com/quyvo193/ferry/internal/discovery"
	"github.com/quyvo193/ferry/internal/identity"
)

func runPeers(args []string) error {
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

	peers, err := svc.Collect(context.Background(), 2*time.Second)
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
