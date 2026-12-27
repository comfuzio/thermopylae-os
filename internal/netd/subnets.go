package netd

// Subnets: what arrives for each address that a provider sends in addition to
// the WAN's own. The table is made in compile.SubnetTable.

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"slices"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/compile"
	"github.com/comfuzio/thermopylae-os/internal/config"
)

// SubnetsStatus has only the addresses for which something came.
type SubnetsStatus struct {
	Since     time.Time       `json:"since,omitzero"` // counting began
	Addresses []SubnetAddress `json:"addresses"`
}

type SubnetAddress struct {
	Address netip.Addr     `json:"address"`
	Packets int64          `json:"packets"`
	Bytes   int64          `json:"bytes"`
	Last    time.Time      `json:"last"`
	From    []SubnetSender `json:"from"` // in the last hour, latest first, at most 20
}

type SubnetSender struct {
	Time     time.Time  `json:"time"`
	Address  netip.Addr `json:"address"`
	Protocol string     `json:"protocol"`
	Port     int        `json:"port,omitempty"`
}

// watchSubnets loads the counters, if the subnets changed. The caller holds the lock.
func (d *Daemon) watchSubnets(c *config.Config) error {
	text := compile.SubnetTable(c)
	if text == d.subnets {
		return nil
	}
	if err := nft(text); err != nil {
		return fmt.Errorf("subnets: %w", err)
	}
	d.subnets, d.subnetsSince = text, time.Now().UTC().Truncate(time.Second)
	return nil
}

// Subnets tells what arrived.
func (d *Daemon) Subnets() *SubnetsStatus {
	d.mu.Lock()
	on, since := d.subnets != "" && d.subnets != compile.NoSubnets, d.subnetsSince
	d.mu.Unlock()
	s := &SubnetsStatus{Addresses: []SubnetAddress{}}
	if !on {
		return s
	}
	s.Since = since
	seen, err := run("", "nft", "-j", "list", "set", "inet", "thermopylae_subnets", compile.SubnetSeen)
	if err != nil {
		return s
	}
	from, _ := run("", "nft", "-j", "list", "set", "inet", "thermopylae_subnets", compile.SubnetFrom)
	s.Addresses = arrivals(seen, from, time.Now())
	return s
}

// arrivals reads both sets as nft writes them. When something came last follows
// from how long its entry stays.
func arrivals(seen, from []byte, now time.Time) []SubnetAddress {
	type set struct {
		All []struct {
			Set struct {
				Timeout int64 `json:"timeout"`
				Elem    []struct {
					Elem struct {
						Val     json.RawMessage `json:"val"`
						Expires int64           `json:"expires"`
						Counter struct {
							Packets int64 `json:"packets"`
							Bytes   int64 `json:"bytes"`
						} `json:"counter"`
					} `json:"elem"`
				} `json:"elem"`
			} `json:"set"`
		} `json:"nftables"`
	}
	when := func(timeout, expires int64) time.Time {
		return now.Add(-time.Duration(timeout-expires) * time.Second).UTC().Truncate(time.Second)
	}
	senders := map[netip.Addr][]SubnetSender{}
	var l set
	json.Unmarshal(from, &l)
	for _, x := range l.All {
		for _, e := range x.Set.Elem {
			var v struct {
				Concat []any `json:"concat"`
			}
			if json.Unmarshal(e.Elem.Val, &v) != nil || len(v.Concat) != 4 {
				continue
			}
			to, err := netip.ParseAddr(fmt.Sprint(v.Concat[0]))
			by, err2 := netip.ParseAddr(fmt.Sprint(v.Concat[1]))
			if err != nil || err2 != nil {
				continue
			}
			port, _ := v.Concat[3].(float64)
			senders[to] = append(senders[to], SubnetSender{when(x.Set.Timeout, e.Elem.Expires), by, fmt.Sprint(v.Concat[2]), int(port)})
		}
	}
	out := []SubnetAddress{}
	l = set{}
	json.Unmarshal(seen, &l)
	for _, x := range l.All {
		for _, e := range x.Set.Elem {
			var a netip.Addr
			if json.Unmarshal(e.Elem.Val, &a) != nil {
				continue
			}
			f := senders[a]
			slices.SortFunc(f, func(a, b SubnetSender) int { return b.Time.Compare(a.Time) })
			out = append(out, SubnetAddress{a, e.Elem.Counter.Packets, e.Elem.Counter.Bytes, when(x.Set.Timeout, e.Elem.Expires), append([]SubnetSender{}, f[:min(len(f), 20)]...)})
		}
	}
	slices.SortFunc(out, func(a, b SubnetAddress) int { return a.Address.Compare(b.Address) })
	return out
}

// extraProto marks the addresses that this file sets, for "ip addr".
const extraProto = "0x54"

// extraAddresses gives a WAN the addresses of its subnets that are in use, and
// takes away the others. Then the router also answers for them where the
// provider asks on the cable (ARP). Their scope is "link", so that the kernel
// never chooses one for what the router itself sends, or for other devices.
func extraAddresses(dev string, want []netip.Addr) error {
	have := map[netip.Prefix]bool{}
	if out, err := run("", "ip", "-4", "-j", "addr", "show", "dev", dev); err == nil {
		have = readExtra(out)
	} else if len(want) > 0 && index(dev) == "" {
		return nil // PPPoE is not connected; it comes here again
	}
	for a := range have {
		if !slices.Contains(want, a.Addr()) {
			run("", "ip", "addr", "del", a.String(), "dev", dev)
		}
	}
	for _, a := range want {
		if have[netip.PrefixFrom(a, 32)] {
			continue
		}
		if _, err := run("", "ip", "addr", "replace", a.String()+"/32", "dev", dev, "scope", "link", "proto", extraProto); err != nil {
			return err
		}
	}
	return nil
}

// readExtra reads the addresses with extraProto from "ip -j addr".
func readExtra(out []byte) map[netip.Prefix]bool {
	have := map[netip.Prefix]bool{}
	var l []struct {
		Info []struct {
			Local netip.Addr `json:"local"`
			Bits  int        `json:"prefixlen"`
			Proto string     `json:"protocol"`
		} `json:"addr_info"`
	}
	json.Unmarshal(out, &l)
	for _, x := range l {
		for _, i := range x.Info {
			if i.Proto == extraProto && i.Local.IsValid() {
				have[netip.PrefixFrom(i.Local, i.Bits)] = true
			}
		}
	}
	return have
}
