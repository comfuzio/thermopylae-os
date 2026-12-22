package capture

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	tcpdump = "/usr/bin/tcpdump"
	perTick = 20  // packets shown as text in each second
	kept    = 200 // lines of text
	// The kernel hands packets over when a block is full, or after a second.
	// Whoever ends earlier loses the last ones.
	batch = 1200 * time.Millisecond
)

var dropped = regexp.MustCompile(`(\d+) packets? dropped by (?:kernel|interface)`)

// command is how tcpdump records. Not promiscuous: only what reaches the router.
func command(q *Request) []string {
	snap := headers
	if q.Full {
		snap = 262144
	}
	args := []string{"-i", q.Dev, "-p", "-n", "-B", "8192", "-s", strconv.Itoa(snap), "-U", "-w", "-"}
	if q.Filter != "" {
		args = append(args, "--", q.Filter)
	}
	return args
}

// Run records what RequestFile asks for, until the time or the space is used up
// or systemd stops it. systemd starts it as a user of its own.
func Run() error {
	state, run := os.Getenv("STATE_DIRECTORY"), os.Getenv("RUNTIME_DIRECTORY")
	if state == "" || run == "" {
		return errors.New("only systemd runs this")
	}
	var q Request
	if !Read(RequestFile, &q) || !id.MatchString(q.ID) {
		return fmt.Errorf("%s cannot be read", RequestFile)
	}
	// Leftovers of a recording that was cut off, by a power failure for example.
	files, _ := filepath.Glob(filepath.Join(state, "*.pcap"))
	for _, f := range files {
		if _, err := os.Stat(strings.TrimSuffix(f, ".pcap") + ".json"); err != nil {
			os.Remove(f)
		}
	}
	List(state, time.Now())
	r := &recorder{c: Capture{Request: q, State: "running", Started: time.Now().UTC(), Lines: []string{}}, live: filepath.Join(run, "status.json")}
	defer os.Remove(r.live)
	r.save()
	err := r.record(filepath.Join(state, q.ID+".pcap"), free(state))
	if err != nil {
		log.Print(err)
		r.c.State, r.c.Problem = "failed", err.Error()
	} else {
		r.c.State = "done"
	}
	r.c.Updated = time.Now().UTC()
	return write(filepath.Join(state, q.ID+".json"), &r.c)
}

// free is how many bytes the files may still take.
func free(dir string) int64 {
	var s syscall.Statfs_t
	if err := syscall.Statfs(dir, &s); err != nil {
		return 0
	}
	return int64(s.Bavail)*int64(s.Bsize) - 300<<20
}

type recorder struct {
	mu   sync.Mutex
	c    Capture
	live string
}

func (r *recorder) save() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.c.Updated = time.Now().UTC()
	if err := write(r.live, &r.c); err != nil {
		log.Print(err)
	}
}

func (r *recorder) record(file string, space int64) error {
	limit := int64(r.c.MB) << 20
	out, err := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o640)
	if err != nil {
		return err
	}
	defer out.Close()
	if space < limit {
		return errors.New("there is not enough free space on the disk")
	}
	c := exec.Command(tcpdump, command(&r.c.Request)...)
	c.Env = []string{"PATH=/usr/bin", "LANG=C.UTF-8"}
	pipe, err := c.StdoutPipe()
	if err != nil {
		return err
	}
	var said bytes.Buffer
	c.Stderr = &said
	if err := c.Start(); err != nil {
		return err
	}
	stop := make(chan string, 4)
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT)
	defer signal.Stop(sig)
	finished := make(chan struct{})
	why := ""
	var waiting sync.WaitGroup
	waiting.Go(func() {
		end := time.NewTimer(time.Duration(r.c.Seconds) * time.Second)
		defer end.Stop()
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			reason := ""
			select {
			case <-finished:
				return
			case <-tick.C:
				r.save()
				continue
			case <-end.C:
				reason = "time"
			case <-sig:
				reason = "stopped"
			case reason = <-stop:
			}
			if why != "" {
				continue
			}
			why = reason
			if reason == "time" || reason == "stopped" {
				select {
				case <-time.After(batch):
				case <-stop:
				case <-finished:
					return
				}
			}
			c.Process.Signal(syscall.SIGINT)
		}
	})

	text := newText(r)
	w := bufio.NewWriterSize(out, 256<<10)
	err = r.copy(w, bufio.NewReaderSize(pipe, 1<<20), limit, text, func() { stop <- "size" })
	if err != nil {
		stop <- "" // no use in going on
	}
	io.Copy(io.Discard, pipe)
	ended := c.Wait()
	close(finished)
	waiting.Wait()
	text.close()
	err = errors.Join(err, w.Flush(), out.Sync())
	for _, m := range dropped.FindAllStringSubmatch(said.String(), -1) {
		n, _ := strconv.ParseInt(m[1], 10, 64)
		r.c.Dropped += n
	}
	r.c.End = why
	switch {
	case err != nil:
		return err
	case why != "":
		return nil
	case r.c.Bytes > 0: // it was recording
		r.c.End = "gone"
		return nil
	}
	return problem(said.String(), ended)
}

