package netd

import "testing"

func TestHasDefault(t *testing.T) {
	for table, want := range map[string]bool{
		"": false,
		"unreachable default metric 4294967295 \n":                                                               false,
		"192.0.2.0/24 via 198.51.100.1 dev wan1 onlink \nunreachable default metric 4294967295 \n":               false,
		"default via 198.51.100.1 dev wan1 onlink \nunreachable default metric 4294967295 \n":                    true,
		"192.0.2.0/24 via 198.51.100.1 dev wan1 \ndefault dev ppp.1 scope link \nunreachable default metric 1\n": true,
	} {
		if got := hasDefault(table); got != want {
			t.Errorf("%q: %v", table, got)
		}
	}
}
