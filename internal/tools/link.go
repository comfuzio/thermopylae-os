package tools

import (
	"cmp"
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Device is an address that answered in a network.
type Device struct {
	Address string   `json:"address"`
	MACs    []string `json:"macs"`          // more than one: several devices use the address
	Own     bool     `json:"own,omitempty"` // it is the router's own address
}

const largest = 1024 // addresses

func htons(v uint16) uint16 { return binary.NativeEndian.Uint16(binary.BigEndian.AppendUint16(nil, v)) }

// listen opens a raw socket on an interface. Reading gives up twice a second.
func listen(index int, protocol uint16) (int, error) {
	fd, err := syscall.Socket(syscall.AF_PACKET, syscall.SOCK_RAW|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		return 0, err
	}
	err = errors.Join(syscall.SetsockoptTimeval(fd, syscall.SOL_SOCKET, syscall.SO_RCVTIMEO, &syscall.Timeval{Usec: 500000}),
		syscall.Bind(fd, &syscall.SockaddrLinklayer{Protocol: htons(protocol), Ifindex: index}))
	if err != nil {
		syscall.Close(fd)
		return 0, err
	}
	return fd, nil
}

// arpAsk asks who has an address. from is empty where that is not to be told.
func arpAsk(mac net.HardwareAddr, from, who netip.Addr) []byte {
	b := slices.Repeat([]byte{0xff}, 6)
	b = append(append(b, mac...), 8, 6, 0, 1, 8, 0, 6, 4, 0, 1)
	b = append(append(b, mac...), from.AsSlice()...)
	b = append(append(b, 0, 0, 0, 0, 0, 0), who.AsSlice()...)
	return append(b, make([]byte, 60-len(b))...)
}

// arpFrom reads who sent an ARP frame.
func arpFrom(b []byte) (netip.Addr, string, bool) {
	if len(b) < 42 || !slices.Equal(b[12:20], []byte{8, 6, 0, 1, 8, 0, 6, 4}) {
		return netip.Addr{}, "", false
	}
	a := netip.AddrFrom4([4]byte(b[28:32]))
	return a, net.HardwareAddr(b[22:28]).String(), !a.IsUnspecified()
}

type found map[netip.Addr][]string

func (f found) add(a netip.Addr, mac string) {
	if !slices.Contains(f[a], mac) && len(f[a]) < 8 {
		f[a] = append(f[a], mac)
	}
}

// devices lists them in order. The router is only there if someone else uses
// its address too.
func (f found) devices(own netip.Addr) []Device {
	out := []Device{}
	for a, m := range f {
		out = append(out, Device{a.String(), slices.Sorted(slices.Values(m)), a == own})
	}
	slices.SortFunc(out, func(a, b Device) int {
		return cmp.Or(cmp.Compare(len(b.MACs), len(a.MACs)), netip.MustParseAddr(a.Address).Compare(netip.MustParseAddr(b.Address)))
	})
	return out
}

// scan asks for every address of a network.
func (j *job) scan(ctx context.Context, q *Request) error {
	net4, own := q.Net.Masked(), q.Net.Addr()
	if !own.Is4() || 1<<(32-net4.Bits()) > largest {
		return fmt.Errorf("only networks of up to %d addresses can be searched", largest)
	}
	i, err := net.InterfaceByName(q.Dev)
	if err != nil {
		return err
	}
	fd, err := listen(i.Index, syscall.ETH_P_ARP)
	if err != nil {
		return err
	}
	j.set(func(r *Result) { r.Devices = []Device{} })
	stop := make(chan struct{})
	var reading sync.WaitGroup
	reading.Go(func() {
		defer syscall.Close(fd)
		all, b := found{}, make([]byte, 2048)
		for {
			select {
			case <-stop:
				return
			default:
			}
			n, _, err := syscall.Recvfrom(fd, b, 0)
			if err != nil {
				continue // nothing for a while
			}
			if a, mac, ok := arpFrom(b[:n]); ok && net4.Contains(a) && mac != i.HardwareAddr.String() {
				all.add(a, mac)
				j.set(func(r *Result) { r.Devices = all.devices(own) })
			}
		}
	})
	defer func() { close(stop); reading.Wait() }()
	to := &syscall.SockaddrLinklayer{Protocol: htons(syscall.ETH_P_ARP), Ifindex: i.Index, Halen: 6, Addr: [8]byte{255, 255, 255, 255, 255, 255}}
	for range 2 {
		for a := net4.Addr(); net4.Contains(a) && ctx.Err() == nil; a = a.Next() {
			from := own
			if a == own { // a question that no device takes for an announcement
				from = netip.IPv4Unspecified()
			}
			if err := syscall.Sendto(fd, arpAsk(i.HardwareAddr, from, a), 0, to); err != nil && !errors.Is(err, syscall.ENOBUFS) {
				return err
			}
			time.Sleep(2 * time.Millisecond)
		}
		select {
		case <-ctx.Done():
		case <-time.After(1500 * time.Millisecond):
		}
	}
	return nil
}

// Neighbour is a switch, access point or other device that says what it is.
type Neighbour struct {
	Port     string `json:"port"`     // of this router
	Protocol string `json:"protocol"` // LLDP or CDP
	Name     string `json:"name"`
	About    string `json:"about,omitempty"`
	Remote   string `json:"remote,omitempty"` // its port
	Address  string `json:"address,omitempty"`
	id       string
}

const wait = 65 * time.Second // LLDP comes every 30 seconds, CDP every 60

func (j *job) neighbours(ctx context.Context, q *Request) error {
	ctx, end := context.WithTimeout(ctx, wait)
	defer end()
	j.set(func(r *Result) { r.Neighbours = []Neighbour{} })
	var listening sync.WaitGroup
	for _, p := range q.Ports {
		i, err := net.InterfaceByName(p)
		if err != nil {
			continue // the card is missing
		}
		fd, err := listen(i.Index, syscall.ETH_P_ALL)
		if err != nil {
			return err
		}
		filter := []syscall.SockFilter{ // LLDP, or to CDP's address; nothing else is copied
			*syscall.LsfStmt(syscall.BPF_LD+syscall.BPF_H+syscall.BPF_ABS, 12),
			*syscall.LsfJump(syscall.BPF_JMP+syscall.BPF_JEQ+syscall.BPF_K, 0x88cc, 4, 0),
			*syscall.LsfStmt(syscall.BPF_LD+syscall.BPF_W+syscall.BPF_ABS, 0),
			*syscall.LsfJump(syscall.BPF_JMP+syscall.BPF_JEQ+syscall.BPF_K, 0x01000ccc, 0, 3),
			*syscall.LsfStmt(syscall.BPF_LD+syscall.BPF_H+syscall.BPF_ABS, 4),
			*syscall.LsfJump(syscall.BPF_JMP+syscall.BPF_JEQ+syscall.BPF_K, 0xcccc, 0, 1),
			*syscall.LsfStmt(syscall.BPF_RET+syscall.BPF_K, 2048),
			*syscall.LsfStmt(syscall.BPF_RET+syscall.BPF_K, 0),
		}
		if err := syscall.AttachLsf(fd, filter); err != nil {
			syscall.Close(fd)
			return err
		}
		for _, group := range []net.HardwareAddr{{0x01, 0x80, 0xc2, 0, 0, 0x0e}, {0x01, 0, 0x0c, 0xcc, 0xcc, 0xcc}} {
			if err := join(fd, i.Index, group); err != nil {
				log.Printf("%s: %v", p, err)
			}
		}
		listening.Go(func() {
			defer syscall.Close(fd)
			b := make([]byte, 2048)
			for ctx.Err() == nil {
				n, from, err := syscall.Recvfrom(fd, b, 0)
				if l, ok := from.(*syscall.SockaddrLinklayer); err != nil || !ok || l.Pkttype == syscall.PACKET_OUTGOING {
					continue
				}
				if x, ok := neighbour(b[:n]); ok {
					x.Port = p
					j.set(func(r *Result) {
						same := func(o Neighbour) bool { return o.Port == p && o.id == x.id && o.Protocol == x.Protocol }
						if !slices.ContainsFunc(r.Neighbours, same) && len(r.Neighbours) < 200 {
							r.Neighbours = append(r.Neighbours, x)
						}
					})
				}
			}
		})
	}
	listening.Wait()
	return nil
}

// join asks the card for the frames to a group.
func join(fd, index int, group net.HardwareAddr) error {
	const solPacket, addMembership = 263, 1
	b := binary.NativeEndian.AppendUint32(nil, uint32(index))
	b = binary.NativeEndian.AppendUint16(b, 0) // multicast
	b = binary.NativeEndian.AppendUint16(b, 6)
	b = append(append(b, group...), 0, 0)
	return syscall.SetsockoptString(fd, solPacket, addMembership, string(b))
}

func neighbour(b []byte) (Neighbour, bool) {
	switch {
	case len(b) > 14 && binary.BigEndian.Uint16(b[12:]) == 0x88cc:
		return lldp(b[14:])
	case len(b) > 26 && string(b[14:22]) == "\xaa\xaa\x03\x00\x00\x0c\x20\x00":
		return cdp(b[22:])
	}
	return Neighbour{}, false
}

// ident reads a chassis or port ID: text, or a hardware or network address.
func ident(b []byte, mac, addr byte) string {
	if len(b) < 2 {
		return ""
	}
	switch kind, v := b[0], b[1:]; {
	case kind == mac && len(v) == 6:
		return net.HardwareAddr(v).String()
	case kind == addr:
		return family(v)
	default:
		return clean(string(v), 100)
	}
}

// family reads an address after the number of its family.
func family(b []byte) string {
	if len(b) == 5 && b[0] == 1 || len(b) == 17 && b[0] == 2 {
		a, _ := netip.AddrFromSlice(b[1:])
		return a.String()
	}
	return ""
}

func lldp(b []byte) (Neighbour, bool) {
	n := Neighbour{Protocol: "LLDP"}
	id := ""
	for len(b) >= 2 {
		h := binary.BigEndian.Uint16(b)
		kind, size := h>>9, int(h&511)
		if 2+size > len(b) {
			return n, false
		}
		v := b[2 : 2+size]
		b = b[2+size:]
		switch kind {
		case 0:
			b = nil
		case 1:
			id, n.id = ident(v, 4, 5), hex.EncodeToString(v)
		case 2:
			n.Remote = ident(v, 3, 4)
			n.id += hex.EncodeToString(v)
		case 4: // the port's description says more than its number
			if d := clean(string(v), 100); d != "" && !strings.EqualFold(d, n.Remote) {
				n.Remote = strings.TrimSpace(n.Remote + " " + "(" + d + ")")
			}
		case 5:
			n.Name = clean(string(v), 100)
		case 6:
			n.About = clean(string(v), 200)
		case 8:
			if len(v) > 1 && 1+int(v[0]) <= len(v) && n.Address == "" {
				n.Address = family(v[1 : 1+int(v[0])])
			}
		}
	}
	if n.Name == "" {
		n.Name = id
	}
	return n, n.id != ""
}

func cdp(b []byte) (Neighbour, bool) {
	n := Neighbour{Protocol: "CDP"}
	if len(b) < 4 {
		return n, false
	}
	for b = b[4:]; len(b) >= 4; {
		kind, size := binary.BigEndian.Uint16(b), int(binary.BigEndian.Uint16(b[2:]))
		if size < 4 || size > len(b) {
			break // padding
		}
		v := b[4:size]
		b = b[size:]
		switch kind {
		case 1:
			n.Name = clean(string(v), 100)
		case 2: // count, then type, length, protocol, length, address
			if len(v) >= 13 && v[4] == 1 && v[5] == 1 && v[6] == 0xcc && v[8] == 4 {
				n.Address = netip.AddrFrom4([4]byte(v[9:13])).String()
			}
		case 3:
			n.Remote = clean(string(v), 100)
		case 6:
			n.About = clean(string(v), 200)
		}
	}
	n.id = n.Name + n.Remote
	return n, n.Name != ""
}
