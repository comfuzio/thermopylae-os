package netd

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/config"
)

// wanPlan changes whenever a WAN has to be rebuilt. The login is hashed,
// because plans are stored where everyone can read them.
func wanPlan(w *config.WAN) string {
	s := fmt.Sprintf(" path=%d %s %s %s sqm=%d/%d name=%s", w.Path, w.Addressing, w.Address, w.Gateway, w.DownKbit, w.UpKbit, w.ID())
	if w.VLAN > 0 {
		s += fmt.Sprintf(" vlan=%d pbit=%d", w.VLAN, w.PBit)
	}
	if d := w.DHCP; d != nil {
		s += fmt.Sprintf(" options=%x", sha256.Sum256([]byte(d.VendorClass+"\x00"+d.ClientID)))
	}
	if w.Addressing == "pppoe" {
		s += fmt.Sprintf(" login=%x", sha256.Sum256([]byte(w.Username+"\x00"+w.Password)))
	}
	if w.IPv6 != "" {
		s += " ipv6=" + w.IPv6
	}
	return s
}

var (
	planPath    = regexp.MustCompile(` path=(\d+) `)
	planName    = regexp.MustCompile(` name=(\S+)`)
	planThrough = regexp.MustCompile(` through=\d+>(\d+)`)
)

// pppoeMTU leaves room for the PPPoE header, so that packets can have the usual size.
const pppoeMTU = 1508

// throughPlan is the same for a VLAN that passes through.
func throughPlan(t *config.Through) string {
	return fmt.Sprintf(" through=%d>%d pbit=%d", t.VLAN, t.Inside(), t.PBit)
}

// Every VLAN of a WAN port has a part of its own in the port's plan, so that a
// change of one leaves the others alone.
const partMark = " |"

// onlyVLANs compares two plans of a WAN port. ok means that nothing but whole
// VLANs changed, and gone and added are those.
func onlyVLANs(old, want string) (gone, added []string, ok bool) {
	o, w := strings.Split(old, partMark), strings.Split(want, partMark)
	if o[0] != w[0] || !strings.Contains(w[0], " wan ") || strings.Contains(old, "half-built") {
		return nil, nil, false
	}
	without := func(a, b []string) (out []string) {
		for _, x := range a {
			if !slices.Contains(b, x) {
				out = append(out, x)
			}
		}
		return out
	}
	return without(o[1:], w[1:]), without(w[1:], o[1:]), true
}

// devsOf returns the interfaces a plan, or a part of it, names.
func devsOf(plan string) (devs []string) {
	for _, m := range planPath.FindAllStringSubmatch(plan, -1) {
		devs = append(devs, config.VLANDev(m[1]), "ppp."+m[1])
	}
	for _, m := range planThrough.FindAllStringSubmatch(plan, -1) {
		devs = append(devs, "thru."+m[1])
	}
	return devs
}

// wansOf returns the names of the WANs in a plan, or in a part of it.
func wansOf(plan string) (names []string) {
	for _, m := range planName.FindAllStringSubmatch(plan, -1) {
		names = append(names, m[1])
	}
	return names
}

// stopWAN ends what ran on a port according to its old plan. It waits for the
// clients, or they might give the port its old address back.
func stopWAN(port, plan string) {
	if strings.Contains(plan, " wan ") {
		stopVLANs(plan, "thermo-wan-dhcp@"+port+".service", v6Unit(port))
	}
}

// stopVLANs ends what the parts of a plan name, and these units.
func stopVLANs(plan string, units ...string) {
	names := wansOf(plan)
	for _, name := range names {
		units = append(units, "thermo-pppoe@"+name+".service")
	}
	var vlans []string
	for _, m := range planPath.FindAllStringSubmatch(plan, -1) {
		dev := config.VLANDev(m[1])
		units, vlans = append(units, "thermo-wan-dhcp@"+dev+".service", v6Unit(dev), v6Unit("ppp."+m[1])), append(vlans, dev)
	}
	for _, m := range planThrough.FindAllStringSubmatch(plan, -1) {
		vlans = append(vlans, "thru."+m[1])
	}
	if len(units) > 0 {
		run("", "systemctl", append([]string{"stop"}, units...)...)
	}
	for _, dev := range vlans {
		run("", "ip", "link", "del", "dev", dev, "type", "vlan") // may not exist
	}
	for _, name := range names {
		os.Remove(filepath.Join(runDir, "wan", name+".json"))
		os.Remove(filepath.Join(runDir, "ppp", name))
	}
}

