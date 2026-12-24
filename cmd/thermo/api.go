package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"slices"
	"strings"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/api"
	"github.com/comfuzio/thermopylae-os/internal/rpc"
	"github.com/comfuzio/thermopylae-os/internal/terminal"
)

// runAPI serves the web interface. It runs as the user thermo-api.
func runAPI([]string) error {
	certs := &api.Certificates{Dir: os.Getenv("STATE_DIRECTORY")}
	s := &http.Server{
		Handler:           api.New(os.DirFS("/usr/share/thermopylae/web")).Handler(),
		TLSConfig:         &tls.Config{GetCertificate: certs.Get, MinVersion: tls.VersionTLS12},
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    16 << 10,
		// With HTTP/2 a browser would keep waiting on one dead connection after a
		// change. With HTTP/1.1 it opens a new one for each attempt.
		Protocols: new(http.Protocols),
		// Browsers that do not trust the certificate yet would fill the journal.
		ErrorLog: log.New(io.Discard, "", 0),
	}
	s.Protocols.SetHTTP1(true)
	l, err := net.Listen("tcp", ":443")
	if err != nil {
		return err
	}
	ready()
	return s.ServeTLS(api.PerAddress(l, 64), "", "")
}

// auth checks one password. systemd starts it for each login, with the
// connection as standard input, so nothing with access to the password file
// keeps running.
func auth([]string) error {
	c, err := net.FileConn(os.Stdin)
	if err != nil {
		return err
	}
	rpc.Answer(c, func(op string, decode func(any) error) (any, error) {
		var q api.Credentials
		if err := decode(&q); op != "login" || err != nil {
			return nil, errors.New("not understood")
		}
		start := time.Now()
		if err := checkPassword(q); err != nil {
			// The same answer, at the same time, whatever was wrong.
			time.Sleep(time.Until(start.Add(1500 * time.Millisecond)))
			return nil, errors.New("wrong user name or password")
		}
		pass, err := terminal.System.New(q.User, api.Longest)
		if err != nil {
			log.Printf("this login cannot open a terminal: %v", err)
		}
		return pass, nil
	})
	return nil
}

// isAdmin fails unless this is an administrator whose account may be used.
func isAdmin(name string) error {
	if !userName.MatchString(name) {
		return errors.New("not a valid name")
	}
	u, err := user.Lookup(name)
	if err != nil {
		return err
	}
	groups, err := u.GroupIds()
	if err != nil {
		return err
	}
	admins, err := user.LookupGroup("wheel")
	if err != nil {
		return err
	}
	if u.Uid == "0" || !slices.Contains(groups, admins.Gid) {
		return errors.New("not an administrator")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "/usr/bin/unix_chkpwd", name, "chkexpiry").Run()
}

func checkPassword(q api.Credentials) error {
	if q.Password == "" || strings.ContainsRune(q.Password, 0) {
		return errors.New("not a valid password")
	}
	if err := isAdmin(q.User); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	// PAM's own helper, which knows every kind of password hash.
	cmd := exec.CommandContext(ctx, "/usr/bin/unix_chkpwd", q.User, "nonull")
	cmd.Stdin = strings.NewReader(q.Password + "\x00")
	return cmd.Run()
}

// apiHealth fails if the web interface does not answer.
func apiHealth() error {
	c := http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}} // we are talking to ourselves
	r, err := c.Get("https://127.0.0.1/api/status")
	if err != nil {
		return err
	}
	r.Body.Close()
	if r.StatusCode != http.StatusUnauthorized {
		return fmt.Errorf("the web interface answers with %s", r.Status)
	}
	return nil
}
