package netd

import (
	"syscall"
	"unsafe"
)

// bindTo makes a socket use one path only: its mark selects the path's routing
// table, and the interface is the path's.
func bindTo(dev string, mark int) func(network, address string, c syscall.RawConn) error {
	return func(_, _ string, c syscall.RawConn) error {
		var err error
		if e := c.Control(func(fd uintptr) {
			if err = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_MARK, mark); err == nil {
				err = syscall.BindToDevice(int(fd), dev)
			}
		}); e != nil {
			return e
		}
		return err
	}
}

// acked returns how many bytes the other end of a TCP connection has confirmed.
func acked(c syscall.RawConn) (n int64) {
	var info [136]byte // struct tcp_info, up to the field we want and the next one
	size := uint32(len(info))
	c.Control(func(fd uintptr) {
		_, _, e := syscall.Syscall6(syscall.SYS_GETSOCKOPT, fd, syscall.IPPROTO_TCP, syscall.TCP_INFO,
			uintptr(unsafe.Pointer(&info)), uintptr(unsafe.Pointer(&size)), 0)
		if e == 0 && size >= 128 {
			n = int64(*(*uint64)(unsafe.Pointer(&info[120]))) // tcpi_bytes_acked
		}
	})
	return n
}