// addVLANs builds the new parts of a WAN port that stays as it is.
func (d *Daemon) addVLANs(s *script, c *config.Config, port string, added []string) {
	b, err := os.ReadFile("/sys/class/net/" + port + "/mtu")
	mtu := 0
	if err == nil {
		mtu, err = strconv.Atoi(strings.TrimSpace(string(b)))
	}
	if err != nil {
		s.err = errors.Join(s.err, err)
		return
	}
	for _, w := range c.WANsOn(port) {
		if w.VLAN > 0 && slices.Contains(added, wanPlan(&w)) {
			d.startWAN(s, w, mtu)
		}
	}
	for _, t := range c.Through {
		if t.Port == port && slices.Contains(added, throughPlan(&t)) {
			through(s, t, mtu)
		}
	}
}

// startWANs builds every way out on a port that is down and empty.
func (d *Daemon) startWANs(s *script, c *config.Config, p config.Port, mtu int) {
	s.do("ip", "link set up dev", p.Name)
	wans := c.WANsOn(p.Name)
	// Few network cards look into PPPoE packets, so all of them arrive on one
	// core. Let the kernel look and spread the work.
	spread(p.Name, slices.ContainsFunc(wans, isPPPoE))
	for _, w := range wans {
		d.startWAN(s, w, mtu)
	}
	for _, t := range c.Through {
		if t.Port == p.Name {
			through(s, t, mtu)
		}
	}
}

func isPPPoE(w config.WAN) bool { return w.Addressing == "pppoe" }

// tagged adds an interface for one VLAN of a port. The room a port has for the
// PPPoE header is not for the others.
func tagged(s *script, port, dev string, vlan, pbit, mtu int) {
	args := []string{port, "name", dev, "mtu", fmt.Sprint(mtu), "type", "vlan", "id", fmt.Sprint(vlan)}
	if pbit > 0 {
		// Whatever priority a packet has here, the provider sees this one.
		args = append(args, "egress-qos-map")
		for i := range 16 {
			args = append(args, fmt.Sprintf("%d:%d", i, pbit))
		}
	}
	s.do("ip", "link add link", args...)
}

func usual(mtu int) int {
	if mtu == pppoeMTU {
		return 1500
	}
	return mtu
}

func (d *Daemon) startWAN(s *script, w config.WAN, mtu int) {
	base := w.Base()
	if w.VLAN > 0 {
		m := mtu
		if !isPPPoE(w) {
			m = usual(mtu)
		}
		tagged(s, w.Port, base, w.VLAN, w.PBit, m)
		s.do("ip", "link set up dev", base)
	}
	switch w.Addressing {
	case "static":
		s.do("ip", "addr add", w.Address.String(), "dev", base)
		shape(s, w)
	case "dhcp":
		shape(s, w)
		if s.err == nil {
			s.err = writeSecret(filepath.Join(runDir, "dhcp", base+".conf"), dhcpOptions(w))
		}
		if s.err == nil {
			s.err = service("restart", "thermo-wan-dhcp@"+base+".service")
		}
	case "pppoe": // its queues and IPv6 are set up once the connection exists
		if s.err == nil {
			s.err = writeSecret(filepath.Join(runDir, "ppp", w.ID()), pppOptions(w, min(mtu-8, 1500)))
		}
		if s.err == nil {
			s.err = service("restart", "thermo-pppoe@"+w.ID()+".service")
		}
		return
	}
	if s.err == nil {
		s.err = startIPv6(w)
	}
}

// through connects a VLAN of the provider with the ports that carry it. It has a
// VLAN of its own on the bridge, without the router: nothing gets from there to
// your networks or back.
func through(s *script, t config.Through, mtu int) {
	dev, vid := t.Dev(), fmt.Sprint(t.Inside())
	tagged(s, t.Port, dev, t.VLAN, t.PBit, usual(mtu))
	s.do("ip", "link set dev", dev, "addrgenmode", "none") // the router itself says nothing there
	s.do("ip", "link set dev", dev, "master", "br0")
	s.do("bridge", "vlan add dev", dev, "vid", vid, "pvid", "untagged")
	// Switches talk to each other at these addresses. The provider's and yours must
	// not: a provider may turn the line off when it hears another switch.
	s.do("tc", "qdisc add dev", dev, "clsact")
	for _, way := range []string{"ingress", "egress"} {
		s.do("tc", "filter add dev", dev, way, "protocol", "all", "flower", "dst_mac", "01:80:c2:00:00:00/ff:ff:ff:ff:ff:f0", "action", "drop")
	}
	s.do("ip", "link set up dev", dev)
}

