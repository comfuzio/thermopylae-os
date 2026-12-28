package netd

import (
	"encoding/binary"
	"log"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/compile"
	"github.com/comfuzio/thermopylae-os/internal/config"
)

// fastPath puts the network cards that exist now on the fast path. One that was
// taken out and came back is not on it any more. The caller holds the lock.
func (d *Daemon) fastPath(c *config.Config) {
	ports, devs := compile.FastPorts(c)
	var now []string
	ports = slices.DeleteFunc(ports, func(dev string) bool {
		i := index(dev)
		if i != "" {
			now = append(now, dev+" "+i)
		}
		return i == ""
	})
	if d.emergency != nil {
		ports, now = nil, []string{"none, an emergency"}
	}
	key := strings.Join(now, ", ")
	if key == d.fast {
		return
	}
	d.fast = key // also after a failure, which would only repeat
	if err := nft(compile.FastPath(ports, devs)); err != nil {
		log.Printf("no fast path, all connections take the normal way: %v", err)
	}
}

// station is a device in one VLAN of the bridge.
type station struct {
	mac  [6]byte
	vlan uint16
}

// moves remembers behind which port each device is.
type moves map[station]int32

// moved reads one message about the bridge, and tells whether a device that was
// behind one port is behind another one now.
func (m moves) moved(msg syscall.NetlinkMessage) bool {
	const lladdr, vlan, size = 2, 5, 12 // NDA_LLADDR, NDA_VLAN, struct ndmsg
	b := msg.Data
	if msg.Header.Type != syscall.RTM_NEWNEIGH || len(b) < size || b[0] != syscall.AF_BRIDGE {
		return false
	}
	port := int32(binary.NativeEndian.Uint32(b[4:]))
	var s station
	var known bool
	for b = b[size:]; len(b) >= 4; {
		n, kind := int(binary.NativeEndian.Uint16(b)), binary.NativeEndian.Uint16(b[2:])
		if n < 4 || n > len(b) {
			break
		}
		switch v := b[4:n]; {
		case kind == lladdr && len(v) == 6:
			s.mac, known = [6]byte(v), true
		case kind == vlan && len(v) == 2:
			s.vlan = binary.NativeEndian.Uint16(v)
		}
		b = b[min((n+3)&^3, len(b)):]
	}
	if !known {
		return false
	}
	if len(m) > 20000 { // somebody invents addresses
		clear(m)
	}
	was, had := m[s]
	m[s] = port
	return had && was != port
}

// WatchMoves empties the fast path when a device appears behind another port,
// such as a phone that changes to another access point. The fast path would go
// on sending to the old one.
func (d *Daemon) WatchMoves() {
	for ; ; time.Sleep(5 * time.Second) {
		if err := d.watchMoves(); err != nil {
			log.Printf("devices that change to another port: %v", err)
		}
	}
}

func (d *Daemon) watchMoves() error {
	fd, err := syscall.Socket(syscall.AF_NETLINK, syscall.SOCK_RAW|syscall.SOCK_CLOEXEC, syscall.NETLINK_ROUTE)
	if err != nil {
		return err
	}
	defer syscall.Close(fd)
	if err := syscall.Bind(fd, &syscall.SockaddrNetlink{Family: syscall.AF_NETLINK, Groups: 1 << (syscall.RTNLGRP_NEIGH - 1)}); err != nil {
		return err
	}
	m, buf := moves{}, make([]byte, 1<<16)
	for {
		n, _, err := syscall.Recvfrom(fd, buf, 0)
		if err == syscall.EINTR {
			continue
		}
		again := err == syscall.ENOBUFS // we missed some
		if err != nil && !again {
			return err
		}
		if !again {
			msgs, err := syscall.ParseNetlinkMessage(buf[:n])
			if err != nil {
				return err
			}
			for _, x := range msgs {
				again = m.moved(x) || again
			}
		}
		if again {
			d.mu.Lock()
			if d.cfg != nil && d.fast != "" {
				d.fast = ""
				d.fastPath(d.cfg)
			}
			d.mu.Unlock()
			time.Sleep(200 * time.Millisecond) // a device that keeps jumping must not keep us busy
		}
	}
}
