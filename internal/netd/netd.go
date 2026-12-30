// Package netd applies compiled generations to the kernel and keeps the paths
// to the internet healthy.
// SPDX-License-Identifier: AGPL-3.0-or-later
package netd

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/alerts"
	"github.com/comfuzio/thermopylae-os/internal/compile"
	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/crowdsec"
	"github.com/comfuzio/thermopylae-os/internal/lists"
	"github.com/comfuzio/thermopylae-os/internal/load"
	"github.com/comfuzio/thermopylae-os/internal/loop"
	"github.com/comfuzio/thermopylae-os/internal/ping"
	"github.com/comfuzio/thermopylae-os/internal/speed"
	"github.com/comfuzio/thermopylae-os/internal/store"
	"github.com/comfuzio/thermopylae-os/internal/suricata"
	"github.com/comfuzio/thermopylae-os/internal/traffic"
	"github.com/comfuzio/thermopylae-os/internal/tv"
	"github.com/comfuzio/thermopylae-os/internal/zabbix"
)

const runDir = "/run/thermopylae"

// Lease is what a WAN learned over DHCP or PPPoE.
type Lease struct {
	Address netip.Prefix `json:"address"`
	Gateway netip.Addr   `json:"gateway"`
	// Lists with spaces between, so that leases can be compared: the provider's
	// DNS servers, and its routes as "range gateway" pairs.
	DNS    string `json:"dns,omitempty"`
	Routes string `json:"routes,omitempty"`
}

// applied records what the kernel was told, so that restarting this daemon or
// changing one port does not disturb the others.
type applied struct {
	Gen   int               `json:"gen"`
	Mode  string            `json:"mode"` // normal, recovery, rescue, factory
	Ports map[string]string `json:"ports"`
	VPNs  map[string]string `json:"vpns"`
}

type Daemon struct {
	Store store.Store
	Pings *ping.Store // the health check's history; nil keeps none

	load    load.Recorder
	traffic *traffic.Counter // nil: not counted
	// The counter of traffic is at work.
	watching atomic.Bool
	stats    sync.Mutex // held while the statistics are written or cleared
	measures bool       // what was stored is read; under stats

	vpnAsks   vpnQuestions
	sleepers  sleepers   // devices that NetBird calls idle
	capturing sync.Mutex // one start of a recording at a time
	tool      toolState

	mu     sync.Mutex
	cfg    *config.Config
	state  applied
	leases map[string]Lease
	can    map[string][]int // see speeds
	cables cables
	// IPv6, by WAN port: what each learned, which carry it now, and the /64s
	// each network has.
	leases6   map[string]Lease6
	live6     map[string]bool
	nets6     map[string][]netip.Prefix
	former6   map[string]map[netip.Prefix]time.Time // subnets that a network lost, until when its devices are told
	announces bool                                  // the networks are told about their prefixes
	retry6    bool                                  // the last attempt failed
	soon6     bool                                  // a new address was not ready to send from
	// Addresses of VPN servers, once known.
	endpoints map[string]netip.AddrPort
	wgAddrs   map[string]string  // of each WireGuard interface, as last set
	knocks    map[string]*knocks // who tries the WireGuard servers, by name

	down  map[string]bool // WANs and VPNs whose health check fails
	news  news
	known map[string][]netip.Prefix // addresses of the provider's services, see learned
	since map[string]time.Time      // when each working WAN began to work
	live  map[string]bool           // WANs and VPNs new connections may use, as last told to nftables
	// For PPPoE: the interface each connection has, and why it has none.
	sessions, problems map[string]string
	listed             string            // version of the premade lists in use
	stop               func()            // ends the health checks
	emergency          *Emergency        // nil: none
	guard              loop.Guard        // networks blocked on ports that make a loop
	missing            map[string]string // why packages do not run
	tailnet            *TailscaleStatus  // nil: not installed
	mesh               *NetBirdStatus    // nil: not installed
	zt                 *ZeroTierStatus   // nil: not installed
	netbirdLink        string            // the login link, while someone may use it
	guards             *CrowdSecStatus   // nil: not installed
	blocks             crowdsec.Blocks   // whom CrowdSec wants blocked
	csWake             chan struct{}     // asks CrowdSec for its list at once
	abroad             string            // what the table of countries was made from
	subnets            string            // the table that counts for extra addresses
	subnetsSince       time.Time
	ids                *SuricataStatus   // nil: not installed
	system             *SystemStatus     // nil: not updated from here
	fast               string            // the cards on the fast path, see fastPath
	asked              time.Time         // when we last looked for an update by ourselves
	cloudMu            sync.Mutex        // for order and cloud.json; taken before mu
	order              *CloudOrder       // the last one
	shaped             map[string]string // the smart queues each WAN has, see shape
	tests              []QueueTest       // the last tests of the delay
	blocked            string            // version of the block lists in use
	blockUse           map[string]listUse
	pausedPID          string  // the DNS server process that has blocking paused
	counts             counter // DNS questions and blocked answers
	cache              cacheState
	controllers        []ControllerStatus
	tunnel             *TunnelStatus
	preload            preloadState
	preloading         sync.Mutex // one run is started at a time
	preparing          sync.Mutex // one disk is erased at a time
	adopting           adoption
}

