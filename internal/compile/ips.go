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
// refused never gets here, and what Suricata lets through goes on. "bypass"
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
