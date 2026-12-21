package alerts

import (
	"bufio"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestTelegram(t *testing.T) {
	const token = "123456:AAbbCCddEEffGGhhIIjjKKllMMnnOOppQQ"
	var got map[string]any
	answer := func(w http.ResponseWriter) { w.Write([]byte(`{"ok":true}`)) }
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/bot"+token+"/sendMessage" {
			t.Errorf("path %s", r.URL.Path)
		}
		json.NewDecoder(r.Body).Decode(&got)
		answer(w)
	}))
	defer srv.Close()
	tg := Telegram{Token: token, Chat: "-1001234567890", API: srv.URL}
	if err := tg.Send(context.Background(), "gate: <b>wan1</b> is down"); err != nil {
		t.Fatal(err)
	}
	if got["chat_id"] != "-1001234567890" || got["text"] != "gate: <b>wan1</b> is down" || got["parse_mode"] != nil {
		t.Errorf("sent %v", got)
	}

	answer = func(w http.ResponseWriter) {
		w.WriteHeader(429)
		w.Write([]byte(`{"ok":false,"error_code":429,"description":"Too Many Requests: retry after 7","parameters":{"retry_after":7}}`))
	}
	var temp *Temporary
	if err := tg.Send(context.Background(), "x"); !errors.As(err, &temp) || temp.After != 7*time.Second {
		t.Errorf("429: %v", err)
	}
	answer = func(w http.ResponseWriter) {
		w.WriteHeader(400)
		w.Write([]byte(`{"ok":false,"error_code":400,"description":"Bad Request: chat not found"}`))
	}
	var refused *Refused
	if err := tg.Send(context.Background(), "x"); !errors.As(err, &refused) || !strings.Contains(err.Error(), "chat not found") {
		t.Errorf("400: %v", err)
	}

	// Failures must not show the token, which is part of the address.
	srv.Close()
	err := tg.Send(context.Background(), "x")
	if !errors.As(err, &temp) || strings.Contains(err.Error(), token) || strings.Contains(err.Error(), "AAbb") {
		t.Errorf("no connection: %v", err)
	}

	for _, c := range []struct {
		token, chat string
		ok          bool
	}{
		{token, "-1001234567890", true}, {token, "@my_channel", true}, {token, "12", true},
		{"123456", "1", false}, {"abc:AAbbCCddEEffGGhhIIjjKKll", "1", false}, {token + "/x", "1", false},
		{token, "", false}, {token, "me", false}, {token, "1 2", false},
	} {
		if err := CheckTelegram(c.token, c.chat); (err == nil) != c.ok {
			t.Errorf("%q %q: %v", c.token, c.chat, err)
		}
	}
}

// fakeSMTP is a mail server with STARTTLS or TLS, one login, and a list of what it got.
type fakeSMTP struct {
	addr     string
	tls      bool
	starttls bool
	mu       sync.Mutex
	mails    []string
	logins   []string
}

func newFakeSMTP(t *testing.T, implicit, starttls bool) (*fakeSMTP, *x509.CertPool) {
	cert, pool := testCert(t)
	conf := &tls.Config{Certificates: []tls.Certificate{cert}}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if implicit {
		l = tls.NewListener(l, conf)
	}
	f := &fakeSMTP{addr: l.Addr().String(), tls: implicit, starttls: starttls}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go f.serve(c, conf)
		}
	}()
	return f, pool
}

