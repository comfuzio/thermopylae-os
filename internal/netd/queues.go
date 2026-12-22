package netd

// Smart queues: CAKE on every WAN with speeds. The upload is shaped where it
// leaves, the download on an ifb device that the WAN's arriving packets are
// redirected to. They follow the configuration without a new connection.

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/rpc"
)

func ifbOf(path int) string { return fmt.Sprintf("ifb%d", path) }

// cake returns the arguments of CAKE for the upload and the download.
func cake(w config.WAN) (up, down []string) {
	line := []string{"overhead", strconv.Itoa(w.Overhead())}
	switch w.Link() {
	case "ethernet":
		line = append(line, "mpu", "84", "noatm")
	case "docsis":
		line = append(line, "mpu", "64", "noatm")
	case "vdsl":
		line = append(line, "ptm")
	case "adsl":
		line = append(line, "atm")
	}
	// A little below the line, so that the queue stays here. Arriving packets
	// have already crossed the line, so the download needs more room.
	up = append([]string{"bandwidth", fmt.Sprintf("%dkbit", w.UpKbit*95/100), "diffserv4", "dual-srchost", "nat"}, line...)
	down = append([]string{"bandwidth", fmt.Sprintf("%dkbit", w.DownKbit*90/100), "besteffort", "dual-dsthost", "nat", "ingress"}, line...)
	return up, down
}

// shape gives a WAN the smart queues it should have, or takes them away. It
// does nothing when they are already right. The caller holds the lock.
func (d *Daemon) shape(s *script, w config.WAN) {
	dev, ifb := w.Dev(), ifbOf(w.Path)
	now := index(dev)
	if now == "" { // a PPPoE connection that is not there yet
		delete(d.shaped, w.ID())
		return
	}
	want := now + " off"
	up, down := cake(w)
	if w.Shaped() {
		want = now + " " + strings.Join(up, " ") + " / " + strings.Join(down, " ")
	}
	was := d.shaped[w.ID()]
	if was == want {
		return
	}
	if !w.Shaped() {
		run("", "tc", "qdisc", "del", "dev", dev, "root") // may not exist
		run("", "tc", "qdisc", "del", "dev", dev, "clsact")
		run("", "ip", "link", "del", ifb)
		d.shaped[w.ID()] = want
		return
	}
	run("", "ip", "link", "add", ifb, "type", "ifb") // may be there already
	s.do("ip", "link set up dev", ifb)
	s.do("tc", "qdisc replace dev", append([]string{dev, "root", "cake"}, up...)...)
	s.do("tc", "qdisc replace dev", append([]string{ifb, "root", "cake"}, down...)...)
	// Only new speeds: the redirect is there already.
	if !strings.HasPrefix(was, now+" ") || was == now+" off" {
		run("", "tc", "qdisc", "del", "dev", dev, "clsact") // left from before a restart of this daemon
		s.do("tc", "qdisc add dev", dev, "clsact")
		s.do("tc", "filter add dev", dev, "ingress", "matchall", "action", "mirred", "egress", "redirect", "dev", ifb)
	}
	if s.err == nil {
		d.shaped[w.ID()] = want
	}
}

// shapeAll does it for every WAN, and removes what no WAN needs any more.
func (d *Daemon) shapeAll(s *script, c *config.Config) {
	keep := map[string]bool{}
	for _, w := range c.WANs {
		d.shape(s, w)
		if w.Shaped() {
			keep[ifbOf(w.Path)] = true
		}
	}
	for id := range d.shaped {
		if c.WAN(id) == nil {
			delete(d.shaped, id)
		}
	}
	ifbs, _ := filepath.Glob("/sys/class/net/ifb*")
	for _, p := range ifbs {
		if name := filepath.Base(p); !keep[name] {
			run("", "ip", "link", "del", name)
		}
	}
}

// ---- the test of the delay under load

// SpeedServer answers GET /__down?bytes=N with N bytes, and takes POST /__up.
const SpeedServer = "https://speed.cloudflare.com"

// QueueTest is the delay through one WAN, without load and while the line is full.
type QueueTest struct {
	WAN      string    `json:"wan"`
	Time     time.Time `json:"time"`
	Shaped   bool      `json:"shaped"`    // smart queues were on
	Idle     float64   `json:"idle_ms"`   // the median of the pings, without load
	Down     float64   `json:"down_ms"`   // while downloading
	Up       float64   `json:"up_ms"`     // while uploading
	DownKbit int       `json:"down_kbit"` // what the downloads reached
	UpKbit   int       `json:"up_kbit"`
}

