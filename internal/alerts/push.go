package alerts

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

// Browser notifications use Web Push (RFC 8030), encrypted for each browser
// (RFC 8291) and signed with the router's own VAPID key (RFC 8292). The push
// services of the browser makers carry the message, but cannot read it.

var b64 = base64.RawURLEncoding

// VAPID is the router's key for push services. It is made on the router, once,
// and never leaves it; browsers get only the public half.
type VAPID struct {
	key *ecdsa.PrivateKey
}

// LoadVAPID reads the key from dir, or makes it there.
func LoadVAPID(dir string) (*VAPID, error) {
	file := filepath.Join(dir, "vapid.pem")
	if b, err := os.ReadFile(file); err == nil {
		if p, _ := pem.Decode(b); p != nil {
			if k, err := x509.ParseECPrivateKey(p.Bytes); err == nil && k.Curve == elliptic.P256() {
				return &VAPID{k}, nil
			}
		}
		// A damaged key is replaced: browsers sign up again.
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	der, err := x509.MarshalECPrivateKey(k)
	if err != nil {
		return nil, err
	}
	tmp := file + ".new"
	if err := os.WriteFile(tmp, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der}), 0o600); err != nil {
		return nil, err
	}
	return &VAPID{k}, os.Rename(tmp, file)
}

// Public is the key as browsers want it: the uncompressed point, base64url.
func (v *VAPID) Public() string {
	k, _ := v.key.PublicKey.ECDH()
	return b64.EncodeToString(k.Bytes())
}

// Who the push services may write to about this router: the project, since a
// router has no address of its own.
const vapidSubject = "https://thermopylae-os.eu"

// authorization is the header for one push service: a JWT for its origin,
// valid for 12 hours.
func (v *VAPID) authorization(endpoint string, now time.Time) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return "", err
	}
	head := b64.EncodeToString([]byte(`{"typ":"JWT","alg":"ES256"}`))
	claims, _ := json.Marshal(map[string]any{"aud": u.Scheme + "://" + u.Host, "exp": now.Add(12 * time.Hour).Unix(), "sub": vapidSubject})
	signed := head + "." + b64.EncodeToString(claims)
	sum := sha256.Sum256([]byte(signed))
	r, s, err := ecdsa.Sign(rand.Reader, v.key, sum[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return "vapid t=" + signed + "." + b64.EncodeToString(sig) + ", k=" + v.Public(), nil
}

// Subscription is one browser, as its PushSubscription.toJSON() gives it.
type Subscription struct {
	Endpoint string `json:"endpoint"`
	Keys     struct {
		P256dh string `json:"p256dh"`
		Auth   string `json:"auth"`
	} `json:"keys"`
	Added time.Time `json:"added,omitzero"`
}

// Check says whether a subscription can be used.
func (s Subscription) Check() error {
	u, err := url.Parse(s.Endpoint)
	if err != nil || u.Scheme != "https" || u.Host == "" || len(s.Endpoint) > 2000 {
		return errors.New("the browser's push address must be https://")
	}
	if _, _, err := s.keys(); err != nil {
		return err
	}
	return nil
}

func (s Subscription) keys() (*ecdh.PublicKey, []byte, error) {
	p, err := b64.DecodeString(s.Keys.P256dh)
	if err != nil {
		return nil, nil, errors.New("the browser's key is not base64url")
	}
	pub, err := ecdh.P256().NewPublicKey(p)
	if err != nil {
		return nil, nil, errors.New("the browser's key is not a P-256 key")
	}
	auth, err := b64.DecodeString(s.Keys.Auth)
	if err != nil || len(auth) != 16 {
		return nil, nil, errors.New("the browser's secret is not 16 bytes of base64url")
	}
	return pub, auth, nil
}

// MaxBrowsers is how many browsers one channel can have.
const MaxBrowsers = 20

// Browsers keeps which browsers signed up for which channel. It lives next to
// the alerts, not in the configuration: signing up is not a change to the
// router, and needs no undo.
type Browsers struct {
	Dir string
	mu  sync.Mutex
	m   map[string][]Subscription // by channel
}

// LoadBrowsers reads the list from dir.
func LoadBrowsers(dir string) *Browsers {
	b := &Browsers{Dir: dir, m: map[string][]Subscription{}}
	if raw, err := os.ReadFile(filepath.Join(dir, "browsers.json")); err == nil {
		json.Unmarshal(raw, &b.m)
	}
	if b.m == nil {
		b.m = map[string][]Subscription{}
	}
	return b
}

// Add signs a browser up for a channel, or renews it.
func (b *Browsers) Add(channel string, s Subscription, now time.Time) error {
	if err := s.Check(); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	l := slices.DeleteFunc(b.m[channel], func(x Subscription) bool { return x.Endpoint == s.Endpoint })
	if len(l) >= MaxBrowsers {
		return fmt.Errorf("%d browsers get these notifications already; stop one first", MaxBrowsers)
	}
	s.Added = now
	b.m[channel] = append(l, s)
	b.save()
	return nil
}

// Remove takes a browser off a channel, or off all of them if channel is "".
func (b *Browsers) Remove(channel, endpoint string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for name, l := range b.m {
		if channel == "" || name == channel {
			b.m[name] = slices.DeleteFunc(l, func(x Subscription) bool { return x.Endpoint == endpoint })
			if len(b.m[name]) == 0 {
				delete(b.m, name)
			}
		}
	}
	b.save()
}

// Keep forgets the channels that are not in names.
func (b *Browsers) Keep(names []string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for name := range b.m {
		if !slices.Contains(names, name) {
			delete(b.m, name)
		}
	}
	b.save()
}

// Of lists the browsers of a channel.
func (b *Browsers) Of(channel string) []Subscription {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.m[channel])
}

