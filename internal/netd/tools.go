package netd

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/netip"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/capture"
	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/rpc"
	"github.com/comfuzio/thermopylae-os/internal/tools"
)

// Finding faults. A service of its own does the work, except for "why is this
// blocked", which needs to see the firewall.

type toolState struct {
	start   sync.Mutex // one start at a time
	mu      sync.Mutex
	blocked *tools.Result // the last one, if it was "blocked"
	stop    context.CancelFunc
}

const watchFor = time.Minute

// toolRequest adds what the tool has to know of the configuration.
func toolRequest(c *config.Config, w tools.Wish, now time.Time) (*tools.Request, error) {
	refuse := func(f string, a ...any) error { return &rpc.Error{Text: fmt.Sprintf(f, a...), Code: 422} }
	if err := w.Check(); err != nil {
		return nil, refuse("%s", err)
	}
	q := &tools.Request{ID: now.UnixMilli(), Wish: w}
	if w.Tool != "blocked" {
		q.Client, q.Router = netip.Addr{}, netip.Addr{}
	}
	kind, name, _ := strings.Cut(w.Via, ":")
	switch w.Tool {
	case "neighbours":
		q.Via = ""
		for _, p := range c.Ports {
			q.Ports = append(q.Ports, p.Name)
		}
	case "scan":
		n := c.Network(name)
		if kind != "network" || n == nil {
			return nil, refuse("%q is not a network of this router", w.Via)
		}
		q.Dev, q.Net = n.Dev(), n.Address
	case "speed":
		a, _ := netip.ParseAddr(w.Target)
		for _, n := range c.Networks {
			if n.Address.Masked().Contains(a) && n.Address.Addr() != a {
				q.Dev = n.Dev()
			}
		}
		if q.Dev == "" {
			return nil, refuse("%s is not a device in one of your networks", w.Target)
		}
		q.Dev, q.Via = "", ""
	case "blocked":
		if kind == "port" {
			return nil, refuse("choose a network, an internet connection or a VPN")
		}
		dev, _, _, err := captureDev(c, w.Via)
		if err != nil {
			return nil, err
		}
		q.Dev = dev
	default:
		if w.Via == "" {
			break
		}
		if kind != "wan" && kind != "vpn" {
			return nil, refuse("%q is not an internet connection or VPN", w.Via)
		}
		dev, _, _, err := captureDev(c, w.Via)
		if err != nil {
			return nil, err
		}
		q.Dev, q.Mark = dev, c.Path(name)
	}
	return q, nil
}

// Tool starts a tool.
func (d *Daemon) Tool(w tools.Wish) error {
	d.tool.start.Lock()
	defer d.tool.start.Unlock()
	d.mu.Lock()
	c := d.cfg
	d.mu.Unlock()
	if c == nil {
		return &rpc.Error{Text: "the router has no configuration yet", Code: 409}
	}
	q, err := toolRequest(c, w, time.Now())
	if err != nil {
		return err
	}
	if r := d.Tools(); r != nil && r.State == "running" {
		return &rpc.Error{Text: "another test is still running, please stop it first", Code: 409}
	}
	if q.Tool == "blocked" {
		return d.watchBlocked(c, q)
	}
	b, _ := json.Marshal(q)
	if _, err := writeFile(tools.RequestFile, b); err != nil {
		return err
	}
	d.tool.mu.Lock()
	d.tool.blocked = nil
	d.tool.mu.Unlock()
	return service("start", tools.Unit)
}

// Tools is what the last tool found, or nil.
func (d *Daemon) Tools() *tools.Result {
	d.tool.mu.Lock()
	if b := d.tool.blocked; b != nil {
		r := *b
		r.Findings = append([]tools.Finding{}, b.Findings...)
		d.tool.mu.Unlock()
		return &r
	}
	d.tool.mu.Unlock()
	var q tools.Request
	if !capture.Read(tools.RequestFile, &q) {
		return nil
	}
	runs := unitRuns(tools.Unit) // before the result, which is written last
	var r tools.Result
	if !capture.Read(tools.StatusFile, &r) || r.ID != q.ID {
		r = tools.Result{Request: q, State: "running", Started: time.UnixMilli(q.ID).UTC(), Updated: time.Now().UTC()}
		runs = runs || time.Since(r.Started) < 5*time.Second // systemd has yet to start it
	}
	if r.State == "running" && !runs {
		r.State, r.Problem = "failed", "it ended without a result"
	}
	return &r
}