func (f *fakeSMTP) serve(c net.Conn, conf *tls.Config) {
	defer c.Close()
	r, w := bufio.NewReader(c), c
	say := func(s string) { io.WriteString(w, s+"\r\n") }
	say("220 fake ESMTP")
	secure := f.tls
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		cmd := strings.TrimSpace(line)
		switch up := strings.ToUpper(cmd); {
		case strings.HasPrefix(up, "EHLO"):
			if f.starttls && !secure {
				say("250-fake\r\n250-STARTTLS\r\n250 AUTH PLAIN")
			} else {
				say("250-fake\r\n250 AUTH PLAIN")
			}
		case up == "STARTTLS":
			say("220 go ahead")
			tc := tls.Server(c, conf)
			if tc.Handshake() != nil {
				return
			}
			c, r, w, secure = tc, bufio.NewReader(tc), tc, true
		case strings.HasPrefix(up, "AUTH PLAIN"):
			raw, _ := base64.StdEncoding.DecodeString(strings.TrimSpace(cmd[len("AUTH PLAIN"):]))
			parts := strings.Split(string(raw), "\x00")
			f.mu.Lock()
			f.logins = append(f.logins, strings.Join(parts[1:], ":"))
			f.mu.Unlock()
			if len(parts) == 3 && parts[1] == "router" && parts[2] == "right" {
				say("235 ok")
			} else {
				say("535 5.7.8 Authentication credentials invalid")
			}
		case strings.HasPrefix(up, "MAIL FROM"), strings.HasPrefix(up, "RCPT TO"):
			say("250 ok")
		case up == "DATA":
			say("354 go on")
			var b strings.Builder
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if l == ".\r\n" {
					break
				}
				b.WriteString(l)
			}
			f.mu.Lock()
			f.mails = append(f.mails, b.String())
			f.mu.Unlock()
			say("250 queued")
		case up == "QUIT":
			say("221 bye")
			return
		default:
			say("502 what")
		}
	}
}

func testCert(t *testing.T) (tls.Certificate, *x509.CertPool) {
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "fake"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, DNSNames: []string{"localhost"}, KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, IsCA: true, BasicConstraintsValid: true,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	c, _ := x509.ParseCertificate(der)
	pool := x509.NewCertPool()
	pool.AddCert(c)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: k}, pool
}

func TestEmail(t *testing.T) {
	for _, implicit := range []bool{false, true} {
		f, pool := newFakeSMTP(t, implicit, true)
		host, port, _ := net.SplitHostPort(f.addr)
		var p int
		json.Unmarshal([]byte(port), &p)
		e := Email{Server: host, Port: p, TLS: implicit, User: "router", Password: "right", From: "Gate <gate@example.com>", To: []string{"admin@example.com", "Two <two@example.com>"}, Roots: pool}
		if err := e.Send(context.Background(), "gate: Internet connection wan1 is down\nSecond line, ünïcode"); err != nil {
			t.Fatalf("tls=%v: %v", implicit, err)
		}
		m := f.mails[0]
		for _, want := range []string{"Subject: gate: Internet connection wan1 is down\r\n", "From: \"Gate\" <gate@example.com>", "To: <admin@example.com>, \"Two\" <two@example.com>", "Auto-Submitted: auto-generated", "Second line, =C3=BCn=C3=AFcode"} {
			if !strings.Contains(m, want) {
				t.Errorf("tls=%v: %q is not in\n%s", implicit, want, m)
			}
		}
		e.Password = "wrong"
		var refused *Refused
		if err := e.Send(context.Background(), "x"); !errors.As(err, &refused) || !strings.Contains(err.Error(), "535") {
			t.Errorf("a wrong password: %v", err)
		}
		e.Password, e.Roots = "right", nil
		if err := e.Send(context.Background(), "x"); !errors.As(err, &refused) || !strings.Contains(err.Error(), "certificate") {
			t.Errorf("an unknown certificate: %v", err)
		}
	}

	// A server without STARTTLS never gets the password.
	f, pool := newFakeSMTP(t, false, false)
	host, port, _ := net.SplitHostPort(f.addr)
	var p int
	json.Unmarshal([]byte(port), &p)
	e := Email{Server: host, Port: p, User: "router", Password: "right", From: "gate@example.com", To: []string{"admin@example.com"}, Roots: pool}
	var refused *Refused
	if err := e.Send(context.Background(), "x"); !errors.As(err, &refused) || !strings.Contains(err.Error(), "STARTTLS") || len(f.logins) > 0 {
		t.Errorf("no STARTTLS: %v, logins %v", err, f.logins)
	}
	// Nobody there: try again later.
	e.Port = 1
	var temp *Temporary
	if err := e.Send(context.Background(), "x"); !errors.As(err, &temp) {
		t.Errorf("no server: %v", err)
	}
}