func New(s store.Store) *Daemon {
	d := &Daemon{Store: s, leases: map[string]Lease{}, down: map[string]bool{}, endpoints: map[string]netip.AddrPort{},
		sessions: map[string]string{}, problems: map[string]string{}, stop: func() {}, csWake: make(chan struct{}, 1), shaped: map[string]string{},
		leases6: map[string]Lease6{}, live6: map[string]bool{}, nets6: map[string][]netip.Prefix{}}
	if b, err := os.ReadFile(runDir + "/applied.json"); err == nil {
		json.Unmarshal(b, &d.state)
	}
	d.listed = listState()
	d.since = map[string]time.Time{}
	if b, err := os.ReadFile(runDir + "/since.json"); err == nil {
		json.Unmarshal(b, &d.since)
	}
	if b, err := os.ReadFile(d.knownFile()); err == nil {
		json.Unmarshal(b, &d.known)
	}
	files, _ := filepath.Glob(runDir + "/wan/*.json")
	for _, f := range files {
		var l Lease
		if b, err := os.ReadFile(f); err == nil && json.Unmarshal(b, &l) == nil {
			d.leases[strings.TrimSuffix(filepath.Base(f), ".json")] = l
		}
	}
	files, _ = filepath.Glob(runDir + "/wan6/*.json")
	for _, f := range files {
		var l Lease6
		if b, err := os.ReadFile(f); err == nil && json.Unmarshal(b, &l) == nil {
			d.leases6[strings.TrimSuffix(filepath.Base(f), ".json")] = l
		}
	}
	return d
}

// Boot loads the confirmed generation. If that fails it tries older ones, and
// finally keeps only the LAN side up so that someone can log in and repair.
func (d *Daemon) Boot() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.resumeEmergency()
	first := d.Store.Confirmed()
	if first == 0 {
		if err := d.factory(); err != nil {
			log.Printf("factory state: %v", err)
		}
		return
	}
	last, ok := d.start(first, func(gen int, mode string, c *config.Config, files map[string][]byte) error {
		return d.activate(gen, mode, c, files, false)
	})
	if ok {
		return
	}
	if last == nil {
		log.Print("no configuration is readable, staying closed")
		return
	}
	r := Rescue(last)
	if err := d.activate(0, "rescue", r, compile.Files(r), false); err != nil {
		log.Printf("rescue configuration: %v", err)
	}
}

// start runs the first stored generation that works, the confirmed one before
// the others, newest first. All of them are read: after the owner went back to an
// older version of the system, it may not know a setting that the newer ones have.
// But only four are tried, since one that fails can take a while. If none works, it
// returns the newest one it understood, or nil.
func (d *Daemon) start(first int, activate func(int, string, *config.Config, map[string][]byte) error) (last *config.Config, ok bool) {
	stored, tried := d.Store.Generations(), 0
	for _, gen := range append([]int{first}, d.Store.Older(first)...) {
		if gen != first && !slices.Contains(stored, gen) {
			continue // the history is longer than what is kept
		}
		c, files, err := d.Store.Load(gen)
		if err == nil {
			if last == nil {
				last = c
			}
			mode := "normal"
			if gen != first {
				mode = "recovery"
			}
			if err = activate(gen, mode, c, files); err == nil {
				return last, true
			}
			tried++
		}
		log.Printf("generation %d: %v", gen, err)
		if tried == 4 {
			break
		}
	}
	return last, false
}

// Rescue keeps the LAN side of a configuration and nothing else.
func Rescue(c *config.Config) *config.Config {
	r := &config.Config{Version: 1, Hostname: c.Hostname, Networks: c.Networks}
	for _, p := range c.Ports {
		if p.Role == "wan" {
			p.Role = "disabled"
		}
		r.Ports = append(r.Ports, p)
	}
	return r
}

// Check validates a configuration against its rules, this hardware and nftables.
func (d *Daemon) Check(raw []byte) (*config.Config, error) {
	d.mu.Lock()
	running := d.cfg
	d.mu.Unlock()
	known := []*config.Config{running}
	if bytes.Contains(raw, []byte(`"`+config.Hidden+`"`)) {
		// The secret may belong to a VPN that was removed since.
		first := d.Store.Confirmed()
		for _, gen := range append([]int{first}, d.Store.Older(first)...) {
			if c, _, err := d.Store.Load(gen); err == nil {
				known = append(known, c)
			}
		}
	}
	c, err := config.ParseWith(raw, known...)
	if err != nil {
		return nil, err
	}
	if err := canPPPoE(c); err != nil {
		return nil, err
	}
	if err := havePackages(c); err != nil {
		return nil, err
	}
	if err := countriesFit(c); err != nil {
		return nil, err
	}
	ls, err := links()
	if err != nil {
		return nil, err
	}
	if _, err := match(c, ls, true); err != nil {
		return nil, err
	}
	if _, err := run(compile.Ruleset(c), "nft", "--check", "-f", "-"); err != nil {
		return nil, fmt.Errorf("the firewall rules were rejected: %w", err)
	}
	return c, nil
}

// Apply switches to a generation. Generation 0 is a router without any.
func (d *Daemon) Apply(gen int) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if gen == 0 {
		return d.factory()
	}
	c, files, err := d.Store.Load(gen)
	if err != nil {
		return err
	}
	return d.activate(gen, "normal", c, files, true)
}

// match finds the NIC of every port by MAC address.
func match(c *config.Config, ls []link, strict bool) (map[string]string, error) {
	found := map[string]string{} // port name -> current kernel name
	var errs []error
	for _, p := range c.Ports {
		i := slices.IndexFunc(ls, func(l link) bool { return l.nic() && l.mac() == p.MAC })
		if i >= 0 {
			found[p.Name] = ls[i].Name
			continue
		}
		err := fmt.Errorf("port %s: no network card with the address %s", p.Name, p.MAC)
		if strict && p.Role != "disabled" {
			errs = append(errs, err)
		} else {
			log.Print(err) // a failed card must not take the others down
		}
	}
	return found, errors.Join(errs...)
}

