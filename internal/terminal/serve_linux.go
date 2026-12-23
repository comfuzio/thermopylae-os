package terminal

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/comfuzio/thermopylae-os/internal/rpc"
)

// Guard decides who gets a shell, and which one.
type Guard struct {
	// Allowed fails with an *rpc.Error if the terminal is turned off.
	Allowed func() error
	Check   func(user, password string) error
	// Opened tells the administrator. Without that, there is no shell.
	Opened func(user, from string) error
	Shell  func(user string) *exec.Cmd
	Idle   time.Duration
	Every  time.Duration // how often to ask whether it is still allowed
}

// Serve handles one connection, until the shell or the browser is gone.
func (g Guard) Serve(c net.Conn) error {
	defer c.Close()
	in := reader(c)
	var mu sync.Mutex
	send := func(o Output) error {
		mu.Lock()
		defer mu.Unlock()
		return json.NewEncoder(c).Encode(o)
	}
	refuse := func(text string, code int) error {
		send(Output{Error: text, Code: code})
		return nil
	}

	c.SetReadDeadline(time.Now().Add(10 * time.Second))
	var q Open
	if err := in.next(&q); err != nil {
		return nil // nobody asked for anything
	}
	c.SetReadDeadline(time.Time{})
	if err := g.Allowed(); err != nil {
		if no := (*rpc.Error)(nil); errors.As(err, &no) {
			return refuse(no.Text, 409)
		}
		return errors.Join(err, refuse("the router could not check whether the terminal is allowed", 503))
	}
	start := time.Now()
	if err := g.Check(q.User, q.Password); err != nil {
		// The same answer, at the same time, whatever was wrong.
		time.Sleep(time.Until(start.Add(1500 * time.Millisecond)))
		return refuse("wrong password", 401)
	}
	if err := g.Opened(q.User, q.From); err != nil {
		return errors.Join(err, refuse("the router could not record that the terminal was opened", 503))
	}

	if !q.Size.valid() {
		q.Size = Size{80, 24}
	}
	cmd := g.Shell(q.User)
	pty, err := run(cmd, q.Size)
	if err != nil {
		return errors.Join(err, refuse("the shell did not start", 500))
	}
	if err := send(Output{}); err != nil {
		stop(cmd, pty)
		return nil
	}

	// Whoever finishes first says why.
	end := make(chan string, 4)
	alive := make(chan struct{}, 1)
	go func() { // keys
		for {
			var i Input
			if err := in.next(&i); err != nil {
				end <- ""
				return
			}
			if i.Size.valid() {
				resize(pty, i.Size)
			}
			if len(i.Data) > 0 {
				select {
				case alive <- struct{}{}:
				default:
				}
				if _, err := pty.Write(i.Data); err != nil {
					return // the shell is gone, and the other side says so
				}
			}
		}
	}()
	go func() { // what the shell writes
		b := make([]byte, 32<<10)
		for {
			n, err := pty.Read(b)
			if n > 0 && send(Output{Data: b[:n]}) != nil {
				end <- ""
				return
			}
			if err != nil {
				end <- EndExit
				return
			}
		}
	}()

	idle := time.NewTimer(g.Idle)
	defer idle.Stop()
	ask := time.NewTicker(g.Every)
	defer ask.Stop()
	why := ""
wait:
	for {
		select {
		case why = <-end:
			break wait
		case <-alive:
			idle.Reset(g.Idle)
		case <-idle.C:
			why = EndIdle
			break wait
		case <-ask.C:
			// thermo-netd may be restarting. Only a clear no ends the terminal.
			if no := (*rpc.Error)(nil); errors.As(g.Allowed(), &no) {
				why = EndOff
				break wait
			}
		}
	}
	stop(cmd, pty)
	if why != "" {
		c.SetWriteDeadline(time.Now().Add(5 * time.Second))
		send(Output{End: why})
	}
	return nil
}

// run starts cmd on a terminal of its own.
func run(cmd *exec.Cmd, size Size) (*os.File, error) {
	pty, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, err
	}
	var n uint32
	var unlock int32
	err = ioctl(pty, syscall.TIOCGPTN, unsafe.Pointer(&n))
	if err == nil {
		err = ioctl(pty, syscall.TIOCSPTLCK, unsafe.Pointer(&unlock))
	}
	if err == nil {
		err = resize(pty, size)
	}
	var tty *os.File
	if err == nil {
		tty, err = os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|syscall.O_NOCTTY, 0)
	}
	if err != nil {
		pty.Close()
		return nil, err
	}
	defer tty.Close()
	cmd.Stdin, cmd.Stdout, cmd.Stderr = tty, tty, tty
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	if err := cmd.Start(); err != nil {
		pty.Close()
		return nil, err
	}
	return pty, nil
}

// stop hangs up, as a modem would. What does not listen is killed.
func stop(cmd *exec.Cmd, pty *os.File) {
	var front int32
	if ioctl(pty, syscall.TIOCGPGRP, unsafe.Pointer(&front)) != nil {
		front = 0
	}
	pty.Close()
	gone := make(chan struct{})
	go func() { cmd.Wait(); close(gone) }()
	group := func(s syscall.Signal) {
		syscall.Kill(-cmd.Process.Pid, s)
		if front > 1 && int(front) != cmd.Process.Pid {
			syscall.Kill(-int(front), s)
		}
	}
	group(syscall.SIGHUP)
	select {
	case <-gone:
	case <-time.After(3 * time.Second):
	}
	group(syscall.SIGKILL)
	<-gone
}

func resize(pty *os.File, s Size) error {
	w := struct{ rows, cols, x, y uint16 }{s.Rows, s.Cols, 0, 0}
	return ioctl(pty, syscall.TIOCSWINSZ, unsafe.Pointer(&w))
}

func ioctl(f *os.File, what uintptr, arg unsafe.Pointer) error {
	c, err := f.SyscallConn()
	if err != nil {
		return err
	}
	var no syscall.Errno
	if err := c.Control(func(fd uintptr) { _, _, no = syscall.Syscall(syscall.SYS_IOCTL, fd, what, uintptr(arg)) }); err != nil {
		return err
	}
	if no != 0 {
		return no
	}
	return nil
}
