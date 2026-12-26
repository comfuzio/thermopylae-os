package config

import (
	"net/netip"
	"strings"
	"testing"
)

func TestCountries(t *testing.T) {
	nets := map[string]bool{"lan": true}
	for want, c := range map[string]*Config{
		"":                       {Forwards: []Forward{{To: netip.MustParseAddr("10.0.0.2"), Countries: CountryRule{Only: []string{"GR", "XK"}}}}, Countries: &Countries{Networks: []NetworkCountries{{"lan", []string{"FR"}}}, Allow: []string{"192.0.2.1", "2001:db8::/32"}}},
		"not the code":           {Forwards: []Forward{{Countries: CountryRule{Only: []string{"gr"}}}}},
		"there twice":            {WireGuard: WireGuards{{Name: "home", Countries: CountryRule{Except: []string{"GR", "GR"}}}}},
		"either only":            {WireGuard: WireGuards{{Name: "home", Countries: CountryRule{Only: []string{"GR"}, Except: []string{"FR"}}}}},
		"no country is chosen":   {Countries: &Countries{Networks: []NetworkCountries{{"lan", nil}}}},
		`network "iot" does not`: {Countries: &Countries{Networks: []NetworkCountries{{"iot", []string{"FR"}}}}},
		"not an address or":      {Countries: &Countries{Allow: []string{"0.0.0.0/0"}}},
	} {
		errs := c.validateCountries(nets)
		if want == "" && len(errs) > 0 || want != "" && (len(errs) != 1 || !strings.Contains(errs[0].Error(), want)) {
			t.Errorf("%q: %v", want, errs)
		}
	}
}
