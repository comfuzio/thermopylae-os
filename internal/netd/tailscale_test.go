package netd

import (
	"net/netip"
	"strings"
	"testing"
)

func TestTailscaleOutsideItsRange(t *testing.T) {
	part := netip.MustParsePrefix("100.64.0.0/16")
	for _, x := range []struct {
		addresses []string
		want      bool
	}{
		{nil, false}, // not logged in
		{[]string{"100.64.3.4", "fd7a:115c:a1e0::7"}, false},
		{[]string{"fd7a:115c:a1e0::7"}, false}, // IPv6 has a range of its own
		{[]string{"100.91.3.4", "fd7a:115c:a1e0::7"}, true},
		{[]string{"nonsense"}, false},
	} {
		if got := outside(x.addresses, part); got != x.want {
			t.Errorf("%v: %v", x.addresses, got)
		}
	}
	if s := misplacedTailnet(false, nil, part); s != "" {
		t.Errorf("nobody is outside, but: %s", s)
	}
	s := misplacedTailnet(true, []string{"tv", "phone"}, part)
	if !strings.Contains(s, "outside 100.64.0.0/16") || !strings.Contains(s, ": this router, phone, tv.") {
		t.Error(s)
	}
	if s := misplacedTailnet(false, strings.Split("a b c d e f g", " "), part); !strings.Contains(s, ": a, b, c, d, e and 2 more.") {
		t.Error(s)
	}
}
