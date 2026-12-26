package compile

import (
	"fmt"
	"strings"

	"github.com/comfuzio/thermopylae-os/internal/config"
)

const NoSubnets = "table inet thermopylae_subnets\ndelete table inet thermopylae_subnets\n"

// Sets of what came for the addresses of your subnets.
const (
	SubnetSeen = "seen" // address, with a counter; an entry stays for 30 days
	SubnetFrom = "from" // address, sender, protocol, port; stays for an hour
)

// SubnetTable counts what arrives for each address that a provider sends in
// addition to a WAN's own. It only looks: what is let in, the firewall decides.
// It is the first to see a packet, so it also counts what is refused.
func SubnetTable(c *config.Config) string {
	var b strings.Builder
	p := func(f string, a ...any) { fmt.Fprintf(&b, f+"\n", a...) }
	b.WriteString(NoSubnets)
	var rules []string
	for _, w := range c.WANs {
		var l []string
		for _, s := range w.Subnets {
			l = append(l, s.String())
		}
		if len(l) == 0 {
			continue
		}
		on := fmt.Sprintf("    iifname %q ip daddr { %s }", w.Dev(), strings.Join(l, ", "))
		rules = append(rules, on+" update @"+SubnetSeen+" { ip daddr counter }",
			on+" meta l4proto { tcp, udp } ct state new update @"+SubnetFrom+" { ip daddr . ip saddr . meta l4proto . th dport }",
			on+" meta l4proto icmp ct state new update @"+SubnetFrom+" { ip daddr . ip saddr . meta l4proto . 0 }")
	}
	if len(rules) == 0 {
		return b.String()
	}
	p("table inet thermopylae_subnets {")
	p("  set %s { type ipv4_addr; size %d; flags dynamic,timeout; timeout 30d; counter; }", SubnetSeen, config.MaxSubnetAddresses)
	p("  set %s { type ipv4_addr . ipv4_addr . inet_proto . inet_service; size 4096; flags dynamic,timeout; timeout 1h; }", SubnetFrom)
	// After connection tracking (-200), which tells what is new.
	p("  chain arrives {\n    type filter hook prerouting priority -190; policy accept;\n%s\n  }\n}", strings.Join(rules, "\n"))
	return b.String()
}
