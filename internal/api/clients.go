package api

import (
	"cmp"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/config"
)

// Client is a device in one of the networks.
type Client struct {
	MAC      string       `json:"mac"`
	IP       netip.Addr   `json:"ip"`
	IPv6     []netip.Addr `json:"ipv6,omitempty"` // those seen lately
	Hostname string       `json:"hostname"`
	Network  string       `json:"network"`
	Port     string       `json:"port"` // empty if it has been silent for a while
	LastSeen time.Time    `json:"last_seen"`
	You      bool         `json:"you,omitempty"` // the device that asks
}

type lease struct {
	mac, name string
	start     time.Time
}

// leases reads Kea's file, in which later lines replace earlier ones.
func leases(text string, now time.Time, into map[netip.Addr]lease) {
	r := csv.NewReader(strings.NewReader(text))
	r.FieldsPerRecord = -1
	col := map[string]int{}
	for {
		f, err := r.Read()
		if err == io.EOF {
			return
		}
		if err != nil {
			continue // a line Kea is still writing
		}
		if len(f) > 0 && f[0] == "address" {
			for i, n := range f {
				col[n] = i
			}
			continue
		}
		get := func(n string) string {
			if i, ok := col[n]; ok && i < len(f) {
				return f[i]
			}
			return ""
		}
		ip, err := netip.ParseAddr(get("address"))
		if err != nil {
			continue
		}
		length, _ := strconv.ParseInt(get("valid_lifetime"), 10, 64)
		end, _ := strconv.ParseInt(get("expire"), 10, 64)
		if get("state") != "0" || end <= now.Unix() {
			delete(into, ip)
			continue
		}
		into[ip] = lease{get("hwaddr"), strings.TrimSuffix(strings.ReplaceAll(get("hostname"), "&#x2c", ","), "."), time.Unix(end-length, 0)}
	}
}

type neighbour struct {
	IP        netip.Addr `json:"dst"`
	Dev       string     `json:"dev"`
	MAC       string     `json:"lladdr"`
	Confirmed int        `json:"confirmed"` // seconds ago
	State     []string   `json:"state"`
}

type bridged struct {
	MAC  string `json:"mac"`
	Port string `json:"ifname"`
	// Our own addresses are listed, too.
	State string `json:"state"`
}

// merge joins what the kernel sees with what the DHCP server knows.
func merge(c *config.Config, near []neighbour, fdb []bridged, known map[netip.Addr]lease, now time.Time) []Client {
	port := map[string]string{}
	for _, b := range fdb {
		if b.State != "permanent" && b.Port != "br0" {
			port[b.MAC] = b.Port
		}
	}
	all := map[netip.Addr]Client{}
	for _, n := range c.Networks {
		for ip, l := range known {
			if n.Address.Contains(ip) {
				all[ip] = Client{MAC: l.mac, IP: ip, Hostname: l.name, Network: n.Name, Port: port[l.mac], LastSeen: l.start.UTC()}
			}
		}
		for _, x := range near {
			if x.Dev != n.Dev() || x.MAC == "" || slices.Contains(x.State, "FAILED") || slices.Contains(x.State, "INCOMPLETE") {
				continue
			}
			o := Client{MAC: x.MAC, IP: x.IP, Network: n.Name, Port: port[x.MAC], LastSeen: now.Add(-time.Duration(x.Confirmed) * time.Second).Truncate(time.Second).UTC()}
			if l := all[x.IP]; l.MAC == x.MAC {
				o.Hostname = l.Hostname
				if l.LastSeen.After(o.LastSeen) {
					o.LastSeen = l.LastSeen
				}
			}
			all[x.IP] = o
		}
	}
	out := []Client{}
	for _, x := range all {
		out = append(out, x)
	}
	slices.SortFunc(out, func(a, b Client) int { return cmp.Or(a.IP.Compare(b.IP)) })
	return out
}

// withIPv6 adds the IPv6 addresses the kernel sees behind the same hardware
// address in the same network. A device changes them often, and has several.
func withIPv6(c *config.Config, list []Client, near []neighbour) []Client {
	for i := range list {
		n := c.Network(list[i].Network)
		for _, x := range near {
			if n != nil && x.Dev == n.Dev() && x.MAC != "" && x.MAC == list[i].MAC && !x.IP.IsLinkLocalUnicast() && !slices.Contains(x.State, "FAILED") {
				list[i].IPv6 = append(list[i].IPv6, x.IP)
			}
		}
		slices.SortFunc(list[i].IPv6, netip.Addr.Compare)
	}
	return list
}

func clients(c *config.Config) ([]Client, error) {
	var near []neighbour
	if err := ask(&near, "ip", "-s", "-j", "-4", "neigh", "show"); err != nil {
		return nil, err
	}
	var fdb []bridged
	if err := ask(&fdb, "bridge", "-j", "fdb", "show", "br", "br0"); err != nil {
		return nil, err
	}
	now, known := time.Now(), map[netip.Addr]lease{}
	for _, f := range []string{".2", ""} { // the older file first
		b, err := os.ReadFile("/var/lib/kea/kea-leases4.csv" + f)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		leases(string(b), now, known)
	}
	var near6 []neighbour
	if err := ask(&near6, "ip", "-s", "-j", "-6", "neigh", "show"); err != nil {
		return nil, err
	}
	return withIPv6(c, merge(c, near, fdb, known, now), near6), nil
}

func ask(v any, name string, args ...string) error {
	out, err := exec.Command(name, args...).Output()
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	if len(strings.TrimSpace(string(out))) == 0 {
		return nil
	}
	return json.Unmarshal(out, v)
}
