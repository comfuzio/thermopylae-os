// Package report takes out of a text what nobody else may read: passwords, keys
// and tokens, and on request also names and addresses that point to a person.
// SPDX-License-Identifier: AGPL-3.0-or-later
package report

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/comfuzio/thermopylae-os/internal/config"
)

const removed = "[removed]"

// Section is one part of a report.
type Section struct {
	Name string `json:"name"`
	Text string `json:"text"`
}

// Cleaner cleans the parts of one report. The same address gets the same
// number everywhere, so the text can still be understood.
type Cleaner struct {
	secrets []string
	names   []string
	hide    bool // also names and addresses
	seen    map[string]string
	count   map[string]int
}

// New knows the secrets of these configurations.
func New(hide bool, all ...*config.Config) *Cleaner {
	c := &Cleaner{hide: hide, seen: map[string]string{}, count: map[string]int{}}
	for _, x := range all {
		c.secret(Secrets(x)...)
		for _, w := range x.WANs {
			c.secret(w.Username) // half of a login
		}
		c.names = append(c.names, x.Hostname)
		for _, z := range x.ZeroTier {
			c.names = append(c.names, z.ID)
		}
		for _, k := range x.Containers {
			for _, v := range k.Env {
				if len(v) >= 8 { // "1" or "true" is everywhere
					c.secret(v)
				}
			}
			for _, w := range k.Command {
				if _, v, ok := strings.Cut(w, "="); ok {
					w = v
				}
				if len(w) >= 8 {
					c.secret(w)
				}
			}
		}
		if x.NetBird != nil { // your own server
			if u, err := url.Parse(x.NetBird.ManagementURL); err == nil && u.Hostname() != "" && x.NetBird.ManagementURL != config.NetBirdCloud {
				if _, err := netip.ParseAddr(u.Hostname()); err != nil {
					c.names = append(c.names, u.Hostname())
				}
			}
		}
		for _, w := range x.WireGuard {
			c.names = append(c.names, w.Name)
			if _, err := netip.ParseAddr(w.Host); err != nil {
				c.names = append(c.names, w.Host)
			}
			for _, p := range w.Peers {
				c.names = append(c.names, p.Name) // "Anna's phone"
			}
		}
		if b := x.DNS.Blocking; b != nil { // what a family blocks or allows is nobody's business
			c.names = append(append(c.names, b.Allow...), b.Block...)
			for _, l := range b.Lists {
				c.secret(l.URL) // may have a key in it
			}
		}
		for _, v := range x.VPNs {
			host, _, _ := strings.Cut(v.Endpoint, ":")
			if _, err := netip.ParseAddr(host); err != nil {
				c.names = append(c.names, host)
			}
		}
	}
	slices.SortFunc(c.names, longest)
	c.names = slices.Compact(c.names)
	return c
}

func longest(a, b string) int { return cmp.Or(len(b)-len(a), strings.Compare(a, b)) }

// Name adds names to hide.
func (c *Cleaner) Name(names ...string) {
	c.names = append(c.names, names...)
	slices.SortFunc(c.names, longest)
	c.names = slices.Compact(c.names)
}

// secret also adds the forms that a program may write it in.
func (c *Cleaner) secret(all ...string) {
	for _, s := range all {
		if s == "" || s == config.Hidden {
			continue
		}
		j, _ := json.Marshal(s)
		c.secrets = append(c.secrets, s, strings.Trim(string(j), `"`), url.QueryEscape(s), url.PathEscape(s), strings.Trim(fmt.Sprintf("%q", s), `"`))
		if u, err := url.Parse(s); err == nil && u.Host != "" { // the address of a webhook: its last parts are the secret
			for p := range strings.SplitSeq(u.Path, "/") {
				if len(p) >= 12 {
					c.secrets = append(c.secrets, p)
				}
			}
		}
		if _, key, ok := strings.Cut(s, ":"); ok && len(key) >= 20 && !strings.Contains(s, "/") { // a bot's token
			c.secrets = append(c.secrets, key)
		}
	}
	slices.SortFunc(c.secrets, longest)
	c.secrets = slices.Compact(c.secrets)
}

// Config is a configuration as a report shows it. The owner may see the variables
// and the command of a container, and others may not: a program often gets its
// password there, and nothing tells which one it is.
func Config(c *config.Config) *config.Config {
	out := c.WithoutSecrets()
	out.Containers = slices.Clone(out.Containers)
	for i := range out.Containers {
		x := &out.Containers[i]
		if x.Env != nil {
			env := make(map[string]string, len(x.Env))
			for k := range x.Env {
				env[k] = removed
			}
			x.Env = env
		}
		if len(x.Command) > 0 {
			x.Command = []string{removed}
		}
	}
	return out
}