// shape sets up the smart queues of a WAN.
func shape(s *script, w config.WAN) {
	if w.UpKbit == 0 {
		return
	}
	dev, ifb := w.Dev(), fmt.Sprintf("ifb%d", w.Path)
	var size []string
	if w.Addressing == "pppoe" {
		size = []string{"overhead", "22"} // the Ethernet and PPPoE headers, which are not visible here
	}
	run("", "ip", "link", "add", ifb, "type", "ifb") // may be there already
	s.do("ip", "link set up dev", ifb)
	s.do("tc", "qdisc replace dev", append([]string{dev, "root", "cake", "bandwidth", fmt.Sprintf("%dkbit", w.UpKbit*95/100), "diffserv4", "dual-srchost", "nat"}, size...)...)
	run("", "tc", "qdisc", "del", "dev", dev, "clsact") // left from before a restart of this daemon
	s.do("tc", "qdisc add dev", dev, "clsact")
	s.do("tc", "filter add dev", dev, "ingress", "matchall", "action", "mirred", "egress", "redirect", "dev", ifb)
	s.do("tc", "qdisc replace dev", append([]string{ifb, "root", "cake", "bandwidth", fmt.Sprintf("%dkbit", w.DownKbit*95/100), "besteffort", "dual-dsthost", "nat", "ingress"}, size...)...)
}

// spread lets every core receive packets of a port, or only the one its network
// card chose.
func spread(port string, on bool) {
	mask := "0"
	if on && runtime.NumCPU() > 1 {
		mask = cpuMask(runtime.NumCPU())
	}
	queues, _ := filepath.Glob("/sys/class/net/" + port + "/queues/rx-*/rps_cpus")
	for _, q := range queues {
		if err := os.WriteFile(q, []byte(mask), 0); err != nil && on {
			log.Printf("%s: all packets stay on one core: %v", port, err)
			return
		}
	}
}

// cpuMask has one bit per core, in groups of 32 as the kernel wants them.
func cpuMask(n int) string {
	var groups []string
	for ; n > 0; n -= 32 {
		groups = append([]string{fmt.Sprintf("%x", uint32(1<<min(n, 32)-1))}, groups...)
	}
	for i := range groups[1:] {
		groups[i+1] = fmt.Sprintf("%08s", groups[i+1])
	}
	return strings.Join(groups, ",")
}

var idBytes = regexp.MustCompile(`^([0-9A-Fa-f]{2}:)+[0-9A-Fa-f]{2}$`)

// dhcpOptions is the file dhcpcd reads. The client ID can be a login.
func dhcpOptions(w config.WAN) string {
	s := `# Generated by thermopylae-os.
# dhcpcd only talks to the provider. Address, routes and DNS belong to thermo-netd.
noconfigure
nogateway
noipv4ll
option routers, subnet_mask, broadcast_address, domain_name_servers
option classless_static_routes, ms_classless_static_routes
script /usr/libexec/thermopylae/dhcp-event
`
	quote := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	if d := w.DHCP; d != nil {
		if d.VendorClass != "" {
			s += `vendorclassid "` + quote.Replace(d.VendorClass) + "\"\n"
		}
		if d.ClientID != "" {
			id := `"` + quote.Replace(d.ClientID) + `"`
			if idBytes.MatchString(d.ClientID) {
				id = d.ClientID // without quotes dhcpcd reads bytes
			}
			s += "clientid " + id + "\n"
		}
	}
	return s
}

// pppOptions is the file pppd reads. It contains the password.
func pppOptions(w config.WAN, mtu int) string {
	quote := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	return fmt.Sprintf(`# Generated by thermopylae-os.
plugin pppoe.so
nic-%s
ifname %s
ipparam %s
user "%s"
password "%s"
mtu %d
mru %d
pppoe-padi-timeout 2
lcp-echo-interval 5
lcp-echo-failure 4
ip-up-script /usr/libexec/thermopylae/ppp-event
ip-down-script /usr/libexec/thermopylae/ppp-event
noauth
noipdefault
nodefaultroute
%s
nodetach
nolog
noaccomp
nopcomp
novj
noccp
`, w.Base(), w.Dev(), w.ID(), quote.Replace(w.Username), quote.Replace(w.Password), mtu, mtu, ipv6cp(w))
}

