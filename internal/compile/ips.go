package compile

import (
	"fmt"
	"strings"

	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/suricata"
)

const NoIPS = "table inet thermopylae_ips\ndelete table inet thermopylae_ips\n"

// IPS hands the traffic that the firewall let through to Suricata, in IPS
// mode. It is apart from the firewall and comes after it: what the firewall
// refused never gets here, and what Suricata lets through goes on. Only
// forwarded traffic: the router's own page, SSH, DNS and VPN tunnels never pass
// Suricata, so no rule can lock anybody out, also long after a change was
// confirmed. "bypass"
// lets traffic flow while Suricata is not there, so routing never depends on it.
// Not "fanout": that picks the queue by processor, so the packets of one
// connection could reach Suricata's threads in the wrong order. Without it, both
// directions of a connection always go to the same queue.
func IPS(c *config.Config) string {
	var b strings.Builder
	p := func(f string, a ...any) { fmt.Fprintf(&b, f+"\n", a...) }
	b.WriteString(NoIPS)
	if c.Package("suricata") == "" || c.SuricataMode() != "ips" {
		return b.String()
	}
	mark := fmt.Sprintf("0x%08x", suricata.Bypass)
	p("table inet thermopylae_ips {")
	p("  chain forward {\n    type filter hook forward priority filter + 10; policy accept;")
	p("    # Connections that Suricata has seen enough of, such as encrypted ones after their start.")
	p("    ct mark & %s == %s accept", mark, mark)
	for _, m := range c.UnwatchedDevices() {
		p("    ether saddr %s ct mark set ct mark | %s accept", m, mark)
	}
	p("    # VPN tunnels of devices: encrypted, so there is nothing to find, and a rule that")
	p("    # fits by accident would cut the whole VPN. WireGuard, also inside Tailscale and")
	p("    # NetBird, is known by its handshake, on any port: a question, then an answer.")
	p("    udp length 156 @th,64,32 0x01000000 accept")
	p("    udp length 100 @th,64,32 0x02000000 ct mark set ct mark | %s accept", mark)
	p("    # IPsec, OpenVPN and ZeroTier.")
	p("    meta l4proto { esp, ah } accept")
	p("    udp dport { 500, 1194, 4500, 9993 } accept\n    udp sport { 500, 1194, 4500, 9993 } accept")
	p("    tcp dport 1194 accept\n    tcp sport 1194 accept")
	watched, others := []string{}, []string{}
	for _, n := range c.Networks {
		if c.Watched(n.Name) {
			watched = append(watched, fmt.Sprintf("%q", n.Dev()))
		} else {
			others = append(others, fmt.Sprintf("%q", n.Dev()))
		}
	}
	if len(others) > 0 {
		p("    # Networks that it leaves alone, except for their traffic with those that it watches.")
		not := ""
		if len(watched) > 0 {
			not = "%s != { " + strings.Join(watched, ", ") + " } "
		}
		for _, x := range [][2]string{{"iifname", "oifname"}, {"oifname", "iifname"}} {
			p("    %s { %s } %saccept", x[0], strings.Join(others, ", "), strings.ReplaceAll(not, "%s", x[1]))
		}
	}
	p("    # TV: many packets, and nothing to look for.")
	p("    ip daddr 224.0.0.0/4 accept\n    ip6 daddr ff00::/8 accept")
	p("    queue flags bypass to %d-%d\n  }", suricata.QueueFirst, suricata.QueueFirst+suricata.Queues-1)
	p("  # Suricata marks a packet when it no longer needs to see the connection: the connection keeps that.")
	p("  chain postrouting {\n    type filter hook postrouting priority filter + 10; policy accept;")
	p("    meta mark & %s == %s ct mark set ct mark | %s\n  }\n}", mark, mark, mark)
	return b.String()
}
