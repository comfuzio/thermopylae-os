package tools

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/capture"
)

// job is one use of a tool. Its result is written once a second.
type job struct {
	mu   sync.Mutex
	r    Result
	file string
}

// set changes the result.
func (j *job) set(f func(*Result)) {
	j.mu.Lock()
	defer j.mu.Unlock()
	f(&j.r)
}

func (j *job) save() {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.r.Updated = time.Now().UTC()
	b, err := json.Marshal(&j.r)
	if err == nil {
		err = os.WriteFile(j.file+".new", b, 0o640)
	}
	if err == nil {
		err = os.Rename(j.file+".new", j.file)
	}
	if err != nil {
		log.Print(err)
	}
}

// Run does what RequestFile asks for. systemd starts it as a user of its own.
func Run() error {
	dir := os.Getenv("RUNTIME_DIRECTORY")
	if dir == "" {
		return errors.New("only systemd runs this")
	}
	var q Request
	if b, err := os.ReadFile(RequestFile); err != nil {
		return err
	} else if err := json.Unmarshal(b, &q); err != nil {
		return err
	}
	if err := q.Check(); err != nil {
		return err
	}
	ctx, end := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer end()
	j := &job{r: Result{Request: q, State: "running", Started: time.Now().UTC()}, file: filepath.Join(dir, "status.json")}
	j.save()
	done := make(chan struct{})
	var saving sync.WaitGroup
	saving.Go(func() {
		for t := time.NewTicker(500 * time.Millisecond); ; {
			select {
			case <-done:
				t.Stop()
				return
			case <-t.C:
				j.save()
			}
		}
	})
	tool := map[string]func(context.Context, *Request) error{"ping": j.ping, "trace": j.trace, "dns": j.dns, "port": j.port, "scan": j.scan, "speed": j.speed, "neighbours": j.neighbours}[q.Tool]
	err := fmt.Errorf("there is no tool %q", q.Tool)
	if tool != nil {
		err = tool(ctx, &q)
	}
	close(done)
	saving.Wait()
	if err != nil && ctx.Err() == nil {
		j.r.State, j.r.Problem = "failed", clean(err.Error(), 300)
	} else {
		j.r.State = "done"
	}
	j.save()
	return nil
}

// resolve finds the address of the target, with the router's own DNS server.
func (j *job) resolve(ctx context.Context, target string) (netip.Addr, error) {
	if a, ok := address(target); ok {
		return a, nil
	}
	ctx, end := context.WithTimeout(ctx, 10*time.Second)
	defer end()
	all, err := net.DefaultResolver.LookupNetIP(ctx, "ip", strings.TrimSuffix(target, ".")+".")
	if err != nil || len(all) == 0 {
		return netip.Addr{}, fmt.Errorf("the name %s has no address, or the DNS server did not answer", target)
	}
	best := all[0].Unmap()
	for _, a := range all {
		if a.Unmap().Is4() {
			best = a.Unmap()
			break
		}
	}
	j.set(func(r *Result) { r.Address = best.String() })
	return best, nil
}

// lines runs a program and hands over each line it prints.
func lines(ctx context.Context, each func(string), name string, args ...string) error {
	c := exec.CommandContext(ctx, name, args...)
	c.Env = []string{"PATH=/usr/bin", "LANG=C.UTF-8"}
	c.Cancel = func() error { return c.Process.Signal(syscall.SIGINT) }
	c.WaitDelay = 3 * time.Second
	var said bytes.Buffer
	c.Stderr = &said
	out, err := c.StdoutPipe()
	if err != nil {
		return err
	}
	if err := c.Start(); err != nil {
		return err
	}
	s := bufio.NewScanner(out)
	for s.Scan() {
		each(s.Text())
	}
	io.Copy(io.Discard, out)
	if err := c.Wait(); err != nil {
		if t := strings.TrimSpace(said.String()); t != "" {
			return errors.New(t)
		}
		return err
	}
	if said.Len() > 0 {
		log.Print(strings.TrimSpace(said.String()))
	}
	return nil
}

var (
	pingCount = regexp.MustCompile(`^(\d+) packets transmitted, (\d+) received`)
	pingTimes = regexp.MustCompile(`= ([\d.]+)/([\d.]+)/([\d.]+)/`)
	pingTime  = regexp.MustCompile(`icmp_seq=\d+ .*time=`)
)

