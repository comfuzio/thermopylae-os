//go:build !linux

package guard

import (
	"errors"
	"net"
)

// thermo-guard runs on Linux only. This lets the package build elsewhere.
func peerUID(*net.UnixConn) (int, error) { return -1, errors.New("peer credentials need Linux") }
