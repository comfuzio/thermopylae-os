package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/capture"
	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/guard"
	"github.com/comfuzio/thermopylae-os/internal/load"
	"github.com/comfuzio/thermopylae-os/internal/netd"
	"github.com/comfuzio/thermopylae-os/internal/ping"
	"github.com/comfuzio/thermopylae-os/internal/rpc"
	"github.com/comfuzio/thermopylae-os/internal/store"
	"github.com/comfuzio/thermopylae-os/internal/traffic"
)

// router is a pretend router: configuration 2 runs, the password is "correct".
type router struct {
	pending  *store.Pending
	prepared int
	last     guard.Request
	broken   bool
	asked    string
}

func (f *router) call(socket, op string, args, out any, _ time.Duration) error {
	if f.broken {
		return errors.New("no answer")
	}
	give := func(v any) error {
		b, _ := json.Marshal(v)
		if out == nil {
			return nil
		}
		return json.Unmarshal(b, out)
	}
	switch socket[strings.LastIndex(socket, "/")+1:] + " " + op {
	case "auth.sock login":
		if args.(Credentials).Password != "correct" {
			return &rpc.Error{Text: "wrong"}
		}
		return give("pass for " + args.(Credentials).User)
	case "netd.sock status":
		return give(map[string]any{"gen": 2, "confirmed": 2, "mode": "normal"})
	case "alerts.sock list":
		return give(map[string]any{"alerts": []map[string]any{{"id": 1, "kind": "wan.down", "subject": "wan1", "text": "Internet connection wan1 is down"}},
			"channels": []map[string]any{{"name": "team", "state": "ok", "waiting": 0}}})
	case "alerts.sock push":
		return give(map[string]any{"key": "BKEY", "channels": []string{}})
	case "alerts.sock subscribe":
		if raw, _ := json.Marshal(args); !strings.Contains(string(raw), "p256dh") {
			return &rpc.Error{Text: "the browser's key is not a P-256 key", Code: 422}
		}
		return nil
	case "alerts.sock unsubscribe":
		return nil
	case "alerts.sock test":
		if args.(string) != "team" {
			return &rpc.Error{Text: "refused with 404: Unknown Webhook", Code: 502}
		}
		return nil
	case "netd.sock load":
		x := 12.5
		return give(load.History{Step: 60, CPU: []*float64{&x, nil}})
	case "netd.sock services":
		return give([]netd.ServiceState{{Name: "dns", State: "on"}})
	case "netd.sock usage":
		return give(traffic.Usage{Counting: true, Devices: []traffic.Device{{MAC: "02:00:00:00:00:05", Down: uint64(args.(int))}}})
	case "netd.sock vpn-devices":
		return give([]netd.VPNDevices{{Kind: "wireguard", Up: true, Devices: []netd.VPNDevice{{Name: "phone", Addresses: []string{"10.100.0.2"}, State: "online"}}}})
	case "netd.sock ping":
		f.asked = "ping " + args.(string)
		return give(ping.History{Range: args.(string), Step: 6, Series: []ping.Series{{Key: ping.Key{Path: "wan1", Target: "gateway"}, Kind: "wan",
			Points: []ping.Point{{Time: 1798538400, Sent: 3, Lost: 1, RTT: 1.5, Jitter: 0.5, Max: 2}}}}})
	case "guard.sock status":
		return give(guard.Status{Pending: f.pending, Left: 5})
	case "netd.sock check", "netd.sock prepare":
		if strings.Contains(string(args.(json.RawMessage)), "bad") {
			return &rpc.Error{Text: "port x: wrong\nport y: wrong"}
		}
		f.prepared++
		return give(3)
	case "guard.sock commit":
		f.last = args.(guard.Request)
		if f.pending != nil {
			if f.pending.Nonce != f.last.Nonce {
				return &rpc.Error{Text: guard.Waiting, Code: 409}
			}
			return give(f.pending)
		}
		return give(store.Pending{From: 2, To: 3, Nonce: f.last.Nonce})
	}
	if op == "export" || op == "open" {
		q := args.(netd.SettingsRequest)
		if q.Password != "correct-horse-42" {
			return &rpc.Error{Text: "the password is wrong, or the file was changed", Code: 403}
		}
		if op == "export" {
			return give(`{"kind": "thermopylae-os settings"}`)
		}
		return give(netd.Opened{Config: json.RawMessage(`{"version":1}`)})
	}
	if op == "queue-test" {
		f.asked = fmt.Sprintf("%s %+v", op, args)
		return give(netd.QueueTest{WAN: "wan1", Idle: 10, Down: 300})
	}
	if op == "peer-file" {
		if args.(netd.PeerName) != (netd.PeerName{Server: "home", Peer: "phone"}) {
			return &rpc.Error{Text: "there is no device", Code: 404}
		}
		return give(map[string]string{"name": "pass.conf", "text": "[Interface]\n"})
	}
	switch op {
	case "tftp", "speed-server":
		return nil
	case "captures":
		return give(netd.Captures{Files: []capture.Capture{{Request: capture.Request{ID: "20261222-120000"}, State: "done"}}})
	case "capture", "tftp-set", "speed-server-set", "dhcp-clear":
		b, _ := json.Marshal(args)
		f.asked = op + " " + string(b)
		return nil
	case "tools":
		return give(nil)
	case "report":
		f.asked = fmt.Sprint(op, " ", args)
		return give(map[string]any{"version": "0.1.0", "sections": []any{}})
	case "tool":
		b, _ := json.Marshal(args)
		f.asked = op + " " + string(b)
		return nil
	case "emergency":
		f.asked = fmt.Sprintf("%s %+v", op, args)
		return nil
	case "capture-stop", "tool-stop":
		f.asked = op
		return nil
	case "package-fetch", "capture-delete", "tailscale-login", "netbird-login", "crowdsec-unblock", "crowdsec-enroll":
		f.asked = op + " " + args.(string)
		return nil
	case "crowdsec-block":
		b, _ := json.Marshal(args)
		f.asked = op + " " + string(b)
		return nil
	}
	return errors.New("unexpected " + socket + " " + op)
}