func (d *Daemon) StopTool() error {
	d.tool.mu.Lock()
	stop := d.tool.stop
	d.tool.mu.Unlock()
	if stop != nil {
		stop()
		return nil
	}
	return service("stop", tools.Unit)
}

// watchBlocked follows packets through the firewall for a while.
func (d *Daemon) watchBlocked(c *config.Config, q *tools.Request) error {
	if err := nft(tools.Trace(q)); err != nil {
		return err
	}
	ctx, stop := context.WithTimeout(context.Background(), watchFor)
	// nft would keep what it prints to itself until there is a lot of it.
	cmd := exec.CommandContext(ctx, "stdbuf", "-oL", "nft", "monitor", "trace")
	cmd.WaitDelay = time.Second
	out, err := cmd.StdoutPipe()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		stop()
		nft(tools.NoTrace)
		return err
	}
	r := &tools.Result{Request: *q, State: "running", Started: time.Now().UTC(), Updated: time.Now().UTC()}
	d.tool.mu.Lock()
	d.tool.blocked, d.tool.stop = r, stop
	d.tool.mu.Unlock()
	lines := make(chan string, 1000)
	go func() {
		s := bufio.NewScanner(out)
		for s.Scan() {
			lines <- s.Text()
		}
		io.Copy(io.Discard, out)
		close(lines)
	}()
	go func() {
		t := tools.Tracer{Answered: answered}
		show := func() {
			t.Quiet(time.Now())
			f := append([]tools.Finding{}, t.Findings...)
			for i := range f {
				f[i].Out = devName(c, f[i].Out)
			}
			d.tool.mu.Lock()
			r.Findings, r.Updated = f, time.Now().UTC()
			d.tool.mu.Unlock()
		}
		tick := time.NewTicker(500 * time.Millisecond)
		defer tick.Stop()
		for more := true; more; {
			select {
			case l, ok := <-lines:
				if more = ok; ok {
					t.Line(l, time.Now())
				}
			case <-tick.C:
				show()
			}
		}
		if err := nft(tools.NoTrace); err != nil {
			log.Print(err)
		}
		early := ctx.Err() == nil
		stop()
		cmd.Wait()
		t.Quiet(time.Now().Add(time.Minute)) // what was still under way
		show()
		d.tool.mu.Lock()
		defer d.tool.mu.Unlock()
		if r.State = "done"; early {
			r.State, r.Problem = "failed", "the firewall could not be watched"
		}
		d.tool.stop = nil
	}()
	return nil
}

// devName is how people call an interface.
func devName(c *config.Config, dev string) string {
	for _, n := range c.Networks {
		if n.Dev() == dev {
			return n.Name
		}
	}
	for _, e := range c.Egress() {
		if e.Dev == dev {
			return e.Name
		}
	}
	return dev
}

// answered tells whether the other side of a connection sent anything back.
func answered(protocol, from, sport, to string, port int) *bool {
	args := []string{"-L", "-s", from, "-d", to}
	if strings.Contains(from, ":") {
		args = append(args, "-f", "ipv6")
	}
	switch protocol {
	case "tcp", "udp":
		args = append(args, "-p", protocol, "--dport", strconv.Itoa(port))
	case "icmp":
		if strings.Contains(from, ":") {
			protocol = "icmpv6"
		}
		args = append(args, "-p", protocol)
	default:
		return nil
	}
	out, err := run("", "conntrack", args...)
	if err != nil {
		return nil
	}
	return tools.ConntrackAnswer(string(out), sport)
}

// TidyTools removes what a crash may have left in the firewall.
func TidyTools() { nft(tools.NoTrace) }