// plan describes everything about a port that needs the port to be rebuilt when it changes.
func plan(c *config.Config, p config.Port) string {
	s := fmt.Sprintf("%s %s mtu=%d", p.MAC, p.Role, p.MTU)
	if n := c.InsideVLAN(p.Network); n != 0 {
		s += fmt.Sprintf(" untagged=%d", n)
	}
	for _, t := range p.Tagged {
		s += fmt.Sprintf(" tagged=%d", c.InsideVLAN(t))
	}
	wans := c.WANsOn(p.Name)
	if slices.ContainsFunc(wans, isPPPoE) {
		s += " pppoe" // it changes the size of the port's packets
	}
	for _, w := range wans {
		if w.VLAN == 0 {
			s += wanPlan(&w) // it uses the port itself
		}
	}
	for _, w := range wans {
		if w.VLAN > 0 {
			s += partMark + wanPlan(&w)
		}
	}
	for _, t := range c.Through {
		if t.Port == p.Name {
			s += partMark + throughPlan(&t)
		}
	}
	return s
}

// activate follows the order of Phase 2, section 3.3: while a port changes its
// role, all of its traffic is dropped.
func (d *Daemon) activate(gen int, mode string, c *config.Config, files map[string][]byte, strict bool) error {
	ls, err := links()
	if err != nil {
		return err
	}
	nics, err := match(c, ls, strict)
	if err != nil {
		return err
	}

	want, changed, closed := map[string]string{}, []config.Port{}, []string{}
	type vlans struct {
		port        string
		gone, added []string
	}
	var some []vlans // ports where only VLANs change
	for _, p := range c.Ports {
		if nics[p.Name] == "" {
			continue
		}
		want[p.Name] = plan(c, p)
		if d.state.Ports[p.Name] != want[p.Name] || nics[p.Name] != p.Name {
			if gone, added, ok := onlyVLANs(d.state.Ports[p.Name], want[p.Name]); ok && nics[p.Name] == p.Name {
				some = append(some, vlans{p.Name, gone, added})
				for _, part := range slices.Concat(gone, added) {
					closed = append(closed, devsOf(part)...)
				}
				continue
			}
			changed = append(changed, p)
			closed = append(closed, p.Name, nics[p.Name])
			for _, w := range c.WANsOn(p.Name) {
				closed = append(closed, w.Base(), w.Dev())
			}
			for _, t := range c.Through {
				if t.Port == p.Name {
					closed = append(closed, t.Dev())
				}
			}
		}
	}
	for name := range d.state.Ports {
		if want[name] == "" {
			closed = append(closed, name)
		}
	}
	slices.Sort(closed)
	closed = slices.Compact(closed)
	tunnels := map[string]string{}
	for _, v := range c.VPNs {
		tunnels[v.Name] = vpnPlan(c, v)
	}

	d.stop()
	if len(closed) > 0 {
		if err := nft(transition(closed)); err != nil {
			return err
		}
	}
	// Until we finish, every port counts as half-built. After a failure or a
	// crash the next attempt therefore rebuilds or clears all of them.
	old := d.state
	d.state = applied{Gen: -1, Mode: "changing", Ports: map[string]string{}, VPNs: map[string]string{}}
	for _, m := range []map[string]string{old.VPNs, tunnels} {
		for name := range m {
			d.state.VPNs[name] = "half-built"
		}
	}
	for _, m := range []map[string]string{old.Ports, want} {
		for name, p := range m {
			d.state.Ports[name] += "half-built " + p + "; "
		}
	}
	if err := d.record(); err != nil {
		return err
	}

	var s script
	// Stop the connections first: the interfaces of PPPoE come and go with them.
	fresh := map[string]bool{} // WANs that start from nothing
	for _, name := range closed {
		stopWAN(name, old.Ports[name])
		for _, w := range wansOf(old.Ports[name]) {
			fresh[w] = true
		}
		for _, w := range c.WANsOn(name) {
			fresh[w.ID()] = true
		}
	}
	for _, x := range some {
		for _, part := range x.gone {
			stopVLANs(part)
		}
		for _, part := range slices.Concat(x.gone, x.added) {
			for _, w := range wansOf(part) {
				fresh[w] = true
			}
		}
	}
	for name := range fresh {
		delete(d.leases, name)
		d.storeLease6(name, Lease6{}) // its prefix is gone with it
		delete(d.down, name)
		delete(d.sessions, name)
		delete(d.problems, name)
		delete(d.shaped, name) // its interface loses its queues
	}
	if ls, err = links(); err != nil {
		return err
	}
	for _, name := range closed {
		if find(ls, name) == nil {
			continue
		}
		s.do("ip", "link set dev", name, "nomaster")
		s.do("ip", "link set dev", name, "down")
		s.do("ip", "addr flush dev", name)
		run("", "tc", "qdisc", "del", "dev", name, "root") // neither may exist
		run("", "tc", "qdisc", "del", "dev", name, "clsact")
	}
	// Two steps, because ports may swap names.
	for i, p := range changed {
		if nics[p.Name] != p.Name {
			s.do("ip", "link set dev", nics[p.Name], "name", fmt.Sprintf("tmp%d", i))
		}
	}
	for i, p := range changed {
		if nics[p.Name] != p.Name {
			s.do("ip", "link set dev", fmt.Sprintf("tmp%d", i), "name", p.Name)
		}
	}

	if find(ls, "br0") == nil {
		s.do("ip", "link add br0 address", bridgeMAC(), "type", "bridge", "vlan_filtering", "1", "vlan_default_pvid", "0")
	}
	// Television is multicast. Of the VLANs on the bridge, the kernel would learn
	// from one provider's questions who listens, and forget the listeners in your
	// networks, where nobody asks. So each port gets all multicast of its VLANs.
	s.do("ip", "link set br0 type bridge mcast_snooping", map[bool]string{true: "0", false: "1"}[len(c.Through) > 0])
	s.do("ip", "link set br0 up")
	d.networks(&s, c, ls)
	for _, p := range changed {
		d.port(&s, c, p)
	}
	for _, x := range some {
		d.addVLANs(&s, c, x.port, x.added)
	}
	d.rules(&s, c)
	for _, w := range c.WANs {
		if w.Addressing == "pppoe" {
			// It may have ended while this daemon was not looking, and the next one
			// has its interface a few seconds before it has an address.
			if l := session(w.Dev()); !l.Gateway.IsValid() {
				delete(d.leases, w.ID())
			} else if d.leases[w.ID()] != l {
				d.leases[w.ID()] = l
				delete(d.down, w.ID())
			}
		}
		d.routes(&s, c, w)
	}
	d.shapeAll(&s, c)
	stale := d.tunnels(&s, c, ls, old.VPNs, tunnels)
	d.wireguard(&s, c, ls)
	if s.err != nil {
		return s.err
	}

	// Open connections keep their path. After a change of the rules that could
	// be the wrong one, for example around a new VPN, so end them all.
	if d.cfg == nil || !reflect.DeepEqual([]any{d.cfg.Rules, d.cfg.Groups}, []any{c.Rules, c.Groups}) {
		stale = nil
		for _, e := range c.Egress() {
			stale = append(stale, e.Path)
		}
	}
	// Before the rules that open a port: nobody shall slip in between.
	if err := d.byCountry(c); err != nil {
		return err
	}
	if err := d.watchSubnets(c); err != nil {
		return err
	}
	for _, w := range c.WANs {
		if err := extraAddresses(w.Dev(), c.Extra(&w)); err != nil {
			return err
		}
	}
	was, cut := d.cfg, cutOff(d.cfg, c) // WireGuard devices that may reach less now
	d.cfg = c
	d.live = d.healthy()
	if err := nft(string(files["ruleset.nft"]) + compile.GroupUpdate(c, d.live, d.carries6()) + compile.ListUpdate(c, current) + compile.BypassUpdate(c, bypassAddresses()) + d.addresses(c) + d.learned(c) + speedPort(c, speed.Read(speed.WishFile), time.Now())); err != nil {
		return err
	}
	if len(c.PortLocks()) == 0 {
		// The table is there only if the configuration before this one had it.
		run("", "nft", "destroy", "table", "bridge", "thermopylae")
	}
	d.fast = ""
	d.fastPath(c)

	for name := range d.leases6 {
		if w := c.WAN(name); w == nil || !w.HasIPv6() {
			d.storeLease6(name, Lease6{})
		} else if d.leases6[name].Fixed && w.IPv6 == config.IPv6Auto {
			d.storeLease6(name, d.leases6[name].update(Event6{What: "down"}, time.Now()))
		}
	}
	d.sync6() // never a reason to undo the configuration
	for _, w := range c.WANs {
		if fresh[w.ID()] {
			forget(w.Path)
		}
	}
	for _, path := range stale {
		forget(path)
	}
	forgetDevices(cut)
	d.cutRefused(was, c)
	d.stamp()
	d.mainRoute()
	d.blocking(c)
	d.ips(c)
	again := d.crowdsecSettings(c)
	look := d.suricataSettings(c)
	anew, hub := d.zabbixSettings(c), d.beszelSettings(c)
	d.packages(c)
	for _, a := range []struct {
		name, unit string
		off, anew  bool
	}{{"zabbix", zabbix.Unit, c.Zabbix == nil, anew}, {"beszel", beszelUnit, c.Beszel == nil, hub}} {
		if verb := map[bool]string{true: "stop", false: "restart"}[a.off]; (a.anew || a.off) && d.missing[a.name] == "" {
			if err := service(verb, a.unit); err != nil {
				log.Print(err)
			}
		}
	}
	if again && d.missing["crowdsec"] == "" {
		d.guards = nil // "starting", until it answers again
		if err := service("restart", crowdsecUnit); err != nil {
			log.Print(err)
		}
	}
	if look && d.missing["suricata"] == "" {
		// packages() started it if it did not run; then this changes nothing.
		if err := service("try-restart", suricata.Unit); err != nil {
			log.Print(err)
		}
	}
	if err := d.services(c, files); err != nil {
		return err
	}
	disks(c)
	containers(c)
	if err := verify(c, nics); err != nil {
		return err
	}
	if len(closed) > 0 {
		if err := nft("delete table inet thermopylae_transition\n"); err != nil {
			return err
		}
	}
	d.state = applied{Gen: gen, Mode: mode, Ports: want, VPNs: tunnels}
	if err := d.record(); err != nil {
		return err
	}
	d.monitor()
	d.setSpeeds(c)
	log.Printf("generation %d is active (%s), %d port(s) rebuilt", gen, mode, len(changed)+len(some))
	switch mode {
	case "normal":
		d.news.add("info", "Configuration %d is running", gen)
	case "recovery":
		d.news.alert("error", alerts.ConfigFailed, "", "The current configuration does not work, number %d is running instead", gen)
	case "rescue":
		d.news.alert("error", alerts.ConfigFailed, "", "No configuration works. Only your own networks are running, without internet")
	}
	return nil
}