func (j *job) ping(ctx context.Context, q *Request) error {
	a, err := j.resolve(ctx, q.Target)
	if err != nil {
		return err
	}
	args := []string{"-n", "-O", "-c", "10", "-i", "0.5", "-W", "2"}
	if q.Mark > 0 {
		args = append(args, "-I", q.Dev, "-m", strconv.Itoa(q.Mark))
	}
	p := &Ping{Lines: []string{}}
	j.set(func(r *Result) { r.Ping = p })
	err = lines(ctx, func(s string) { j.set(func(*Result) { p.line(s) }) }, "/usr/bin/ping", append(args, a.String())...)
	if p.Sent > 0 { // no answer is an answer, too
		return nil
	}
	return err
}

func (p *Ping) line(s string) {
	if s = clean(s, 200); s == "" {
		return
	}
	if len(p.Lines) < 100 {
		p.Lines = append(p.Lines, s)
	}
	if m := pingCount.FindStringSubmatch(s); m != nil {
		p.Sent, _ = strconv.Atoi(m[1])
		p.Received, _ = strconv.Atoi(m[2])
	} else if m := pingTimes.FindStringSubmatch(s); m != nil {
		p.Min, _ = strconv.ParseFloat(m[1], 64)
		p.Avg, _ = strconv.ParseFloat(m[2], 64)
		p.Max, _ = strconv.ParseFloat(m[3], 64)
	} else if pingTime.MatchString(s) {
		p.Received++
	}
}

// Hop is one router on the way.
type Hop struct {
	Address  string  `json:"address,omitempty"` // empty: it does not answer
	Name     string  `json:"name,omitempty"`
	Sent     int     `json:"sent"`
	Received int     `json:"received"`
	Avg      float64 `json:"avg"` // milliseconds
	Best     float64 `json:"best"`
	Worst    float64 `json:"worst"`
}

func (j *job) trace(ctx context.Context, q *Request) error {
	a, err := j.resolve(ctx, q.Target)
	if err != nil {
		return err
	}
	args := []string{"--raw", "-n", "-c", "10", "-i", "1", "-G", "2", "-m", "30"} // faster is only for root
	if q.Mark > 0 {
		args = append(args, "-I", q.Dev, "-M", strconv.Itoa(q.Mark))
	}
	t := &path{target: a.String()}
	var names sync.WaitGroup
	asked := map[string]bool{}
	err = lines(ctx, func(s string) {
		at := t.line(s)
		j.set(func(r *Result) { r.Hops = t.hops() })
		if at != "" && !asked[at] && len(asked) < 60 {
			asked[at] = true
			names.Go(func() {
				c, end := context.WithTimeout(ctx, 3*time.Second)
				defer end()
				if n, err := net.DefaultResolver.LookupAddr(c, at); err == nil && len(n) > 0 {
					j.set(func(r *Result) { t.name(at, clean(strings.TrimSuffix(n[0], "."), 100)); r.Hops = t.hops() })
				}
			})
		}
	}, "/usr/bin/mtr", append(args, a.String())...)
	names.Wait()
	return err
}

// path collects what "mtr --raw" says: "x HOP SEQ" sent, "h HOP ADDRESS",
// "p HOP MICROSECONDS SEQ" answered.
type path struct {
	mu     sync.Mutex
	target string
	all    []Hop
}

