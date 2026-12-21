// Package tv brings a provider's TV streams (IPv4 multicast) to devices in your
// own networks: an IGMP proxy as in RFC 4605. It asks the provider for the
// channels your devices ask for, and the kernel's multicast routing forwards
// each stream only to the networks that want it. Bridges then send it only to
// the ports where someone listens.
package tv

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/netip"
	"os"
	"os/signal"
	"slices"
	"sort"
	"sync"
	"syscall"
	"time"
)

// Config is what thermo-netd writes to /run/thermopylae/services/tv.json.
type Config struct {
	Upstream   string   `json:"upstream"`   // the provider's interface, such as isp.3
	Downstream []string `json:"downstream"` // your networks, such as br0.10
}

const (
	queryInterval  = 125 * time.Second
	responseTime   = 10 * time.Second
	membership     = 2*queryInterval + responseTime // RFC 3376, robustness 2
	lastMember     = time.Second                    // between the queries after a leave
	idleSources    = 5 * time.Minute                // a blocked stream is looked at again after this
	maxSources     = 4096
	maxGroups      = 1024
	mrtInit        = 200
	mrtDone        = 201
	mrtAddVIF      = 202
	mrtAddMFC      = 204
	mrtDelMFC      = 205
	vifUseIfindex  = 0x8
	igmpmsgNocache = 1
)

// Never asked for upstream: link-local groups, and SSDP, which only finds devices nearby.
func proxied(g netip.Addr) bool {
	return g.Is4() && g.IsMulticast() && !g.IsLinkLocalMulticast() && g != netip.MustParseAddr("239.255.255.250")
}

type source struct{ src, grp netip.Addr }

type entry struct {
	parent int
	since  time.Time
}

// Proxy is one upstream and its downstream networks.
type Proxy struct {
	mu      sync.Mutex
	cfg     Config
	mrt     int // the multicast routing socket, raw IGMP
	join    int // a UDP socket whose memberships the provider hears about
	vifs    []vif
	members map[netip.Addr]map[int]time.Time // group -> downstream vif -> until
	joined  map[netip.Addr]bool
	routes  map[source]entry
	now     func() time.Time
}

type vif struct {
	name  string
	index int // the interface's
	addr  netip.Addr
}

// Load reads the configuration.
func Load(path string) (Config, error) {
	var c Config
	b, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(b, &c)
	}
	if err == nil && (c.Upstream == "" || len(c.Downstream) == 0 || len(c.Downstream) > 30) {
		err = errors.New("tv: needs one upstream and 1 to 30 downstream interfaces")
	}
	return c, err
}

// Run proxies until an interface is replaced or an error happens; systemd then
// starts it again. It waits for the provider's interface, which comes and goes
// with the connection.
func Run(c Config) error {
	p := &Proxy{cfg: c, members: map[netip.Addr]map[int]time.Time{}, joined: map[netip.Addr]bool{}, routes: map[source]entry{}, now: time.Now}
	for waited := 0; ; waited++ {
		if _, err := net.InterfaceByName(c.Upstream); err == nil {
			break
		}
		if waited == 0 {
			log.Printf("tv: waiting for %s", c.Upstream)
		}
		time.Sleep(2 * time.Second)
	}
	if err := p.open(); err != nil {
		return err
	}
	defer p.close()
	log.Printf("TV from %s to %v", c.Upstream, c.Downstream)
	packets := make(chan []byte, 256)
	errs := make(chan error, 1)
	go p.read(packets, errs)
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, syscall.SIGINT)
	p.queryAll(netip.Addr{}) // learn at once who listens; then twice more early (startup queries)
	startup := []time.Duration{queryInterval / 4, queryInterval / 4}
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	next := p.now().Add(startup[0])
	for {
		select {
		case err := <-errs:
			return err
		case <-stop:
			return nil
		case b := <-packets:
			p.handle(b)
		case <-tick.C:
			if err := p.same(); err != nil {
				return err
			}
			if p.now().After(next) {
				p.queryAll(netip.Addr{})
				startup = startup[min(1, len(startup)):]
				next = p.now().Add(queryInterval)
				if len(startup) > 0 {
					next = p.now().Add(startup[0])
				}
			}
			p.expire()
			p.status()
		}
	}
}

