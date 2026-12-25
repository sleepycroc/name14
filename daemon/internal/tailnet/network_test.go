package tailnet_test

import (
	"net/netip"
	"slices"
	"testing"

	"github.com/sleepycroc/name14/daemon/internal/tailnet"
)

func TestOnlyLocalTailnetAndLoopback(t *testing.T) {
	ip := netip.MustParseAddr("100.104.202.112")
	lan := netip.MustParseAddr("192.168.219.100")
	local := []netip.Addr{lan, ip, netip.IPv4Unspecified()}
	got, err := tailnet.Addresses(ip, local, false)
	if err != nil || !slices.Equal(got, []string{ip.String(), "127.0.0.1"}) {
		t.Fatal(got, err)
	}
	for _, bad := range []netip.Addr{lan, netip.IPv4Unspecified(), {}, ip.Next()} {
		if got, err := tailnet.Addresses(bad, local, false); err == nil || len(got) != 0 {
			t.Fatal(got, err)
		}
	}
	got, err = tailnet.Addresses(netip.Addr{}, nil, true)
	if err != nil || !slices.Equal(got, []string{"127.0.0.1"}) {
		t.Fatal(got, err)
	}
}
