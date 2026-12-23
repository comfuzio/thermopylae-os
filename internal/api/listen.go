package api

import (
	"net"
	"sync"
)

// PerAddress limits how many connections one address may have open, so that no
// single device can use up the memory of the web interface: every connection
// costs some, also one that never says a word. A browser needs about seven.
func PerAddress(l net.Listener, most int) net.Listener {
	return &perAddress{Listener: l, most: most, open: map[string]int{}}
}

type perAddress struct {
	net.Listener
	most int
	mu   sync.Mutex
	open map[string]int
}

func (l *perAddress) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		from, _, _ := net.SplitHostPort(c.RemoteAddr().String())
		l.mu.Lock()
		ok := l.open[from] < l.most
		if ok {
			l.open[from]++
		}
		l.mu.Unlock()
		if ok {
			return &counted{Conn: c, done: func() { l.closed(from) }}, nil
		}
		c.Close()
	}
}

func (l *perAddress) closed(from string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.open[from]--; l.open[from] == 0 {
		delete(l.open, from)
	}
}

type counted struct {
	net.Conn
	once sync.Once
	done func()
}

func (c *counted) Close() error {
	c.once.Do(c.done)
	return c.Conn.Close()
}
