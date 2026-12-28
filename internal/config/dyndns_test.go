package config

import (
	"errors"
	"strings"
	"testing"

	"github.com/comfuzio/thermopylae-os/internal/dyndns"
)

func TestDynDNSSecrets(t *testing.T) {
	old := &Config{DynDNS: []dyndns.Name{
		{Host: "a.example.eu", Provider: "he", Password: "one"},
		{Host: "b.example.eu", Provider: "he", Password: "two"},
		{Host: "c.example.eu", Provider: "custom", URL: "https://x.example/{ip}", User: "u", Password: "three"},
	}}
	shown := old.WithoutSecrets()
	for _, n := range shown.DynDNS {
		if n.Password != Hidden || n.URL != "" && n.URL != Hidden {
			t.Errorf("shown: %+v", n)
		}
	}
	if old.DynDNS[0].Password != "one" {
		t.Fatal("hiding changed the original")
	}
	take := func(n dyndns.Name) dyndns.Name {
		c := &Config{DynDNS: []dyndns.Name{n}}
		c.takeSecrets([]*Config{nil, old})
		return c.DynDNS[0]
	}
	if n := take(shown.DynDNS[1]); n.Password != "two" {
		t.Error(n)
	}
	if n := take(shown.DynDNS[2]); n.Password != "three" || n.URL != "https://x.example/{ip}" {
		t.Error(n)
	}
	// Another service, or another address of one's own service, never gets the password.
	if n := take(dyndns.Name{Host: "a.example.eu", Provider: "desec", Password: Hidden}); n.Password != Hidden {
		t.Error(n)
	}
	x := dyndns.Name{Host: "c.example.eu", Provider: "custom", URL: "https://evil.example/{ip}", User: "u", Password: Hidden}
	if n := take(x); n.Password != Hidden {
		t.Error(n)
	}
	c := &Config{DynDNS: []dyndns.Name{x, x, {Host: "d.example.eu", Provider: "he", Password: "p", WAN: "wan9"}}}
	got := errors.Join(c.validateDynDNS()...).Error()
	for _, want := range []string{"enter it again", "there twice", `"wan9" is not an internet connection`} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in %s", want, got)
		}
	}
}