// Channels lists the channels a browser signed up for.
func (b *Browsers) Channels(endpoint string) []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := []string{}
	for name, l := range b.m {
		if endpoint != "" && slices.ContainsFunc(l, func(x Subscription) bool { return x.Endpoint == endpoint }) {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

func (b *Browsers) save() {
	if b.Dir == "" {
		return
	}
	raw, _ := json.Marshal(b.m)
	tmp := filepath.Join(b.Dir, ".browsers.json")
	if os.WriteFile(tmp, raw, 0o600) == nil {
		os.Rename(tmp, filepath.Join(b.Dir, "browsers.json"))
	}
}

// Push sends to every browser that signed up for one channel.
type Push struct {
	Channel  string
	Key      *VAPID
	Browsers *Browsers
	Client   *http.Client
}

// pushLimit keeps a message within the 4096 bytes that push services carry.
const pushLimit = 1000

// Send encrypts the text for each browser and hands it to its push service. A
// browser that is gone for good is forgotten.
func (p Push) Send(ctx context.Context, text string) error {
	l := p.Browsers.Of(p.Channel)
	if len(l) == 0 {
		return &Refused{Text: "no browser gets these notifications yet: open the web interface in one, and turn them on there"}
	}
	payload, _ := json.Marshal(map[string]string{"text": cut(text, pushLimit), "url": "/alerts"})
	c := p.Client
	if c == nil {
		c = &http.Client{Timeout: 20 * time.Second}
	}
	var temp, refused error
	sent := 0
	for _, s := range l {
		switch err := p.one(ctx, c, s, payload); {
		case err == nil:
			sent++
		case errors.Is(err, errGone):
			p.Browsers.Remove(p.Channel, s.Endpoint)
		case errors.As(err, new(*Temporary)):
			temp = err
		default:
			refused = err
		}
	}
	switch {
	case sent > 0:
		return nil // the others are tried with the next message
	case temp != nil:
		return temp
	case refused != nil:
		return refused
	}
	return &Refused{Text: "the browsers that got these notifications stopped them; turn them on again in the web interface"}
}

var errGone = errors.New("the browser stopped notifications")

func (p Push) one(ctx context.Context, c *http.Client, s Subscription, payload []byte) error {
	body, err := encrypt(s, payload)
	if err != nil {
		return &Refused{Text: err.Error()}
	}
	auth, err := p.Key.authorization(s.Endpoint, time.Now())
	if err != nil {
		return &Refused{Text: err.Error()}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.Endpoint, bytes.NewReader(body))
	if err != nil {
		return &Refused{Text: err.Error()}
	}
	req.Header.Set("Authorization", auth)
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("TTL", "86400") // a browser that is off gets it within a day
	req.Header.Set("Urgency", "high")
	r, err := c.Do(req)
	if err != nil {
		return &Temporary{Err: fmt.Errorf("cannot reach the push service: %v", withoutURL(err))}
	}
	defer r.Body.Close()
	reply, _ := io.ReadAll(io.LimitReader(r.Body, 512))
	switch {
	case r.StatusCode >= 200 && r.StatusCode < 300:
		return nil
	case r.StatusCode == http.StatusNotFound || r.StatusCode == http.StatusGone:
		return errGone
	case r.StatusCode == http.StatusTooManyRequests || r.StatusCode >= 500:
		return &Temporary{Err: fmt.Errorf("the push service answered %s", r.Status), After: retryAfter(r, nil)}
	}
	return &Refused{Status: r.StatusCode, Text: fmt.Sprintf("the push service refused with %s %s", r.Status, bytes.TrimSpace(reply))}
}

// encrypt is RFC 8291 with one record: a new key and salt for every message.
func encrypt(s Subscription, payload []byte) ([]byte, error) {
	ua, auth, err := s.keys()
	if err != nil {
		return nil, err
	}
	as, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	salt := make([]byte, 16)
	rand.Read(salt)
	return seal(as, ua, auth, salt, payload)
}

func seal(as *ecdh.PrivateKey, ua *ecdh.PublicKey, auth, salt, payload []byte) ([]byte, error) {
	shared, err := as.ECDH(ua)
	if err != nil {
		return nil, err
	}
	asPub := as.PublicKey().Bytes()
	prk, err := hkdf.Extract(sha256.New, shared, auth)
	if err != nil {
		return nil, err
	}
	ikm, err := hkdf.Expand(sha256.New, prk, "WebPush: info\x00"+string(ua.Bytes())+string(asPub), 32)
	if err != nil {
		return nil, err
	}
	prk, err = hkdf.Extract(sha256.New, ikm, salt)
	if err != nil {
		return nil, err
	}
	cek, err := hkdf.Expand(sha256.New, prk, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		return nil, err
	}
	nonce, err := hkdf.Expand(sha256.New, prk, "Content-Encoding: nonce\x00", 12)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	head := make([]byte, 0, 86)
	head = append(head, salt...)
	head = binary.BigEndian.AppendUint32(head, 4096)
	head = append(head, byte(len(asPub)))
	head = append(head, asPub...)
	// 0x02 ends the last (and only) record.
	return gcm.Seal(head, nonce, append(slices.Clone(payload), 2), nil), nil
}