func (p *Proxy) open() (err error) {
	if p.mrt, err = syscall.Socket(syscall.AF_INET, syscall.SOCK_RAW, syscall.IPPROTO_IGMP); err != nil {
		return err
	}
	if err = syscall.SetsockoptInt(p.mrt, syscall.IPPROTO_IP, mrtInit, 1); err != nil {
		return fmt.Errorf("tv: multicast routing: %w (does another program route multicast?)", err)
	}
	syscall.SetsockoptInt(p.mrt, syscall.IPPROTO_IP, syscall.IP_PKTINFO, 1)
	syscall.SetsockoptInt(p.mrt, syscall.IPPROTO_IP, syscall.IP_MULTICAST_TTL, 1)
	syscall.SetsockoptInt(p.mrt, syscall.IPPROTO_IP, syscall.IP_MULTICAST_LOOP, 0)
	// Router Alert, which IGMP messages carry (RFC 2113).
	if err = syscall.SetsockoptString(p.mrt, syscall.IPPROTO_IP, syscall.IP_OPTIONS, "\x94\x04\x00\x00"); err != nil {
		return err
	}
	if p.join, err = syscall.Socket(syscall.AF_INET, syscall.SOCK_DGRAM, 0); err != nil {
		return err
	}
	for i, name := range append([]string{p.cfg.Upstream}, p.cfg.Downstream...) {
		ifi, err := net.InterfaceByName(name)
		if err != nil {
			if i == 0 {
				return fmt.Errorf("tv: %s is not there (yet)", name)
			}
			log.Printf("tv: %s is not there, skipped", name)
			continue
		}
		v := vif{name: name, index: ifi.Index, addr: address(ifi)}
		// struct vifctl: vifi, flags, threshold, rate limit, ifindex, remote address
		var b [16]byte
		binary.NativeEndian.PutUint16(b[0:], uint16(len(p.vifs)))
		b[2], b[3] = vifUseIfindex, 1
		binary.NativeEndian.PutUint32(b[8:], uint32(ifi.Index))
		if err := syscall.SetsockoptString(p.mrt, syscall.IPPROTO_IP, mrtAddVIF, string(b[:])); err != nil {
			return fmt.Errorf("tv: %s: %w", name, err)
		}
		if i > 0 {
			// Reports of IGMPv3 go to 224.0.0.22 and leaves of v2 to 224.0.0.2:
			// the kernel hands them over only on interfaces that joined these.
			for _, g := range []string{"224.0.0.2", "224.0.0.22"} {
				var m [12]byte
				copy(m[0:4], netip.MustParseAddr(g).AsSlice())
				binary.NativeEndian.PutUint32(m[8:], uint32(ifi.Index))
				if err := syscall.SetsockoptString(p.join, syscall.IPPROTO_IP, syscall.IP_ADD_MEMBERSHIP, string(m[:])); err != nil {
					return fmt.Errorf("tv: %s: join %s: %w", name, g, err)
				}
			}
		}
		p.vifs = append(p.vifs, v)
	}
	return nil
}

// same tells whether the interfaces are still the ones the kernel routes with.
func (p *Proxy) same() error {
	for _, v := range p.vifs {
		if ifi, err := net.InterfaceByName(v.name); err != nil || ifi.Index != v.index {
			return fmt.Errorf("tv: %s was replaced, starting again", v.name)
		}
	}
	return nil
}

func (p *Proxy) close() {
	syscall.SetsockoptInt(p.mrt, syscall.IPPROTO_IP, mrtDone, 1) // the kernel forgets every route
	syscall.Close(p.mrt)
	syscall.Close(p.join)
	os.Remove(StatusFile)
}

func address(ifi *net.Interface) netip.Addr {
	as, _ := ifi.Addrs()
	for _, a := range as {
		if n, ok := a.(*net.IPNet); ok {
			if x, ok := netip.AddrFromSlice(n.IP.To4()); ok && n.IP.To4() != nil {
				return x
			}
		}
	}
	return netip.Addr{}
}

func (p *Proxy) read(out chan<- []byte, errs chan<- error) {
	buf, oob := make([]byte, 65536), make([]byte, 256)
	for {
		n, oobn, _, _, err := syscall.Recvmsg(p.mrt, buf, oob, 0)
		if err != nil {
			if err == syscall.EINTR {
				continue
			}
			errs <- err
			return
		}
		ifindex := 0
		if msgs, err := syscall.ParseSocketControlMessage(oob[:oobn]); err == nil {
			for _, m := range msgs {
				if m.Header.Level == syscall.IPPROTO_IP && m.Header.Type == syscall.IP_PKTINFO && len(m.Data) >= 4 {
					ifindex = int(binary.NativeEndian.Uint32(m.Data))
				}
			}
		}
		b := make([]byte, 4+n)
		binary.NativeEndian.PutUint32(b, uint32(ifindex))
		copy(b[4:], buf[:n])
		out <- b
	}
}

func (p *Proxy) vifOf(ifindex int) int {
	for i, v := range p.vifs {
		if v.index == ifindex {
			return i
		}
	}
	return -1
}

