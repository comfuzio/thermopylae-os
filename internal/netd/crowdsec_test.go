package netd

import (
	"net/netip"
	"strings"
	"testing"
)

func TestBlockable(t *testing.T) {
	never := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("203.0.113.1/32"), netip.MustParsePrefix("2001:db8:1::/48")}
	for _, ok := range []string{"198.51.100.7", "198.51.100.0/24", "192.0.0.0/16", "2001:db8:2::1", "2001:db9::/32", " 192.0.2.66 "} {
		if err := blockable(ok, 4, never); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for addr, why := range map[string]string{
		"nonsense": "not an address", "198.51.0.0/15": "too large", "2001:db8::/31": "too large",
		"10.1.2.3": "never", "203.0.113.0/24": "never", "2001:db8::/32": "never", "0.0.0.0/0": "not an address",
	} {
		if err := blockable(addr, 4, never); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%s: %v", addr, err)
		}
	}
	for _, h := range []int{0, -1, 24*365 + 1} {
		if blockable("198.51.100.7", h, never) == nil {
			t.Errorf("%d hours", h)
		}
	}
}
