package assistant

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/rpc"
)

// Settings is what the owner chose. Keys never leave this process except to
// their own provider.
type Settings struct {
	On       bool              `json:"on"`
	Provider string            `json:"provider"`
	Model    string            `json:"model"`
	URL      string            `json:"url,omitempty"` // for your own model
	Keys     map[string]string `json:"keys,omitempty"`
}

// Status is for the web interface: the settings without the keys.
type Status struct {
	On        bool       `json:"on"`
	Provider  string     `json:"provider"`
	Model     string     `json:"model"`
	URL       string     `json:"url,omitempty"`
	Keys      []string   `json:"keys"` // the providers that have one
	Providers []Provider `json:"providers"`
}

// Change is what the web interface sends. An empty key keeps the one there is.
type Change struct {
	On       bool   `json:"on"`
	Provider string `json:"provider"`
	Model    string `json:"model"`
	URL      string `json:"url"`
	Key      string `json:"key"`
	Forget   bool   `json:"forget"` // remove the provider's key
}

// Question is what the web interface asks, with what the owner agreed to send.
type Question struct {
	Text    string          `json:"text"`
	Context json.RawMessage `json:"context"`
}

// Preview is a question that is ready to go, exactly as it would.
type Preview struct {
	ID       string    `json:"id"`
	Provider string    `json:"provider"`
	EU       bool      `json:"eu"`
	Request  *Outgoing `json:"request"`
	Expires  time.Time `json:"expires"`
}

// Reply is the provider's text, not yet looked at.
type Reply struct {
	Text string `json:"text"`
}

const (
	maxQuestion = 4000
	maxContext  = 512 << 10
	keepPreview = 15 * time.Minute
)

type Daemon struct {
	Dir  string
	HTTP *http.Client
	// Base replaces the providers' addresses, for tests.
	Base map[string]string

	mu       sync.Mutex
	settings Settings
	previews map[string]*Preview
	outgoing map[string]*Outgoing
	asked    int
	idle     time.Time
}

