package alerts

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"strconv"
	"strings"
	"time"
)

// Email sends through a mail server, always encrypted: STARTTLS on the
// submission port, or TLS from the start.
type Email struct {
	Server   string
	Port     int
	TLS      bool // TLS from the start (port 465) instead of STARTTLS
	User     string
	Password string
	From     string
	To       []string
	// Roots are the certificates trusted; the system's if nil. For tests.
	Roots *x509.CertPool
}

// CheckMailServer says whether a name can be a mail server.
func CheckMailServer(s string) error {
	if s == "" || len(s) > 253 || strings.ContainsAny(s, " :/@") {
		return fmt.Errorf("the mail server is a name like smtp.example.com, without a port")
	}
	return nil
}

// Send sends one message. Its first line is the subject.
func (e Email) Send(ctx context.Context, text string) error {
	msg, err := e.message(text, time.Now())
	if err != nil {
		return &Refused{Text: err.Error()}
	}
	addr := net.JoinHostPort(e.Server, strconv.Itoa(e.Port))
	conf := &tls.Config{ServerName: e.Server, RootCAs: e.Roots, MinVersion: tls.VersionTLS12}
	d := net.Dialer{Timeout: 20 * time.Second}
	var conn net.Conn
	if e.TLS {
		conn, err = (&tls.Dialer{NetDialer: &d, Config: conf}).DialContext(ctx, "tcp", addr)
	} else {
		conn, err = d.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return mailError("cannot reach the mail server", err)
	}
	defer conn.Close()
	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(time.Minute)
	}
	conn.SetDeadline(deadline)
	c, err := smtp.NewClient(conn, e.Server)
	if err != nil {
		return mailError("the mail server did not greet", err)
	}
	defer c.Close()
	if !e.TLS {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return &Refused{Text: "the mail server does not offer STARTTLS, and mail is never sent unencrypted: choose TLS, or another server"}
		}
		if err := c.StartTLS(conf); err != nil {
			return mailError("STARTTLS failed", err)
		}
	}
	if e.User != "" {
		if err := c.Auth(smtp.PlainAuth("", e.User, e.Password, e.Server)); err != nil {
			return mailError("the mail server refused the login", err)
		}
	}
	if err := c.Mail(address(e.From)); err != nil {
		return mailError("the mail server refused the sender", err)
	}
	for _, to := range e.To {
		if err := c.Rcpt(address(to)); err != nil {
			return mailError("the mail server refused "+address(to), err)
		}
	}
	w, err := c.Data()
	if err != nil {
		return mailError("the mail server refused the message", err)
	}
	if _, err := w.Write(msg); err != nil {
		return mailError("sending the message failed", err)
	}
	if err := w.Close(); err != nil {
		return mailError("the mail server refused the message", err)
	}
	c.Quit()
	return nil
}

func address(s string) string {
	if a, err := mail.ParseAddress(s); err == nil {
		return a.Address
	}
	return s
}

// message is the mail itself: plain text, quoted-printable, a subject made
// from the first line.
func (e Email) message(text string, now time.Time) ([]byte, error) {
	from, err := mail.ParseAddress(e.From)
	if err != nil {
		return nil, fmt.Errorf("from %q is not an email address", e.From)
	}
	var to []string
	for _, t := range e.To {
		a, err := mail.ParseAddress(t)
		if err != nil {
			return nil, fmt.Errorf("to %q is not an email address", t)
		}
		to = append(to, a.String())
	}
	subject, _, _ := strings.Cut(text, "\n")
	subject = cut(strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f {
			return ' '
		}
		return r
	}, subject), 120)
	id := make([]byte, 12)
	rand.Read(id)
	domain := from.Address[strings.LastIndexByte(from.Address, '@')+1:]
	var b bytes.Buffer
	h := func(k, v string) { fmt.Fprintf(&b, "%s: %s\r\n", k, v) }
	h("From", from.String())
	h("To", strings.Join(to, ", "))
	h("Subject", mime.QEncoding.Encode("utf-8", subject))
	h("Date", now.Format(time.RFC1123Z))
	h("Message-ID", "<"+hex.EncodeToString(id)+"@"+domain+">")
	h("Auto-Submitted", "auto-generated")
	h("MIME-Version", "1.0")
	h("Content-Type", "text/plain; charset=utf-8")
	h("Content-Transfer-Encoding", "quoted-printable")
	b.WriteString("\r\n")
	q := quotedprintable.NewWriter(&b)
	q.Write([]byte(strings.ReplaceAll(text, "\n", "\r\n") + "\r\n"))
	q.Close()
	return b.Bytes(), nil
}

// mailError sorts a failure: what the server refused for good (5xx), a bad
// certificate, or something worth trying again.
func mailError(what string, err error) error {
	var p *textproto.Error
	if errors.As(err, &p) {
		if p.Code >= 500 {
			return &Refused{Status: p.Code, Text: fmt.Sprintf("%s: %d %s", what, p.Code, p.Msg)}
		}
		return &Temporary{Err: fmt.Errorf("%s: %d %s", what, p.Code, p.Msg)}
	}
	var cert *tls.CertificateVerificationError
	var host x509.HostnameError
	var auth x509.UnknownAuthorityError
	if errors.As(err, &cert) || errors.As(err, &host) || errors.As(err, &auth) {
		return &Refused{Text: fmt.Sprintf("the mail server's certificate is not valid: %v", err)}
	}
	if strings.Contains(err.Error(), "unencrypted connection") { // from smtp.PlainAuth
		return &Refused{Text: what + ": " + err.Error()}
	}
	return &Temporary{Err: fmt.Errorf("%s: %v", what, err)}
}
