// Package blocklists keeps lists of names that the router's DNS server does not
// answer, such as those of advertisers and trackers. thermo-blocklists downloads
// them daily; a list that fails to download keeps its last good copy.
// SPDX-License-Identifier: AGPL-3.0-or-later
package blocklists

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/foreign"
)

// Dir is where downloaded lists are kept. thermo-netd only reads them.
const Dir = "/var/lib/thermopylae-blocklists"

// Wanted is written by thermo-netd: one "name url" per line.
var Wanted = "/run/thermopylae/blocklists"

// Preset is a well-known free list.
type Preset struct {
	Name    string `json:"name"`
	Title   string `json:"title"`
	About   string `json:"about"`
	License string `json:"license"`
	URL     string `json:"url"`
	// Names is about how many names it has. The DNS server keeps them all in memory.
	Names int `json:"names"`
	// Below tells that a name in the list also stands for every name below it.
	// Such a list leaves those out, so without them it would block very little.
	Below bool `json:"-"`
}

// Presets can be chosen by name. Each is free to use, and its licence is shown.
var Presets = []Preset{
	{"hagezi_light", "HaGeZi Light", "Ads, tracking and malware. Breaks almost nothing.", "GPL-3.0",
		"https://raw.githubusercontent.com/hagezi/dns-blocklists/main/wildcard/light-onlydomains.txt", 110_000, true},
	{"hagezi_normal", "HaGeZi Normal", "Also more trackers, scams and phishing.", "GPL-3.0",
		"https://raw.githubusercontent.com/hagezi/dns-blocklists/main/wildcard/multi-onlydomains.txt", 200_000, true},
	{"hagezi_pro", "HaGeZi Pro", "Blocks more. Now and then a website needs an allowed name.", "GPL-3.0",
		"https://raw.githubusercontent.com/hagezi/dns-blocklists/main/wildcard/pro-onlydomains.txt", 240_000, true},
	{"hagezi_threats", "HaGeZi Threats", "Malware, scams and phishing only.", "GPL-3.0",
		"https://raw.githubusercontent.com/hagezi/dns-blocklists/main/wildcard/tif-onlydomains.txt", 880_000, true},
	{"stevenblack", "Steven Black's hosts", "Ads and malware, from many sources.", "MIT",
		"https://raw.githubusercontent.com/StevenBlack/hosts/master/hosts", 90_000, false},
	{"adguard", "AdGuard DNS filter", "Ads and tracking, made for DNS.", "GPL-3.0",
		"https://adguardteam.github.io/AdGuardSDNSFilter/Filters/filter.txt", 210_000, false},
}

// Lists that stop devices from going around the router's DNS: the names and
// addresses of encrypted DNS services. Their names cannot clash with yours,
// which have no "-".
var (
	BypassNames     = Preset{"doh-names", "Encrypted DNS services", "", "GPL-3.0", "https://raw.githubusercontent.com/hagezi/dns-blocklists/main/wildcard/doh-onlydomains.txt", 3_600, true}
	BypassAddresses = Preset{"doh-addresses", "Encrypted DNS servers", "", "GPL-3.0", "https://raw.githubusercontent.com/hagezi/dns-blocklists/main/ips/doh.txt", 1_500, false}
)

// Canary tells Firefox that this network does not want it to use its own DNS.
const Canary = "use-application-dns.net"

func Find(name string) *Preset {
	i := slices.IndexFunc(Presets, func(p Preset) bool { return p.Name == name })
	if i < 0 {
		return nil
	}
	return &Presets[i]
}