func New(dir string) *Daemon {
	t := &http.Transport{Proxy: nil, TLSHandshakeTimeout: 20 * time.Second, IdleConnTimeout: time.Minute, MaxResponseHeaderBytes: 64 << 10, ResponseHeaderTimeout: 4 * time.Minute}
	return &Daemon{Dir: dir, idle: time.Now(), previews: map[string]*Preview{}, outgoing: map[string]*Outgoing{},
		HTTP: &http.Client{Transport: t, Timeout: 5 * time.Minute, // big local models are slow
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

func (d *Daemon) file() string { return filepath.Join(d.Dir, "settings.json") }

// Load reads the settings. Without a file, the assistant is off.
func (d *Daemon) Load() error {
	b, err := os.ReadFile(d.file())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	var s Settings
	if err := json.Unmarshal(b, &s); err != nil {
		return errors.New("settings.json is damaged: the assistant is off until it is set up again")
	}
	d.settings = s
	return nil
}

func (d *Daemon) save(s Settings) error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	w, err := os.OpenFile(filepath.Join(d.Dir, "settings.new"), os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = w.Write(b)
	if err = errors.Join(err, w.Sync(), w.Close()); err != nil {
		return err
	}
	return os.Rename(filepath.Join(d.Dir, "settings.new"), d.file())
}

// Idle tells whether nothing needs this process: systemd starts it again when
// someone asks. A question that waits for its "send" keeps it.
func (d *Daemon) Idle() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.expire()
	return d.asked == 0 && len(d.previews) == 0 && time.Since(d.idle) > time.Minute
}

func (d *Daemon) expire() {
	for id, p := range d.previews {
		if time.Now().After(p.Expires) {
			delete(d.previews, id)
			delete(d.outgoing, id)
		}
	}
}

// Handle answers the web interface's process.
func (d *Daemon) Handle(op string, decode func(any) error) (any, error) {
	d.mu.Lock()
	d.asked++
	d.mu.Unlock()
	defer func() {
		d.mu.Lock()
		d.asked--
		d.idle = time.Now()
		d.mu.Unlock()
	}()
	switch op {
	case "status":
		return d.Status(), nil
	case "settings":
		var c Change
		if err := decode(&c); err != nil {
			return nil, err
		}
		return d.Change(c)
	case "models":
		return d.Models(context.Background())
	case "preview":
		var q Question
		if err := decode(&q); err != nil {
			return nil, err
		}
		return d.Preview(q)
	case "send":
		var id string
		if err := decode(&id); err != nil {
			return nil, err
		}
		return d.Send(context.Background(), id)
	}
	return nil, fmt.Errorf("unknown operation %q", op)
}

func (d *Daemon) Status() *Status {
	d.mu.Lock()
	defer d.mu.Unlock()
	s := d.settings
	st := &Status{On: s.On, Provider: s.Provider, Model: s.Model, URL: s.URL, Keys: []string{}, Providers: Providers}
	for _, p := range Providers {
		if s.Keys[p.ID] != "" {
			st.Keys = append(st.Keys, p.ID)
		}
	}
	return st
}

func refuse(text string) error { return &rpc.Error{Text: text, Code: 422} }

// Change stores new settings. Turning it on needs everything the provider needs.
func (d *Daemon) Change(c Change) (*Status, error) {
	d.mu.Lock()
	s := d.settings
	d.mu.Unlock()
	keys := map[string]string{}
	for k, v := range s.Keys {
		keys[k] = v
	}
	s.Keys = keys
	p := Find(c.Provider)
	if c.Provider != "" && p == nil {
		return nil, refuse("there is no such provider")
	}
	old := s.URL
	s.On, s.Provider, s.Model, s.URL = c.On, c.Provider, strings.TrimSpace(c.Model), ""
	if p != nil && p.Local && strings.TrimSpace(c.URL) != "" {
		u, err := CheckURL(c.URL)
		if err != nil {
			return nil, refuse(err.Error())
		}
		s.URL = u
	}
	if p != nil && p.Local && s.URL != old {
		delete(s.Keys, p.ID) // it belongs to the server at the old address
	}
	if s.Model != "" {
		if err := CheckModel(s.Model); err != nil {
			return nil, refuse(err.Error())
		}
	}
	if c.Key = strings.TrimSpace(c.Key); c.Key != "" {
		if p == nil {
			return nil, refuse("please choose a provider for this key")
		}
		if err := CheckKey(c.Key); err != nil {
			return nil, refuse(err.Error())
		}
		s.Keys[p.ID] = c.Key
	} else if c.Forget && p != nil {
		delete(s.Keys, p.ID)
	}
	if s.On {
		switch {
		case p == nil:
			return nil, refuse("please choose a provider")
		case p.Key && s.Keys[p.ID] == "":
			return nil, refuse("please enter your key for " + p.Name)
		case p.Local && s.URL == "":
			return nil, refuse("please enter the address of your model's API")
		case s.Model == "":
			return nil, refuse("please choose a model")
		}
	}
	if err := d.save(s); err != nil {
		return nil, err
	}
	d.mu.Lock()
	d.settings = s
	// Questions prepared with other settings would go somewhere else than shown.
	clear(d.previews)
	clear(d.outgoing)
	d.mu.Unlock()
	log.Printf("assistant: on %v, provider %q, model %q", s.On, s.Provider, s.Model)
	return d.Status(), nil
}

func (d *Daemon) current() (Settings, *Provider, error) {
	d.mu.Lock()
	s := d.settings
	d.mu.Unlock()
	p := Find(s.Provider)
	if p == nil {
		return s, nil, refuse("please choose a provider first")
	}
	if p.Key && s.Keys[p.ID] == "" {
		return s, nil, refuse("please enter your key for " + p.Name + " first")
	}
	if p.Local && s.URL == "" {
		return s, nil, refuse("please enter the address of your model's API first")
	}
	if b := d.Base[p.ID]; b != "" {
		q := *p
		q.base = b
		p = &q
	}
	return s, p, nil
}

// Models asks the chosen provider which models it has. It works before the
// assistant is on, so that the owner can choose one.
func (d *Daemon) Models(ctx context.Context) ([]string, error) {
	s, p, err := d.current()
	if err != nil {
		return nil, err
	}
	b, err := d.do(ctx, p.models(s.URL, s.Keys[p.ID]))
	if err != nil {
		return nil, err
	}
	l, err := p.modelList(b)
	if err != nil {
		return nil, refuse(err.Error())
	}
	return l, nil
}

// Preview prepares a question and shows it. Nothing leaves the router yet.
func (d *Daemon) Preview(q Question) (*Preview, error) {
	s, p, err := d.current()
	if err != nil {
		return nil, err
	}
	switch {
	case !s.On:
		return nil, refuse("the assistant is off")
	case strings.TrimSpace(q.Text) == "":
		return nil, refuse("please write a question")
	case len([]rune(q.Text)) > maxQuestion:
		return nil, refuse(fmt.Sprintf("please ask in at most %d characters", maxQuestion))
	case len(q.Context) > maxContext || !json.Valid(q.Context):
		return nil, refuse("the summary of the router is not valid")
	}
	o, err := p.request(s.URL, s.Model, s.Keys[p.ID], System(), UserMessage(q.Text, q.Context))
	if err != nil {
		return nil, err
	}
	b := make([]byte, 16)
	rand.Read(b)
	pv := &Preview{ID: hex.EncodeToString(b), Provider: p.Name, EU: p.EU && (!p.Local || atHome(s.URL)), Request: o, Expires: time.Now().Add(keepPreview).UTC().Truncate(time.Second)}
	d.mu.Lock()
	d.expire()
	if len(d.previews) >= 20 {
		d.mu.Unlock()
		return nil, refuse("too many questions wait to be sent. Please send or wait 15 minutes")
	}
	d.previews[pv.ID], d.outgoing[pv.ID] = pv, o
	d.mu.Unlock()
	return pv, nil
}

// Send sends a question that the owner saw, byte for byte, once.
func (d *Daemon) Send(ctx context.Context, id string) (*Reply, error) {
	d.mu.Lock()
	d.expire()
	o := d.outgoing[id]
	delete(d.previews, id)
	delete(d.outgoing, id)
	d.mu.Unlock()
	if o == nil {
		return nil, &rpc.Error{Text: "this question is older than 15 minutes, or was sent already. Please ask again", Code: 410}
	}
	_, p, err := d.current()
	if err != nil {
		return nil, err
	}
	b, err := d.do(ctx, o)
	if err != nil {
		return nil, err
	}
	t, err := p.text(b)
	if err != nil {
		return nil, refuse(err.Error())
	}
	return &Reply{Text: t}, nil
}

// do sends one request. Nothing of it, and nothing of the answer, is logged.
func (d *Daemon) do(ctx context.Context, o *Outgoing) ([]byte, error) {
	var body io.Reader
	if o.Body != "" {
		body = strings.NewReader(o.Body)
	}
	r, err := http.NewRequestWithContext(ctx, o.Method, o.URL, body)
	if err != nil {
		return nil, err
	}
	for k, v := range o.header {
		r.Header.Set(k, v)
	}
	r.Header.Set("User-Agent", "thermopylae-os")
	start := time.Now()
	a, err := d.HTTP.Do(r)
	if err != nil {
		log.Printf("assistant: %s %s: no answer after %.0f s", o.Method, host(o.URL), time.Since(start).Seconds())
		return nil, refuse("the provider could not be reached, or did not answer in time")
	}
	defer a.Body.Close()
	b, err := io.ReadAll(io.LimitReader(a.Body, 4<<20))
	log.Printf("assistant: %s %s: %d, %d bytes in %.0f s", o.Method, host(o.URL), a.StatusCode, len(b), time.Since(start).Seconds())
	if err != nil {
		return nil, refuse("the answer broke off")
	}
	if a.StatusCode/100 != 2 {
		text := problem(a.StatusCode, b)
		if o.key != "" { // some providers repeat a wrong key
			text = strings.ReplaceAll(text, o.key, shownKey)
		}
		return nil, refuse(text)
	}
	return b, nil
}

func host(u string) string {
	u = u[strings.Index(u, "://")+3:]
	if i := strings.IndexByte(u, '/'); i >= 0 {
		u = u[:i]
	}
	return u
}
