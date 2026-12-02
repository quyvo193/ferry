package discovery

import (
	"errors"
	"net"
	"strings"
	"testing"
)

func tcp(ip string, port int) *net.TCPAddr {
	return &net.TCPAddr{IP: net.ParseIP(ip), Port: port}
}

// Two devices share the name "laptop"; their IDs share the prefix "a1".
func testPeers() []Peer {
	return []Peer{
		{DeviceID: "a1b2c3d4", Name: "laptop", Addr: tcp("192.168.1.5", 9000)},
		{DeviceID: "a1ff0000", Name: "laptop", Addr: tcp("192.168.1.6", 9000)},
		{DeviceID: "9f8e7d6c", Name: "desktop", Addr: tcp("192.168.1.9", 9001)},
		{DeviceID: "b2000000", Name: "phone", Addr: tcp("192.168.1.7", 9000)},
	}
}

func TestResolve(t *testing.T) {
	tests := []struct {
		name      string
		target    string
		want      string // expected address when err is nil
		wantErr   error  // sentinel, checked with errors.Is
		wantAmbig int    // expected candidate count when ambiguous
	}{
		// literal ip:port
		{name: "literal ipv4", target: "10.0.0.1:9000", want: "10.0.0.1:9000"},
		{name: "literal ipv6", target: "[fe80::1]:9000", want: "[fe80::1]:9000"},
		{name: "bare ip is not a literal", target: "192.168.1.5", wantErr: ErrNotFound},

		// exact name
		{name: "exact name", target: "desktop", want: "192.168.1.9:9001"},
		{name: "name ignores case", target: "DeskTop", want: "192.168.1.9:9001"},
		{name: "duplicate name is ambiguous", target: "laptop", wantAmbig: 2},

		// device-ID prefix
		{name: "unique id prefix", target: "9f8e", want: "192.168.1.9:9001"},
		{name: "longer prefix picks one of a pair", target: "a1b", want: "192.168.1.5:9000"},
		{name: "shared id prefix is ambiguous", target: "a1", wantAmbig: 2},
		{name: "id prefix is case sensitive", target: "9F8E", wantErr: ErrNotFound},

		// nothing matches
		{name: "empty target", target: "", wantErr: ErrNotFound},
		{name: "unknown name", target: "nobody", wantErr: ErrNotFound},
		{name: "name must match exactly, not as prefix", target: "lap", wantErr: ErrNotFound},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Resolve(tc.target, testPeers())

			if tc.wantAmbig > 0 {
				var amb *AmbiguousError
				if !errors.As(err, &amb) {
					t.Fatalf("err = %v, want *AmbiguousError", err)
				}
				if len(amb.Candidates) != tc.wantAmbig {
					t.Fatalf("candidates = %d, want %d", len(amb.Candidates), tc.wantAmbig)
				}
				if got != "" {
					t.Fatalf("got address %q alongside an ambiguity error", got)
				}
				return
			}

			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("err = %v, want %v", err, tc.wantErr)
				}
				if got != "" {
					t.Fatalf("got address %q alongside error %v", got, err)
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestResolveLiteralNeedsNoPeers(t *testing.T) {
	got, err := Resolve("10.0.0.1:9000", nil)
	if err != nil || got != "10.0.0.1:9000" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestResolveNameBeatsIDPrefix(t *testing.T) {
	peers := []Peer{
		{DeviceID: "9f8e0000", Name: "alpha", Addr: tcp("192.168.1.1", 9000)},
		{DeviceID: "zzzz0000", Name: "9f8e", Addr: tcp("192.168.1.2", 9000)},
	}
	got, err := Resolve("9f8e", peers)
	if err != nil {
		t.Fatal(err)
	}
	if got != "192.168.1.2:9000" {
		t.Fatalf("got %q, want the device named 9f8e", got)
	}
}

func TestResolveNilAddrDoesNotPanic(t *testing.T) {
	peers := []Peer{{DeviceID: "abcd0000", Name: "ghost"}} // Addr is nil

	for _, target := range []string{"ghost", "abcd"} {
		if _, err := Resolve(target, peers); !errors.Is(err, ErrNotFound) {
			t.Fatalf("Resolve(%q) err = %v, want ErrNotFound", target, err)
		}
	}
}

func TestAmbiguousErrorMessage(t *testing.T) {
	_, err := Resolve("laptop", testPeers())
	if err == nil {
		t.Fatal("expected an error")
	}
	msg := err.Error()
	for _, want := range []string{
		`"laptop"`, "2 devices", "a1b2c3d4", "a1ff0000", "192.168.1.5:9000", "device ID prefix",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("message missing %q:\n%s", want, msg)
		}
	}
}
