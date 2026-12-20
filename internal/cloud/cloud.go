// Package cloud is the router's side of the link to our cloud. It is optional,
// and off until the owner links the router. It runs as a user without rights,
// only opens connections to the outside, and can ask thermo-netd for two things:
// the short report that the cloud gets, and to install a newer version.
// SPDX-License-Identifier: AGPL-3.0-or-later
package cloud

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/comfuzio/thermopylae-os/internal/netd"
	"github.com/comfuzio/thermopylae-os/internal/rpc"
)

// Link is what the router remembers. The key never leaves it.
type Link struct {
	Seed    []byte    `json:"seed"`
	Account string    `json:"account"`
	Since   time.Time `json:"since"`
}

// Status is for the web interface and the console.
type Status struct {
	Linked  bool            `json:"linked"`
	Account string          `json:"account,omitempty"`
	Since   *time.Time      `json:"since,omitempty"`
	Contact *time.Time      `json:"contact,omitempty"` // when the cloud last answered
	Problem string          `json:"problem,omitempty"`
	Sent    json.RawMessage `json:"sent,omitempty"`  // the last message, as it was
	Ended   string          `json:"ended,omitempty"` // why there is no link any more
}

type Client struct {
	Dir  string // link.json and ended
	URL  string
	Boot string // another text at each start of the router, to notice copies
	Netd func(op string, args, out any) error

	// Times, which tests shorten.
	Look, Gap, Retry, RetryMax, Copied time.Duration

	http   *http.Client
	mu     sync.Mutex
	link   *Link
	status Status
	stop   context.CancelFunc // ends the conversation
	idle   time.Time          // since when nothing needs this process
	asked  int
	doing  sync.Mutex // one link or unlink at a time
}

func New(dir, url, boot string, ask func(op string, args, out any) error) *Client {
	b := sha256.Sum256([]byte("thermopylae-cloud " + boot))
	c := &Client{Dir: dir, URL: strings.TrimSuffix(strings.TrimSpace(url), "/"), Boot: hex.EncodeToString(b[:16]), Netd: ask,
		Look: 5 * time.Second, Gap: 10 * time.Second, Retry: 5 * time.Second, RetryMax: 15 * time.Minute, Copied: 15 * time.Minute, idle: time.Now()}
	// HTTP/1.1, so that giving up on a request also gives up its connection: it
	// may be dead since another internet connection took over.
	t := &http.Transport{Proxy: nil, Protocols: new(http.Protocols), TLSHandshakeTimeout: 20 * time.Second, IdleConnTimeout: time.Minute, MaxResponseHeaderBytes: 16 << 10}
	t.Protocols.SetHTTP1(true)
	c.http = &http.Client{Transport: t, Timeout: 7 * time.Minute, // the cloud answers within five
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return c
}

// Load reads the link and starts to talk, if there is one.
func (c *Client) Load() error {
	b, err := os.ReadFile(c.file("link.json"))
	if errors.Is(err, os.ErrNotExist) {
		t, _ := os.ReadFile(c.file("ended"))
		c.status.Ended = clean(string(t))
		return nil
	} else if err != nil {
		return err
	}
	l := new(Link)
	if err := json.Unmarshal(b, l); err != nil || len(l.Seed) != ed25519.SeedSize {
		return errors.New("link.json is damaged. Please unlink this router and link it again")
	}
	c.begin(l)
	return nil
}

func (c *Client) file(name string) string { return filepath.Join(c.Dir, name) }

func (c *Client) begin(l *Link) {
	ctx, stop := context.WithCancel(context.Background())
	c.mu.Lock()
	c.link, c.stop = l, stop
	c.status = Status{Linked: true, Account: l.Account, Since: &l.Since}
	c.mu.Unlock()
	go c.talk(ctx, l)
}

// end forgets the link. why is empty if the owner wanted it.
func (c *Client) end(l *Link, why string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.link != l {
		return nil
	}
	if err := os.Remove(c.file("link.json")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	os.Remove(c.file("ended"))
	if why != "" {
		os.WriteFile(c.file("ended"), []byte(why), 0o600)
	}
	if c.stop != nil {
		c.stop()
	}
	c.link, c.stop, c.status, c.idle = nil, nil, Status{Ended: why}, time.Now()
	return nil
}

// Idle tells whether nothing needs this process: systemd starts it again when
// someone asks.
func (c *Client) Idle() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.link == nil && c.asked == 0 && time.Since(c.idle) > time.Minute
}

// Handle answers the web interface and the console.
func (c *Client) Handle(op string, decode func(any) error) (any, error) {
	c.mu.Lock()
	c.asked++
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		c.asked--
		c.idle = time.Now()
		c.mu.Unlock()
	}()
	switch op {
	case "status":
		c.mu.Lock()
		defer c.mu.Unlock()
		s := c.status
		return &s, nil
	case "link":
		var code string
		if err := decode(&code); err != nil {
			return nil, err
		}
		return nil, c.Link(code)
	case "unlink":
		return c.Unlink()
	}
	return nil, fmt.Errorf("unknown operation %q", op)
}

