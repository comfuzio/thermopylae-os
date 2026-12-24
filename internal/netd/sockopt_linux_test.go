package netd

import (
	"io"
	"net"
	"testing"
	"time"
)

// Only what arrived counts, not what waits in this machine's own buffers.
func TestConfirmed(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	there := make(chan net.Conn, 1)
	go func() { c, _ := l.Accept(); there <- c }()
	c, err := net.Dial("tcp", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	var s confirmed
	c = s.add(c)
	other := <-there // reads nothing for now
	defer other.Close()

	handed := 0
	c.SetWriteDeadline(time.Now().Add(300 * time.Millisecond))
	for {
		n, err := c.Write(make([]byte, 64<<10))
		if handed += n; err != nil {
			break // both sides' buffers are full
		}
	}
	if n := s.total(); n <= 0 || n >= int64(handed) {
		t.Errorf("%d confirmed of %d handed over", n, handed)
	}
	go io.Copy(io.Discard, other)
	for end := time.Now().Add(5 * time.Second); s.total() < int64(handed) && time.Now().Before(end); {
		time.Sleep(10 * time.Millisecond)
	}
	// Opening a connection counts as one byte.
	if n := s.total(); n < int64(handed) || n > int64(handed)+1 {
		t.Errorf("%d confirmed of %d", n, handed)
	}
	before := s.total()
	c.Close()
	if n := s.total(); n != before {
		t.Errorf("after closing: %d, before %d", n, before)
	}
}
