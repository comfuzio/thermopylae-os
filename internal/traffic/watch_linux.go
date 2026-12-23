package traffic

import (
	"context"
	"encoding/binary"
	"errors"
	"syscall"
	"time"
)

const (
	netfilter  = 12       // NETLINK_NETFILTER
	getAll     = 1<<8 | 1 // IPCTNL_MSG_CT_GET
	ended      = 1<<8 | 2 // IPCTNL_MSG_CT_DELETE
	groupEnded = 3        // NFNLGRP_CONNTRACK_DESTROY
	every      = 10 * time.Second
	// A flood of new connections must not take the processor: what is over this
	// is dropped by the kernel when our buffer is full, and only not counted.
	mostEvents = 20000 // a second
)

func open(group int) (int, error) {
	fd, err := syscall.Socket(syscall.AF_NETLINK, syscall.SOCK_RAW|syscall.SOCK_CLOEXEC, netfilter)
	if err != nil {
		return -1, err
	}
	const rcvbufForce = 33 // SO_RCVBUFFORCE
	syscall.SetsockoptInt(fd, syscall.SOL_SOCKET, rcvbufForce, 4<<20)
	if err = syscall.Bind(fd, &syscall.SockaddrNetlink{Family: syscall.AF_NETLINK}); err == nil && group > 0 {
		const membership = 1 // NETLINK_ADD_MEMBERSHIP
		err = syscall.SetsockoptInt(fd, 270, membership, group)
	}
	if err != nil {
		syscall.Close(fd)
		return -1, err
	}
	return fd, nil
}

func timeout(fd int, d time.Duration) {
	tv := syscall.NsecToTimeval(max(d, time.Millisecond).Nanoseconds())
	syscall.SetsockoptTimeval(fd, syscall.SOL_SOCKET, syscall.SO_RCVTIMEO, &tv)
}

// Watch counts until ctx ends. home is asked before each look at the list.
func (c *Counter) Watch(ctx context.Context, home func() Home) error {
	events, err := open(groupEnded)
	if err != nil {
		return err
	}
	defer syscall.Close(events)
	buf := make([]byte, 1<<18)
	for ctx.Err() == nil {
		// First what ended, in the order it happened, then what is still there.
		c.Know(home())
		began := time.Now()
		if err := c.list(buf); err != nil {
			return err
		}
		c.Listed()
		// On a router with very many connections this takes longer: at most a
		// hundredth of one processor, but once a minute in any case.
		next := time.Now().Add(min(max(every, 100*time.Since(began)), time.Minute))
		for ctx.Err() == nil && time.Now().Before(next) {
			if err := c.ends(events, buf, min(time.Until(next), time.Second)); err != nil {
				return err
			}
		}
	}
	return ctx.Err()
}

// ends reads for a while which connections ended.
func (c *Counter) ends(fd int, buf []byte, d time.Duration) error {
	until := time.Now().Add(d)
	for n := 0; ; {
		left := time.Until(until)
		if left <= 0 {
			return nil
		}
		if n >= mostEvents {
			time.Sleep(left)
			return nil
		}
		timeout(fd, left)
		size, _, err := syscall.Recvfrom(fd, buf, 0)
		if errors.Is(err, syscall.EAGAIN) || errors.Is(err, syscall.EINTR) || errors.Is(err, syscall.ENOBUFS) {
			continue
		}
		if err != nil {
			return err
		}
		msgs, err := syscall.ParseNetlinkMessage(buf[:size])
		if err != nil {
			continue
		}
		for _, m := range msgs {
			n++
			if m.Header.Type == ended {
				if x, ok := parse(m.Data); ok {
					c.Add(x, true)
				}
			}
		}
	}
}

// list reads all connections.
func (c *Counter) list(buf []byte) error {
	fd, err := open(0)
	if err != nil {
		return err
	}
	defer syscall.Close(fd)
	timeout(fd, 5*time.Second)
	q := make([]byte, 20) // struct nlmsghdr, and struct nfgenmsg with zeros: IPv4 and IPv6
	binary.NativeEndian.PutUint32(q, 20)
	binary.NativeEndian.PutUint16(q[4:], getAll)
	binary.NativeEndian.PutUint16(q[6:], syscall.NLM_F_REQUEST|syscall.NLM_F_DUMP)
	if err := syscall.Sendto(fd, q, 0, &syscall.SockaddrNetlink{Family: syscall.AF_NETLINK}); err != nil {
		return err
	}
	for {
		size, _, err := syscall.Recvfrom(fd, buf, 0)
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if err != nil {
			return err
		}
		msgs, err := syscall.ParseNetlinkMessage(buf[:size])
		if err != nil {
			return err
		}
		for _, m := range msgs {
			switch m.Header.Type {
			case syscall.NLMSG_DONE:
				return nil
			case syscall.NLMSG_ERROR:
				if len(m.Data) >= 4 {
					if e := int32(binary.NativeEndian.Uint32(m.Data)); e != 0 {
						return syscall.Errno(-e)
					}
				}
				return nil
			}
			if x, ok := parse(m.Data); ok {
				c.Add(x, false)
			}
		}
	}
}
