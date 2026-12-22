package netd

import "syscall"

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
