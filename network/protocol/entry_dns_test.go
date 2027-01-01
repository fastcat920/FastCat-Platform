package protocol

import (
	"context"
	"errors"
	"net/netip"
	"testing"
)

func TestEntryResolverIsScoped(t *testing.T) {
	calls := 0
	blocked := errors.New("unavailable")
	ctx := WithEntryLookup(t.Context(), func(_ context.Context, host string) ([]netip.Addr, error) {
		calls++
		if host != "entry.example" {
			t.Fatal(host)
		}
		return nil, blocked
	})
	allow := func(netip.Addr) bool { return false }
	if _, err := DialPeer(ctx, "entry.example:443", "secure.example", nil, allow); !errors.Is(err, blocked) {
		t.Fatal(err)
	}
	if _, err := DialPeer(ctx, "203.0.113.7:443", "secure.example", nil, allow); !errors.Is(err, ErrNoEndpoint) {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatal(calls)
	}
}