func (p *Proxy) handle(b []byte) {
	p.mu.Lock()
	defer p.mu.Unlock()
	ifindex, pkt := int(binary.NativeEndian.Uint32(b)), b[4:]
	if len(pkt) < 20 {
		return
	}
	// The kernel's messages look like an IP header with protocol 0.
	if pkt[9] == 0 && len(pkt) >= 20 {
		if pkt[8] == igmpmsgNocache {
			src, _ := netip.AddrFromSlice(pkt[12:16])
			grp, _ := netip.AddrFromSlice(pkt[16:20])
			p.unknown(int(pkt[10]), src, grp)
		}
		return
	}
	hl := int(pkt[0]&15) * 4
	if pkt[0]>>4 != 4 || hl < 20 || len(pkt) < hl+8 || pkt[9] != syscall.IPPROTO_IGMP {
		return
	}
	v := p.vifOf(ifindex)
	if v <= 0 { // reports from the provider's side are not ours to follow
		return
	}
	from, _ := netip.AddrFromSlice(pkt[12:16])
	if from == p.vifs[v].addr {
		return // our own query, looped back
	}
	m := pkt[hl:]
	switch m[0] {
	case 0x12, 0x16: // v1 and v2 report
		g, _ := netip.AddrFromSlice(m[4:8])
		p.report(v, g, true)
	case 0x17: // v2 leave
		g, _ := netip.AddrFromSlice(m[4:8])
		p.report(v, g, false)
	case 0x22: // v3 report: group records
		n, r := int(binary.BigEndian.Uint16(m[6:8])), m[8:]
		for ; n > 0 && len(r) >= 8; n-- {
			kind, aux, srcs := r[0], int(r[1])*4, int(binary.BigEndian.Uint16(r[2:4]))
			g, _ := netip.AddrFromSlice(r[4:8])
			size := 8 + 4*srcs + aux
			if len(r) < size {
				return
			}
			// Sources are not told apart: a stream comes from one source.
			// Exclude {} and any include with sources mean "I want it",
			// include {} means "I leave".
			switch {
			case kind == 2 || kind == 4: // MODE_IS_EXCLUDE, CHANGE_TO_EXCLUDE
				p.report(v, g, true)
			case (kind == 1 || kind == 3 || kind == 5) && srcs > 0: // include, allow
				p.report(v, g, true)
			case kind == 3 && srcs == 0: // CHANGE_TO_INCLUDE {}: leaves
				p.report(v, g, false)
			}
			r = r[size:]
		}
	}
}

// report records that a network wants a group, or no longer does.
func (p *Proxy) report(v int, g netip.Addr, wants bool) {
	if !proxied(g) {
		return
	}
	m := p.members[g]
	if wants {
		if m == nil {
			if len(p.members) >= maxGroups {
				return
			}
			m = map[int]time.Time{}
			p.members[g] = m
		}
		_, had := m[v]
		m[v] = p.now().Add(membership)
		if !had {
			p.changed(g)
		}
		return
	}
	if _, ok := m[v]; ok {
		// Somebody else in that network may still watch: ask, and wait a little.
		m[v] = p.now().Add(2*lastMember + 100*time.Millisecond)
		go func() {
			for range 2 {
				p.query(v, g)
				time.Sleep(lastMember)
			}
		}()
	}
}

func (p *Proxy) expire() {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	for g, m := range p.members {
		gone := false
		for v, until := range m {
			if now.After(until) {
				delete(m, v)
				gone = true
			}
		}
		if len(m) == 0 {
			delete(p.members, g)
		}
		if gone {
			p.changed(g)
		}
	}
	for s, e := range p.routes {
		if len(p.members[s.grp]) == 0 && now.Sub(e.since) > idleSources {
			p.drop(s)
		}
	}
}

// changed brings the provider and the kernel in line with who wants g.
func (p *Proxy) changed(g netip.Addr) {
	want := len(p.members[g]) > 0
	if want != p.joined[g] {
		// struct ip_mreqn: group, local address, interface
		var b [12]byte
		copy(b[0:4], g.AsSlice())
		binary.NativeEndian.PutUint32(b[8:], uint32(p.vifs[0].index))
		opt := map[bool]int{true: syscall.IP_ADD_MEMBERSHIP, false: syscall.IP_DROP_MEMBERSHIP}[want]
		if err := syscall.SetsockoptString(p.join, syscall.IPPROTO_IP, opt, string(b[:])); err != nil {
			log.Printf("tv: %s %s: %v", map[bool]string{true: "join", false: "leave"}[want], g, err)
		} else if want {
			p.joined[g] = true
		} else {
			delete(p.joined, g)
		}
	}
	for s := range p.routes {
		if s.grp != g {
			continue
		}
		if want {
			p.route(s, 0)
		} else {
			p.drop(s)
		}
	}
}