var nameRe = regexp.MustCompile(`^([a-z0-9_]([a-z0-9_-]{0,61}[a-z0-9_])?\.)+[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// ValidName tells whether s is a domain name in lower case, with at least one dot.
// that fits into every zone. In a zone, a label such as rpz-client-ip means
// something else than a name: it would refuse every question of a network.
func ValidName(s string) bool {
	return len(s) <= longest && nameRe.MatchString(s) && !strings.HasPrefix(s, "rpz-") && !strings.Contains(s, ".rpz-")
}

// longest leaves room for "*." and the name of the zone, of at most 40
// characters with its list's name in it: DNS allows 253 in all.
const longest = 200

// A parsed list has one entry per name. An entry that starts with "*." also
// stands for the name itself, every other one only for itself. One that starts
// with "+" is an exception the list makes for itself.
const maxNames = 2_000_000

// maxAddresses keeps the firewall quick to load. The list has about 1,500.
const maxAddresses = 20_000

// maxFile is how large a downloaded list may be, and what is kept of it.
const maxFile = 64 << 20

// Parse reads hosts files ("0.0.0.0 name"), lists of names, "*.name" and
// "||name^" lines. Comments and other filter rules are skipped. It is strict
// enough that an error page is never mistaken for a list.
func Parse(b []byte) ([]string, error) {
	if t := bytes.TrimSpace(b); bytes.HasPrefix(t, []byte("<")) || bytes.HasPrefix(t, []byte("{")) {
		return nil, errors.New("this is a web page or a document, not a list of names")
	}
	var out []string
	bad := 0
	s := bufio.NewScanner(bytes.NewReader(b))
	s.Buffer(nil, 1<<16)
	for s.Scan() {
		line := strings.TrimSpace(s.Text())
		if line != "" && line[0] == '#' {
			continue
		}
		if i := strings.Index(line, " #"); i >= 0 { // a comment at the end; "##" is a filter for browsers
			line = strings.TrimSpace(line[:i])
		}
		if line == "" || line[0] == '!' || line[0] == '[' {
			continue
		}
		f := strings.Fields(line)
		wild, except := false, false
		if strings.HasPrefix(line, "@@||") && strings.HasSuffix(line, "^") {
			line, except = line[2:], true // an exception of the list itself
		}
		switch {
		case strings.HasPrefix(line, "@@"):
			continue
		case len(f) >= 2 && (f[0] == "0.0.0.0" || f[0] == "127.0.0.1" || f[0] == "::" || f[0] == "::1"):
			line = f[1] // hosts files may name more than one, the others are rare
		case len(f) != 1:
			bad++
			continue
		case strings.HasPrefix(line, "||") && strings.HasSuffix(line, "^"):
			line, wild = line[2:len(line)-1], true
		case strings.HasPrefix(line, "*."):
			line, wild = line[2:], true
		case strings.ContainsAny(line, "|^$/*#"):
			continue // a filter rule for browsers, not for DNS
		}
		line = strings.TrimSuffix(strings.ToLower(line), ".")
		if slices.Contains([]string{"localhost", "localhost.localdomain", "local", "broadcasthost", "ip6-localhost", "ip6-loopback", "0.0.0.0"}, line) {
			continue
		}
		if !ValidName(line) {
			bad++
			continue
		}
		if wild {
			line = "*." + line
		}
		if except {
			line = "+" + line
		}
		out = append(out, line)
		if len(out) > maxNames {
			return nil, fmt.Errorf("more than %d names", maxNames)
		}
	}
	if err := s.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, errors.New("the list has no names")
	}
	if bad > len(out) {
		return nil, fmt.Errorf("%d of its lines are not names", bad)
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

// ParseAddresses reads one address or range per line, for the bypass list.
func ParseAddresses(b []byte) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for line := range strings.Lines(string(b)) {
		line, _, _ = strings.Cut(line, "#")
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		var p netip.Prefix
		a, err := netip.ParseAddr(line)
		if err == nil && a.Zone() == "" {
			p = netip.PrefixFrom(a, a.BitLen())
		} else if p, err = netip.ParsePrefix(line); err != nil {
			return nil, fmt.Errorf("%q is not an address", line)
		}
		// Nothing of your own, and nothing that would take a large part of the internet.
		if p.Addr().IsPrivate() || !p.Addr().IsGlobalUnicast() || (p.Addr().Is4() && p.Bits() < 24) || (p.Addr().Is6() && p.Bits() < 48) {
			continue
		}
		if out = append(out, p.Masked()); len(out) > maxAddresses {
			return nil, fmt.Errorf("more than %d addresses", maxAddresses)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("the list has no addresses")
	}
	slices.SortFunc(out, netip.Prefix.Compare)
	return slices.Compact(out), nil
}

// file is a downloaded list on disk: its address on the first line, then its entries.
func file(dir, name string) string { return filepath.Join(dir, name+".txt") }

// Read returns a downloaded list, if it came from url. The caller has more
// rights than the downloader, so it does not trust the entries, see Zone.
func Read(dir, name, url string) []string {
	b, err := foreign.ReadLarge(file(dir, name), 2*maxFile)
	if err != nil {
		return nil
	}
	head, rest, _ := bytes.Cut(b, []byte("\n"))
	if string(head) != "# "+url {
		return nil // an older list of the same name
	}
	return strings.Fields(string(rest))
}

// Result is what the last download of a list did.
type Result struct {
	URL     string    `json:"url"`
	Entries int       `json:"entries"`
	Updated time.Time `json:"updated,omitzero"` // when the list in use came
	Tried   time.Time `json:"tried"`
	Error   string    `json:"error,omitempty"` // why the last attempt failed
}

// Results reads what the downloads did, by list name.
func Results(dir string) map[string]Result {
	r := map[string]Result{}
	if foreign.ReadJSON(filepath.Join(dir, "results.json"), &r); r == nil {
		r = map[string]Result{}
	}
	return r
}

// below tells whether the names of the list at url stand for those below them.
func below(url string) bool {
	return slices.ContainsFunc(append(Presets[:len(Presets):len(Presets)], BypassNames), func(p Preset) bool { return p.Below && p.URL == url })
}

// Get downloads a list. Lists of addresses are for the bypass list only.
func Get(url string, addresses bool) ([]string, error) {
	c := http.Client{Timeout: 60 * time.Second, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("too many redirects")
		}
		if via[0].URL.Scheme == "https" && r.URL.Scheme != "https" {
			return errors.New("the address leads to one without encryption")
		}
		return nil
	}}
	r, err := c.Get(url)
	if err != nil {
		return nil, err
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK {
		return nil, errors.New(r.Status)
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, maxFile+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxFile {
		return nil, errors.New("the list is larger than 64 MB")
	}
	if !addresses {
		list, err := Parse(b)
		if below(url) {
			for i, x := range list {
				if !strings.HasPrefix(x, "*.") && !strings.HasPrefix(x, "+") {
					list[i] = "*." + x
				}
			}
			slices.Sort(list)
			list = slices.Compact(list)
		}
		return list, err
	}
	p, err := ParseAddresses(b)
	var out []string
	for _, x := range p {
		out = append(out, x.String())
	}
	return out, err
}

// Update downloads every wanted list into dir, and forgets the others. A list
// that fails keeps the copy it has, and so does one that shrinks to less than
// half: a mistake at its source must not end the blocking.
func Update(dir string, wanted map[string]string) error {
	results := Results(dir)
	var errs []error
	for name, url := range wanted {
		res := results[name]
		if res.URL != url {
			res = Result{URL: url}
		}
		res.Tried = time.Now().UTC().Truncate(time.Second)
		os.WriteFile(filepath.Join(dir, running), []byte(name), 0o644) // see Ended
		list, err := Get(url, name == BypassAddresses.Name)
		if old := len(Read(dir, name, url)); err == nil && len(list)*2 < old {
			err = fmt.Errorf("refused: only %d entries instead of %d", len(list), old)
		}
		if err == nil {
			err = write(dir, name, url, list)
		}
		if err != nil {
			res.Error = err.Error()
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
		} else {
			res.Error, res.Entries, res.Updated = "", len(list), res.Tried
		}
		results[name] = res
	}
	os.Remove(filepath.Join(dir, running))
	files, _ := filepath.Glob(filepath.Join(dir, "*.txt"))
	for _, f := range files {
		if _, ok := wanted[strings.TrimSuffix(filepath.Base(f), ".txt")]; !ok {
			os.Remove(f)
		}
	}
	for name := range results {
		if _, ok := wanted[name]; !ok {
			delete(results, name)
		}
	}
	if err := save(dir, results); err != nil {
		return err
	}
	return errors.Join(errs...)
}

func save(dir string, results map[string]Result) error {
	b, _ := json.MarshalIndent(results, "", " ")
	if err := os.WriteFile(filepath.Join(dir, ".results"), b, 0o644); err != nil {
		return err
	}
	return os.Rename(filepath.Join(dir, ".results"), filepath.Join(dir, "results.json"))
}

// running names the list that is being worked on.
const running = ".running"

// Ended notes the list at which the downloader was killed, if it was, for
// example because the memory was full. why comes from systemd.
func Ended(dir, why string) error {
	b, err := os.ReadFile(filepath.Join(dir, running))
	if err != nil {
		return nil // it ended by itself, and wrote what it did
	}
	os.Remove(filepath.Join(dir, running))
	wanted, err := ReadWanted(Wanted)
	name := string(b)
	if err != nil || wanted[name] == "" {
		return err
	}
	results := Results(dir)
	r := results[name]
	if r.URL != wanted[name] {
		r = Result{URL: wanted[name]}
	}
	r.Tried, r.Error = time.Now().UTC().Truncate(time.Second), "the download was stopped ("+why+")"
	results[name] = r
	return save(dir, results)
}

func write(dir, name, url string, list []string) error {
	var b strings.Builder
	b.WriteString("# " + url + "\n")
	for _, x := range list {
		b.WriteString(x + "\n")
	}
	tmp := filepath.Join(dir, "."+name)
	if err := os.WriteFile(tmp, []byte(b.String()), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, file(dir, name))
}

// ReadWanted reads the lists thermo-netd wants.
func ReadWanted(path string) (map[string]string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for line := range strings.Lines(string(b)) {
		if name, url, ok := strings.Cut(strings.TrimSpace(line), " "); ok {
			out[name] = url
		}
	}
	return out, nil
}

// Zone turns entries into a response policy zone for the DNS server: each name
// gets no answer, or with pass, the real answer even if another list blocks it.
// It leaves out what is not a name.
func Zone(entries []string, pass bool) []byte {
	var b bytes.Buffer
	b.WriteString("$TTL 300\n@ SOA localhost. nobody.invalid. 1 3600 600 86400 300\n@ NS localhost.\n")
	seen := make(map[string]bool, len(entries)*2)
	add := func(owner string, pass bool) {
		if seen[owner] {
			return
		}
		seen[owner] = true
		b.WriteString(owner)
		if pass {
			b.WriteString(" CNAME rpz-passthru.\n")
		} else {
			b.WriteString(" CNAME .\n")
		}
	}
	// Exceptions first, so that they win over the list's own entries, and before
	// them what they must not open, see Settle.
	for _, round := range []string{"!", "+", ""} {
		for _, e := range entries {
			kind := ""
			if e != "" && (e[0] == '!' || e[0] == '+') {
				kind = e[:1]
			}
			if kind != round {
				continue
			}
			e = e[len(kind):]
			name, below := strings.CutPrefix(e, "*.")
			if !ValidName(name) {
				continue
			}
			if below {
				add(name, pass || kind == "+")
			}
			add(e, pass || kind == "+")
		}
	}
	return b.Bytes()
}