func TestEmailSubject(t *testing.T) {
	e := Email{From: "gate@example.com", To: []string{"a@example.com"}}
	m, err := e.message("gate: wan1\r is down\nBcc: someone@example.com", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	head, _, _ := strings.Cut(string(m), "\r\n\r\n")
	if strings.Contains(head, "Bcc") || !strings.Contains(head, "Subject: gate: wan1  is down\r\n") {
		t.Errorf("a line break must not make a header:\n%s", head)
	}
}

func un(t *testing.T, s string) []byte {
	b, err := b64.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// The example of RFC 8291, section 5.
func TestPushRFC8291(t *testing.T) {
	as, err := ecdh.P256().NewPrivateKey(un(t, "yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw"))
	if err != nil {
		t.Fatal(err)
	}
	ua, err := ecdh.P256().NewPublicKey(un(t, "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := seal(as, ua, un(t, "BTBZMqHH6r4Tts7J_aSIgg"), un(t, "DGv6ra1nlYgDCS1FRnbzlw"), []byte("When I grow up, I want to be a watermelon"))
	if err != nil {
		t.Fatal(err)
	}
	const want = "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A_yl95bQpu6cVPTpK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN"
	if b64.EncodeToString(got) != want {
		t.Errorf("got  %s\nwant %s", b64.EncodeToString(got), want)
	}
}

// decrypt reads a message as a browser does.
func decrypt(t *testing.T, ua *ecdh.PrivateKey, auth, body []byte) []byte {
	salt, rs, n := body[:16], binary.BigEndian.Uint32(body[16:20]), int(body[20])
	if rs != 4096 {
		t.Errorf("record size %d", rs)
	}
	as, err := ecdh.P256().NewPublicKey(body[21 : 21+n])
	if err != nil {
		t.Fatal(err)
	}
	shared, _ := ua.ECDH(as)
	prk, _ := hkdf.Extract(sha256.New, shared, auth)
	ikm, _ := hkdf.Expand(sha256.New, prk, "WebPush: info\x00"+string(ua.PublicKey().Bytes())+string(as.Bytes()), 32)
	prk, _ = hkdf.Extract(sha256.New, ikm, salt)
	cek, _ := hkdf.Expand(sha256.New, prk, "Content-Encoding: aes128gcm\x00", 16)
	nonce, _ := hkdf.Expand(sha256.New, prk, "Content-Encoding: nonce\x00", 12)
	block, _ := aes.NewCipher(cek)
	gcm, _ := cipher.NewGCM(block)
	plain, err := gcm.Open(nil, nonce, body[21+n:], nil)
	if err != nil {
		t.Fatal(err)
	}
	if plain[len(plain)-1] != 2 {
		t.Errorf("the last record must end with 2")
	}
	return plain[:len(plain)-1]
}

func TestPush(t *testing.T) {
	dir := t.TempDir()
	key, err := LoadVAPID(dir)
	if err != nil {
		t.Fatal(err)
	}
	again, _ := LoadVAPID(dir)
	if again.Public() != key.Public() || len(un(t, key.Public())) != 65 {
		t.Fatal("the key must be kept")
	}

	ua, _ := ecdh.P256().GenerateKey(rand.Reader)
	auth := make([]byte, 16)
	rand.Read(auth)
	type got struct {
		path, auth, encoding, ttl string
		body                      []byte
	}
	var mu sync.Mutex
	var gotten []got
	status := map[string]int{"/gone": 410}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		gotten = append(gotten, got{r.URL.Path, r.Header.Get("Authorization"), r.Header.Get("Content-Encoding"), r.Header.Get("TTL"), b})
		mu.Unlock()
		if s := status[r.URL.Path]; s != 0 {
			w.WriteHeader(s)
			return
		}
		w.WriteHeader(201)
	}))
	defer srv.Close()

	browsers := LoadBrowsers(dir)
	sub := func(path string) Subscription {
		var s Subscription
		s.Endpoint = srv.URL + path
		s.Keys.P256dh, s.Keys.Auth = b64.EncodeToString(ua.PublicKey().Bytes()), b64.EncodeToString(auth)
		return s
	}
	p := Push{Channel: "browser", Key: key, Browsers: browsers, Client: srv.Client()}
	var refused *Refused
	if err := p.Send(context.Background(), "x"); !errors.As(err, &refused) || !strings.Contains(err.Error(), "turn them on") {
		t.Errorf("no browsers: %v", err)
	}
	for _, path := range []string{"/one", "/gone"} {
		if err := browsers.Add("browser", sub(path), time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.Send(context.Background(), "gate: Internet connection wan1 is down"); err != nil {
		t.Fatal(err)
	}
	if len(gotten) != 2 {
		t.Fatalf("got %d", len(gotten))
	}
	g := gotten[0]
	if g.path != "/one" || g.encoding != "aes128gcm" || g.ttl != "86400" {
		t.Errorf("%+v", g)
	}
	var payload map[string]string
	if err := json.Unmarshal(decrypt(t, ua, auth, g.body), &payload); err != nil || payload["text"] != "gate: Internet connection wan1 is down" || payload["url"] != "/alerts" {
		t.Errorf("payload %v %v", payload, err)
	}

	// The VAPID header: a JWT for the push service's origin, signed with the router's key.
	jwt, k, ok := strings.Cut(strings.TrimPrefix(g.auth, "vapid t="), ", k=")
	if !ok || k != key.Public() {
		t.Fatalf("authorization %q", g.auth)
	}
	parts := strings.Split(jwt, ".")
	var claims struct {
		Aud string `json:"aud"`
		Exp int64  `json:"exp"`
		Sub string `json:"sub"`
	}
	json.Unmarshal(un(t, parts[1]), &claims)
	if claims.Aud != srv.URL || claims.Sub != "https://thermopylae-os.eu" || claims.Exp < time.Now().Add(11*time.Hour).Unix() {
		t.Errorf("claims %+v", claims)
	}
	sig := un(t, parts[2])
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	x, y := elliptic.Unmarshal(elliptic.P256(), un(t, k)) //nolint:staticcheck // only to check the signature
	if !ecdsa.Verify(&ecdsa.PublicKey{Curve: elliptic.P256(), X: x, Y: y}, sum[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		t.Error("the signature does not match the key")
	}

	// The browser that is gone is forgotten, also after a restart.
	if l := LoadBrowsers(dir).Of("browser"); len(l) != 1 || !strings.HasSuffix(l[0].Endpoint, "/one") {
		t.Errorf("browsers %+v", l)
	}
	if c := browsers.Channels(srv.URL + "/one"); len(c) != 1 || c[0] != "browser" {
		t.Errorf("channels %v", c)
	}
	status["/one"] = 500
	var temp *Temporary
	if err := p.Send(context.Background(), "x"); !errors.As(err, &temp) {
		t.Errorf("a push service that fails: %v", err)
	}
	status["/one"] = 410
	if err := p.Send(context.Background(), "x"); !errors.As(err, &refused) || len(browsers.Of("browser")) != 0 {
		t.Errorf("the last browser is gone: %v", err)
	}

	bad := sub("/x")
	bad.Endpoint = "http://push.example/x"
	if browsers.Add("browser", bad, time.Now()) == nil {
		t.Error("a push address must be https")
	}
	bad = sub("/x")
	bad.Keys.Auth = "AAAA"
	if browsers.Add("browser", bad, time.Now()) == nil {
		t.Error("a short secret")
	}
	bad = sub("/x")
	bad.Keys.P256dh = b64.EncodeToString(make([]byte, 65))
	if browsers.Add("browser", bad, time.Now()) == nil {
		t.Error("a key that is not a point")
	}
	for i := range MaxBrowsers + 1 {
		err := browsers.Add("browser", sub("/n"+string(rune('a'+i))), time.Now())
		if (err == nil) != (i < MaxBrowsers) {
			t.Errorf("browser %d: %v", i, err)
		}
	}
	browsers.Keep(nil)
	if len(browsers.Of("browser")) != 0 {
		t.Error("a channel that is gone keeps no browsers")
	}
}