// Link joins the account that made the code.
func (c *Client) Link(code string) error {
	c.doing.Lock()
	defer c.doing.Unlock()
	c.mu.Lock()
	linked := c.link != nil
	c.mu.Unlock()
	if linked {
		return &rpc.Error{Text: "this router is linked already. Unlink it first", Code: 409}
	}
	code = strings.TrimSpace(code)
	if code == "" || len(code) > 40 {
		return &rpc.Error{Text: "please enter the code that the cloud shows", Code: 422}
	}
	r, err := c.report()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	_, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		return err
	}
	l := &Link{Seed: key.Seed(), Since: time.Now().UTC().Truncate(time.Second)}
	var a struct {
		Account string `json:"account"`
	}
	err = c.post(ctx, l, "/v1/link", map[string]any{"code": code, "report": r}, &a)
	var no *refused
	if err != nil && !errors.As(err, &no) && ctx.Err() == nil {
		// Maybe only the answer was lost, and the code is used up by now.
		if c.post(ctx, l, "/v1/sync", map[string]any{"report": r, "boot": c.Boot}, &a) == nil {
			err = nil
		}
	}
	if errors.As(err, &no) {
		return &rpc.Error{Text: "the cloud says: " + no.text, Code: 422}
	} else if err != nil {
		log.Printf("linking: %v", err)
		return &rpc.Error{Text: "the cloud could not be reached. Please check the internet connection and the clock of the router", Code: 422}
	}
	l.Account = clean(a.Account)
	if err := c.save(l); err != nil {
		c.post(ctx, l, "/v1/unlink", struct{}{}, nil)
		return err
	}
	os.Remove(c.file("ended"))
	c.begin(l)
	return nil
}