type browser struct {
	t      *testing.T
	h      http.Handler
	cookie *http.Cookie
	header map[string]string
}

func (b *browser) do(method, path, body string) (int, string) {
	b.t.Helper()
	r := httptest.NewRequest(method, "https://router"+path, strings.NewReader(body))
	if b.cookie != nil {
		r.AddCookie(b.cookie)
	}
	for k, v := range b.header {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	b.h.ServeHTTP(w, r)
	for _, c := range w.Result().Cookies() {
		if !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode {
			b.t.Errorf("weak cookie: %v", c)
		}
		b.cookie = c
	}
	out, _ := io.ReadAll(w.Result().Body)
	return w.Code, string(out)
}

func start(t *testing.T) (*router, *Server, *browser) {
	f := &router{}
	s := New(fstest.MapFS{"index.html": {Data: []byte("<h1>hello")}, "assets/a.js": {Data: []byte("1")}})
	s.Call = f.call
	return f, s, &browser{t: t, h: s.Handler()}
}

func (b *browser) want(code int, method, path, body string) string {
	b.t.Helper()
	got, text := b.do(method, path, body)
	if got != code {
		b.t.Errorf("%s %s: got %d, want %d: %s", method, path, got, code, text)
	}
	return text
}

const right, wrong = `{"user":"admin","password":"correct"}`, `{"user":"admin","password":"x"}`

func TestLogin(t *testing.T) {
	_, s, b := start(t)
	for _, p := range []string{"/api/status", "/api/config", "/api/events", "/api/clients", "/api/history", "/api/nothing"} {
		b.want(401, "GET", p, "")
	}
	for _, p := range []string{"/api/config", "/api/config/confirm", "/api/config/rollback", "/api/vpn/parse"} {
		b.want(401, "POST", p, "{}")
	}
	b.want(401, "POST", "/api/login", wrong)
	b.want(204, "POST", "/api/login", right)
	b.want(200, "GET", "/api/status", "")
	b.want(404, "GET", "/api/nothing", "")

	old := b.cookie
	b.want(204, "POST", "/api/logout", "")
	b.cookie = old
	b.want(401, "GET", "/api/status", "")

	b.want(204, "POST", "/api/login", right)
	for _, x := range s.sessions.open {
		x.used = time.Now().Add(-idle - time.Second)
	}
	b.want(401, "GET", "/api/status", "")

	for range tries {
		b.want(401, "POST", "/api/login", wrong)
	}
	b.want(429, "POST", "/api/login", right) // has to wait, even with the right one
	for _, f := range s.sessions.failed {
		f.until = time.Now()
	}
	b.want(204, "POST", "/api/login", right)
}

func TestOtherWebsites(t *testing.T) {
	_, _, b := start(t)
	b.want(204, "POST", "/api/login", right)
	b.header = map[string]string{"Sec-Fetch-Site": "cross-site"}
	b.want(403, "POST", "/api/config/rollback", "")
	b.header = map[string]string{"Origin": "https://evil.example"}
	b.want(403, "POST", "/api/config/rollback", "")
}

func TestCommit(t *testing.T) {
	f, _, b := start(t)
	b.want(204, "POST", "/api/login", right)
	b.want(400, "POST", "/api/config", `{"config":{}}`)
	b.want(400, "POST", "/api/config", `{"base":2,"config":{},"nonce":"short"}`)
	b.want(400, "POST", "/api/config", `{"base":2,"config":{},"typo":1}`)
	b.want(409, "POST", "/api/config", `{"base":1,"config":{}}`)
	if text := b.want(422, "POST", "/api/config", `{"base":2,"config":{"bad":1}}`); !strings.Contains(text, `x: wrong\nport y`) {
		t.Errorf("not every problem is reported: %s", text)
	}
	f.pending = &store.Pending{From: 2, To: 3, Nonce: "SECRETSECRETSECRET"}
	b.want(409, "POST", "/api/config", `{"base":2,"config":{}}`)
	if text := b.want(200, "GET", "/api/status", ""); strings.Contains(text, "SECRET") || !strings.Contains(text, `"pending":{"from":2,"to":3}`) {
		t.Errorf("pending change: %s", text)
	}
	// A browser that lost the answer repeats its request.
	if text := b.want(200, "POST", "/api/config", `{"base":2,"config":{},"nonce":"SECRETSECRETSECRET"}`); !strings.Contains(text, `"gen":3`) {
		t.Errorf("repeated request: %s", text)
	}
	b.want(409, "POST", "/api/config", `{"base":2,"config":{},"nonce":"0123456789abcdef"}`)
	f.pending = nil
	if f.prepared != 0 {
		t.Error("a refused change was stored")
	}
	text := b.want(200, "POST", "/api/config", `{"base":2,"config":{},"nonce":"0123456789abcdef"}`)
	if !strings.Contains(text, `"gen":3`) || !strings.Contains(text, "0123456789abcdef") || f.last.Seconds != 60 || *f.last.Base != 2 {
		t.Errorf("%s %+v", text, f.last)
	}
	f.broken = true
	if text := b.want(503, "GET", "/api/config", ""); strings.Contains(text, "no answer") {
		t.Errorf("internal text shown: %s", text)
	}
}

func TestPages(t *testing.T) {
	_, s, b := start(t)
	for _, p := range []string{"/", "/settings/networks"} {
		if text := b.want(200, "GET", p, ""); text != "<h1>hello" {
			t.Errorf("%s: %s", p, text)
		}
	}
	b.want(200, "GET", "/assets/a.js", "")
	b.want(404, "GET", "/assets/old.js", "")
	s.Web = fstest.MapFS{}
	b.want(404, "GET", "/", "")
}

func TestPackages(t *testing.T) {
	f, _, b := start(t)
	b.want(401, "POST", "/api/packages/fetch", `{"name":"tailscale"}`)
	b.want(401, "POST", "/api/tailscale/login", `{"key":"k"}`)
	b.want(401, "POST", "/api/netbird/login", `{"key":"k"}`)
	b.want(204, "POST", "/api/login", `{"user":"admin","password":"correct"}`)
	b.want(204, "POST", "/api/packages/fetch", `{"name":"tailscale"}`)
	if f.asked != "package-fetch tailscale" {
		t.Error(f.asked)
	}
	b.want(204, "POST", "/api/tailscale/login", `{"key":"k"}`)
	if f.asked != "tailscale-login k" {
		t.Error(f.asked)
	}
	b.want(204, "POST", "/api/netbird/login", `{"key":"setup"}`)
	if f.asked != "netbird-login setup" {
		t.Error(f.asked)
	}
}

func TestCrowdSec(t *testing.T) {
	f, _, b := start(t)
	b.want(401, "POST", "/api/crowdsec/unblock", `{"address":"203.0.113.66"}`)
	b.want(401, "POST", "/api/crowdsec/block", `{"address":"203.0.113.66","hours":4}`)
	b.want(204, "POST", "/api/login", right)
	for q, want := range map[[2]string]string{
		{"unblock", `{"address":"203.0.113.66"}`}:             "crowdsec-unblock 203.0.113.66",
		{"block", `{"address":"198.51.100.0/24","hours":24}`}: `crowdsec-block {"address":"198.51.100.0/24","hours":24}`,
		{"enroll", `{"key":"abcdefghij"}`}:                    "crowdsec-enroll abcdefghij",
	} {
		b.want(204, "POST", "/api/crowdsec/"+q[0], q[1])
		if f.asked != want {
			t.Errorf("%s: %s", q[0], f.asked)
		}
	}
}

func TestPing(t *testing.T) {
	f, _, b := start(t)
	b.want(401, "GET", "/api/ping", "")
	b.want(204, "POST", "/api/login", right)
	if got := b.want(200, "GET", "/api/ping", ""); f.asked != "ping 1h" || !strings.Contains(got, `"target":"gateway"`) || !strings.Contains(got, `"ms":1.5`) {
		t.Errorf("%s: %s", f.asked, got)
	}
	b.want(400, "GET", "/api/ping?range=2h", "")
	got := b.want(200, "GET", "/api/ping.csv?range=7d", "")
	if f.asked != "ping 7d" || got != "time,path,kind,target,sent,lost,loss_percent,latency_ms,jitter_ms,max_ms\n2026-12-29T10:00:00Z,wan1,wan,gateway,3,1,33.333,1.5,0.5,2\n" {
		t.Errorf("%q", got)
	}
}

// The web interface can start a test of the delay, but not choose its server.
func TestQueueTest(t *testing.T) {
	f, _, b := start(t)
	b.want(401, "POST", "/api/queues/test", `{"wan":"wan1"}`)
	b.want(204, "POST", "/api/login", right)
	if out := b.want(200, "POST", "/api/queues/test", `{"wan":"wan1"}`); !strings.Contains(out, `"down_ms":300`) || f.asked != "queue-test {WAN:wan1 Server:}" {
		t.Error(out, f.asked)
	}
	b.want(400, "POST", "/api/queues/test", `{"wan":"wan1","server":"http://evil.example"}`)
}

func TestParseVPN(t *testing.T) {
	_, _, b := start(t)
	b.want(204, "POST", "/api/login", right)
	q, _ := json.Marshal(map[string]string{"name": "sweden", "text": "[Interface]\nPrivateKey=k\nAddress=10.0.0.2/32\nPostUp=x\n[Peer]\nAllowedIPs=0.0.0.0/0\nEndpoint=a.example:1\n"})
	text := b.want(200, "POST", "/api/vpn/parse", string(q))
	if strings.Contains(text, `"path"`) || !strings.Contains(text, `"endpoint":"a.example:1"`) || !strings.Contains(text, "postup") {
		t.Error(text)
	}
	b.want(422, "POST", "/api/vpn/parse", `{"name":"x","text":"nonsense"}`)
}

func TestClients(t *testing.T) {
	raw, err := os.ReadFile("../config/testdata/full.json")
	if err != nil {
		t.Fatal(err)
	}
	c, err := config.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	var n config.Network
	for _, x := range c.Networks {
		if x.DHCP != nil {
			n = x
		}
	}
	now := time.Unix(2000000, 0)
	a, b := n.DHCP.Start, n.DHCP.Start.Next()
	known := map[netip.Addr]lease{}
	leases("address,hwaddr,client_id,valid_lifetime,expire,subnet_id,fqdn_fwd,fqdn_rev,hostname,state,user_context,pool_id\n"+
		a.String()+",aa:aa:aa:aa:aa:aa,,3600,1999000,1,0,0,old,0,,0\n"+
		a.String()+",aa:aa:aa:aa:aa:aa,,3600,2003000,1,0,0,laptop.,0,,0\n"+
		b.String()+",bb:bb:bb:bb:bb:bb,,3600,2003000,1,0,0,phone,0,,0\n"+
		b.String()+",bb:bb:bb:bb:bb:bb,,3600,0,1,0,0,phone,0,,0\n", now, known)
	near := []neighbour{{a, n.Dev(), "aa:aa:aa:aa:aa:aa", 10, []string{"STALE"}}, {b, "wan1", "cc:cc:cc:cc:cc:cc", 1, nil}, {b, n.Dev(), "", 1, []string{"FAILED"}}}
	got := merge(c, near, []bridged{{"aa:aa:aa:aa:aa:aa", "lan1", ""}}, known, now)
	if len(got) != 1 || got[0].Hostname != "laptop" || got[0].Port != "lan1" || got[0].Network != n.Name || !got[0].LastSeen.Equal(now.Add(-10*time.Second)) {
		t.Errorf("%+v", got)
	}
}

func TestRates(t *testing.T) {
	st := new(Status)
	json.Unmarshal([]byte(`{"ports":[{"name":"wan1"},{"name":"lan1"}]}`), st)
	old := counters("Inter-| Receive\n face |bytes\n  wan1: 1000 1 0 0 0 0 0 0 500 1 0 0 0 0 0 0\n  lan1: 9000 1 0 0 0 0 0 0 1 1 0 0 0 0 0 0\n")
	now := counters("  wan1: 3000 1 0 0 0 0 0 0 1000 1 0 0 0 0 0 0\n  lan1: 5 1 0 0 0 0 0 0 1 1 0 0 0 0 0 0\n")
	got := rates(st, old, now, 2)
	if got["wan1"] != (rate{8000, 2000}) || got["lan1"] != (rate{}) || len(got) != 2 {
		t.Errorf("%+v", got)
	}
}

func TestAlerts(t *testing.T) {
	_, _, b := start(t)
	b.want(401, "GET", "/api/alerts", "")
	b.want(401, "POST", "/api/alerts/test", `{"channel": "team"}`)
	b.want(204, "POST", "/api/login", right)
	if got := b.want(200, "GET", "/api/alerts", ""); !strings.Contains(got, "wan1 is down") || !strings.Contains(got, `"name":"team"`) {
		t.Errorf("list: %s", got)
	}
	b.want(204, "POST", "/api/alerts/test", `{"channel": "team"}`)
	if got := b.want(200, "POST", "/api/alerts/push", `{"endpoint": ""}`); !strings.Contains(got, `"key":"BKEY"`) {
		t.Errorf("push: %s", got)
	}
	// As the browser gives it, with fields the router does not need.
	b.want(204, "POST", "/api/alerts/subscribe", `{"channel": "browser", "subscription": {"endpoint": "https://push.example/1", "expirationTime": null, "keys": {"p256dh": "x", "auth": "y"}}}`)
	b.want(204, "POST", "/api/alerts/unsubscribe", `{"channel": "browser", "endpoint": "https://push.example/1"}`)
	if got := b.want(422, "POST", "/api/alerts/test", `{"channel": "gone"}`); !strings.Contains(got, "Unknown Webhook") {
		t.Errorf("a refused test should say why: %s", got)
	}
}

func TestSettingsFile(t *testing.T) {
	_, _, b := start(t)
	b.want(401, "POST", "/api/settings/export", `{"password":"correct-horse-42"}`)
	b.want(204, "POST", "/api/login", right)
	r := httptest.NewRequest("POST", "https://router/api/settings/export", strings.NewReader(`{"password":"correct-horse-42"}`))
	r.AddCookie(b.cookie)
	w := httptest.NewRecorder()
	b.h.ServeHTTP(w, r)
	if w.Code != 200 || w.Body.String() != `{"kind": "thermopylae-os settings"}` || !strings.Contains(w.Header().Get("Content-Disposition"), "attachment") || w.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("%d %q %v", w.Code, w.Body, w.Header())
	}
	b.want(403, "POST", "/api/settings/export", `{"password":"wrong-password"}`)
	if got := b.want(200, "POST", "/api/settings/open", `{"password":"correct-horse-42","file":"{}"}`); !strings.Contains(got, `"config":{"version":1}`) {
		t.Errorf("open: %s", got)
	}
	b.want(403, "POST", "/api/settings/open", `{"password":"wrong-password","file":"{}"}`)
	b.want(400, "POST", "/api/settings/open", `{"password":"x","file":"{}","more":1}`)
}