// QueueTests are the last results, one with and one without smart queues for each WAN.
type QueueTests struct {
	Running string      `json:"running,omitempty"` // the WAN being tested
	Last    []QueueTest `json:"last"`
}

// QueueTestArgs asks for a test. Only the command line may name another server.
type QueueTestArgs struct {
	WAN    string `json:"wan"`
	Server string `json:"server,omitempty"`
}

var tester struct {
	sync.Mutex
	running string
}

// How long each part of a test takes.
var (
	idleTime = 5 * time.Second
	rampTime = 2 * time.Second // for the load to fill the line
	loadTime = 6 * time.Second
)

// QueueTests returns the last results.
func (d *Daemon) QueueTests() QueueTests {
	d.mu.Lock()
	last := slices.Clone(d.tests)
	d.mu.Unlock()
	tester.Lock()
	defer tester.Unlock()
	if last == nil {
		last = []QueueTest{}
	}
	return QueueTests{Running: tester.running, Last: last}
}

// TestQueues measures the delay through a WAN, without load and under load.
func (d *Daemon) TestQueues(a QueueTestArgs) (*QueueTest, error) {
	server := SpeedServer
	if a.Server != "" {
		u, err := url.Parse(a.Server)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || strings.Trim(u.Path, "/") != "" || u.RawQuery != "" {
			return nil, &rpc.Error{Text: "the server must look like https://speed.example.eu", Code: 400}
		}
		server = strings.TrimSuffix(a.Server, "/")
	}
	d.mu.Lock()
	var w *config.WAN
	var e config.Egress
	if d.cfg != nil {
		w = d.cfg.WAN(a.WAN)
		for _, x := range d.cfg.Egress() {
			if x.Name == a.WAN {
				e = x
			}
		}
	}
	up := w != nil && d.gateway(*w).IsValid() && !d.down[w.ID()]
	d.mu.Unlock()
	switch {
	case w == nil:
		return nil, &rpc.Error{Text: fmt.Sprintf("there is no internet connection %q", a.WAN), Code: 404}
	case len(e.Check) == 0:
		return nil, &rpc.Error{Text: "this connection has no test addresses to ping", Code: 400}
	case !up:
		return nil, &rpc.Error{Text: "this connection is not up", Code: 409}
	}
	tester.Lock()
	if tester.running != "" {
		tester.Unlock()
		return nil, &rpc.Error{Text: "a test is already running", Code: 409}
	}
	tester.running = w.ID()
	tester.Unlock()
	defer func() {
		tester.Lock()
		tester.running = ""
		tester.Unlock()
	}()

	t := QueueTest{WAN: w.ID(), Time: time.Now().UTC().Truncate(time.Second), Shaped: w.Shaped()}
	target := e.Check[0].String()
	var err error
	if t.Idle, err = pings(e.Dev, e.Path, target, idleTime); err != nil {
		return nil, err
	}
	sent := &confirmed{}
	c := loadClient(e.Dev, e.Path, sent)
	defer c.CloseIdleConnections()
	if t.Down, t.DownKbit, err = underLoad(e, target, nil, func(ctx context.Context, n *atomic.Int64) error { return download(ctx, c, server, n) }); err != nil {
		return nil, err
	}
	if t.Up, t.UpKbit, err = underLoad(e, target, sent, func(ctx context.Context, n *atomic.Int64) error { return upload(ctx, c, server, n) }); err != nil {
		return nil, err
	}
	d.mu.Lock()
	d.tests = slices.DeleteFunc(d.tests, func(x QueueTest) bool { return x.WAN == t.WAN && x.Shaped == t.Shaped })
	d.tests = append(d.tests, t)
	d.mu.Unlock()
	return &t, nil
}

// pings returns the median time of pings through one path, in milliseconds.
func pings(dev string, path int, target string, how time.Duration) (float64, error) {
	out, _ := run("", "ping", "-n", "-i", "0.2", "-W", "2", "-w", fmt.Sprint(int(how.Seconds())), "-I", dev, "-m", fmt.Sprint(path), target)
	ms := pingTimes(string(out))
	if len(ms) == 0 {
		return 0, fmt.Errorf("%s does not answer pings through this connection", target)
	}
	slices.Sort(ms)
	return ms[len(ms)/2], nil
}

func pingTimes(out string) (ms []float64) {
	for line := range strings.Lines(out) {
		if _, t, ok := strings.Cut(line, " time="); ok {
			if v, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(t), "ms")), 64); err == nil {
				ms = append(ms, v)
			}
		}
	}
	return ms
}

