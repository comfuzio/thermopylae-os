package tools

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// "Why is this blocked?" marks packets as they arrive and has nftables tell
// which rules they meet. So the answer is what really happened, not a guess
// from the configuration. thermo-netd runs this part: only it may see that.

const (
	traceTable = "table inet thermopylae_trace"
	// NoTrace ends the marking.
	NoTrace = traceTable + "\ndelete " + traceTable + "\n"
)

// Trace is the table that marks the packets. It lets everything pass.
func Trace(q *Request) string {
	m := fmt.Sprintf("iifname %q ", q.Dev)
	for _, x := range [][2]string{{q.Target, "saddr"}, {q.To, "daddr"}} {
		if a, ok := address(x[0]); ok {
			m += fmt.Sprintf("%s %s %s ", map[bool]string{true: "ip", false: "ip6"}[a.Is4()], x[1], a)
		}
	}
	switch {
	case q.Protocol == "icmp":
		m += "meta l4proto { icmp, ipv6-icmp } "
	case q.Port > 0 && q.Protocol == "":
		m += fmt.Sprintf("meta l4proto { tcp, udp } th dport %d ", q.Port)
	case q.Port > 0:
		m += fmt.Sprintf("%s dport %d ", q.Protocol, q.Port)
	case q.Protocol != "":
		m += "meta l4proto " + q.Protocol + " "
	}
	page := ""
	if c, r := q.Client, q.Router; c.IsValid() && r.IsValid() {
		f := map[bool]string{true: "ip", false: "ip6"}[c.Is4()]
		page = fmt.Sprintf("    %s saddr %s %s daddr %s tcp dport 443 accept\n", f, c, f, r)
	}
	// After connection tracking, before everything that can refuse. The limit is
	// for busy networks: a few packets are enough to learn from.
	return NoTrace + traceTable + " {\n  chain start {\n    type filter hook prerouting priority -190; policy accept;\n" + page +
		"    " + m + "ct state new,invalid limit rate 10/second meta nftrace set 1\n  }\n}\n"
}

// Finding is what happened to packets that look the same.
type Finding struct {
	Protocol string `json:"protocol"`
	From     string `json:"from"`
	To       string `json:"to"`
	Port     int    `json:"port,omitempty"`
	// Result is passed, router (it reached the router itself), dropped or nowhere.
	Result string `json:"result"`
	// Why it was dropped: rule, policy (no rule allows it), router (this network
	// may not use the router this way), path (the way out is down), guard (it
	// would leave by a wrong way), source, invalid, crowdsec or other.
	Why      string `json:"why,omitempty"`
	Rule     int    `json:"rule,omitempty"`  // number of the firewall rule, from 1
	Group    string `json:"group,omitempty"` // whose way out is down
	Text     string `json:"text,omitempty"`  // for other: the rule itself
	Out      string `json:"out,omitempty"`   // interface it left through
	Now      string `json:"now,omitempty"`   // address behind a port forward
	Answered *bool  `json:"answered,omitempty"`
	Count    int    `json:"count"`
}

type traced struct {
	f    Finding
	port string // the source port
	last time.Time
	seen []string // chains
}

// Tracer puts together what "nft monitor trace" prints.
type Tracer struct {
	open     map[string]*traced
	Findings []Finding
	// Answered tells whether a passed packet's connection got an answer, if known.
	Answered func(protocol, from, sport, to string, port int) *bool
}

var (
	traceLine = regexp.MustCompile(`^trace id (\w+) inet (\S+) (\S+) (packet:|rule|policy|verdict|unknown|conntrack:) ?(.*)$`)
	ruleName  = regexp.MustCompile(`comment "rule (\d+)"`)
)

// Line takes one line of nftables' output.
func (t *Tracer) Line(s string, now time.Time) {
	m := traceLine.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return
	}
	id, table, chain, kind, rest := m[1], m[2], m[3], m[4], m[5]
	x := t.open[id]
	if x == nil {
		if len(t.open) >= 200 {
			return
		}
		if t.open == nil {
			t.open = map[string]*traced{}
		}
		x = &traced{}
		t.open[id] = x
	}
	x.last = now
	if table == "thermopylae" || table == "thermopylae_blocks" {
		if !slices.Contains(x.seen, chain) {
			x.seen = append(x.seen, chain)
		}
	}
	switch kind {
	case "packet:":
		x.packet(rest)
	case "policy":
		if strings.HasPrefix(rest, "drop") {
			t.end(id, x, table, chain, "")
		}
	case "rule":
		if strings.HasSuffix(rest, "(verdict drop)") {
			t.end(id, x, table, chain, strings.TrimSuffix(rest, " (verdict drop)"))
		}
	}
}

