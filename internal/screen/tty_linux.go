package screen

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

func ioctl(f *os.File, request uintptr, p unsafe.Pointer) error {
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), request, uintptr(p)); e != 0 {
		return e
	}
	return nil
}

func space(path string) (used, free int64, device uint64, ok bool) {
	var s syscall.Statfs_t
	var t syscall.Stat_t
	if syscall.Statfs(path, &s) != nil || syscall.Stat(path, &t) != nil || s.Blocks == 0 {
		return
	}
	return int64(s.Blocks-s.Bfree) * int64(s.Bsize), int64(s.Bavail) * int64(s.Bsize), uint64(t.Dev), true
}

// again is how often everything is drawn anew: a message of the kernel may have
// written over it, or a serial terminal was connected only now.
const again = 10 * time.Second

// Run shows the screen until somebody typed a user name, and returns it. The
// caller starts the login on the same terminal. status is a file.
func Run(tty *os.File, version, status string, emergency func() error) (string, error) {
	var old syscall.Termios
	if err := ioctl(tty, syscall.TCGETS, unsafe.Pointer(&old)); err != nil {
		return "", err
	}
	raw := old
	raw.Lflag &^= syscall.ICANON | syscall.ECHO | syscall.ISIG | syscall.IEXTEN
	raw.Iflag &^= syscall.IXON | syscall.ICRNL | syscall.INLCR | syscall.IGNCR
	raw.Iflag |= syscall.IGNBRK
	raw.Cc[syscall.VMIN], raw.Cc[syscall.VTIME] = 1, 0
	const drain = 0x5403 // TCSETSW
	if err := ioctl(tty, drain, unsafe.Pointer(&raw)); err != nil {
		return "", err
	}
	defer ioctl(tty, drain, unsafe.Pointer(&old))

	keys := make(chan string)
	go func() {
		defer close(keys)
		b := make([]byte, 256)
		for {
			n, err := tty.Read(b)
			if err != nil || n == 0 {
				return
			}
			keys <- string(b[:n])
		}
	}()

	var (
		in         Input
		meter      = Meter{Space: space}
		figures    = meter.Measure(time.Now())
		shown      []string
		w, h       int
		full       time.Time
		asked      time.Time // the serial terminal, for its size
		done       = make(chan error, 1)
		host, _    = os.Hostname()
		statusText string
	)
	show := func(now time.Time) error {
		in.tick(now)
		var size struct{ rows, cols, x, y uint16 }
		_ = ioctl(tty, syscall.TIOCGWINSZ, unsafe.Pointer(&size))
		serial := size.rows == 0 || size.cols == 0
		nw, nh := int(size.cols), int(size.rows)
		if serial {
			if nw, nh = 80, 24; in.Rows >= 10 && in.Cols >= 40 {
				nw, nh = in.Cols, in.Rows
			}
		}
		var b strings.Builder
		b.WriteString("\x1b[?25l")
		if nw != w || nh != h {
			w, h, shown, full = nw, nh, nil, now
			b.WriteString("\x1b[0m\x1b[2J")
		} else if now.Sub(full) >= again {
			shown, full = nil, now
		}
		if shown == nil && serial && in.Name == "" {
			b.WriteString("\x1b[999;999H\x1b[6n") // it answers with its last row and column
			asked = now
		}
		rows, row, column := draw(View{version, host, statusText, figures, &in}, w, h)
		for i, r := range rows {
			if i >= len(shown) || shown[i] != r {
				fmt.Fprintf(&b, "\x1b[%d;1H%s\x1b[K", i+1, r)
			}
		}
		shown = rows
		fmt.Fprintf(&b, "\x1b[%d;%dH\x1b[?25h", row, column)
		_, err := tty.WriteString(b.String())
		return err
	}
	measure := func(now time.Time) {
		figures = meter.Measure(now)
		if h, err := os.Hostname(); err == nil {
			host = h
		}
		b, _ := os.ReadFile(status)
		statusText = string(b)
	}
	measure(time.Now())
	if err := show(time.Now()); err != nil {
		return "", err
	}
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case now := <-tick.C:
			measure(now)
		case s, ok := <-keys:
			if !ok {
				return "", errors.New("the terminal is gone")
			}
			now := time.Now()
			switch in.Type(s, now, View{Status: statusText}.emergency()) {
			case Login:
				// An answer about the size must not end up in the password.
				if in.Rows == 0 && now.Sub(asked) < 500*time.Millisecond {
					time.Sleep(500*time.Millisecond - now.Sub(asked))
				}
				err := show(now)
				tty.WriteString("\r\n")
				return in.Name, err
			case Emergency:
				in.say(now.Add(time.Minute), "Cutting every connection ...")
				go func() { done <- emergency() }()
			}
		case err := <-done:
			if err != nil {
				in.say(time.Now(), "It did NOT work: "+parse(err.Error()).text())
			} else {
				in.say(time.Now(), "Every connection is cut. Log in to end it: thermo emergency off")
			}
		}
		if err := show(time.Now()); err != nil {
			return "", err
		}
	}
}
