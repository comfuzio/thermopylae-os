// Package lists holds premade address lists: the published IPv4 ranges of
// services that connect to yours: CDNs, uptime monitors, webhooks. A snapshot ships with the OS, and
// thermo-lists refreshes it daily. SPDX-License-Identifier: AGPL-3.0-or-later
package lists

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Dir is where refreshed lists are kept. thermo-netd only reads them.
const Dir = "/var/lib/thermopylae-lists"

// Preset is a list that someone else maintains.
type Preset struct {
	Name  string `json:"name"`
	Title string `json:"title"`
	// The provider's own publication, never a third party's. If only one part of
	// a JSON document is meant, its key comes after a "#".
	URL string `json:"url"`
}

// Presets can be used by name in a configuration. To add one, add it here and
// run: go run ./cmd/thermo lists-update internal/lists/data NAME
var Presets = []Preset{
	{"betterstack", "Better Stack", "https://uptime.betterstack.com/ips.txt"},
	{"bunny", "bunny.net", "https://bunnycdn.com/api/system/edgeserverlist/plain"},
	{"cloudflare", "Cloudflare", "https://www.cloudflare.com/ips-v4"},
	{"cloudfront", "Amazon CloudFront", "https://d7uri8nf7uskq.cloudfront.net/tools/list-cloudfront-ips"},
	{"fastly", "Fastly", "https://api.fastly.com/public-ip-list"},
	{"gcore", "Gcore", "https://api.gcore.com/cdn/public-ip-list"},
	// Only the webhooks: the rest of the document has machines that anybody can rent.
	{"github", "GitHub webhooks", "https://api.github.com/meta#hooks"},
	{"mollie", "Mollie", "https://ip-ranges.mollie.com/ips.txt"},
	{"pingdom", "Pingdom", "https://my.pingdom.com/probes/ipv4"},
	{"quiccloud", "QUIC.cloud", "https://quic.cloud/ips?ln"},
	{"statuscake", "StatusCake", "https://app.statuscake.com/Workfloor/Locations.php?format=json"},
	{"stripe", "Stripe webhooks", "https://stripe.com/files/ips/ips_webhooks.txt"},
	{"uptimerobot", "UptimeRobot", "https://api.uptimerobot.com/meta/ips"},
}

//go:embed data
var data embed.FS

func Find(name string) *Preset {
	i := slices.IndexFunc(Presets, func(p Preset) bool { return p.Name == name })
	if i < 0 {
		return nil
	}
	return &Presets[i]
}

// Snapshot is the list as it was when this OS version was built.
func Snapshot(name string) []netip.Prefix {
	b, err := data.ReadFile("data/" + name + ".txt")
	if err != nil {
		return nil
	}
	p, _ := Parse(b)
	return p
}

// Current is the refreshed list, or the snapshot if there is no usable one.
func Current(dir, name string) []netip.Prefix {
	if b, err := os.ReadFile(filepath.Join(dir, name+".txt")); err == nil {
		if p, err := Parse(b); err == nil {
			return p
		}
	}
	return Snapshot(name)
}

// ParseEntry reads "192.0.2.1" or "192.0.2.0/24".
func ParseEntry(s string) (netip.Prefix, error) {
	if a, err := netip.ParseAddr(s); err == nil && a.Zone() == "" {
		return netip.PrefixFrom(a, a.BitLen()), nil
	}
	p, err := netip.ParsePrefix(s)
	if err != nil {
		return p, fmt.Errorf("%q is not an address or range", s)
	}
	return p.Masked(), nil
}

// Parse reads one entry per line, or any JSON document that contains entries.
// It is strict, so that an error page is never mistaken for a list.
func Parse(b []byte) ([]netip.Prefix, error) {
	var out []netip.Prefix
	add := func(p netip.Prefix) error {
		if !p.Addr().Is4() {
			return nil // IPv6 comes later
		}
		if p.Bits() < 8 || p.Addr().IsPrivate() || !p.Addr().IsGlobalUnicast() {
			return fmt.Errorf("%s does not belong in a public list", p)
		}
		out = append(out, p)
		return nil
	}
	text := strings.TrimSpace(string(b))
	if strings.HasPrefix(text, "{") || strings.HasPrefix(text, "[") {
		var doc any
		if err := json.Unmarshal(b, &doc); err != nil {
			return nil, err
		}
		var walk func(any) error
		walk = func(v any) error {
			switch v := v.(type) {
			case string:
				if p, err := ParseEntry(v); err == nil {
					return add(p)
				}
			case []any:
				for _, x := range v {
					if err := walk(x); err != nil {
						return err
					}
				}
			case map[string]any:
				for _, x := range v {
					if err := walk(x); err != nil {
						return err
					}
				}
			}
			return nil
		}
		if err := walk(doc); err != nil {
			return nil, err
		}
	} else {
		for line := range strings.Lines(text) {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			p, err := ParseEntry(line)
			if err != nil {
				return nil, err
			}
			if err := add(p); err != nil {
				return nil, err
			}
		}
	}
	if len(out) == 0 {
		return nil, errors.New("the list is empty")
	}
	slices.SortFunc(out, netip.Prefix.Compare)
	return slices.Compact(out), nil
}

// part returns the value of one key of a JSON document, or all of it without a key.
func part(b []byte, key string) ([]byte, error) {
	if key == "" {
		return b, nil
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(b, &doc); err != nil {
		return nil, err
	}
	if doc[key] == nil {
		return nil, fmt.Errorf("the document has no %q", key)
	}
	return doc[key], nil
}

// Update downloads one list into dir. A list that shrinks to less than half is
// refused: a mistake at the provider must not lock visitors out.
func Update(dir string, p Preset) error {
	c := http.Client{Timeout: 30 * time.Second}
	url, key, _ := strings.Cut(p.URL, "#")
	r, err := c.Get(url)
	if err != nil {
		return err
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", p.Name, r.Status)
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if err != nil {
		return err
	}
	b, err = part(b, key)
	if err != nil {
		return fmt.Errorf("%s: %w", p.Name, err)
	}
	list, err := Parse(b)
	if err != nil {
		return fmt.Errorf("%s: %w", p.Name, err)
	}
	if old := Current(dir, p.Name); len(list)*2 < len(old) {
		return fmt.Errorf("%s: refused, only %d entries instead of %d", p.Name, len(list), len(old))
	}
	var out strings.Builder
	for _, x := range list {
		fmt.Fprintln(&out, x)
	}
	tmp := filepath.Join(dir, "."+p.Name)
	if err := os.WriteFile(tmp, []byte(out.String()), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, p.Name+".txt"))
}