// problem is what tcpdump said about why it did not start.
func problem(said string, err error) error {
	lines := strings.Split(strings.TrimSpace(said), "\n")
	last := strings.TrimPrefix(lines[len(lines)-1], "tcpdump: ")
	if last == "" && err != nil {
		last = err.Error()
	}
	if len(last) > 300 {
		last = last[:300]
	}
	return errors.New(strings.ToValidUTF8(last, "?"))
}

// copy takes the packets one by one, so that the file ends with a whole one.
func (r *recorder) copy(w io.Writer, in io.Reader, limit int64, text *text, full func()) error {
	head := make([]byte, 24)
	if _, err := io.ReadFull(in, head); err != nil {
		return nil // tcpdump did not start, and says why
	}
	var order binary.ByteOrder = binary.LittleEndian
	switch {
	case binary.LittleEndian.Uint32(head) == 0xa1b2c3d4, binary.LittleEndian.Uint32(head) == 0xa1b23c4d:
	case binary.BigEndian.Uint32(head) == 0xa1b2c3d4, binary.BigEndian.Uint32(head) == 0xa1b23c4d:
		order = binary.BigEndian
	default:
		return errors.New("tcpdump sent something else than packets")
	}
	if _, err := w.Write(head); err != nil {
		return err
	}
	text.start(head)
	r.mu.Lock()
	r.c.Bytes = int64(len(head))
	r.mu.Unlock()
	buf := make([]byte, 16+262144)
	for {
		if _, err := io.ReadFull(in, buf[:16]); err != nil {
			return nil // the end
		}
		n := order.Uint32(buf[8:])
		if n > 262144 {
			return errors.New("tcpdump sent a packet that cannot be")
		}
		p := buf[:16+n]
		if _, err := io.ReadFull(in, p[16:]); err != nil {
			return nil
		}
		if r.c.Bytes+int64(len(p)) > limit {
			full()
			return nil
		}
		if _, err := w.Write(p); err != nil {
			return fmt.Errorf("the file could not be written: %w", err)
		}
		r.mu.Lock()
		r.c.Packets++
		r.c.Bytes += int64(len(p))
		r.mu.Unlock()
		text.packet(p)
	}
}

// text turns some of the packets into lines to read, with a second tcpdump that
// has no rights at all: it takes apart what strangers sent.
type text struct {
	packets chan []byte
	second  int64
	count   int
	done    chan struct{}
	r       *recorder
	off     bool // in tests
}

func newText(r *recorder) *text {
	return &text{packets: make(chan []byte, 2*perTick), done: make(chan struct{}), r: r}
}

func (t *text) start(head []byte) {
	if t.off {
		return
	}
	head = bytes.Clone(head)
	go func() {
		defer close(t.done)
		// The rights end with this thread, and what it starts has none.
		runtime.LockOSThread()
		if err := DropRights(); err != nil {
			log.Printf("no text of the packets: %v", err)
			for range t.packets {
			}
			return
		}
		c := exec.Command(tcpdump, "-n", "-tttt", "-l", "-r", "-")
		c.Env = []string{"PATH=/usr/bin", "LANG=C.UTF-8", "TZ=UTC"}
		in, err1 := c.StdinPipe()
		out, err2 := c.StdoutPipe()
		if err := errors.Join(err1, err2); err != nil {
			log.Print(err)
			return
		}
		if err := c.Start(); err != nil {
			log.Print(err)
			for range t.packets {
			}
			return
		}
		go func() {
			in.Write(head)
			for p := range t.packets {
				in.Write(p) // after an error, the rest is only taken away
			}
			in.Close()
		}()
		s := bufio.NewScanner(out)
		s.Buffer(nil, 1<<20)
		for s.Scan() {
			t.r.line(s.Text())
		}
		io.Copy(io.Discard, out)
		c.Wait()
	}()
}

func (r *recorder) line(s string) {
	s = strings.Map(func(c rune) rune {
		if c < ' ' || c == 0x7f {
			return ' '
		}
		return c
	}, strings.ToValidUTF8(s, "?"))
	if strings.TrimSpace(s) == "" {
		return
	}
	if c := []rune(s); len(c) > 300 {
		s = string(c[:300]) + "…"
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.c.Lines = append(r.c.Lines, s)
	if n := len(r.c.Lines); n > kept {
		r.c.Lines = slices.Clone(r.c.Lines[n-kept:])
	}
}

// packet shows a packet, unless there were enough in this second. Recording
// never waits for it.
func (t *text) packet(p []byte) {
	if now := time.Now().Unix(); now != t.second {
		t.second, t.count = now, 0
	}
	if t.count++; t.count > perTick {
		return
	}
	select {
	case t.packets <- bytes.Clone(p):
	default:
	}
}

func (t *text) close() {
	close(t.packets)
	if t.r.c.Bytes == 0 {
		return // never started
	}
	select {
	case <-t.done:
	case <-time.After(5 * time.Second):
	}
}