func (c *Client) save(l *Link) error {
	b, err := json.Marshal(l)
	if err != nil {
		return err
	}
	w, err := os.OpenFile(c.file("link.new"), os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = w.Write(b)
	if err = errors.Join(err, w.Sync(), w.Close()); err != nil {
		return err
	}
	return os.Rename(c.file("link.new"), c.file("link.json"))
}

// Unlinked tells whether the cloud knows that the link is over.
type Unlinked struct {
	Told bool `json:"told"`
}

// Unlink works at once, also when the cloud does not answer.
func (c *Client) Unlink() (*Unlinked, error) {
	c.doing.Lock()
	defer c.doing.Unlock()
	c.mu.Lock()
	l := c.link
	c.mu.Unlock()
	if l == nil { // or the file is damaged
		return &Unlinked{true}, os.RemoveAll(c.file("link.json"))
	}
	if err := c.end(l, ""); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err := c.post(ctx, l, "/v1/unlink", struct{}{}, nil)
	if err != nil {
		log.Printf("unlinking: %v", err)
	}
	return &Unlinked{err == nil}, nil
}

func (c *Client) report() (*netd.CloudReport, error) {
	r := new(netd.CloudReport)
	return r, c.Netd("report", nil, r)
}

// ---- the conversation

// refused is an answer of the cloud other than yes.
type refused struct {
	code  int
	text  string
	after time.Duration
}

func (e *refused) Error() string { return fmt.Sprintf("%d: %s", e.code, e.text) }

func signed(origin, path, when string, body []byte) []byte {
	sum := sha256.Sum256(body)
	return []byte("thermopylae-cloud 1\n" + origin + "\n" + path + "\n" + when + "\n" + hex.EncodeToString(sum[:]))
}

func (c *Client) post(ctx context.Context, l *Link, path string, in, out any) error {
	b, err := json.Marshal(in)
	if err != nil {
		return err
	}
	q, err := http.NewRequestWithContext(ctx, "POST", c.URL+path, bytes.NewReader(b))
	if err != nil {
		return err
	}
	key, when := ed25519.NewKeyFromSeed(l.Seed), strconv.FormatInt(time.Now().Unix(), 10)
	q.Header.Set("User-Agent", "thermopylae-os")
	q.Header.Set("Content-Type", "application/json")
	q.Header.Set("Thermo-Key", base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey)))
	q.Header.Set("Thermo-Time", when)
	q.Header.Set("Thermo-Signature", base64.StdEncoding.EncodeToString(ed25519.Sign(key, signed(c.URL, path, when, b))))
	a, err := c.http.Do(q)
	if err != nil {
		return err
	}
	defer a.Body.Close()
	b, err = io.ReadAll(io.LimitReader(a.Body, 64<<10))
	if err != nil {
		return err
	}
	if a.StatusCode == 200 || a.StatusCode == 204 {
		if out == nil {
			return nil
		}
		return json.Unmarshal(b, out)
	}
	var e struct {
		Error string `json:"error"`
	}
	// Only our cloud says it like this. A proxy in between does not.
	if json.Unmarshal(b, &e) != nil || e.Error == "" || a.StatusCode < 400 || a.StatusCode > 499 {
		return errors.New("the cloud answers with " + a.Status)
	}
	n, _ := strconv.Atoi(a.Header.Get("Retry-After"))
	return &refused{a.StatusCode, clean(e.Error), time.Duration(min(max(n, 0), 3600)) * time.Second}
}

type reply struct {
	Account string `json:"account"`
	Copied  bool   `json:"copied"`
	Order   *struct {
		ID      string `json:"id"`
		Version string `json:"version"`
	} `json:"order"`
}

type progress struct {
	ID    string `json:"id"`
	State string `json:"state"`
	Error string `json:"error,omitempty"`
}

type message struct {
	Report *netd.CloudReport `json:"report"`
	Boot   string            `json:"boot"`
	Order  *progress         `json:"order,omitempty"`
	Wait   bool              `json:"wait"` // answer when there is something to do
}

var errChanged = errors.New("there is something new to tell")