// bridgeMAC stays the same for the life of the router. Left alone, the bridge
// takes the lowest address of its ports, and clients would lose their gateway
// whenever a port joins or leaves.
func bridgeMAC() string {
	id, _ := os.ReadFile("/etc/machine-id")
	h := sha256.Sum256(append([]byte("br0 "), id...))
	return fmt.Sprintf("02:%02x:%02x:%02x:%02x:%02x", h[0], h[1], h[2], h[3], h[4])
}

func (d *Daemon) record() error {
	b, _ := json.Marshal(d.state)
	_, err := writeFile(runDir+"/applied.json", b)
	return err
}

func current(name string) []netip.Prefix { return lists.Current(lists.Dir, name) }

// listState changes whenever thermo-lists brings something new.
func listState() string {
	s := ""
	for _, p := range lists.Presets {
		if i, err := os.Stat(filepath.Join(lists.Dir, p.Name+".txt")); err == nil {
			s += fmt.Sprint(p.Name, i.ModTime().UnixNano(), " ")
		}
	}
	return s
}

// Reconcile notices refreshed lists, and network cards that appeared or
// vanished since the last change.
func (d *Daemon) Reconcile() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.cfg == nil || d.state.Gen <= 0 {
		return
	}
	d.watchCables(time.Now())
	again := d.retry6 || d.soon6
	for _, l := range d.leases6 {
		// An old prefix has had its time.
		again = again || slices.ContainsFunc(l.Old, func(r Retired) bool { return !r.Until.After(time.Now()) })
	}
	if again {
		d.sync6()
	}
	if now := listState(); now != d.listed {
		if err := nft(compile.ListUpdate(d.cfg, current)); err != nil {
			log.Printf("premade lists: %v", err)
		}
		d.listed = now
	}
	d.refreshBlocking()
	d.refreshCountries()
	d.applyPause()
	d.fastPath(d.cfg)
	ls, err := links()
	if err != nil {
		log.Print(err)
		return
	}
	found := false
	for _, p := range d.cfg.Ports {
		if find(ls, p.Name) == nil {
			delete(d.state.Ports, p.Name)
			found = found || slices.ContainsFunc(ls, func(l link) bool { return l.nic() && l.mac() == p.MAC })
		} else if d.state.Ports[p.Name] == "" {
			found = true
		}
	}
	for _, v := range d.cfg.VPNs {
		found = found || find(ls, v.Name) == nil
	}
	for _, w := range d.cfg.WANs {
		if w.Addressing == "pppoe" {
			if err := d.ppp(w, ""); err != nil {
				log.Print(err)
			}
		}
	}
	if !found {
		return
	}
	gen, mode := d.state.Gen, d.state.Mode
	log.Print("a network card appeared, or a VPN interface is missing")
	c, files, err := d.Store.Load(gen)
	if err == nil {
		err = d.activate(gen, mode, c, files, false)
	}
	if err != nil {
		log.Print(err)
		d.state.Gen, d.state.Mode = gen, mode // try again next time
	}
}