func TestPeerFile(t *testing.T) {
	_, _, b := start(t)
	b.want(401, "GET", "/api/wireguard/home/phone", "")
	b.want(204, "POST", "/api/login", right)
	if got := b.want(200, "GET", "/api/wireguard/home/phone", ""); !strings.Contains(got, `"text":"[Interface]\n"`) {
		t.Error(got)
	}
	b.want(404, "GET", "/api/wireguard/home/nope", "")
}

func TestClientsIPv6(t *testing.T) {
	c := &config.Config{Networks: []config.Network{{Name: "home", VLAN: 10}, {Name: "iot", VLAN: 20}}}
	home, iot := c.Networks[0].Dev(), c.Networks[1].Dev()
	a := netip.MustParseAddr
	got := withIPv6(c, []Client{{MAC: "02:00:00:00:00:0a", Network: "home"}, {MAC: "02:00:00:00:00:0b", Network: "home"}}, []neighbour{
		{a("2001:db8::a"), home, "02:00:00:00:00:0a", 1, []string{"REACHABLE"}},
		{a("fd00::a"), home, "02:00:00:00:00:0a", 1, []string{"STALE"}},
		{a("fe80::a"), home, "02:00:00:00:00:0a", 1, []string{"REACHABLE"}},
		{a("2001:db8::b"), home, "02:00:00:00:00:0a", 1, []string{"FAILED"}},
		{a("2001:db8:1::a"), iot, "02:00:00:00:00:0a", 1, []string{"REACHABLE"}},
		{a("2001:db8::c"), home, "", 1, []string{"INCOMPLETE"}},
	})
	if fmt.Sprint(got[0].IPv6) != "[2001:db8::a fd00::a]" || got[1].IPv6 != nil {
		t.Errorf("%v %v", got[0].IPv6, got[1].IPv6)
	}
}