// talk keeps one request open: the cloud answers it when there is something to
// do, or after some minutes. It ends with the link.
func (c *Client) talk(ctx context.Context, l *Link) {
	var order *netd.CloudOrder
	wait, failures := false, 0
	for ctx.Err() == nil {
		start := time.Now()
		r, err := c.report()
		if err != nil { // thermo-netd restarts
			log.Print(err)
			sleep(ctx, c.Look)
			continue
		}
		m := message{Report: r, Boot: c.Boot, Wait: wait}
		if order != nil {
			m.Order = &progress{order.ID, order.State, order.Error}
		}
		c.mu.Lock()
		if c.link == l {
			c.status.Sent, _ = json.Marshal(m)
		}
		c.mu.Unlock()

		var a reply
		q, cancel := context.WithCancelCause(ctx)
		watched := make(chan *netd.CloudOrder, 1)
		go func() { watched <- c.watch(q, cancel, r, order) }()
		err = c.post(q, l, "/v1/sync", m, &a)
		changed := err != nil && errors.Is(context.Cause(q), errChanged)
		cancel(nil)
		order = <-watched

		var no *refused
		pause := time.Duration(0)
		switch {
		case ctx.Err() != nil:
			return
		case changed: // nothing is wrong
			wait, failures = false, 0
			pause = c.Gap - time.Since(start) // a connection that flaps is no reason to hurry
			if order != nil {
				pause = min(pause, c.Look)
			}
		case errors.As(err, &no) && no.code == http.StatusGone:
			log.Print("the cloud removed this router from its account")
			if err := c.end(l, "The router was removed from its account in the cloud on "+time.Now().UTC().Format(time.DateOnly)+"."); err != nil {
				log.Print(err)
				sleep(ctx, c.RetryMax)
				continue
			}
			return
		case err != nil:
			wait = false
			pause = min(c.Retry<<min(failures, 20), c.RetryMax)
			failures++
			if no != nil {
				pause = max(pause, no.after)
				c.say(l, "The cloud says: "+no.text)
			} else {
				log.Printf("the cloud: %v", err)
				c.say(l, "The cloud cannot be reached. The router tries again by itself.")
			}
			pause = pause/2 + rand.N(pause/2+1) // so that not all routers come back at once
		case a.Copied:
			wait, order = false, nil
			pause = c.Copied
			c.answered(l, a.Account, "Two routers use this link, probably because a virtual machine was copied. Unlink both, and link each of them again.")
		default:
			wait, failures = true, 0
			c.answered(l, a.Account, "")
			if a.Order == nil {
				order = nil
			} else if order == nil || order.ID != a.Order.ID {
				order = c.update(a.Order.ID, a.Order.Version)
				wait = false
			}
			// Also if a broken cloud answers at once, again and again.
			pause = c.Look/5 - time.Since(start)
		}
		sleep(ctx, pause)
	}
}

// watch ends a waiting request when the cloud should hear something new, and
// returns the order as it is by then.
func (c *Client) watch(ctx context.Context, cancel context.CancelCauseFunc, sent *netd.CloudReport, order *netd.CloudOrder) *netd.CloudOrder {
	was := essence(sent)
	for {
		if !sleep(ctx, c.Look) {
			return order
		}
		if order != nil && order.State == "working" {
			now := c.update(order.ID, order.Version)
			if now.State != order.State {
				cancel(errChanged)
				return now
			}
		}
		if r, err := c.report(); err == nil && essence(r) != was {
			cancel(errChanged)
			return order
		}
	}
}

// essence is the part of a report whose change the cloud hears at once.
func essence(r *netd.CloudReport) string {
	x := *r
	x.Uptime = 0
	b, _ := json.Marshal(x)
	return string(b)
}

// update hands an order to thermo-netd, which decides about it.
func (c *Client) update(id, version string) *netd.CloudOrder {
	o := new(netd.CloudOrder)
	err := c.Netd("update", [2]string{id, version}, o)
	var no *rpc.Error
	switch {
	case errors.As(err, &no):
		return &netd.CloudOrder{ID: id, Version: version, State: "refused", Error: no.Text}
	case err != nil: // it restarts; asking again is harmless
		return &netd.CloudOrder{ID: id, Version: version, State: "working"}
	}
	return o
}

func (c *Client) say(l *Link, problem string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.link == l {
		c.status.Problem = problem
	}
}

func (c *Client) answered(l *Link, account, problem string) {
	now := time.Now().UTC().Truncate(time.Second)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.link == l {
		c.status.Contact, c.status.Problem, c.status.Account = &now, problem, clean(account)
	}
}

// sleep returns false if ctx ended before.
func sleep(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

var spaces = regexp.MustCompile(`\s+`)

// clean makes text of the cloud fit for a page and a terminal.
func clean(s string) string {
	s = strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(s, ""))
	if r := []rune(strings.TrimSpace(spaces.ReplaceAllString(s, " "))); len(r) > 300 {
		return string(r[:300])
	} else {
		return string(r)
	}
}