// transition drops everything on ports that are being rebuilt.
func transition(ports []string) string {
	set := `"` + strings.Join(ports, `", "`) + `"`
	return fmt.Sprintf(`table inet thermopylae_transition
delete table inet thermopylae_transition
table inet thermopylae_transition {
  chain in { type filter hook prerouting priority -350; policy accept; iifname { %s } drop; }
  chain out { type filter hook postrouting priority -350; policy accept; oifname { %s } drop; }
}
`, set, set)
}

// networks creates the gateway interface of each VLAN and removes the others.
func (d *Daemon) networks(s *script, c *config.Config, ls []link) {
	for _, l := range ls {
		if strings.HasPrefix(l.Name, "br0.") && !slices.ContainsFunc(c.Networks, func(n config.Network) bool { return n.Dev() == l.Name }) {
			s.do("ip", "link del", l.Name)
			s.do("bridge", "vlan del dev br0 self vid", strings.TrimPrefix(l.Name, "br0."))
		}
	}
	bridges(s, c, ls)
	for _, n := range c.Networks {
		vid := fmt.Sprint(n.VLAN)
		if !n.Containers() && find(ls, n.Dev()) == nil {
			s.do("bridge", "vlan add dev br0 self vid", vid)
			s.do("ip", "link add link br0 name", n.Dev(), "type", "vlan", "id", vid)
		}
		if s.err != nil {
			return
		}
		have, err := addresses(n.Dev())
		if err != nil {
			s.err = err
			return
		}
		// Add before removing, so that a changed address never leaves a gap.
		if !slices.Contains(have, n.Address) {
			s.do("ip", "addr add", n.Address.String(), "dev", n.Dev())
		}
		for _, a := range have {
			if a != n.Address {
				s.do("ip", "addr del", a.String(), "dev", n.Dev())
			}
		}
		s.do("ip", "link set up dev", n.Dev())
	}
}

// port builds one port for its role. It is down and empty when we get here.
func (d *Daemon) port(s *script, c *config.Config, p config.Port) {
	mtu := p.MTU
	if mtu == 0 {
		mtu = 1500
		if slices.ContainsFunc(c.WANsOn(p.Name), isPPPoE) {
			// Not every card can do it, and not every provider: pppd finds out.
			if _, err := run("", "ip", "link", "set", "dev", p.Name, "mtu", fmt.Sprint(pppoeMTU)); err == nil {
				mtu = pppoeMTU
			}
		}
	}
	s.do("ip", "link set dev", p.Name, "mtu", fmt.Sprint(mtu))
	switch p.Role {
	case "lan", "trunk":
		s.do("ip", "link set dev", p.Name, "master", "br0")
		if n := c.InsideVLAN(p.Network); n != 0 {
			s.do("bridge", "vlan add dev", p.Name, "vid", fmt.Sprint(n), "pvid", "untagged")
		}
		for _, t := range p.Tagged {
			s.do("bridge", "vlan add dev", p.Name, "vid", fmt.Sprint(c.InsideVLAN(t)))
		}
		s.do("ip", "link set up dev", p.Name)
	case "wan":
		d.startWANs(s, c, p, mtu)
	}
}

