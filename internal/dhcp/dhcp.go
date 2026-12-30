// Package dhcp gets the DHCP server ready to move devices to other addresses.
//
// A device keeps its address until it asks again, whatever the server forgets
// meanwhile. When it does ask, Kea must answer "no" to an address that is no
// longer right. It does so if it holds another address for the device, but is
// silent if the old one is only outside of its range now: then the device keeps
// it until the lease ends. So such a device gets a new address held for it.
// SPDX-License-Identifier: AGPL-3.0-or-later
package dhcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	Leases = "/var/lib/kea/kea-leases4.csv"
	// Base is what thermo-netd writes, Ready what the server reads.
	Base   = "/run/thermopylae/services/kea.json"
	Forget = "/run/thermopylae/services/kea-forget.json"
	Ready  = "/run/kea/kea.json"
	// Again is how often devices ask again, at most, in seconds: so long it takes
	// until one behind a switch or an access point notices a change.
	Again = 900
)

// Lease is the last record about an address.
type Lease struct {
	Address    netip.Addr
	MAC        string
	Start, End time.Time
	State      string
	fields     []string
}

// Wish names the leases to forget: those given out before At.
type Wish struct {
	At        time.Time    `json:"at"`
	Addresses []netip.Addr `json:"addresses"`
}

// table is a lease file: its columns, and its records by address.
func table(text string, into map[netip.Addr]Lease) (columns []string) {
	for line := range strings.Lines(text) {
		f := strings.Split(strings.TrimRight(line, "\r\n"), ",")
		if f[0] == "address" {
			columns = f
			continue
		}
		get := func(name string) string {
			if i := slices.Index(columns, name); i >= 0 && i < len(f) {
				return f[i]
			}
			return ""
		}
		a, err := netip.ParseAddr(f[0])
		length, err1 := strconv.ParseInt(get("valid_lifetime"), 10, 64)
		end, err2 := strconv.ParseInt(get("expire"), 10, 64)
		if err != nil || err1 != nil || err2 != nil || len(f) != len(columns) {
			continue // a line the server was still writing
		}
		into[a] = Lease{a, get("hwaddr"), time.Unix(end-length, 0), time.Unix(end, 0), get("state"), f}
	}
	return columns
}

// Current reads the leases that hold now. The older file comes first.
func Current(now time.Time, texts ...string) []Lease {
	all := map[netip.Addr]Lease{}
	for _, t := range texts {
		table(t, all)
	}
	out := []Lease{}
	for _, l := range all {
		if l.State == "0" && l.End.After(now) && l.End.After(l.Start) {
			out = append(out, l)
		}
	}
	slices.SortFunc(out, func(a, b Lease) int { return a.Address.Compare(b.Address) })
	return out
}

// Files are the lease files of the server, as text. It tidies up from time to time.
func Files() ([]string, error) {
	var out []string
	for _, f := range []string{".2", ".1", ""} {
		b, err := os.ReadFile(Leases + f)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		out = append(out, string(b))
	}
	return out, nil
}

// forget returns the leases that stay, and the records that end the others, as
// the server itself writes them: with a lifetime of 0, so they end when they began.
func forget(leases []Lease, columns []string, w Wish) (stay []Lease, records string) {
	i, e := slices.Index(columns, "valid_lifetime"), slices.Index(columns, "expire")
	for _, l := range leases {
		if i < 0 || e < 0 || !slices.Contains(w.Addresses, l.Address) || l.Start.After(w.At) || len(l.fields) != len(columns) {
			stay = append(stay, l)
			continue
		}
		f := slices.Clone(l.fields)
		f[i], f[e] = "0", strconv.FormatInt(l.Start.Unix(), 10)
		records += strings.Join(f, ",") + "\n"
	}
	return stay, records
}