func TestVPNDevices(t *testing.T) {
	_, _, b := start(t)
	b.want(401, "GET", "/api/vpn-devices", "")
	b.want(204, "POST", "/api/login", right)
	if got := b.want(200, "GET", "/api/vpn-devices", ""); !strings.Contains(got, `"state":"online"`) || strings.Contains(got, "seen") {
		t.Errorf("a time that is not known must be left out: %s", got)
	}
}

func TestDashboard(t *testing.T) {
	_, _, b := start(t)
	for _, path := range []string{"/api/load", "/api/services", "/api/usage"} {
		b.want(401, "GET", path, "")
	}
	b.want(204, "POST", "/api/login", right)
	if got := b.want(200, "GET", "/api/load", ""); !strings.Contains(got, `"cpu":[12.5,null]`) {
		t.Error(got)
	}
	if got := b.want(200, "GET", "/api/services", ""); !strings.Contains(got, `{"name":"dns","state":"on"}`) {
		t.Error(got)
	}
	for q, hours := range map[string]string{"": "24", "?hours=1": "1", "?hours=999999": "0"} {
		if got := b.want(200, "GET", "/api/usage"+q, ""); !strings.Contains(got, `"down":`+hours+",") {
			t.Errorf("%q: %s", q, got)
		}
	}
}

func TestEmergency(t *testing.T) {
	f, s, b := start(t)
	b.want(401, "POST", "/api/emergency", `{"on":true}`)
	b.want(204, "POST", "/api/login", `{"user":"admin","password":"correct"}`)
	other := s.sessions.create("admin", "")
	b.want(204, "POST", "/api/emergency", `{"on":true}`)
	if !strings.Contains(f.asked, "emergency") || !strings.Contains(f.asked, "192.0.2.1") && !strings.Contains(f.asked, "127.0.0.1") {
		t.Error(f.asked)
	}
	if s.sessions.open[other] != nil || len(s.sessions.open) != 1 {
		t.Error("another login is still valid")
	}
	b.want(200, "GET", "/api/status", "")
	s.sessions.create("admin", "")
	b.want(204, "POST", "/api/emergency", `{"on":false}`)
	if len(s.sessions.open) != 2 {
		t.Error("the end of an emergency logged somebody out")
	}
}
