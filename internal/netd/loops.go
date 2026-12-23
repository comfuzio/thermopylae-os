package netd

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"log"
	"net"
	"os"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/loop"
)

// LoopStatus is there while a cable connects a port to another one.
type LoopStatus struct {
	With     string   `json:"with"`     // the port that keeps working
	Networks []string `json:"networks"` // blocked on this port
}

// routerID marks our own frames. It is new at every start.
var routerID = func() (id loop.ID) { rand.Read(id[:]); return }()

// startLoops prepares and starts the protection against loops. The caller
// holds the lock.
func (d *Daemon) startLoops(ctx context.Context) {
	ports := loop.Ports(d.cfg)
	d.guard.Set(ports)
	// The kernel may not agree: rebuilt ports have nothing blocked, and before a
	// restart of this daemon there may have been a loop.
	var in strings.Builder
	for _, b := range loop.All(d.cfg) {
		in.WriteString(setVLAN(b, d.guard.Has(b)))
	}
	if in.Len() > 0 {
		run(in.String(), "bridge", "-force", "-batch", "-") // fails for cards that are missing
	}
	if len(ports) > 0 {
		go d.loops(ctx, d.cfg, ports)
	}
}

func setVLAN(b loop.Block, block bool) string {
	return fmt.Sprintf("vlan set vid %d dev %s state %s\n", b.VLAN, b.Port, map[bool]string{true: "blocking", false: "forwarding"}[block])
}

// relearn makes the bridge learn anew behind which port each device of a VLAN is.
// While frames circle, it learns them behind the wrong one, and it would send
// their traffic there until they speak again.
func relearn(vlan int) {
	if _, err := run("", "bridge", "fdb", "flush", "dev", "br0", "vlan", fmt.Sprint(vlan), "dynamic"); err != nil {
		log.Print(err)
	}
}

// networkOf names what a VLAN carries.
func networkOf(c *config.Config, vlan int) string {
	for _, n := range c.Networks {
		if n.VLAN == vlan {
			return n.Name
		}
	}
	for _, x := range c.Through {
		if c.InsideVLAN(x.Name) == vlan {
			return x.Name
		}
	}
	return fmt.Sprint("VLAN ", vlan)
}

type tap struct {
	loop.Port
	fd  int
	mac [6]byte
	up  bool
}