// rules installs the policy routing rules of Phase 2, section 4.2.
func (d *Daemon) rules(s *script, c *config.Config) {
	if s.err != nil {
		return
	}
	out, err := run("", "ip", "-j", "rule")
	if err != nil {
		s.err = err
		return
	}
	var have []struct {
		Priority int `json:"priority"`
	}
	if s.err = json.Unmarshal(out, &have); s.err != nil {
		return
	}
	want := map[int]bool{200: true}
	for _, e := range c.Egress() {
		want[1000+e.Path] = true
	}
	for _, r := range have {
		if ours := r.Priority == 200 || (r.Priority > 1000 && r.Priority <= 1250); ours && !want[r.Priority] {
			s.do("ip", fmt.Sprintf("rule del pref %d", r.Priority))
			run("", "ip", "route", "flush", "table", fmt.Sprint(r.Priority))
		}
		delete(want, r.Priority)
	}
	for pref := range want {
		if pref == 200 {
			s.do("ip", "rule add pref 200 lookup main suppress_prefixlength 0")
		} else {
			s.do("ip", fmt.Sprintf("rule add pref %d fwmark %d/0xff lookup %d", pref, pref-1000, pref))
		}
	}
	rules6(s, c)
}

// rules6 does the same for IPv6. Every path gets them, with or without IPv6:
// its table then rejects what would otherwise take the main table.
func rules6(s *script, c *config.Config) {
	if s.err != nil {
		return
	}
	out, err := run("", "ip", "-6", "-j", "rule")
	if err != nil {
		s.err = err
		return
	}
	var have []struct {
		Priority int `json:"priority"`
	}
	if s.err = json.Unmarshal(out, &have); s.err != nil {
		return
	}
	want := map[int]bool{200: true}
	for _, e := range c.Egress() {
		want[1000+e.Path] = true
	}
	for _, r := range have {
		if ours := r.Priority == 200 || (r.Priority > 1000 && r.Priority <= 1250); ours && !want[r.Priority] {
			s.do("ip", fmt.Sprintf("-6 rule del pref %d", r.Priority))
			run("", "ip", "-6", "route", "flush", "table", fmt.Sprint(r.Priority))
		}
		delete(want, r.Priority)
	}
	for pref := range want {
		if pref == 200 {
			s.do("ip", "-6 rule add pref 200 lookup main suppress_prefixlength 0")
		} else {
			s.do("ip", fmt.Sprintf("-6 rule add pref %d fwmark %d/0xff lookup %d", pref, pref-1000, pref))
			s.do("ip", "-6 route replace unreachable default metric 4294967295 table", fmt.Sprint(pref))
		}
	}
}

func (d *Daemon) gateway(w config.WAN) netip.Addr {
	if w.Addressing == "static" {
		return w.Gateway
	}
	return d.leases[w.ID()].Gateway
}

// routes fills a path's table. Its last entry stops traffic when the path is gone.
func (d *Daemon) routes(s *script, _ *config.Config, w config.WAN) {
	table := fmt.Sprint(1000 + w.Path)
	s.do("ip", "route replace unreachable default metric 4294967295 table", table)
	if gw := d.gateway(w); gw.IsValid() {
		args := append(strings.Fields("route replace default"), append(nextHop(w, gw), "table", table)...)
		if w.Addressing != "pppoe" {
			s.do("ip", "", args...)
		} else if _, err := run("", "ip", args...); err != nil {
			log.Print(err) // the connection can end at any moment, and that breaks nothing else
		}
	} else {
		// "unicast", or this would remove the unreachable entry instead.
		run("", "ip", "route", "del", "unicast", "default", "table", table)
	}
	d.serviceRoutes(w, table)
}

// restore puts back what the kernel removed with the link of a WAN's card. When
// the link returns, the kernel only restores the card's own network. Without the
// path's default route no check can pass again, and the WAN would stay down for
// good. The caller holds the lock.
func (d *Daemon) restore(name string) {
	w := d.cfg.WAN(name)
	if w == nil || !d.gateway(*w).IsValid() {
		return
	}
	out, err := run("", "ip", "-4", "route", "show", "table", fmt.Sprint(1000+w.Path))
	if err != nil || hasDefault(string(out)) {
		return
	}
	var s script
	if d.routes(&s, d.cfg, *w); s.err != nil {
		return // the link is still down
	}
	log.Printf("%s: its route was gone, and is back", name)
	d.mainRoute() // it went the same way, if this WAN is the router's own way out
}

// hasDefault tells whether a table has a way out, besides its unreachable entry.
func hasDefault(table string) bool {
	return strings.HasPrefix(table, "default ") || strings.Contains(table, "\ndefault ")
}

// nextHop is how a route names the way through a WAN.
func nextHop(w config.WAN, gw netip.Addr) []string {
	if w.Addressing == "pppoe" { // only one can be at the other end
		return []string{"dev", w.Dev()}
	}
	return []string{"via", gw.String(), "dev", w.Dev(), "onlink"}
}

// connected tells whether a WAN has a gateway, or a VPN a server.
func (d *Daemon) connected(name string) bool {
	if w := d.cfg.WAN(name); w != nil {
		return d.gateway(*w).IsValid()
	}
	return d.endpoints[name].IsValid()
}

// healthy returns the WANs and VPNs that are connected and pass their checks.
func (d *Daemon) healthy() map[string]bool {
	h := map[string]bool{}
	for _, e := range d.cfg.Egress() {
		h[e.Name] = d.connected(e.Name) && !d.down[e.Name]
	}
	return h
}

// mainRoute points the router's own traffic at the best WAN.
func (d *Daemon) mainRoute() {
	var best *config.WAN
	rank := func(w *config.WAN) int {
		r := w.Tier*1000 - w.Weight
		if !d.live[w.ID()] {
			r += 1 << 20 // better a doubtful way out than none
		}
		return r
	}
	for i := range d.cfg.WANs {
		w := &d.cfg.WANs[i]
		if !w.Service() && d.gateway(*w).IsValid() && (best == nil || rank(w) < rank(best)) {
			best = w
		}
	}
	var err error
	if best == nil {
		run("", "ip", "route", "del", "unicast", "default")
	} else {
		_, err = run("", "ip", append([]string{"route", "replace", "default"}, nextHop(*best, d.gateway(*best))...)...)
	}
	if err != nil {
		log.Print(err)
	}
}