// streams is how many connections fill the line, in each direction.
const streams = 6

// underLoad pings while streams load the line, and returns the median and the
// speed they reached: of what was confirmed if sent is given, of what the load
// counts itself otherwise.
func underLoad(e config.Egress, target string, sent *confirmed, load func(context.Context, *atomic.Int64) error) (float64, int, error) {
	ctx, cancel := context.WithCancel(context.Background())
	var n atomic.Int64
	var wg sync.WaitGroup
	errs := make([]error, streams)
	for i := range streams {
		wg.Go(func() { errs[i] = load(ctx, &n) })
	}
	total := n.Load
	if sent != nil {
		total = sent.total
	}
	time.Sleep(rampTime)
	start, at := total(), time.Now()
	ms, err := pings(e.Dev, e.Path, target, loadTime)
	kbit := int(float64(total()-start) * 8 / 1000 / time.Since(at).Seconds())
	cancel()
	wg.Wait()
	if kbit == 0 {
		return 0, 0, fmt.Errorf("the speed test server does not work through this connection: %w", errors.Join(errs...))
	}
	return ms, kbit, err
}

const chunk = 25_000_000 // bytes a request moves; then the next one starts

func download(ctx context.Context, c *http.Client, server string, n *atomic.Int64) error {
	buf := make([]byte, 64<<10)
	for ctx.Err() == nil {
		req, _ := http.NewRequestWithContext(ctx, "GET", fmt.Sprintf("%s/__down?bytes=%d", server, chunk), nil)
		resp, err := c.Do(req)
		if err != nil {
			return err
		}
		for {
			k, err := resp.Body.Read(buf)
			n.Add(int64(k))
			if err != nil {
				break
			}
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("%s", resp.Status)
		}
	}
	return nil
}

func upload(ctx context.Context, c *http.Client, server string, n *atomic.Int64) error {
	for ctx.Err() == nil {
		req, _ := http.NewRequestWithContext(ctx, "POST", server+"/__up", &zeros{left: chunk, n: n})
		req.ContentLength = chunk
		req.Header.Set("Content-Type", "application/octet-stream")
		resp, err := c.Do(req)
		if err != nil {
			return err
		}
		io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("%s", resp.Status)
		}
	}
	return nil
}

// zeros is a body of nothing, counted as it is sent.
type zeros struct {
	left int
	n    *atomic.Int64
}

func (z *zeros) Read(p []byte) (int, error) {
	if z.left == 0 {
		return 0, io.EOF
	}
	k := min(len(p), z.left)
	clear(p[:k])
	z.left -= k
	z.n.Add(int64(k))
	return k, nil
}

// confirmed counts what the other end of the load's connections has confirmed.
// What was only handed to the kernel does not count: megabytes of it wait in the
// router, and a slow line would look a third faster than it is.
type confirmed struct {
	mu    sync.Mutex
	open  map[*countedConn]bool
	ended int64 // of connections that are closed
}

type countedConn struct {
	net.Conn
	raw  syscall.RawConn
	from *confirmed
}

func (s *confirmed) add(c net.Conn) net.Conn {
	t, ok := c.(*net.TCPConn)
	if !ok {
		return c
	}
	raw, err := t.SyscallConn()
	if err != nil {
		return c
	}
	x := &countedConn{c, raw, s}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.open == nil {
		s.open = map[*countedConn]bool{}
	}
	s.open[x] = true
	return x
}

func (c *countedConn) Close() error {
	c.from.mu.Lock()
	if c.from.open[c] {
		delete(c.from.open, c)
		c.from.ended += acked(c.raw)
	}
	c.from.mu.Unlock()
	return c.Conn.Close()
}

func (s *confirmed) total() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := s.ended
	for c := range s.open {
		n += acked(c.raw)
	}
	return n
}

// loadClient connects through one path only, with a connection per stream.
func loadClient(dev string, path int, sent *confirmed) *http.Client {
	dial := &net.Dialer{Timeout: 5 * time.Second, Control: bindTo(dev, path)}
	return &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			c, err := dial.DialContext(ctx, network, address)
			if err != nil {
				return nil, err
			}
			return sent.add(c), nil
		},
		TLSHandshakeTimeout: 5 * time.Second,
		MaxIdleConnsPerHost: streams,
		TLSNextProto:        map[string]func(string, *tls.Conn) http.RoundTripper{}, // HTTP/1.1: one stream, one connection
	}}
}
