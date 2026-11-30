package integrations

import (
	"errors"
	"fmt"
	"net/netip"
)

// ErrAddressRefused is returned for a declared endpoint whose host resolves
// to an address kora must not call.
var ErrAddressRefused = errors.New("declared endpoint address refused")

// nonPublicIPv4 lists every IPv4 range that is not global unicast.
var nonPublicIPv4 = prefixes(
	"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12",
	"192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24", "192.168.0.0/16", "198.18.0.0/15",
	"198.51.100.0/24", "203.0.113.0/24", "224.0.0.0/4", "240.0.0.0/4",
)

var (
	globalIPv6 = netip.MustParsePrefix("2000::/3")
	// nonPublicIPv6 lists the special ranges inside 2000::/3. Teredo and 6to4 are decoded first.
	nonPublicIPv6 = prefixes("2001::/23", "2001:db8::/32", "3fff::/20")
	nat64         = netip.MustParsePrefix("64:ff9b::/96")
	sixToFour     = netip.MustParsePrefix("2002::/16")
	teredo        = netip.MustParsePrefix("2001::/32")
)

func prefixes(cidrs ...string) []netip.Prefix {
	out := make([]netip.Prefix, len(cidrs))
	for i, c := range cidrs {
		out[i] = netip.MustParsePrefix(c)
	}
	return out
}

func within(addr netip.Addr, ranges []netip.Prefix) bool {
	for _, r := range ranges {
		if r.Contains(addr) {
			return true
		}
	}
	return false
}

// embeddedIPv4 returns the IPv4 addresses an IPv6 address carries: the
// IPv4-mapped, NAT64 and 6to4 address, and both Teredo addresses. Traffic to
// such an address reaches the embedded one.
func embeddedIPv4(addr netip.Addr) []netip.Addr {
	if addr.Is4In6() {
		return []netip.Addr{addr.Unmap()}
	}
	if !addr.Is6() {
		return nil
	}
	b := addr.As16()
	switch {
	case nat64.Contains(addr):
		return []netip.Addr{netip.AddrFrom4([4]byte(b[12:16]))}
	case sixToFour.Contains(addr):
		return []netip.Addr{netip.AddrFrom4([4]byte(b[2:6]))}
	case teredo.Contains(addr):
		// The server address is stored as is and the client address inverted.
		return []netip.Addr{
			netip.AddrFrom4([4]byte(b[4:8])),
			netip.AddrFrom4([4]byte{^b[12], ^b[13], ^b[14], ^b[15]}),
		}
	}
	return nil
}

// PublicAddress reports whether addr is a global unicast address. Everything
// else is refused: loopback, private, link-local, shared, reserved,
// documentation and multicast ranges, and any IPv6 form that carries one.
func PublicAddress(addr netip.Addr) bool {
	if !addr.IsValid() {
		return false
	}
	if inner := embeddedIPv4(addr); inner != nil {
		for _, v4 := range inner {
			if within(v4, nonPublicIPv4) {
				return false
			}
		}
		return true
	}
	if addr.Is4() {
		return !within(addr, nonPublicIPv4)
	}
	return globalIPv6.Contains(addr) && !within(addr, nonPublicIPv6)
}

// nodeLocal reports an address that reaches the node or its metadata
// service: loopback, link-local, unspecified and multicast.
func nodeLocal(addr netip.Addr) bool {
	return addr.IsLoopback() || addr.IsLinkLocalUnicast() || addr.IsUnspecified() || addr.IsMulticast()
}

// CheckAddress decides whether a call to a declared endpoint may connect to
// addr, the address host resolved to. A Service in the integration's
// namespace may resolve to a private address and never to a node-local one.
// Every other host must resolve to a public address.
func CheckAddress(host, namespace string, addr netip.Addr) error {
	if !InNamespaceService(host, namespace) {
		if PublicAddress(addr) {
			return nil
		}
		return fmt.Errorf("%w: %s resolves to %s, which is not a public address", ErrAddressRefused, host, addr)
	}
	for _, a := range append(embeddedIPv4(addr), addr) {
		if !a.IsValid() || nodeLocal(a) {
			return fmt.Errorf("%w: %s resolves to %s, an address of the node", ErrAddressRefused, host, addr)
		}
	}
	return nil
}
