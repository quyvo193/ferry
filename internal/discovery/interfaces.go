package discovery

import "net"

// usableInterfaces returns the interfaces to send and receive multicast on:
// up, multicast-capable, not loopback or point-to-point, and with a non-link-local
// IPv4 address. addrs is a parameter so tests can fake it. Order is preserved.
func usableInterfaces(ifs []net.Interface, addrs func(net.Interface) ([]net.Addr, error)) []net.Interface {
	var out []net.Interface
	for _, ifi := range ifs {
		if ifi.Flags&net.FlagUp == 0 || ifi.Flags&net.FlagMulticast == 0 {
			continue
		}
		if ifi.Flags&net.FlagLoopback != 0 || ifi.Flags&net.FlagPointToPoint != 0 {
			continue
		}
		as, err := addrs(ifi)
		if err != nil {
			continue
		}
		if hasIPv4(as) {
			out = append(out, ifi)
		}
	}
	return out
}

func hasIPv4(addrs []net.Addr) bool {
	for _, a := range addrs {
		var ip net.IP
		switch v := a.(type) {
		case *net.IPNet:
			ip = v.IP
		case *net.IPAddr:
			ip = v.IP
		}
		if ip.To4() != nil && !ip.IsLinkLocalUnicast() {
			return true
		}
	}
	return false
}

// systemInterfaces lists this machine's usable interfaces (see usableInterfaces).
func systemInterfaces() ([]net.Interface, error) {
	all, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	return usableInterfaces(all, func(i net.Interface) ([]net.Addr, error) {
		return i.Addrs()
	}), nil
}
