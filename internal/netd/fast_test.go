package netd

import (
	"encoding/binary"
	"syscall"
	"testing"
)

func TestMoves(t *testing.T) {
	msg := func(family byte, port uint32, mac byte, vlan uint16) syscall.NetlinkMessage {
		b := make([]byte, 12)
		b[0] = family
		binary.NativeEndian.PutUint32(b[4:], port)
		put := func(kind uint16, v []byte) {
			b = binary.NativeEndian.AppendUint16(b, uint16(4+len(v)))
			b = append(binary.NativeEndian.AppendUint16(b, kind), v...)
			for len(b)%4 != 0 {
				b = append(b, 0)
			}
		}
		put(2, []byte{2, 0, 0, 0, 0, mac})
		put(5, binary.NativeEndian.AppendUint16(nil, vlan))
		return syscall.NetlinkMessage{Header: syscall.NlMsghdr{Type: syscall.RTM_NEWNEIGH}, Data: b}
	}
	m := moves{}
	for i, x := range []struct {
		m    syscall.NetlinkMessage
		want bool
	}{
		{msg(syscall.AF_BRIDGE, 3, 1, 10), false}, // new
		{msg(syscall.AF_BRIDGE, 3, 1, 10), false}, // still there
		{msg(syscall.AF_BRIDGE, 4, 1, 20), false}, // the same card in another network
		{msg(syscall.AF_BRIDGE, 4, 2, 10), false}, // another device
		{msg(syscall.AF_INET, 9, 1, 10), false},   // not about the bridge
		{msg(syscall.AF_BRIDGE, 4, 1, 10), true},
		{msg(syscall.AF_BRIDGE, 4, 1, 10), false},
		{syscall.NetlinkMessage{Header: syscall.NlMsghdr{Type: syscall.RTM_NEWNEIGH}, Data: []byte{syscall.AF_BRIDGE}}, false},
	} {
		if got := m.moved(x.m); got != x.want {
			t.Errorf("message %d: %v", i, got)
		}
	}
}