// loops sends the frames, and ends blocks whose loop is gone.
func (d *Daemon) loops(ctx context.Context, c *config.Config, ports []loop.Port) {
	var taps []*tap
	var wg sync.WaitGroup
	defer func() {
		wg.Wait() // nobody reads any more
		for _, t := range taps {
			syscall.Close(t.fd)
		}
	}()
	for _, p := range ports {
		i, err := net.InterfaceByName(p.Name)
		if err != nil {
			continue // the card is missing. When it comes, everything starts anew
		}
		t := &tap{Port: p}
		copy(t.mac[:], i.HardwareAddr)
		if t.fd, err = openTap(i.Index); err != nil {
			log.Printf("no protection against loops on %s: %v", p.Name, err)
			continue
		}
		taps = append(taps, t)
		wg.Add(1)
		go func() { defer wg.Done(); d.listen(ctx, c, t) }()
	}
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	// A loop begins when a cable goes in, so look at once, and for a while
	// every second: the other side may need time to start.
	hurry, last := 5, time.Time{}
	for {
		for _, t := range taps {
			b, _ := os.ReadFile("/sys/class/net/" + t.Name + "/carrier")
			if up := string(b) == "1\n"; up != t.up {
				t.up = up
				hurry = 5
			}
		}
		if hurry > 0 || time.Since(last) >= loop.Every {
			hurry, last = max(0, hurry-1), time.Now()
			for _, t := range taps {
				t.send()
			}
		}
		d.mu.Lock()
		if ctx.Err() == nil {
			for _, b := range d.guard.Expired(time.Now()) {
				if _, err := run(setVLAN(b, false), "bridge", "-batch", "-"); err != nil {
					log.Print(err)
				}
				d.news.add("info", "The loop on port %s is gone, the network %s works there again", b.Port, networkOf(c, b.VLAN))
			}
		}
		d.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (t *tap) send() {
	if !t.up {
		return
	}
	// Never wait: a full queue only means that this one is lost.
	if t.Native != 0 {
		syscall.Sendto(t.fd, loop.Frame(routerID, t.mac, t.Name, t.Native, false), syscall.MSG_DONTWAIT, nil)
	}
	for _, v := range t.Tagged {
		syscall.Sendto(t.fd, loop.Frame(routerID, t.mac, t.Name, v, true), syscall.MSG_DONTWAIT, nil)
	}
}

// listen blocks a network when a frame comes back on this port.
func (d *Daemon) listen(ctx context.Context, c *config.Config, t *tap) {
	buf, oob := make([]byte, 256), make([]byte, 128)
	recent := map[string]time.Time{} // in a loop the same frame comes back thousands of times
	for ctx.Err() == nil {
		n, on, _, _, err := syscall.Recvmsg(t.fd, buf, oob, 0) // gives up after a second
		if err != nil {
			if err != syscall.EAGAIN && err != syscall.EINTR {
				time.Sleep(time.Second) // the port is down
			}
			continue
		}
		from, vlan, ok := loop.Parse(routerID, buf[:n])
		if !ok || from == t.Name {
			continue
		}
		tag := vlanTag(oob[:on])
		key, now := fmt.Sprint(from, vlan, tag), time.Now()
		if now.Sub(recent[key]) < time.Second/2 {
			continue
		}
		recent[key] = now
		d.mu.Lock()
		if ctx.Err() == nil {
			if b, news := d.guard.Seen(from, vlan, t.Name, tag, now); news {
				if _, err := run(setVLAN(b, true), "bridge", "-batch", "-"); err != nil {
					log.Print(err)
				}
				// Once more when the last circling frames are gone too.
				relearn(b.VLAN)
				time.AfterFunc(time.Second/4, func() { relearn(b.VLAN) })
				_, with := d.guard.Blocked(b.Port)
				d.news.add("warning", "Ports %s and %s are connected to each other, which makes a loop. The network %s is blocked on %s until one cable is removed", with, b.Port, networkOf(c, b.VLAN), b.Port)
			}
		}
		d.mu.Unlock()
	}
}

// The names the standard library does not have.
const (
	solPacket            = 263
	packetAuxdata        = 8
	packetIgnoreOutgoing = 23
	statusVLANValid      = 1 << 4
)

func htons(v uint16) uint16 { return binary.NativeEndian.Uint16(binary.BigEndian.AppendUint16(nil, v)) }

// openTap opens a socket that sees our frames as they arrive on a port, before
// the bridge takes them, so also while the bridge blocks them.
func openTap(index int) (int, error) {
	// Protocol 0: nothing arrives before the filter is in place.
	fd, err := syscall.Socket(syscall.AF_PACKET, syscall.SOCK_RAW|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		return 0, err
	}
	// All other traffic of the port passes here too. The filter drops it before
	// it is copied, and what the port sends is not even shown to it.
	filter := []syscall.SockFilter{
		*syscall.LsfStmt(syscall.BPF_LD+syscall.BPF_H+syscall.BPF_ABS, 12),
		*syscall.LsfJump(syscall.BPF_JMP+syscall.BPF_JEQ+syscall.BPF_K, loop.EtherType, 0, 1),
		*syscall.LsfStmt(syscall.BPF_RET+syscall.BPF_K, 256),
		*syscall.LsfStmt(syscall.BPF_RET+syscall.BPF_K, 0),
	}
	for _, f := range []func() error{
		func() error { return syscall.AttachLsf(fd, filter) },
		func() error { return syscall.SetsockoptInt(fd, solPacket, packetIgnoreOutgoing, 1) },
		func() error { return syscall.SetsockoptInt(fd, solPacket, packetAuxdata, 1) },
		func() error {
			return syscall.SetsockoptTimeval(fd, syscall.SOL_SOCKET, syscall.SO_RCVTIMEO, &syscall.Timeval{Sec: 1})
		},
		func() error {
			return syscall.Bind(fd, &syscall.SockaddrLinklayer{Protocol: htons(syscall.ETH_P_ALL), Ifindex: index})
		},
	} {
		if err := f(); err != nil {
			syscall.Close(fd)
			return 0, err
		}
	}
	return fd, nil
}

// vlanTag reads the VLAN tag that the kernel took off a frame, 0 if none.
func vlanTag(oob []byte) int {
	ms, err := syscall.ParseSocketControlMessage(oob)
	if err != nil {
		return 0
	}
	i := slices.IndexFunc(ms, func(m syscall.SocketControlMessage) bool {
		return m.Header.Level == solPacket && m.Header.Type == packetAuxdata && len(m.Data) >= 20
	})
	if i < 0 || binary.NativeEndian.Uint32(ms[i].Data)&statusVLANValid == 0 {
		return 0
	}
	return int(binary.NativeEndian.Uint16(ms[i].Data[16:]) & 0xfff)
}
