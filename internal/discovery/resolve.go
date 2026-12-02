package discovery

import (
	"errors"
	"fmt"
	"net/netip"
	"strings"
)

var ErrNotFound = errors.New("discovery: no matching device")

type AmbiguousError struct {
	Query      string
	Candidates []Peer
}

func (e *AmbiguousError) Error() string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "%q matches %d devices:", e.Query, len(e.Candidates))
	for _, p := range e.Candidates {
		fmt.Fprintf(&sb, "\n %s %s %s", p.Name, p.DeviceID, p.Addr)
	}
	sb.WriteString("\nuse a device ID prefix to pick one")
	return sb.String()
}

func Resolve(target string, peers []Peer) (string, error) {
	if target == "" {
		return "", ErrNotFound
	}

	if _, err := netip.ParseAddrPort(target); err == nil {
		return target, nil
	}
	var byName []Peer
	for _, p := range peers {
		if strings.EqualFold(p.Name, target) {
			byName = append(byName, p)
		}
	}
	if len(byName) > 0 {
		return pick(target, byName)
	}
	var byID []Peer
	for _, p := range peers {
		if strings.HasPrefix(p.DeviceID, target) {
			byID = append(byID, p)
		}
	}
	if len(byID) > 0 {
		return pick(target, byID)
	}
	return "", ErrNotFound
}

func pick(query string, matches []Peer) (string, error) {
	if len(matches) > 1 {
		return "", &AmbiguousError{Query: query, Candidates: matches}
	}
	if matches[0].Addr == nil {
		return "", ErrNotFound
	}
	return matches[0].Addr.String(), nil
}
