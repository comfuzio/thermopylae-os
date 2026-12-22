// Package loop finds ports of the router that are connected to each other,
// for example by two cables to the same switch. In such a loop broadcasts
// circle forever, and the network drowns in them.
//
// The router sends a small frame out of each port. If it comes back on
// another port, in the same network, there is a loop, and that network is
// blocked on one of the two ports until the frames stop coming back. Only that
// network on that port: others on the same cable keep working.
//
// This is not the spanning tree protocol, on purpose. Many switches shut a port
// that sends spanning tree messages, and behind a virtual router that port is
// the whole server's.
package loop

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"slices"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/config"
)

const (
	EtherType = 0x88b5 // "local experimental", IEEE 802
	Every     = 5 * time.Second
	// Forget is how long a network stays blocked after the last frame that
	// came back: three may get lost.
	Forget = 16 * time.Second
)

var magic = []byte("thermopylae loop")

// Port is a port with the VLANs it shares with other ports. The others cannot
// be part of a loop.
type Port struct {
	Name   string
	Native int   // sent without a tag, 0 if none
	Tagged []int // sent with their tag
}

func (p Port) carries(vlan int) bool { return vlan == p.Native || slices.Contains(p.Tagged, vlan) }

// vlans are all VLANs a port carries, shared or not.
func vlans(c *config.Config, p config.Port) (native int, tagged []int) {
	if p.Role != "lan" && p.Role != "trunk" {
		return 0, nil
	}
	for _, t := range p.Tagged {
		tagged = append(tagged, c.InsideVLAN(t))
	}
	return c.InsideVLAN(p.Network), tagged
}

// Ports lists the ports that share a network with another one, in the order
// of the configuration.
func Ports(c *config.Config) []Port {
	count := map[int]int{}
	for _, p := range c.Ports {
		native, tagged := vlans(c, p)
		for _, v := range append(tagged, native) {
			count[v]++
		}
	}
	var out []Port
	for _, p := range c.Ports {
		native, tagged := vlans(c, p)
		if count[native] < 2 {
			native = 0
		}
		tagged = slices.DeleteFunc(tagged, func(v int) bool { return count[v] < 2 })
		if native != 0 || len(tagged) > 0 {
			out = append(out, Port{p.Name, native, tagged})
		}
	}
	return out
}

// ID tells this router's frames from those of others.
type ID [16]byte

// Frame builds the frame for one network of a port. It is a broadcast,
// because broadcasts are what a loop multiplies.
func Frame(id ID, mac [6]byte, port string, vlan int, tagged bool) []byte {
	b := append(bytes.Repeat([]byte{0xff}, 6), mac[:]...)
	if tagged {
		b = binary.BigEndian.AppendUint16(b, 0x8100)
		b = binary.BigEndian.AppendUint16(b, uint16(vlan))
	}
	b = binary.BigEndian.AppendUint16(b, EtherType)
	b = append(append(b, magic...), id[:]...)
	b = binary.BigEndian.AppendUint16(b, uint16(vlan))
	b = append(append(b, byte(len(port))), port...)
	return append(b, make([]byte, max(0, 64-len(b)))...)
}

// Parse reads a frame whose tag the kernel has taken off. It returns the port
// and VLAN it was sent on, if it is ours.
func Parse(id ID, b []byte) (port string, vlan int, ok bool) {
	const head = 14
	if len(b) < head || binary.BigEndian.Uint16(b[12:]) != EtherType {
		return "", 0, false
	}
	b, ok = bytes.CutPrefix(b[head:], append(slices.Clone(magic), id[:]...))
	if !ok || len(b) < 3 || len(b) < 3+int(b[2]) {
		return "", 0, false
	}
	return string(b[3 : 3+int(b[2])]), int(binary.BigEndian.Uint16(b)), true
}

// Block is a network that is blocked on a port.
type Block struct {
	Port string
	VLAN int
}

type seen struct {
	with string
	at   time.Time
}

// Guard remembers what is blocked. It is not safe for use by several
// goroutines at once.
type Guard struct {
	ports  []Port
	blocks map[Block]seen
}

// Set takes the ports of a new configuration. What no longer fits is
// forgotten, the rest stays blocked.
func (g *Guard) Set(ports []Port) {
	g.ports = ports
	for b, s := range g.blocks {
		p, with := g.port(b.Port), g.port(s.with)
		if p == nil || with == nil || !p.carries(b.VLAN) || !with.carries(b.VLAN) {
			delete(g.blocks, b)
		}
	}
}

func (g *Guard) port(name string) *Port {
	if i := g.index(name); i >= 0 {
		return &g.ports[i]
	}
	return nil
}

func (g *Guard) index(name string) int {
	return slices.IndexFunc(g.ports, func(p Port) bool { return p.Name == name })
}

// Seen takes a frame that was sent on one port and came back on another, with
// this tag (0: none). It returns what has to be blocked now, if anything.
func (g *Guard) Seen(from string, vlan int, to string, tag int, now time.Time) (Block, bool) {
	a, b := g.port(from), g.port(to)
	if a == nil || b == nil || a == b {
		return Block{}, false
	}
	if tag == 0 {
		tag = b.Native
	}
	// Two different networks on one switch are a mistake too, but no loop.
	if vlan == 0 || tag != vlan || !a.carries(vlan) || !b.carries(vlan) {
		return Block{}, false
	}
	// The port that comes first in the configuration keeps working.
	keep, block := from, to
	if g.index(from) > g.index(to) {
		keep, block = to, from
	}
	x := Block{block, vlan}
	_, known := g.blocks[x]
	if g.blocks == nil {
		g.blocks = map[Block]seen{}
	}
	g.blocks[x] = seen{keep, now}
	return x, !known
}

// Expired forgets and returns the blocks whose loop is gone.
func (g *Guard) Expired(now time.Time) []Block {
	var out []Block
	for b, s := range g.blocks {
		if now.Sub(s.at) >= Forget {
			out = append(out, b)
			delete(g.blocks, b)
		}
	}
	sortBlocks(out)
	return out
}

// Blocked lists the VLANs blocked on a port, and the port it is connected to.
func (g *Guard) Blocked(port string) (vlans []int, with string) {
	for b, s := range g.blocks {
		if b.Port == port {
			vlans = append(vlans, b.VLAN)
			if with == "" || g.index(s.with) < g.index(with) {
				with = s.with
			}
		}
	}
	slices.Sort(vlans)
	return vlans, with
}

// Has tells whether a network is blocked on a port.
func (g *Guard) Has(b Block) bool { _, ok := g.blocks[b]; return ok }

// All lists every network on every port of the bridge.
func All(c *config.Config) []Block {
	var out []Block
	for _, p := range c.Ports {
		native, tagged := vlans(c, p)
		for _, v := range append(tagged, native) {
			if v != 0 {
				out = append(out, Block{p.Name, v})
			}
		}
	}
	return out
}

func sortBlocks(b []Block) {
	slices.SortFunc(b, func(x, y Block) int { return cmp.Or(cmp.Compare(x.Port, y.Port), cmp.Compare(x.VLAN, y.VLAN)) })
}
