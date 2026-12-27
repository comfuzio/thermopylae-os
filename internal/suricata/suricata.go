// Package suricata runs the optional package of the same name: it looks into
// the traffic that the firewall lets through, and tells of known attacks and
// malware. In IDS mode it reads a copy of the traffic and only tells; in IPS
// mode the traffic waits for it, and it can also stop a connection.
// SPDX-License-Identifier: AGPL-3.0-or-later
package suricata

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/foreign"
)

const (
	SettingsFile = "/run/thermopylae/suricata.json" // written by thermo-netd, read by Run
	RunDir       = "/run/suricata"                  // status.json and the socket for alerts
	StateDir     = "/var/lib/suricata"              // the rule sets, and how the last update went
	Unit         = "thermo-suricata.service"
	RulesUnit    = "thermo-suricata-rules.service"

	// Queues are the numbers of the kernel's queues in IPS mode, one per thread.
	QueueFirst, Queues = 0, 2
	// Bypass marks a connection that Suricata does not need to see any more,
	// such as the encrypted part of a TLS connection. The low byte of the
	// mark belongs to the paths to the internet.
	Bypass = 0x40000000
)

// programs is where the package puts Suricata. A variable for tests.
var programs = "/usr/lib/thermopylae-packages/suricata"

// Settings is what Suricata has to know of the router's configuration.
type Settings struct {
	Mode    string         `json:"mode"`    // ids, ips
	Devices []string       `json:"devices"` // what it watches in IDS mode: the networks
	Home    []netip.Prefix `json:"home"`    // your own networks
	Ignore  []int          `json:"ignore"`  // rules that are turned off
	// Kinds of traffic that are no attack: off, tell, stop. What is not there is off.
	Kinds map[string]string `json:"kinds"`
	// Except are the MAC addresses of devices that it leaves alone in IDS mode.
	// In IPS mode, the firewall does not hand their traffic over.
	Except []string `json:"except,omitempty"`
}

// RuleSet describes one set of rules on the router.
type RuleSet struct {
	Version string    `json:"version"`         // of ET Open, or "file"
	Date    time.Time `json:"date"`            // when the router got it
	Rules   int       `json:"rules"`           // that Suricata loaded
	Failed  int       `json:"failed"`          // that it could not read
	Kinds   bool      `json:"kinds,omitempty"` // it has the files for the kinds of traffic
}

// Update is how the last update of the rules went.
type Update struct {
	Checked time.Time `json:"checked"`
	Problem string    `json:"problem,omitempty"`
	Current *RuleSet  `json:"current,omitempty"` // the set in use, the last good one
}

// Alert is what Suricata noticed. The same rule between the same two
// addresses counts up, rather than adding another line.
type Alert struct {
	ID       int64     `json:"id"`    // grows, also over restarts
	Time     time.Time `json:"time"`  // the last time
	First    time.Time `json:"first"` // the first time
	Count    int       `json:"count"`
	SID      int       `json:"sid"`
	Rule     string    `json:"rule"`
	Category string    `json:"category"`
	Severity int       `json:"severity"` // 1: high, 2: medium, 3 and more: low
	Proto    string    `json:"proto"`
	From     string    `json:"from"` // address, and port if any
	To       string    `json:"to"`
	Blocked  bool      `json:"blocked"`
}

// Status is what Run tells about itself, in RunDir/status.json.
type Status struct {
	State   string    `json:"state"` // rules (waiting for them), starting, on
	Mode    string    `json:"mode"`
	Rules   *RuleSet  `json:"rules,omitempty"` // the set it loaded
	Problem string    `json:"problem,omitempty"`
	Started time.Time `json:"started"`
	Packets int64     `json:"packets"` // that it looked at, since it started
	Missed  int64     `json:"missed"`  // that it had no time for
	Blocked int64     `json:"blocked"` // that it stopped, in IPS mode
	Alerts  []Alert   `json:"alerts"`  // the latest first
	Last    int64     `json:"last"`    // the highest ID of an alert so far
}

const MaxAlerts = 200

// Read reads a JSON file of Suricata's user, or leaves v as it is. thermo-netd
// reads them as root, so it does not trust them.
func Read(file string, v any) bool { return foreign.ReadJSON(file, v) }

// write replaces a file at once, so that a reader never sees half of it.
func write(file string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	tmp := file + ".new"
	if err := os.WriteFile(tmp, b, 0o640); err != nil {
		return err
	}
	return os.Rename(tmp, file)
}