// unknown is the kernel asking what to do with a stream it has no route for.
func (p *Proxy) unknown(parent int, src, grp netip.Addr) {
	if parent < 0 || parent >= len(p.vifs) {
		return
	}
	s := source{src, grp}
	if len(p.routes) >= maxSources {
		return
	}
	// From your own networks, or a group nobody wants: a route to nowhere, so
	// that the kernel does not ask again for every packet.
	if parent != 0 || len(p.members[grp]) == 0 || !proxied(grp) {
		p.routes[s] = entry{parent, p.now()}
		p.set(s, parent, nil)
		return
	}
	p.route(s, parent)
}

func (p *Proxy) route(s source, parent int) {
	if e, ok := p.routes[s]; ok {
		parent = e.parent
	}
	p.routes[s] = entry{parent, p.now()}
	var to []int
	if parent == 0 {
		for v := range p.members[s.grp] {
			to = append(to, v)
		}
	}
	p.set(s, parent, to)
}

func (p *Proxy) drop(s source) {
	delete(p.routes, s)
	b := mfc(s, 0, nil)
	syscall.SetsockoptString(p.mrt, syscall.IPPROTO_IP, mrtDelMFC, string(b))
}

func (p *Proxy) set(s source, parent int, to []int) {
	if err := syscall.SetsockoptString(p.mrt, syscall.IPPROTO_IP, mrtAddMFC, string(mfc(s, parent, to))); err != nil {
		log.Printf("tv: route %s from %s: %v", s.grp, s.src, err)
	}
}

// mfc is a struct mfcctl: origin, group, parent, a TTL threshold per vif, counters.
func mfc(s source, parent int, to []int) []byte {
	b := make([]byte, 60)
	copy(b[0:4], s.src.AsSlice())
	copy(b[4:8], s.grp.AsSlice())
	binary.NativeEndian.PutUint16(b[8:], uint16(parent))
	for _, v := range to {
		b[10+v] = 1
	}
	return b
}

// query asks a network who listens: to everything if g is not valid, otherwise to one group.
func (p *Proxy) queryAll(g netip.Addr) {
	for v := 1; v < len(p.vifs); v++ {
		p.query(v, g)
	}
}

func (p *Proxy) query(v int, g netip.Addr) {
	// IGMPv3 query (RFC 3376 4.1): type, max response code, checksum, group,
	// flags (QRV 2), QQIC, no sources. v2 hosts read the first eight bytes.
	m := make([]byte, 12)
	m[0], m[1] = 0x11, byte(responseTime/(100*time.Millisecond))
	dst := netip.MustParseAddr("224.0.0.1")
	if g.IsValid() {
		m[1] = byte(lastMember / (100 * time.Millisecond))
		copy(m[4:8], g.AsSlice())
		dst = g
	}
	m[8], m[9] = 2, byte(queryInterval/time.Second)
	binary.BigEndian.PutUint16(m[2:], checksum(m))
	var mreq [12]byte
	binary.NativeEndian.PutUint32(mreq[8:], uint32(p.vifs[v].index))
	if err := syscall.SetsockoptString(p.mrt, syscall.IPPROTO_IP, syscall.IP_MULTICAST_IF, string(mreq[:])); err != nil {
		return
	}
	to := &syscall.SockaddrInet4{Addr: dst.As4()}
	if err := syscall.Sendto(p.mrt, m, 0, to); err != nil {
		log.Printf("tv: query on %s: %v", p.vifs[v].name, err)
	}
}

func checksum(b []byte) uint16 {
	var s uint32
	for i := 0; i+1 < len(b); i += 2 {
		s += uint32(b[i])<<8 | uint32(b[i+1])
	}
	for s > 0xffff {
		s = s&0xffff + s>>16
	}
	return ^uint16(s)
}

// StatusFile is what `thermo tv` shows.
const StatusFile = "/run/thermopylae/tv.json"

// Status is which groups each network watches, and which streams come in.
type Status struct {
	Upstream string              `json:"upstream"`
	Groups   map[string][]string `json:"groups"`  // group -> networks
	Streams  []string            `json:"streams"` // "group from source"
}

func (p *Proxy) status() {
	p.mu.Lock()
	s := Status{Upstream: p.cfg.Upstream, Groups: map[string][]string{}, Streams: []string{}}
	for g, m := range p.members {
		for v := range m {
			s.Groups[g.String()] = append(s.Groups[g.String()], p.vifs[v].name)
		}
		slices.Sort(s.Groups[g.String()])
	}
	for r, e := range p.routes {
		if e.parent == 0 && len(p.members[r.grp]) > 0 {
			s.Streams = append(s.Streams, r.grp.String()+" from "+r.src.String())
		}
	}
	p.mu.Unlock()
	sort.Strings(s.Streams)
	b, _ := json.Marshal(s)
	os.WriteFile(StatusFile+".new", b, 0o644)
	os.Rename(StatusFile+".new", StatusFile)
}
