//go:build !linux

package netd

import (
	"errors"
	"syscall"
)

func bindTo(string, int) func(network, address string, c syscall.RawConn) error {
	return func(string, string, syscall.RawConn) error { return errors.New("only Linux can choose the path") }
}

func acked(syscall.RawConn) int64 { return 0 }
