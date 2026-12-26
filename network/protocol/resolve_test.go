package protocol

import (
	"errors"
	"net/netip"
	"slices"
	"testing"
)

func TestAddressOrder(t *testing.T) {
	in := []netip.Addr{}
	for _, addr := range []string{"::1", "::ffff:192.0.2.1", "192.0.2.1", "192.0.2.2", "192.0.2.3", "2001:db8::1", "2001:db8::2"} {
		in = append(in, netip.MustParseAddr(addr))
	}
	got := endpoints(in, "30501", func(ip netip.Addr) bool { return !ip.IsLoopback() })
	want := []string{"192.0.2.1:30501", "[2001:db8::1]:30501", "192.0.2.2:30501", "[2001:db8::2]:30501"}
	if !slices.Equal(got, want) {
		t.Fatal(got)
	}
	if _, err := DialPeer(t.Context(), "127.0.0.1:30001", "invalid", nil, func(ip netip.Addr) bool { return !ip.IsLoopback() }); !errors.Is(err, ErrNoEndpoint) {
		t.Fatalf("disallowed address reached %v", err)
	}
}