// line returns the address if the line names one.
func (t *path) line(s string) string {
	f := strings.Fields(s)
	if len(f) < 3 {
		return ""
	}
	n, err := strconv.Atoi(f[1])
	if err != nil || n < 0 || n > 63 {
		return ""
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for len(t.all) <= n {
		t.all = append(t.all, Hop{})
	}
	h := &t.all[n]
	switch f[0] {
	case "x":
		h.Sent++
	case "h":
		if a, ok := address(f[2]); ok {
			if h.Address != a.String() {
				h.Address, h.Name = a.String(), ""
			}
			return h.Address
		}
	case "p":
		us, _ := strconv.ParseFloat(f[2], 64)
		ms := math.Round(us/10) / 100
		h.Avg = (h.Avg*float64(h.Received) + ms) / float64(h.Received+1)
		if h.Received == 0 || ms < h.Best {
			h.Best = ms
		}
		h.Worst = max(h.Worst, ms)
		h.Received++
	}
	return ""
}

func (t *path) name(address, name string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for i := range t.all {
		if t.all[i].Address == address {
			t.all[i].Name = name
		}
	}
}

// hops ends with the target, or else with the last hop that answered.
func (t *path) hops() []Hop {
	t.mu.Lock()
	defer t.mu.Unlock()
	last := 0
	for i, h := range t.all {
		if h.Address != "" {
			last = i + 1
		}
		if h.Address == t.target {
			break
		}
	}
	return append([]Hop{}, t.all[:last]...)
}

// control sends a connection the chosen way.
func (q *Request) control(_, _ string, c syscall.RawConn) error {
	if q.Mark == 0 {
		return nil
	}
	var err error
	return errors.Join(c.Control(func(fd uintptr) {
		err = errors.Join(syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_MARK, q.Mark), syscall.BindToDevice(int(fd), q.Dev))
	}), err)
}

func (j *job) port(ctx context.Context, q *Request) error {
	a, err := j.resolve(ctx, q.Target)
	if err != nil {
		return err
	}
	d := net.Dialer{Timeout: 6 * time.Second, Control: q.control}
	began := time.Now()
	c, err := d.DialContext(ctx, "tcp", netip.AddrPortFrom(a, uint16(q.Port)).String())
	ms := float64(time.Since(began).Microseconds()) / 1000
	state := "open"
	var slow net.Error
	switch {
	case err == nil:
		c.Close()
	case errors.Is(err, syscall.ECONNREFUSED):
		state = "refused"
	case errors.Is(err, syscall.EHOSTUNREACH), errors.Is(err, syscall.ENETUNREACH):
		state = "unreachable"
	case errors.As(err, &slow) && slow.Timeout():
		state = "silent"
	default:
		return err
	}
	j.set(func(r *Result) { r.Open, r.MS = state, ms })
	return nil
}

// Speed is in bits per second, as seen from the device.
type Speed struct {
	Down float64 `json:"down"`
	Up   float64 `json:"up"`
}

// speed measures with a device that runs "iperf3 -s".
func (j *job) speed(ctx context.Context, q *Request) error {
	s := &Speed{}
	j.set(func(r *Result) { r.Speed = s })
	for _, up := range []bool{false, true} {
		args := []string{"-c", q.Target, "-J", "-t", "5", "--connect-timeout", "4000"}
		if up {
			args = append(args, "-R")
		}
		bps, err := iperf(ctx, args)
		if err != nil {
			return err
		}
		j.set(func(*Result) {
			if up {
				s.Up = bps
			} else {
				s.Down = bps
			}
		})
	}
	return nil
}

func iperf(ctx context.Context, args []string) (bps float64, err error) {
	var out []byte
	done := make(chan struct{})
	go func() {
		defer close(done)
		// It talks to a program of somebody else, so it gets no rights. They end
		// with this thread.
		runtime.LockOSThread()
		if err = capture.DropRights(); err != nil {
			return
		}
		c := exec.CommandContext(ctx, "/usr/bin/iperf3", args...)
		c.Env = []string{"PATH=/usr/bin", "LANG=C.UTF-8", "TMPDIR=/tmp"}
		out, err = c.Output()
	}()
	<-done
	bps, said := iperfResult(out)
	if said != nil {
		return 0, said
	}
	return bps, err
}

func iperfResult(out []byte) (float64, error) {
	var r struct {
		Error string `json:"error"`
		End   struct {
			Received struct {
				BPS float64 `json:"bits_per_second"`
			} `json:"sum_received"`
		} `json:"end"`
	}
	if err := json.Unmarshal(out, &r); err != nil {
		return 0, errors.New("iperf3 gave no result")
	}
	if r.Error != "" {
		if strings.Contains(r.Error, "unable to connect") {
			return 0, errors.New("no answer from iperf3 on this device. Start it there with: iperf3 -s")
		}
		return 0, errors.New(r.Error)
	}
	return r.End.Received.BPS, nil
}
