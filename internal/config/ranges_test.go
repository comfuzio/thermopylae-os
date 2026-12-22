package config

import (
	"encoding/json"
	"net/netip"
	"os"
	"strings"
	"testing"
)

type rangeCase struct {
	Name      string   `json:"name"`
	Uses      []Use    `json:"uses"`
	Conflicts [][2]int `json:"conflicts"`
	Message   string   `json:"message"`
	Free      []struct {
		Kind string `json:"kind"`
		Bits int    `json:"bits"`
		Want string `json:"want"`
	} `json:"free"`
}

// TestRanges runs the cases the web interface runs, too.
func TestRanges(t *testing.T) {
	raw, err := os.ReadFile("testdata/ranges.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct{ Cases []rangeCase }
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	for _, x := range doc.Cases {
		got := Conflicts(x.Uses)
		if len(got) != len(x.Conflicts) {
			t.Errorf("%s: got %v, want %v", x.Name, got, x.Conflicts)
			continue
		}
		for i, c := range got {
			if c.A != x.Uses[x.Conflicts[i][0]] || c.B != x.Uses[x.Conflicts[i][1]] {
				t.Errorf("%s: conflict %d is %v", x.Name, i, c)
			}
		}
		if x.Message != "" && (len(got) == 0 || got[0].Error() != x.Message) {
			t.Errorf("%s: got %v, want %q", x.Name, got, x.Message)
		}
		for _, f := range x.Free {
			p, ok := FreeRange(x.Uses, f.Kind, f.Bits)
			if s := p.String(); !ok && f.Want != "" || ok && s != f.Want {
				t.Errorf("%s: free %s /%d is %v %v, want %q", x.Name, f.Kind, f.Bits, p, ok, f.Want)
			}
		}
	}
}

func TestUses(t *testing.T) {
	raw, err := os.ReadFile("testdata/full.json")
	if err != nil {
		t.Fatal(err)
	}
	c, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	c.SetPackage("netbird", "1")
	c.NetBird = &NetBird{Range: netip.MustParsePrefix("10.100.0.0/16")}
	var got []string
	for _, u := range c.Uses() {
		got = append(got, u.String()+" "+u.Range.String())
	}
	want := "network lan 10.0.10.0/24,network iot 10.0.20.0/24,network apps 10.89.0.0/24,WAN wan1 198.51.100.0/24,VPN mullvad 10.64.0.2/32,VPN mullvad 10.64.0.1/32,NetBird 10.100.0.0/16"
	if strings.Join(got, ",") != want {
		t.Errorf("got  %s\nwant %s", strings.Join(got, ","), want)
	}
	// A provider may not route your own ranges, nor NetBird's, through a service.
	for p, ok := range map[string]bool{"10.99.0.0/16": true, "10.100.3.0/24": false, "10.0.10.0/25": false, "10.64.0.0/24": false} {
		if c.Usable(netip.MustParsePrefix(p)) != ok {
			t.Errorf("Usable(%s) is not %v", p, ok)
		}
	}
}

// A configuration stored before a rule about ranges existed still loads.
func TestParseStored(t *testing.T) {
	raw, err := os.ReadFile("testdata/full.json")
	if err != nil {
		t.Fatal(err)
	}
	clash := strings.Replace(string(raw), `"address": "10.64.0.2"`, `"address": "10.0.20.9"`, 1)
	if _, err := Parse([]byte(clash)); err == nil {
		t.Fatal("Parse accepted a VPN inside a network")
	}
	if c, err := ParseStored([]byte(clash)); err != nil || c == nil {
		t.Errorf("ParseStored: %v", err)
	}
	broken := strings.Replace(clash, `"management": true, `, ``, 1)
	if _, err := ParseStored([]byte(broken)); err == nil || !strings.Contains(err.Error(), "lock yourself out") {
		t.Errorf("ParseStored let another problem through: %v", err)
	}
}
