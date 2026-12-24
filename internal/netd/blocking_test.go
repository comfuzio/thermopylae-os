package netd

import (
	"slices"
	"strings"
	"testing"

	"github.com/comfuzio/thermopylae-os/internal/compile"
)

// Lists that do not fit into the memory are left out, and the status says why.
func TestListsThatFit(t *testing.T) {
	all := map[string][]string{"small": {"a.example", "+*.b.example"}, "big": make([]string, 100), "last": {"*.b.example"}}
	zones := []compile.Zone{{Name: "allow", Pass: true}, {Name: "list_small", List: "small", Tags: []string{"n_lan"}},
		{Name: "list_big", List: "big", Tags: []string{"n_lan"}}, {Name: "list_last", List: "last", Tags: []string{"n_lan", "n_iot"}}}
	read := func(z compile.Zone) []string { return all[z.List] }

	got, use := fitting(zones, 50, read)
	if use["small"].entries != 2 || use["last"].entries != 1 || !strings.Contains(use["big"].problem, "room for 23 more") || got["big"] != nil {
		t.Errorf("%v %+v", got, use)
	}
	// The last list blocks what the first one excepts.
	if !slices.Equal(got["small"], []string{"a.example"}) {
		t.Error(got["small"])
	}
	zones[3].Tags = []string{"n_iot"} // no network uses both
	if got, _ = fitting(zones, 50, read); len(got["small"]) != 2 {
		t.Error(got["small"])
	}
	// After the DNS server ran out of memory.
	if got, use = fitting(zones, 0, read); len(got) != 0 || !strings.Contains(use["last"].problem, "ran out of memory") {
		t.Errorf("%v %+v", got, use)
	}
}

func TestPlainName(t *testing.T) {
	for in, want := range map[string]string{"ads.example.com": "ads.example.com", "a\x1b[31m.example": `a\027[31m.example`, "\xff b": `\255\032b`} {
		if got := plainName(in); got != want {
			t.Errorf("%q: %s", in, got)
		}
	}
}