// Secrets are the values that WithoutSecrets hides, so a new secret field is
// found here by itself.
func Secrets(c *config.Config) []string {
	var whole, hidden any
	json.Unmarshal(c.JSON(), &whole)
	json.Unmarshal(c.WithoutSecrets().JSON(), &hidden)
	var out []string
	var walk func(a, b any)
	walk = func(a, b any) {
		switch a := a.(type) {
		case map[string]any:
			m, _ := b.(map[string]any)
			for k, v := range a {
				walk(v, m[k])
			}
		case []any:
			l, _ := b.([]any)
			for i, v := range a {
				if i < len(l) {
					walk(v, l[i])
				} else {
					walk(v, nil)
				}
			}
		case string:
			if s, _ := b.(string); s != a {
				out = append(out, a)
			}
		}
	}
	walk(whole, hidden)
	slices.Sort(out)
	return out
}

// Secrets that are not in the configuration, by what they look like.
var patterns = []struct {
	find *regexp.Regexp
	with string
}{
	{regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*(PRIVATE KEY|SECRET)[A-Z ]*-----.*?(-----END [A-Z ]*-----|\z)`), removed},
	{regexp.MustCompile(`(?i)\b(bearer|authorization:\s*\w+)\s+[A-Za-z0-9._~+/=-]{8,}`), "$1 " + removed},
	// Links that let someone in.
	{regexp.MustCompile(`(?i)https?://[^\s"'<>]*(login|activate|device|user_code|enroll|invite|setup-key|token)[^\s"'<>]*`), "[link removed]"},
	{regexp.MustCompile(`([a-z][a-z0-9+.-]*://)[^\s/@"]+@`), "$1" + removed + "@"},
	{regexp.MustCompile(`(?i)((?:password|passwd|passphrase|secret|token|api[_-]?key|auth[_-]?key|setup[_-]?key|private[_-]?key|pre-?shared[_-]?key|psk|cookie|credentials?)"?\s*[:=]\s*)("(?:[^"\\]|\\.)*"|[^\s,;}]+)`), "$1" + removed},
	{regexp.MustCompile(`(?i)(\b(?:serial ?number|serial no\.?|s/n)\s*[:=]\s*)([^\s,;]{4,})`), "$1" + removed}, // "SerialNumber=3" only says where it is
	{regexp.MustCompile(`\btskey-[\w-]+`), removed},
	{regexp.MustCompile(`\b[a-z]*key:[0-9a-fA-F]{16,}`), removed},
	{regexp.MustCompile(`\beyJ[\w-]+\.[\w-]+(\.[\w-]*)?`), removed},
	{regexp.MustCompile(`\b\d{6,}:[\w-]{30,}`), removed},
	{regexp.MustCompile(`[A-Za-z0-9+/]{42}[AEIMQUYcgkosw048]=`), "[key removed]"}, // WireGuard
}

var (
	random = regexp.MustCompile(`[A-Za-z0-9_+-]{40,}={0,2}`)
	mac    = regexp.MustCompile(`(?i)\b(?:[0-9a-f]{2}[:-]){5,}[0-9a-f]{2}\b`)
	ip4    = regexp.MustCompile(`\b\d{1,3}(?:\.\d{1,3}){3}\b`)
	ip6    = regexp.MustCompile(`(?i)[0-9a-f]*:[0-9a-f:]*:[0-9a-f:.]*`)
	mail   = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)*\.[A-Za-z]{2,}\b`)
	tail   = regexp.MustCompile(`(?i)\b[a-z0-9-]+(?:\.[a-z0-9-]+)*\.(?:ts\.net|netbird\.cloud|netbird\.selfhosted)\b`)
	escape = regexp.MustCompile(`\x1b(?:\[[0-?]*[ -/]*[@-~]|\][^\x07\x1b]*(?:\x07|\x1b\\)?|.)?`)
)

// Clean returns the text without what has to stay here.
func (c *Cleaner) Clean(s string) string {
	s = escape.ReplaceAllString(strings.ToValidUTF8(s, "?"), "")
	s = strings.Map(func(r rune) rune {
		if r < ' ' && r != '\n' && r != '\t' || r >= 0x7f && r < 0xa0 || r >= 0x202a && r <= 0x202e || r >= 0x2066 && r <= 0x2069 {
			return -1
		}
		return r
	}, s)
	for _, x := range c.secrets {
		s = replace(s, x, removed)
	}
	for _, p := range patterns {
		s = p.find.ReplaceAllString(s, p.with)
	}
	s = random.ReplaceAllStringFunc(s, func(x string) string {
		if strings.ContainsAny(x, "0123456789") && strings.ContainsFunc(x, letter) && strings.Count(x, "-") < 6 {
			return removed
		}
		return x
	})
	if !c.hide {
		return s
	}
	for _, x := range c.names {
		if len(x) > 2 && x != "localhost" {
			s = replace(s, x, "[name]")
		}
	}
	s = mail.ReplaceAllStringFunc(s, func(x string) string {
		user, host, _ := strings.Cut(x, "@")
		if _, err := netip.ParseAddr(user); err == nil || unit.MatchString(host) {
			return x // a DNS server, or a service of systemd
		}
		return c.number("mail address", x)
	})
	s = tail.ReplaceAllString(s, "[name]")
	s = mac.ReplaceAllStringFunc(s, func(x string) string {
		if strings.Trim(x, "0:-") == "" || strings.Trim(x, "fF:-") == "" { // nobody's, and everybody's
			return x
		}
		return c.number("hardware address", strings.ToLower(strings.ReplaceAll(x, "-", ":")))
	})
	s = ip6.ReplaceAllStringFunc(s, func(x string) string {
		end := len(x) - len(strings.TrimRight(x, ".:")) // of a sentence
		if strings.HasSuffix(x, "::") {
			end = 0
		}
		a, err := netip.ParseAddr(x[:len(x)-end])
		if err != nil {
			return x
		}
		raw := a.As16()
		// An address can carry the hardware address of a device.
		if a.Unmap().Is4() || a.IsMulticast() || !(netip.MustParsePrefix("2000::/3").Contains(a) || raw[11] == 0xff && raw[12] == 0xfe) || known[a] {
			return x
		}
		return c.number("IPv6 address", a.String()) + x[len(x)-end:]
	})
	return ip4.ReplaceAllStringFunc(s, func(x string) string {
		a, err := netip.ParseAddr(x)
		if err != nil || a.IsPrivate() || !a.IsGlobalUnicast() || shared.Contains(a) || known[a] || a.As4()[0] == 0 || a.As4()[0] >= 240 {
			return x
		}
		return c.number("public address", x)
	})
}

var (
	unit   = regexp.MustCompile(`\.(service|socket|slice|timer|mount|device|target|scope|path)$`)
	shared = netip.MustParsePrefix("100.64.0.0/10")
	known  = wellKnown()
)

// wellKnown are the servers that everybody may ask.
func wellKnown() map[netip.Addr]bool {
	m := map[netip.Addr]bool{}
	for _, a := range config.DefaultChecks {
		m[a] = true
	}
	for _, s := range append([]string{"1.1.1.1@", "8.8.8.8@"}, config.EncryptedDNS...) {
		a, _, _ := strings.Cut(s, "@")
		m[netip.MustParseAddr(a)] = true
	}
	return m
}

// number names what is hidden, the same way each time.
func (c *Cleaner) number(kind, x string) string {
	if c.seen[x] == "" {
		c.count[kind]++
		c.seen[x] = fmt.Sprintf("[%s %d]", kind, c.count[kind])
	}
	return c.seen[x]
}

func letter(r rune) bool { return r|0x20 >= 'a' && r|0x20 <= 'z' }

// lower changes only plain letters, so that every byte stays in its place.
func lower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

func word(b byte) bool { return letter(rune(b)) || b >= '0' && b <= '9' }

// replace takes out a value. A short one only as a whole word: "ann" must not
// change "channel", or the gaps would tell what it is.
func replace(s, x, with string) string {
	if len(x) >= 8 && with == removed {
		return strings.ReplaceAll(s, x, with)
	}
	in := s
	if with != removed { // names, however they are written
		in, x = lower(s), lower(x)
	}
	var b strings.Builder
	for from := 0; ; {
		i := strings.Index(in[from:], x)
		if i < 0 {
			b.WriteString(s[from:])
			return b.String()
		}
		i += from
		end := i + len(x)
		if i > 0 && word(s[i-1]) && word(x[0]) || end < len(s) && word(s[end]) && word(x[len(x)-1]) {
			b.WriteString(s[from:end])
		} else {
			b.WriteString(s[from:i] + with)
		}
		from = end
	}
}