// forget drops the connections of a path, so that clients reconnect at once.
func forget(path int) {
	for _, family := range []string{"ipv4", "ipv6"} {
		run("", "conntrack", "-D", "-f", family, "--mark", fmt.Sprintf("%d/0xff", path)) // fails when there are none
	}
}

// refresh tells nftables and the main table which WANs work.
func (d *Daemon) refresh() {
	if d.cfg == nil {
		return
	}
	now := d.healthy()
	if err := nft(compile.GroupUpdate(d.cfg, now, d.carries6())); err != nil {
		log.Print(err)
		return
	}
	before := d.live
	d.live = now
	d.stamp()
	d.mainRoute()
	if !reflect.DeepEqual(before, now) {
		// Which prefixes devices should prefer follows the working WANs.
		d.sync6()
	}
	back := false
	wans := false
	for _, e := range d.cfg.Egress() {
		if before[e.Name] == now[e.Name] {
			continue
		}
		if d.cfg.WAN(e.Name) != nil {
			wans, back = true, back || now[e.Name]
		}
		log.Printf("%s is %s", e.Name, map[bool]string{true: "up", false: "down"}[now[e.Name]])
		what, up, down := "Internet connection", alerts.WANUp, alerts.WANDown
		if w := d.cfg.WAN(e.Name); w != nil && w.Service() {
			what = "Provider service"
		}
		if d.cfg.VPN(e.Name) != nil {
			what, up, down = "VPN", alerts.VPNUp, alerts.VPNDown
		}
		if now[e.Name] {
			d.news.alert("info", up, e.Name, "%s %s is up", what, e.Name)
		} else {
			d.news.alert("warning", down, e.Name, "%s %s is down", what, e.Name)
		}
		if !now[e.Name] {
			forget(e.Path)
		}
	}
	if wans {
		for _, v := range d.cfg.VPNs {
			if ep := d.endpoints[v.Name]; ep.IsValid() {
				d.setEndpoint(v, ep)
			}
		}
	}
	if back {
		// The DNS server remembers for minutes which servers did not answer.
		run("", "unbound-control", "-c", runDir+"/services/unbound.conf", "flush_infra", "all")
	}
}

// DHCP takes a report from the DHCP client. An invalid lease means it was lost.
func (d *Daemon) DHCP(dev string, l Lease) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	port := ""
	if d.cfg != nil {
		for _, w := range d.cfg.WANs {
			if w.Addressing == "dhcp" && w.Dev() == dev {
				port = w.ID()
			}
		}
	}
	if port == "" {
		return fmt.Errorf("%s is not a DHCP WAN", dev)
	}
	// dhcpcd only talks to the provider. If it also set the address, it would put
	// the provider's routes beside your networks, where they come before everything.
	if old := d.leases[port].Address; old.IsValid() && old != l.Address {
		run("", "ip", "addr", "del", old.String(), "dev", dev)
	}
	if l.Address.IsValid() {
		if _, err := run("", "ip", "addr", "replace", l.Address.String(), "broadcast", "+", "dev", dev); err != nil {
			return err
		}
	}
	return d.lease(port, l)
}

// lease stores what a WAN learned and routes accordingly. The caller holds the lock.
func (d *Daemon) lease(port string, l Lease) error {
	file := filepath.Join(runDir, "wan", port+".json")
	if l.Gateway.IsValid() {
		if d.leases[port] != l {
			delete(d.down, port) // a new connection works until checks say otherwise
		}
		d.leases[port] = l
		b, _ := json.Marshal(l)
		if _, err := writeFile(file, b); err != nil {
			return err
		}
	} else {
		delete(d.leases, port)
		os.Remove(file)
	}
	var s script
	d.routes(&s, d.cfg, *d.cfg.WAN(port))
	if w := d.cfg.WAN(port); w.Addressing != "static" {
		if err := nft(compile.AddressUpdate(d.cfg, port, d.leases[port].Address.Addr())); err != nil {
			log.Print(err) // only forwards by the public address suffer
		}
	}
	if w := d.cfg.WAN(port); w.Service() {
		if err := nft(d.learned(d.cfg)); err != nil {
			log.Print(err)
		}
	}
	if w := d.cfg.WAN(port); l.Gateway.IsValid() { // PPPoE has a new interface
		if err := extraAddresses(w.Dev(), d.cfg.Extra(w)); err != nil {
			log.Print(err)
		}
	}
	if err := d.serviceDNS(d.cfg, true); err != nil {
		log.Print(err)
	}
	d.refresh()
	return s.err
}

// addresses fills in what DHCP and PPPoE have given the WANs so far.
func (d *Daemon) addresses(c *config.Config) string {
	s := ""
	for _, w := range c.WANs {
		if w.Addressing != "static" {
			s += compile.AddressUpdate(c, w.ID(), d.leases[w.ID()].Address.Addr())
		}
	}
	return s
}

