package suricata

import (
	"encoding/json"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// eve is the part of Suricata's EVE events that we read.
type eve struct {
	Time     string `json:"timestamp"`
	Type     string `json:"event_type"`
	SrcIP    string `json:"src_ip"`
	SrcPort  int    `json:"src_port"`
	DestIP   string `json:"dest_ip"`
	DestPort int    `json:"dest_port"`
	Proto    string `json:"proto"`
	Alert    *struct {
		Action    string `json:"action"`
		SID       int    `json:"signature_id"`
		Signature string `json:"signature"`
		Category  string `json:"category"`
		Severity  int    `json:"severity"`
	} `json:"alert"`
	Stats *struct {
		Capture struct {
			Packets int64 `json:"kernel_packets"`
			Drops   int64 `json:"kernel_drops"`
		} `json:"capture"`
		Decoder struct {
			Packets int64 `json:"pkts"`
		} `json:"decoder"`
		IPS struct {
			Blocked int64 `json:"blocked"`
		} `json:"ips"`
	} `json:"stats"`
}

// together is how long the same alert counts up instead of adding a line.
const together = 10 * time.Minute

func hostPort(a string, port int) string {
	ip, err := netip.ParseAddr(a)
	if err != nil {
		return a
	}
	if port == 0 {
		return ip.String()
	}
	return netip.AddrPortFrom(ip, uint16(port)).String()
}

// Take adds one EVE event to the status, and tells whether that changed it.
// Alerts that repeat count up, so a flood of them fills nothing.
func (s *Status) Take(b []byte, now time.Time) bool {
	var e eve
	if json.Unmarshal(b, &e) != nil {
		return false
	}
	switch {
	case e.Type == "stats" && e.Stats != nil:
		s.Packets = max(e.Stats.Decoder.Packets, e.Stats.Capture.Packets)
		s.Missed, s.Blocked = e.Stats.Capture.Drops, e.Stats.IPS.Blocked
		return true
	case e.Type != "alert" || e.Alert == nil:
		return false
	}
	t, err := time.Parse("2006-01-02T15:04:05.999999-0700", e.Time)
	if err != nil {
		t = now
	}
	t = t.UTC().Truncate(time.Second)
	a := Alert{Time: t, First: t, Count: 1, SID: e.Alert.SID, Rule: e.Alert.Signature, Category: e.Alert.Category,
		Severity: e.Alert.Severity, Proto: e.Proto, From: hostPort(e.SrcIP, 0), To: hostPort(e.DestIP, e.DestPort),
		Blocked: e.Alert.Action == "blocked"}
	if len(a.Rule) > 300 {
		a.Rule = a.Rule[:300]
	}
	a.Rule, a.Category = plain(a.Rule), plain(a.Category)
	for i, o := range s.Alerts {
		if o.SID == a.SID && o.From == a.From && host(o.To) == host(a.To) && o.Blocked == a.Blocked && t.Sub(o.Time) < together {
			o.Count++
			o.Time = t
			s.Alerts = append([]Alert{o}, slices.Delete(s.Alerts, i, i+1)...)
			return true
		}
	}
	a.ID = max(now.UnixNano(), s.Last+1)
	s.Last = a.ID
	s.Alerts = append([]Alert{a}, s.Alerts[:min(len(s.Alerts), MaxAlerts-1)]...)
	return true
}

// plain takes out what could control a terminal: the text comes from the rules.
func plain(s string) string {
	return strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, s)
}

func host(s string) string {
	if p, err := netip.ParseAddrPort(s); err == nil {
		return p.Addr().String()
	}
	return s
}

// Describe is an alert in a few words, for the events of the router.
func (a Alert) Describe() string {
	verb := "noticed"
	if a.Blocked {
		verb = "blocked"
	}
	return "Suricata " + verb + ": " + a.Rule + ", from " + a.From + " to " + a.To + " (rule " + strconv.Itoa(a.SID) + ")"
}
