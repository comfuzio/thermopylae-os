package blocklists

import (
	"slices"
	"strings"
)

// Records is how many records a list takes in the DNS server.
func Records(list []string) int {
	n := len(list)
	for _, e := range list {
		if strings.HasPrefix(strings.TrimPrefix(e, "+"), "*.") {
			n++
		}
	}
	return n
}

// Settle makes a list's exceptions count for that list alone. The DNS server
// asks the lists in turn, and an exception ends that: it would also open what a
// later list blocks. So exceptions that a later list contradicts are taken out,
// or, where that list blocks only something below them, it is blocked here, too:
// such entries start with "!".
func Settle(list []string, later ...[]string) []string {
	open := map[string]bool{}      // exceptions, and whether they include the names below
	above := map[string][]string{} // every name above an exception, and those exceptions
	for _, e := range list {
		x, ok := strings.CutPrefix(e, "+")
		if !ok {
			continue
		}
		name, below := strings.CutPrefix(x, "*.")
		open[name] = open[name] || below
		for up := range parents(name) {
			above[up] = append(above[up], name)
		}
	}
	if len(open) == 0 || len(later) == 0 {
		return list
	}
	gone, keep := map[string]bool{}, map[string]bool{}
	for _, l := range later {
		same := map[string]bool{} // what this list excepts itself
		for _, e := range l {
			if x, ok := strings.CutPrefix(e, "+"); ok {
				same[strings.TrimPrefix(x, "*.")] = true
			}
		}
		for _, e := range l {
			if strings.HasPrefix(e, "+") {
				continue
			}
			name, below := strings.CutPrefix(e, "*.")
			if wide, ok := open[name]; ok {
				if below || !wide {
					gone[name] = true
				} else {
					keep["!"+e] = true
				}
			}
			for up := range parents(name) {
				if open[up] {
					keep["!"+e] = true
				}
			}
			if below {
				for _, x := range above[name] {
					if !same[x] {
						gone[x] = true
					}
				}
			}
		}
	}
	if len(gone)+len(keep) == 0 {
		return list
	}
	var out []string
	for e := range keep {
		out = append(out, e)
	}
	slices.Sort(out)
	for _, e := range list {
		if x, ok := strings.CutPrefix(e, "+"); !ok || !gone[strings.TrimPrefix(x, "*.")] {
			out = append(out, e)
		}
	}
	return out
}

// parents are the names above a name.
func parents(name string) func(func(string) bool) {
	return func(yield func(string) bool) {
		for {
			_, up, ok := strings.Cut(name, ".")
			if !ok || !yield(up) {
				return
			}
			name = up
		}
	}
}