// ipv6cp gives a PPPoE connection its IPv6 link. Addresses and the prefix come
// afterwards, from the IPv6 client on the ppp interface.
func ipv6cp(w config.WAN) string {
	if w.IPv6 == config.IPv6Auto {
		return "+ipv6"
	}
	return "noipv6"
}

// writeSecret replaces a file that only root may read.
func writeSecret(path, data string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".new"
	os.Remove(tmp) // an old one could have other permissions
	if err := os.WriteFile(tmp, []byte(data), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// canPPPoE tells whether this edition of the router has what PPPoE needs.
func canPPPoE(c *config.Config) error {
	for _, w := range c.WANs {
		if w.Addressing != "pppoe" {
			continue
		}
		if _, err := exec.LookPath("pppd"); err != nil {
			return errors.New("WAN " + w.ID() + ": PPPoE is not available in the container edition")
		}
	}
	return nil
}

// session reads the addresses of a PPPoE connection from the kernel.
func session(dev string) Lease {
	out, err := run("", "ip", "-4", "-j", "addr", "show", "dev", dev)
	if err != nil {
		return Lease{} // not connected
	}
	var l []struct {
		Info []struct {
			Local string `json:"local"`
			Peer  string `json:"address"`
		} `json:"addr_info"`
	}
	if json.Unmarshal(out, &l) != nil {
		return Lease{}
	}
	for _, x := range l {
		for _, a := range x.Info {
			local, err1 := netip.ParseAddr(a.Local)
			peer, err2 := netip.ParseAddr(a.Peer)
			if err1 == nil && err2 == nil {
				return Lease{Address: netip.PrefixFrom(local, 32), Gateway: peer}
			}
		}
	}
	return Lease{}
}

// index changes whenever an interface is created again.
func index(dev string) string {
	b, _ := os.ReadFile("/sys/class/net/" + dev + "/ifindex")
	return strings.TrimSpace(string(b))
}

// PPP looks at a PPPoE connection after it came up or ended. Exit is how pppd
// ended, or empty.
func (d *Daemon) PPP(port, exit string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.cfg == nil || d.cfg.WAN(port) == nil || d.cfg.WAN(port).Addressing != "pppoe" {
		return fmt.Errorf("%s is not a PPPoE WAN", port)
	}
	return d.ppp(*d.cfg.WAN(port), exit)
}

// ppp brings us in line with the kernel. Events can arrive late or get lost, so
// they are only a reason to look. The caller holds the lock.
func (d *Daemon) ppp(w config.WAN, exit string) error {
	l, now := session(w.Dev()), index(w.Dev())
	if !l.Gateway.IsValid() {
		now = ""
	}
	if text := pppProblem(exit); now == "" && text != "" && d.problems[w.ID()] != text {
		d.problems[w.ID()] = text
		d.news.add("warning", "Internet connection %s: %s", w.ID(), text)
	}
	if d.leases[w.ID()] == l && d.sessions[w.ID()] == now {
		return nil
	}
	if d.sessions[w.ID()] != now {
		d.sessions[w.ID()] = now
		delete(d.down, w.ID()) // a new connection works until checks say otherwise
		if w.IPv6 == config.IPv6Auto {
			// A new connection: what the last one learned is gone, and a new client starts.
			d.storeLease6(w.ID(), d.leases6[w.ID()].update(Event6{What: "down"}, time.Now()))
			if now == "" {
				service("stop", v6Unit(v6Dev(w)))
			} else if err := startIPv6(w); err != nil {
				log.Print(err)
			}
			d.sync6()
		}
	}
	if now != "" {
		delete(d.problems, w.ID())
		var s script
		if shape(&s, w); s.err != nil {
			log.Print(s.err)
		}
	}
	return d.lease(w.ID(), l)
}

// pppProblem explains the exit status of pppd.
func pppProblem(exit string) string {
	switch exit {
	case "", "0", "5", "TERM": // nothing wrong, or we stopped it
		return ""
	case "19":
		return "the provider refused the user name or password"
	case "15":
		return "the provider stopped answering"
	}
	return "the provider does not answer"
}
