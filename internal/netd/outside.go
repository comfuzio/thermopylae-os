package netd

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/rpc"
)

// checkIP answers with the address that asks. It belongs to deSEC, a
// non-profit in Berlin. Only a router behind another router needs it.
const checkIP = "https://checkipv4.dedyn.io/"

// Outside asks which address a connection has on the internet. It is asked over
// that connection, whichever the router uses now.
func (d *Daemon) Outside(wan string) (netip.Addr, error) {
	dev, path := "", 0
	d.mu.Lock()
	if d.cfg != nil {
		for _, w := range d.cfg.WANs {
			if w.ID() == wan && !w.Service() {
				dev, path = w.Dev(), w.Path
			}
		}
	}
	d.mu.Unlock()
	if dev == "" {
		return netip.Addr{}, &rpc.Error{Text: wan + " is not an internet connection", Code: 422}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, checkIP, nil)
	if err != nil {
		return netip.Addr{}, err
	}
	r.Header.Set("User-Agent", "thermopylae-os")
	dial := &net.Dialer{Timeout: 5 * time.Second, Control: bindTo(dev, path)}
	c := &http.Client{Transport: &http.Transport{DisableKeepAlives: true, TLSHandshakeTimeout: 5 * time.Second,
		DialContext: func(ctx context.Context, _, address string) (net.Conn, error) {
			return dial.DialContext(ctx, "tcp4", address)
		}}}
	a, err := c.Do(r)
	if err != nil {
		return netip.Addr{}, &rpc.Error{Text: "the address on the internet cannot be found out: " + err.Error(), Code: 502}
	}
	defer a.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(a.Body, 100))
	ip, err := netip.ParseAddr(strings.TrimSpace(string(b)))
	if err != nil || a.StatusCode != 200 || !ip.Is4() {
		return netip.Addr{}, &rpc.Error{Text: "the address on the internet cannot be found out: the answer was not an address", Code: 502}
	}
	return ip, nil
}