func (d *Daemon) services(c *config.Config, files map[string][]byte) error {
	// Only lists in use are fetched, so other providers never hear from this router.
	var wanted []string
	for _, l := range c.Lists {
		wanted = append(wanted, l.Presets...)
	}
	slices.Sort(wanted)
	more, err := writeFile(runDir+"/lists", []byte(strings.Join(slices.Compact(wanted), "\n")))
	if err != nil {
		return err
	}
	if more && len(wanted) > 0 {
		service("start", "thermo-lists.service")
	}
	dir := runDir + "/services/"
	go func() { // cosmetic, and slow while the router is still starting
		if now, _ := os.Hostname(); now != c.Hostname {
			if _, err := run("", "hostnamectl", "hostname", c.Hostname); err != nil {
				log.Print(err)
			}
		}
	}()
	if err := blockLists(c); err != nil {
		return err
	}
	if err := wantCountries(c); err != nil {
		return err
	}
	zones, err := d.writeZones(c) // before the DNS server, which cannot start without them
	if err != nil {
		return err
	}
	d.blocked = blockState()
	changed, err := writeFile(dir+"unbound.conf", files["unbound.conf"])
	if err != nil {
		return err
	}
	if !changed {
		d.reloadZones(zones)
	}
	if err := d.serviceDNS(c, !changed); err != nil {
		return err
	}
	verb := map[bool]string{true: "restart", false: "start"}
	if err := service(verb[changed], "thermo-dns.service"); err != nil {
		return err
	}
	if err := tvService(c, dir); err != nil {
		return err
	}
	if err := tftpService(c, d.tftpState(), time.Now()); err != nil {
		log.Printf("files for devices: %v", err) // no reason to undo a change
	}
	if changed, err = writeFile(dir+"kea.json", files["kea.json"]); err != nil {
		return err
	}
	if !compile.HasDHCP(c) {
		return service("stop", "thermo-dhcp.service")
	}
	if err := service(verb[changed], "thermo-dhcp.service"); err != nil {
		return err
	}
	return nil
}

// tvService runs the TV proxy while a WAN has TV for your networks.
func tvService(c *config.Config, dir string) error {
	w := c.TVWAN()
	if w == nil {
		os.Remove(dir + "tv.json")
		return service("stop", "thermo-tv.service")
	}
	t := tv.Config{Upstream: w.Dev()}
	for _, n := range w.TV {
		t.Downstream = append(t.Downstream, c.Network(n).Dev())
	}
	b, _ := json.Marshal(t)
	changed, err := writeFile(dir+"tv.json", b)
	if err != nil {
		return err
	}
	return service(map[bool]string{true: "restart", false: "start"}[changed], "thermo-tv.service")
}

// verify checks the result instead of trusting the commands.
func verify(c *config.Config, nics map[string]string) error {
	ls, err := links()
	if err != nil {
		return err
	}
	for _, p := range c.Ports {
		l := find(ls, p.Name)
		if nics[p.Name] == "" {
			continue
		}
		if l == nil || ((p.Role == "lan" || p.Role == "trunk") != (l.Master == "br0")) {
			return fmt.Errorf("port %s is not in the expected state", p.Name)
		}
	}
	for _, t := range c.Through {
		if l := find(ls, t.Dev()); nics[t.Port] != "" && (l == nil || l.Master != "br0") {
			return fmt.Errorf("%s is not connected to its ports", t.Name)
		}
	}
	for _, n := range c.Networks {
		if have, err := addresses(n.Dev()); err != nil || !slices.Equal(have, []netip.Prefix{n.Address}) {
			return fmt.Errorf("network %s does not have its address", n.Name)
		}
	}
	_, err = run("", "nft", "list", "chain", "inet", "thermopylae", "egress_guard")
	return err
}

// factory returns to a router without configuration: closed, all ports down.
func (d *Daemon) factory() error {
	d.stop()
	if _, err := run("", "nft", "-f", "/usr/share/thermopylae/boot.nft"); err != nil {
		return err
	}
	for _, u := range []string{"thermo-dns.service", "thermo-dhcp.service", "thermo-ra.service"} {
		service("stop", u)
	}
	d.guard.Set(nil)
	d.packages(new(config.Config))
	d.blocking(new(config.Config))
	if err := d.byCountry(new(config.Config)); err != nil {
		log.Print(err)
	}
	if err := d.watchSubnets(new(config.Config)); err != nil {
		log.Print(err)
	}
	containers(new(config.Config))
	disks(new(config.Config))
	if ls, err := links(); err == nil {
		var s script
		bridges(&s, new(config.Config), ls)
		d.wireguard(&s, new(config.Config), ls)
	}
	d.ips(new(config.Config))
	d.tailnet, d.mesh, d.zt, d.netbirdLink, d.guards, d.ids = nil, nil, nil, "", nil, nil
	for name, p := range d.state.Ports {
		stopWAN(name, p)
		run("", "ip", "link", "set", "dev", name, "nomaster")
		run("", "ip", "addr", "flush", "dev", name)
		run("", "ip", "link", "set", "dev", name, "down")
	}
	for name := range d.state.VPNs {
		run("", "ip", "link", "del", "dev", name, "type", "wireguard")
	}
	run("", "ip", "link", "del", "br0")
	run("", "ip", "route", "del", "unicast", "default")
	run("", "ip", "-6", "route", "del", "unicast", "default")
	run("", "nft", "delete", "table", "inet", "thermopylae_transition")
	os.RemoveAll(runDir + "/wan")
	os.RemoveAll(runDir + "/wan6")
	os.RemoveAll(runDir + "/dhcp")
	os.Remove(runDir + "/since.json")
	os.Remove(d.knownFile())
	d.since, d.known = map[string]time.Time{}, nil
	d.leases6, d.live6, d.nets6, d.retry6 = map[string]Lease6{}, map[string]bool{}, map[string][]netip.Prefix{}, false
	os.RemoveAll(runDir + "/services")
	os.Remove(runDir + "/applied.json")
	if d.cfg != nil {
		for _, w := range d.cfg.WANs {
			w.Queues, w.UpKbit = &config.Queues{Off: true}, 0
			d.shape(&script{}, w) // a port keeps its qdiscs
		}
	}
	d.endpoints, d.sessions, d.problems, d.shaped = map[string]netip.AddrPort{}, map[string]string{}, map[string]string{}, map[string]string{}
	d.shapeAll(&script{}, new(config.Config))
	d.cfg, d.leases, d.down, d.live = nil, map[string]Lease{}, map[string]bool{}, nil
	d.state = applied{Mode: "factory"}
	return nil
}
