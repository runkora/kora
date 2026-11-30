package integrations_test

import (
	"errors"
	"net/netip"
	"testing"

	"github.com/runkora/kora/backend/internal/platform/integrations"
)

func TestPublicAddress(t *testing.T) {
	public := []string{
		"140.82.112.3", "1.1.1.1", "100.63.255.255", "100.128.0.1", "198.17.255.255", "198.20.0.1", "223.255.255.254",
		"2606:50c0:8000::154", "2a00:1450:4001::1",
		// An IPv6 form that carries a public IPv4 address.
		"::ffff:140.82.112.3", "64:ff9b::8c52:7003", "2002:8c52:7003::1",
	}
	refused := []string{
		// Loopback, private, link-local, unspecified and multicast.
		"127.0.0.1", "127.255.255.254", "10.43.0.1", "172.16.0.9", "172.31.255.255", "192.168.1.1", "169.254.169.254",
		"0.0.0.0", "224.0.0.1", "239.255.255.250", "::", "::1", "fe80::1", "fd00::1", "fc00::1", "ff02::1",
		// Shared, reserved and documentation ranges.
		"0.1.2.3", "100.64.0.1", "100.127.255.255", "192.0.0.1", "192.0.2.1", "192.88.99.1", "198.18.0.1", "198.19.255.255",
		"198.51.100.7", "203.0.113.7", "240.0.0.1", "255.255.255.255", "2001:db8::1", "3fff::1", "2001:2::1", "2001:20::1",
		// IPv6 outside global unicast.
		"64:ff9b:1::1", "100::1", "4000::1",
		// IPv6 forms that carry a refused IPv4 address.
		"::ffff:10.0.0.1", "::ffff:169.254.169.254", "::ffff:127.0.0.1",
		"64:ff9b::a00:1", "64:ff9b::a9fe:a9fe", "2002:a00:1::1", "2002:7f00:1::1", "2002:a9fe:a9fe::1",
		// Teredo: a private client address (inverted) and a private server address.
		"2001:0:8c52:7003:0:0:f5ff:fffe", "2001:0:a00:1:0:0:73ad:8ffc",
	}
	for _, a := range public {
		if !integrations.PublicAddress(netip.MustParseAddr(a)) {
			t.Errorf("PublicAddress(%s) = false, want true", a)
		}
	}
	for _, a := range refused {
		if integrations.PublicAddress(netip.MustParseAddr(a)) {
			t.Errorf("PublicAddress(%s) = true, want false", a)
		}
	}
	if integrations.PublicAddress(netip.Addr{}) {
		t.Error("the zero address is public")
	}
	// Teredo with a public server and a public client passes.
	if !integrations.PublicAddress(netip.MustParseAddr("2001:0:8c52:7003:0:0:73ad:8ffc")) {
		t.Error("a Teredo address with public server and client addresses is refused")
	}
}

func TestCheckAddress(t *testing.T) {
	const ns = "kora-tenant-example"
	pins := map[string]string{
		"fake.kora-tenant-example.svc":               "10.43.0.5",
		"fake.kora-tenant-example.svc.cluster.local": "fd00:43::5",
		"node.kora-tenant-example.svc":               "127.0.0.1",
		"meta.kora-tenant-example.svc":               "169.254.169.254",
		"ec2.kora-tenant-example.svc":                "fd00:ec2::254",
		"ali.kora-tenant-example.svc":                "100.100.100.200",
		"bad.kora-tenant-example.svc":                "not-an-address",
	}
	tests := []struct {
		host, addr string
		allowed    bool
	}{
		{"ghe.example.org", "140.82.112.3", true},
		{"ghe.example.org", "10.43.0.5", false},
		{"ghe.example.org", "169.254.169.254", false},
		{"ghe.example.org", "127.0.0.1", false},
		// A verified Service of the integration's namespace is reached at its pin, which may be private.
		{"fake.kora-tenant-example.svc", "10.43.0.5", true},
		{"Fake.kora-tenant-example.svc.", "10.43.0.5", true},
		{"fake.kora-tenant-example.svc", "::ffff:10.43.0.5", true},
		{"fake.kora-tenant-example.svc.cluster.local", "fd00:43::5", true},
		// Any other address is refused: an ExternalName or hand-made endpoints moved the name.
		{"fake.kora-tenant-example.svc", "10.43.0.9", false},
		{"fake.kora-tenant-example.svc", "140.82.112.3", false},
		{"fake.kora-tenant-example.svc", "127.0.0.1", false},
		{"fake.kora-tenant-example.svc", "169.254.169.254", false},
		// A Service the operator has not verified has no pin.
		{"other.kora-tenant-example.svc", "10.43.0.7", false},
		{"bad.kora-tenant-example.svc", "10.43.0.7", false},
		// A pin never admits the node or a metadata service.
		{"node.kora-tenant-example.svc", "127.0.0.1", false},
		{"meta.kora-tenant-example.svc", "169.254.169.254", false},
		{"ec2.kora-tenant-example.svc", "fd00:ec2::254", false},
		{"ali.kora-tenant-example.svc", "100.100.100.200", false},
		// Another namespace's Service gets no allowance.
		{"kora-identity.kora-system.svc", "10.43.0.5", false},
	}
	for _, tt := range tests {
		err := integrations.CheckAddress(tt.host, ns, pins, netip.MustParseAddr(tt.addr))
		if tt.allowed && err != nil {
			t.Errorf("CheckAddress(%s, %s) = %v, want allowed", tt.host, tt.addr, err)
		}
		if !tt.allowed && !errors.Is(err, integrations.ErrAddressRefused) {
			t.Errorf("CheckAddress(%s, %s) = %v, want ErrAddressRefused", tt.host, tt.addr, err)
		}
	}
	for _, none := range []map[string]string{nil, {}} {
		if err := integrations.CheckAddress("fake.kora-tenant-example.svc", ns, none, netip.MustParseAddr("10.43.0.5")); !errors.Is(err, integrations.ErrAddressRefused) {
			t.Errorf("an in-namespace Service with no pins = %v, want ErrAddressRefused", err)
		}
	}
	if err := integrations.CheckAddress("fake.kora-tenant-example.svc", ns, pins, netip.Addr{}); !errors.Is(err, integrations.ErrAddressRefused) {
		t.Errorf("the zero address for an in-namespace Service = %v, want ErrAddressRefused", err)
	}
}
