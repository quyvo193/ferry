package discovery

import (
	"errors"
	"net"
	"slices"
	"testing"
)

// ipnet builds an *net.IPNet that keeps the host address, like Interface.Addrs does.
func ipnet(t *testing.T, cidr string) net.Addr {
	t.Helper()
	ip, n, err := net.ParseCIDR(cidr)
	if err != nil {
		t.Fatal(err)
	}
	n.IP = ip
	return n
}

func TestUsableInterfaces(t *testing.T) {
	const up = net.FlagUp | net.FlagMulticast

	boom := errors.New("boom")
	addrs := map[string][]net.Addr{
		"wifi":      {ipnet(t, "192.168.1.5/24")},
		"eth":       {ipnet(t, "10.0.0.7/8")},
		"both":      {ipnet(t, "fe80::1/64"), ipnet(t, "192.168.2.9/24")},
		"v6only":    {ipnet(t, "fe80::1/64")},
		"linklocal": {ipnet(t, "169.254.3.4/16")},
		"ipaddr":    {&net.IPAddr{IP: net.ParseIP("172.16.0.3")}},
		"down":      {ipnet(t, "192.168.1.6/24")},
		"nomcast":   {ipnet(t, "192.168.1.7/24")},
		"lo":        {ipnet(t, "127.0.0.1/8")},
		"tun":       {ipnet(t, "10.8.0.2/24")},
		"noaddrs":   nil,
	}
	lookup := func(i net.Interface) ([]net.Addr, error) {
		if i.Name == "broken" {
			return nil, boom
		}
		return addrs[i.Name], nil
	}

	tests := []struct {
		name string
		in   []net.Interface
		want []string
	}{
		{"empty input", nil, nil},
		{"up multicast ipv4 is kept", []net.Interface{{Name: "wifi", Flags: up}}, []string{"wifi"}},
		{"down is dropped", []net.Interface{{Name: "down", Flags: net.FlagMulticast}}, nil},
		{"no multicast flag is dropped", []net.Interface{{Name: "nomcast", Flags: net.FlagUp}}, nil},
		{"loopback is dropped", []net.Interface{{Name: "lo", Flags: up | net.FlagLoopback}}, nil},
		{"point-to-point is dropped", []net.Interface{{Name: "tun", Flags: up | net.FlagPointToPoint}}, nil},
		{"ipv6 only is dropped", []net.Interface{{Name: "v6only", Flags: up}}, nil},
		{"link-local ipv4 only is dropped", []net.Interface{{Name: "linklocal", Flags: up}}, nil},
		{"no addresses is dropped", []net.Interface{{Name: "noaddrs", Flags: up}}, nil},
		{"addrs error is dropped", []net.Interface{{Name: "broken", Flags: up}}, nil},
		{"ipv4 among ipv6 is kept", []net.Interface{{Name: "both", Flags: up}}, []string{"both"}},
		{"*net.IPAddr is understood", []net.Interface{{Name: "ipaddr", Flags: up}}, []string{"ipaddr"}},
		{
			"order preserved, bad ones skipped",
			[]net.Interface{
				{Name: "eth", Flags: up},
				{Name: "lo", Flags: up | net.FlagLoopback},
				{Name: "broken", Flags: up},
				{Name: "wifi", Flags: up},
			},
			[]string{"eth", "wifi"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			for _, ifi := range usableInterfaces(tt.in, lookup) {
				got = append(got, ifi.Name)
			}
			if !slices.Equal(got, tt.want) {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
		})
	}
}

func TestHasIPv4(t *testing.T) {
	tests := []struct {
		name  string
		addrs []net.Addr
		want  bool
	}{
		{"none", nil, false},
		{"ipv4", []net.Addr{ipnet(t, "192.168.1.5/24")}, true},
		{"ipv6", []net.Addr{ipnet(t, "2001:db8::1/64")}, false},
		{"link-local ipv4", []net.Addr{ipnet(t, "169.254.1.1/16")}, false},
		{"unknown addr type", []net.Addr{&net.UnixAddr{Name: "x", Net: "unix"}}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := hasIPv4(tt.addrs); got != tt.want {
				t.Fatalf("hasIPv4 = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestSystemInterfacesRuns(t *testing.T) {
	ifs, err := systemInterfaces()
	if err != nil {
		t.Fatal(err)
	}
	// What is usable depends on the machine (a CI runner may have none),
	// so only log it. Every result must still pass the filter's own rules.
	for _, ifi := range ifs {
		t.Logf("usable: %s %v", ifi.Name, ifi.Flags)
		if ifi.Flags&net.FlagUp == 0 || ifi.Flags&net.FlagLoopback != 0 {
			t.Errorf("%s should not have been returned", ifi.Name)
		}
	}
}
