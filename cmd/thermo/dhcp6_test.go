package main

import "testing"

// A provider takes a prefix back with a valid lifetime of 0, alone or next to
// the new one.
func TestDelegated(t *testing.T) {
	const n = "new_dhcp6_ia_pd1_prefix"
	old := map[string]string{n + "1": "2001:db8:a00::", n + "1_length": "56", n + "1_vltime": "0", n + "1_pltime": "0"}
	good := map[string]string{n + "1": "2001:db8:a00::", n + "1_length": "56", n + "1_vltime": "4000", n + "1_pltime": "3000"}
	both := map[string]string{n + "2": "2001:db8:b00::", n + "2_length": "60", n + "2_vltime": "7200", n + "2_pltime": "0"}
	for k, v := range old {
		both[k] = v
	}
	for name, x := range map[string]struct {
		env              map[string]string
		prefix           string
		valid, preferred int
	}{
		"none":      {nil, "invalid Prefix", 0, 0},
		"good":      {good, "2001:db8:a00::/56", 4000, 3000},
		"withdrawn": {old, "invalid Prefix", 0, 0},
		"replaced":  {both, "2001:db8:b00::/60", 7200, 0},
	} {
		p, valid, preferred := delegated(func(k string) string { return x.env[k] })
		if p.String() != x.prefix || valid != x.valid || preferred != x.preferred {
			t.Errorf("%s: got %s %d %d", name, p, valid, preferred)
		}
	}
}