// Config is Suricata's own configuration. Memory is limited, so that it fits
// with the router into 2 GB; the rest is what Suricata does by default.
func Config(s Settings, rules, set, run string) string {
	home := []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "100.64.0.0/10", "fc00::/7", "fe80::/10"}
	for _, p := range s.Home {
		in := slices.ContainsFunc(home, func(h string) bool {
			q := netip.MustParsePrefix(h)
			return q.Bits() <= p.Bits() && q.Contains(p.Addr())
		})
		if !in {
			home = append(home, p.Masked().String())
		}
	}
	// Only the networks of this router, not all private addresses: a provider or
	// another router in front may use those, too.
	own := []string{"fc00::/7", "fe80::/10"}
	for _, p := range s.Home {
		own = append(own, p.Masked().String())
	}
	servers := ""
	for _, n := range []string{"HTTP", "SMTP", "SQL", "DNS", "TELNET", "DC", "DNP3_SERVER", "DNP3_CLIENT", "MODBUS_CLIENT", "MODBUS_SERVER", "ENIP_CLIENT", "ENIP_SERVER"} {
		if !strings.Contains(n, "_") {
			n += "_SERVERS"
		}
		servers += fmt.Sprintf("    %s: \"$HOME_NET\"\n", n)
	}
	var capture strings.Builder
	if s.Mode == "ips" {
		// accept: what Suricata lets through goes on through the rest of the
		// firewall. fail-open: if Suricata cannot keep up, the kernel lets
		// packets through rather than dropping them.
		fmt.Fprintf(&capture, "nfq:\n  mode: accept\n  fail-open: yes\n  bypass-mark: 0x%x\n  bypass-mask: 0x%x\n", Bypass, Bypass)
	} else {
		filter := "not multicast"
		for _, m := range s.Except {
			filter += " and not ether host " + m
		}
		capture.WriteString("af-packet:\n")
		for i, d := range s.Devices {
			// Multicast is TV, and nothing of interest. No promiscuous mode: only
			// what goes through the router.
			fmt.Fprintf(&capture, "  - interface: %s\n    threads: 1\n    cluster-id: %d\n    cluster-type: cluster_flow\n    defrag: yes\n    use-mmap: yes\n    ring-size: 2048\n    disable-promisc: yes\n    checksum-checks: no\n    bpf-filter: \"%s\"\n", d, 90+i, filter)
		}
	}
	return fmt.Sprintf(`%%YAML 1.1
---
vars:
  address-groups:
    HOME_NET: "[%[1]s]"
    OWN_NET: "[%[7]s]"
    EXTERNAL_NET: "any"
    AIM_SERVERS: "$EXTERNAL_NET"
%[2]s  port-groups:
    HTTP_PORTS: "80"
    SHELLCODE_PORTS: "!80"
    ORACLE_PORTS: 1521
    SSH_PORTS: 22
    DNP3_PORTS: 20000
    MODBUS_PORTS: 502
    FILE_DATA_PORTS: "[$HTTP_PORTS,110,143]"
    FTP_PORTS: 21
    GENEVE_PORTS: 6081
    VXLAN_PORTS: 4789
    TEREDO_PORTS: 3544
    SIP_PORTS: "[5060,5061]"
default-log-dir: %[5]s
rule-files: [ %[3]s ]
classification-file: %[4]s/classification.config
reference-config-file: %[4]s/reference.config
threshold-file: %[4]s/threshold.config
stats: { enabled: yes, interval: 30 }
outputs:
  - eve-log:
      enabled: yes
      filetype: unix_dgram
      filename: %[5]s/eve.sock
      types:
        - alert: { payload: no, packet: no, metadata: no, http-body: no, tagged-packets: no }
        - stats: { totals: yes, threads: no, deltas: no }
  - stats: { enabled: no }
logging:
  default-log-level: notice
  outputs:
    - console: { enabled: yes }
    - file: { enabled: no }
    - syslog: { enabled: no }
%[6]srunmode: workers
host-mode: router
max-pending-packets: 1024
# If memory runs out, or anything else fails, the connection goes on without being looked at.
exception-policy: bypass
detect:
  profile: low
  sgh-mpm-context: auto
mpm-algo: auto
spm-algo: auto
defrag: { memcap: 16mb }
flow: { memcap: 64mb, hash-size: 65536, prealloc: 10000 }
host: { memcap: 16mb, hash-size: 4096, prealloc: 1000 }
stream:
  memcap: 64mb
  checksum-validation: no
  inline: auto
  bypass: yes
  reassembly: { memcap: 128mb, depth: 1mb }
app-layer:
  protocols:
    tls: { enabled: yes, detection-ports: { dp: 443 }, encryption-handling: bypass }
    http: { enabled: yes, libhtp: { default-config: { request-body-limit: 64kb, response-body-limit: 64kb } } }
unix-command: { enabled: no }
coredump: { max-dump: 0 }
pcre: { match-limit: 3500, match-limit-recursion: 1500 }
`, strings.Join(home, ","), servers, rules, set, run, capture.String(), strings.Join(own, ","))
}

// command is how Suricata is started, for a mode.
func command(s Settings, conf string) []string {
	args := []string{programs + "/suricata", "-c", conf, "--runmode", "workers", "-k", "none"}
	if s.Mode == "ips" {
		for q := QueueFirst; q < QueueFirst+Queues; q++ {
			args = append(args, "-q", fmt.Sprint(q))
		}
		return args
	}
	return append(args, "--af-packet")
}

// environ lets Suricata find its own libraries.
func environ() []string {
	return append(slices.DeleteFunc(os.Environ(), func(e string) bool { return strings.HasPrefix(e, "LD_") }),
		"LD_LIBRARY_PATH="+filepath.Join(programs, "lib"))
}