func (x *traced) packet(s string) {
	f := strings.Fields(s)
	get := func(a, b string) string {
		for i := 0; i+2 < len(f); i++ {
			if (f[i] == a || a == "ip" && f[i] == "ip6") && f[i+1] == b {
				return f[i+2]
			}
		}
		return ""
	}
	if i := slices.Index(f, "oif"); i >= 0 && i+1 < len(f) {
		x.f.Out = strings.Trim(f[i+1], `"`)
	}
	to := get("ip", "daddr")
	if x.f.From != "" {
		if to != "" && to != x.f.To {
			x.f.Now = to
		}
		return
	}
	x.f.From, x.f.To = get("ip", "saddr"), to
	for _, p := range []string{"tcp", "udp"} {
		if d := get(p, "dport"); d != "" {
			x.f.Protocol, x.port = p, get(p, "sport")
			x.f.Port, _ = strconv.Atoi(d)
		}
	}
	if x.f.Protocol == "" {
		x.f.Protocol = get("ip", "protocol")
		if x.f.Protocol == "" {
			x.f.Protocol = get("ip", "nexthdr")
		}
		if x.f.Protocol == "ipv6-icmp" || slices.Contains(f, "icmpv6") {
			x.f.Protocol = "icmp"
		}
	}
}

// end files a packet that was dropped.
func (t *Tracer) end(id string, x *traced, table, chain, rule string) {
	f := &x.f
	f.Result, f.Why = "dropped", "other"
	switch {
	case table == "thermopylae_blocks":
		f.Why = "crowdsec"
	case table != "thermopylae":
	case strings.HasPrefix(rule, "ct state invalid"):
		f.Why = "invalid"
	case chain == "forward" && rule == "":
		f.Why = "policy"
	case chain == "input" && rule == "":
		f.Why = "router"
	case ruleName.MatchString(rule):
		f.Why = "rule"
		f.Rule, _ = strconv.Atoi(ruleName.FindStringSubmatch(rule)[1])
	case strings.HasPrefix(chain, "group_"):
		f.Why, f.Group = "path", strings.TrimPrefix(chain, "group_")
	case chain == "egress_guard":
		f.Why = "guard"
	case strings.Contains(rule, "@lan_src6"):
		f.Why = "source"
	}
	if f.Why == "other" {
		f.Text = clean(strings.TrimSpace(table+" "+chain+" "+rule), 300)
	}
	t.file(id, x)
}

func (t *Tracer) file(id string, x *traced) {
	delete(t.open, id)
	f := x.f
	if f.From == "" {
		return
	}
	for i := range t.Findings {
		o := &t.Findings[i]
		n := f
		n.Count, n.Answered = o.Count, o.Answered
		if *o == n {
			o.Count++
			if f.Answered != nil {
				o.Answered = f.Answered
			}
			return
		}
	}
	if len(t.Findings) < 100 {
		f.Count = 1
		t.Findings = append(t.Findings, f)
	}
}

// Quiet files the packets that nothing more is said about: they passed.
func (t *Tracer) Quiet(now time.Time) {
	for id, x := range t.open {
		if now.Sub(x.last) < 1500*time.Millisecond {
			continue
		}
		switch f := &x.f; {
		case slices.Contains(x.seen, "input"):
			f.Result, f.Out = "router", ""
		case slices.Contains(x.seen, "forward"):
			f.Result = "passed"
			if t.Answered != nil {
				f.Answered = t.Answered(f.Protocol, f.From, x.port, f.To, f.Port)
			}
		default:
			f.Result = "nowhere"
		}
		t.file(id, x)
	}
}

// ConntrackAnswer reads what "conntrack -L" lists about a connection.
func ConntrackAnswer(list, sport string) *bool {
	for l := range strings.Lines(list) {
		if sport != "" && !slices.Contains(strings.Fields(l), "sport="+sport) {
			continue
		}
		if strings.Contains(l, "src=") {
			a := !strings.Contains(l, "[UNREPLIED]")
			return &a
		}
	}
	return nil
}