// prepare holds a new address for each device whose lease no longer fits.
func prepare(base []byte, leases []Lease) ([]byte, int, error) {
	type object = map[string]any
	var c object
	if err := json.Unmarshal(base, &c); err != nil {
		return nil, 0, err
	}
	server, _ := c["Dhcp4"].(object)
	subnets, _ := server["subnet4"].([]any)
	moved := 0
	for _, s := range subnets {
		s, _ := s.(object)
		text, _ := s["subnet"].(string)
		net, err := netip.ParsePrefix(text)
		pools, _ := s["pools"].([]any)
		if err != nil || len(pools) != 1 {
			return nil, 0, fmt.Errorf("subnet %q is not one of ours", text)
		}
		pool, _ := pools[0].(object)["pool"].(string)
		a, b, _ := strings.Cut(pool, " - ")
		first, err1 := netip.ParseAddr(a)
		last, err2 := netip.ParseAddr(b)
		if err1 != nil || err2 != nil {
			return nil, 0, fmt.Errorf("pool %q is not one of ours", pool)
		}
		in := func(a netip.Addr) bool { return !a.Less(first) && !last.Less(a) }
		held, _ := s["reservations"].([]any)
		known, used, home := map[string]bool{}, map[netip.Addr]bool{}, map[string]bool{}
		for _, r := range held {
			r, _ := r.(object)
			mac, _ := r["hw-address"].(string)
			ip, _ := r["ip-address"].(string)
			known[mac] = true
			if a, err := netip.ParseAddr(ip); err == nil {
				used[a] = true
			}
		}
		for _, l := range leases {
			if net.Contains(l.Address) {
				home[l.MAC] = home[l.MAC] || in(l.Address) && !used[l.Address]
				used[l.Address] = true
			}
		}
		next := first
		for _, l := range leases {
			if !net.Contains(l.Address) || known[l.MAC] || home[l.MAC] || l.MAC == "" {
				continue
			}
			for in(next) && used[next] {
				next = next.Next()
			}
			if !in(next) {
				break // the range is full
			}
			held = append(held, object{"hw-address": l.MAC, "ip-address": next.String()})
			known[l.MAC], used[next] = true, true
			moved++
		}
		if len(held) > 0 {
			s["reservations"] = held
		}
	}
	out, err := json.MarshalIndent(c, "", "  ")
	return append(out, '\n'), moved, err
}

// columns of a lease file, as Kea writes them. The first nine were always there.
var columns = strings.Split("address,hwaddr,client_id,valid_lifetime,expire,subnet_id,fqdn_fwd,fqdn_rev,hostname,state,user_context,pool_id", ",")

// repair makes a lease file readable again. Kea skips damaged records, but with
// a damaged first line it would never start, and nobody would get an address.
func repair(text string) (string, bool) {
	first := strings.TrimLeft(text, "\r\n")
	if first == "" {
		return text, false
	}
	first, _, _ = strings.Cut(first, "\n")
	f := strings.Split(strings.TrimRight(first, "\r"), ",")
	if n := min(len(f), len(columns)); n >= 9 && slices.Equal(f[:n], columns[:n]) {
		return text, false
	}
	out := strings.Join(columns, ",") + "\n"
	for line := range strings.Lines(text) {
		f := strings.Split(strings.TrimRight(line, "\r\n"), ",")
		if _, err := netip.ParseAddr(f[0]); err == nil && len(f) == len(columns) {
			out += strings.Join(f, ",") + "\n"
		}
	}
	return out, true
}

// repairFiles does so for every file that Kea reads, and keeps the damaged one.
func repairFiles(leases string) error {
	var all error
	for _, end := range []string{"", ".1", ".2", ".completed"} {
		b, err := os.ReadFile(leases + end)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		text, damaged := repair(string(b))
		if err == nil && damaged {
			log.Printf("the lease file %s was damaged: %d record(s) in it could be read, the old file is %s.bad", leases+end, strings.Count(text, "\n")-1, leases+end)
			if err = os.Rename(leases+end, leases+end+".bad"); err == nil {
				err = os.WriteFile(leases+end, []byte(text), 0o640)
			}
		}
		all = errors.Join(all, err)
	}
	return all
}

// Run prepares the start of the server, as its own user. Whatever goes wrong
// here, the server starts with what thermo-netd wrote.
func Run() error {
	base, err := os.ReadFile(Base)
	if err != nil {
		return err
	}
	if err := repairFiles(Leases); err != nil {
		log.Printf("lease files: %v", err)
	}
	ready, moved, err := ask(base, time.Now())
	if err != nil {
		log.Printf("addresses that no longer fit are not looked at: %v", err)
		ready = base
	}
	if moved > 0 {
		log.Printf("%d device(s) get another address when they ask again", moved)
	}
	return os.WriteFile(Ready, ready, 0o640)
}

func ask(base []byte, now time.Time) ([]byte, int, error) {
	texts, err := Files()
	if err != nil {
		return nil, 0, err
	}
	leases := Current(now, texts...)
	if b, err := os.ReadFile(Forget); err == nil {
		var w Wish
		if err := json.Unmarshal(b, &w); err != nil {
			return nil, 0, err
		}
		main := texts[len(texts)-1]
		stay, records := forget(leases, table(main, map[netip.Addr]Lease{}), w)
		if records != "" {
			if !strings.HasSuffix(main, "\n") {
				records = "\n" + records
			}
			f, err := os.OpenFile(Leases, os.O_WRONLY|os.O_APPEND, 0)
			if err != nil {
				return nil, 0, err
			}
			_, err = f.WriteString(records)
			if err := errors.Join(err, f.Close()); err != nil {
				return nil, 0, err
			}
			log.Printf("%d old address(es) are free again", len(leases)-len(stay))
		}
		leases = stay
	}
	return prepare(base, leases)
}
