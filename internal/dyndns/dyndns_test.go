package dyndns

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"
)

// fakes answers "METHOD host/path?query" with "status body", and remembers.
type fakes struct {
	answers map[string]string
	got     []string
	header  []http.Header
	fail    error
}

func (f *fakes) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme != "https" {
		return nil, errors.New("not encrypted")
	}
	b, _ := io.ReadAll(r.Body)
	k := r.Method + " " + r.URL.Host + r.URL.RequestURI()
	f.got, f.header = append(f.got, strings.TrimSpace(k+" "+string(b))), append(f.header, r.Header)
	if f.fail != nil {
		return nil, f.fail
	}
	a, ok := f.answers[k]
	if !ok {
		a = "404 {}"
	}
	st := 0
	fmt.Sscanf(a, "%d", &st)
	return &http.Response{StatusCode: st, Header: http.Header{"Retry-After": {"120"}, "Location": {"https://elsewhere.example/"}}, Body: io.NopCloser(strings.NewReader(a[4:]))}, nil
}

var (
	v4 = netip.MustParseAddr("203.0.113.7")
	v6 = netip.MustParseAddr("2001:db8::7")
)

func TestServices(t *testing.T) {
	pause = 0
	const cf = "GET api.cloudflare.com/client/v4/zones"
	for _, x := range []struct {
		name    Name
		only4   bool
		answers map[string]string
		want    []string // the requests that change something, or all if there is just that
		err     string
	}{
		{Name{Provider: "duckdns", Host: "me.duckdns.org", Password: "tok"}, false, map[string]string{"GET www.duckdns.org/update?domains=me&ip=203.0.113.7&ipv6=2001%3Adb8%3A%3A7&token=tok": "200 OK"}, nil, ""},
		{Name{Provider: "duckdns", Host: "me.duckdns.org", Password: "tok"}, true, map[string]string{"GET www.duckdns.org/update?domains=me&ip=203.0.113.7&token=tok": "200 KO"}, nil, "does not accept the name or the token"},
		{Name{Provider: "noip", Host: "a.ddns.net", User: "u", Password: "p"}, false, map[string]string{"GET dynupdate.no-ip.com/nic/update?hostname=a.ddns.net&myip=203.0.113.7%2C2001%3Adb8%3A%3A7": "200 nochg 203.0.113.7"}, nil, ""},
		{Name{Provider: "noip", Host: "a.ddns.net", User: "u", Password: "p"}, true, map[string]string{"GET dynupdate.no-ip.com/nic/update?hostname=a.ddns.net&myip=203.0.113.7": "401 badauth\r\n"}, nil, "does not accept the login"},
		{Name{Provider: "inwx", Host: "a.example.eu", User: "u", Password: "p"}, true, map[string]string{"GET dyndns.inwx.com/nic/update?hostname=a.example.eu&myip=203.0.113.7": "401 dnserr"}, nil, "does not accept the login"},
		{Name{Provider: "infomaniak", Host: "a.example.eu", User: "u", Password: "p"}, true, map[string]string{"GET infomaniak.com/nic/update?hostname=a.example.eu&myip=203.0.113.7": "400 nohost"}, nil, "does not know this name"},
		{Name{Provider: "ovh", Host: "a.example.eu", User: "u", Password: "p"}, false, map[string]string{
			"GET dns.eu.ovhapis.com/nic/update?system=dyndns&hostname=a.example.eu&myip=203.0.113.7":       "200 good 203.0.113.7",
			"GET dns.eu.ovhapis.com/nic/update?system=dyndns&hostname=a.example.eu&myip=2001%3Adb8%3A%3A7": "200 good 2001:db8::7"}, nil, ""},
		{Name{Provider: "strato", Host: "a.example.eu", User: "u", Password: "p"}, false, map[string]string{"GET dyndns.strato.com/nic/update?hostname=a.example.eu&myip=203.0.113.7%2C2001%3Adb8%3A%3A7": "200 good"}, nil, ""},
		{Name{Provider: "dyn", Host: "a.example.eu", User: "u", Password: "p"}, true, map[string]string{"GET members.dyndns.org/nic/update?hostname=a.example.eu&myip=203.0.113.7": "200 abuse"}, nil, "blocked this name"},
		{Name{Provider: "dynu", Host: "a.example.eu", User: "u", Password: "p"}, true, map[string]string{"GET api.dynu.com/nic/update?hostname=a.example.eu&myip=203.0.113.7&myipv6=no": "200 good"}, nil, ""},
		{Name{Provider: "desec", Host: "a.dedyn.io", Password: "p"}, true, map[string]string{"GET update.dedyn.io/?hostname=a.dedyn.io&myipv4=203.0.113.7&myipv6=preserve": "200 good"}, nil, ""},
		{Name{Provider: "dynv6", Host: "a.dynv6.net", Password: "p"}, true, map[string]string{"GET dynv6.com/api/update?ipv4=203.0.113.7&token=p&zone=a.dynv6.net": "200 addresses updated"}, nil, ""},
		{Name{Provider: "he", Host: "a.example.eu", Password: "p"}, false, map[string]string{
			"GET dyn.dns.he.net/nic/update?hostname=a.example.eu&myip=203.0.113.7":       "200 good",
			"GET dyn.dns.he.net/nic/update?hostname=a.example.eu&myip=2001%3Adb8%3A%3A7": "200 good"}, nil, ""},
		{Name{Provider: "ipv64", Host: "a.ipv64.net", Password: "p"}, false, map[string]string{"GET ipv64.net/nic/update?domain=a.ipv64.net&ip=203.0.113.7&ip6=2001%3Adb8%3A%3A7&output=min": "429 "}, nil, "asks to wait"},
		{Name{Provider: "namecheap", Host: "a.example.co.uk", User: "example.co.uk", Password: "p"}, true, map[string]string{"GET dynamicdns.park-your-domain.com/update?domain=example.co.uk&host=a&ip=203.0.113.7&password=p": `200 <?xml version="1.0" encoding="utf-16"?><interface-response><ErrCount>0</ErrCount></interface-response>`}, nil, ""},
		{Name{Provider: "namecheap", Host: "example.com", User: "example.com", Password: "p"}, true, map[string]string{"GET dynamicdns.park-your-domain.com/update?domain=example.com&host=%40&ip=203.0.113.7&password=p": `200 <?xml version="1.0" encoding="utf-16"?><interface-response><ErrCount>1</ErrCount><errors><Err1>Passwords do not match</Err1></errors></interface-response>`}, nil, "Passwords do not match"},
		{Name{Provider: "custom", Host: "a.example.eu", URL: "https://dyn.example/u/KEY?h={host}&a={ip}"}, true, map[string]string{"GET dyn.example/u/KEY?h=a.example.eu&a=203.0.113.7": "200 Updated a.example.eu"}, nil, ""},
		{Name{Provider: "custom", Host: "a.example.eu", URL: "https://dyn.example/u/KEY?a={ip}"}, true, map[string]string{"GET dyn.example/u/KEY?a=203.0.113.7": "200 badauth"}, nil, "does not accept the login"},
		{Name{Provider: "custom", Host: "a.example.eu", URL: "https://dyn.example/u/KEY?a={ip}"}, true, map[string]string{"GET dyn.example/u/KEY?a=203.0.113.7": "302 "}, nil, "does not follow"},

		// Cloudflare: the domain is found, the proxy stays, and a new record is made.
		{Name{Provider: "cloudflare", Host: "a.b.example.eu", Password: "p"}, false, map[string]string{
			cf + "?name=a.b.example.eu": `200 {"success":true,"result":[]}`, cf + "?name=b.example.eu": `200 {"success":true,"result":[]}`,
			cf + "?name=example.eu":                                      `200 {"success":true,"result":[{"id":"z1"}]}`,
			cf + "/z1/dns_records?name=a.b.example.eu&type=A":            `200 {"success":true,"result":[{"id":"r1","type":"A","name":"a.b.example.eu","content":"203.0.113.1","ttl":1,"proxied":true}]}`,
			cf + "/z1/dns_records?name=a.b.example.eu&type=AAAA":         `200 {"success":true,"result":[]}`,
			"PATCH api.cloudflare.com/client/v4/zones/z1/dns_records/r1": `200 {"success":true}`,
			"POST api.cloudflare.com/client/v4/zones/z1/dns_records":     `200 {"success":true}`,
		}, []string{
			`PATCH api.cloudflare.com/client/v4/zones/z1/dns_records/r1 {"type":"A","name":"a.b.example.eu","content":"203.0.113.7","ttl":1,"proxied":true}`,
			`POST api.cloudflare.com/client/v4/zones/z1/dns_records {"type":"AAAA","name":"a.b.example.eu","content":"2001:db8::7","ttl":60,"proxied":false}`}, ""},
		{Name{Provider: "cloudflare", Host: "example.eu", Password: "p"}, true, map[string]string{cf + "?name=example.eu": `200 {"success":true,"result":[]}`}, []string{}, "no domain for example.eu"},
		{Name{Provider: "cloudflare", Host: "example.eu", Password: "p"}, true, map[string]string{cf + "?name=example.eu": `400 {"success":false,"errors":[{"message":"Invalid request headers"}]}`}, []string{}, "Invalid request headers"},
		{Name{Provider: "cloudflare", Host: "example.eu", Password: "p"}, true, map[string]string{cf + "?name=example.eu": `200 {"success":true,"result":[{"id":"z1"}]}`,
			cf + "/z1/dns_records?name=example.eu&type=A": `200 {"success":true,"result":[{"id":"1","content":"203.0.113.1"},{"id":"2","content":"203.0.113.2"}]}`}, []string{}, "several A records"},

		{Name{Provider: "hetzner", Host: "a.example.eu", Password: "p"}, false, map[string]string{
			"GET api.hetzner.cloud/v1/zones/example.eu":                                 `200 {"zone":{}}`,
			"GET api.hetzner.cloud/v1/zones/example.eu/rrsets/a/A":                      `200 {"rrset":{"records":[{"value":"203.0.113.1"}]}}`,
			"POST api.hetzner.cloud/v1/zones/example.eu/rrsets/a/A/actions/set_records": `201 {"action":{"id":5,"status":"running"}}`,
			"GET api.hetzner.cloud/v1/actions/5":                                        `200 {"action":{"id":5,"status":"success"}}`,
			"POST api.hetzner.cloud/v1/zones/example.eu/rrsets":                         `201 {"action":{"id":6,"status":"error","error":{"message":"no luck"}}}`,
		}, []string{
			`POST api.hetzner.cloud/v1/zones/example.eu/rrsets/a/A/actions/set_records {"records":[{"value":"203.0.113.7"}]}`,
			`POST api.hetzner.cloud/v1/zones/example.eu/rrsets {"name":"a","records":[{"value":"2001:db8::7"}],"ttl":60,"type":"AAAA"}`}, "no luck"},
		{Name{Provider: "hetzner", Host: "example.eu", Password: "p"}, true, map[string]string{"GET api.hetzner.cloud/v1/zones/example.eu": `401 {"error":{"message":"the token you have provided is invalid"}}`}, []string{}, "token you have provided is invalid"},

		{Name{Provider: "gandi", Host: "a.example.eu", Password: "p"}, true, map[string]string{
			"GET api.gandi.net/v5/livedns/domains/a.example.eu": `403 {"message":"Access was denied"}`, "GET api.gandi.net/v5/livedns/domains/example.eu": `200 {}`,
			"GET api.gandi.net/v5/livedns/domains/example.eu/records/a/A": `200 {"rrset_values":["203.0.113.1"],"rrset_ttl":1800}`,
			"PUT api.gandi.net/v5/livedns/domains/example.eu/records/a/A": `201 {}`,
		}, []string{`PUT api.gandi.net/v5/livedns/domains/example.eu/records/a/A {"rrset_ttl":1800,"rrset_values":["203.0.113.7"]}`}, ""},
		{Name{Provider: "gandi", Host: "example.eu", Password: "p"}, true, map[string]string{"GET api.gandi.net/v5/livedns/domains/example.eu": `403 {"message":"Access was denied"}`}, []string{}, "Access was denied"},

		{Name{Provider: "porkbun", Host: "a.example.eu", User: "k", Password: "p"}, true, map[string]string{
			"POST api.porkbun.com/api/json/v3/dns/retrieveByNameType/a.example.eu/A": `400 {"status":"ERROR","message":"Invalid domain."}`,
			"POST api.porkbun.com/api/json/v3/dns/retrieveByNameType/example.eu/A/a": `200 {"status":"SUCCESS","records":[]}`,
			"POST api.porkbun.com/api/json/v3/dns/create/example.eu":                 `200 {"status":"SUCCESS"}`,
		}, []string{`POST api.porkbun.com/api/json/v3/dns/create/example.eu {"content":"203.0.113.7","name":"a","ttl":"600","type":"A"}`}, ""},
		{Name{Provider: "porkbun", Host: "example.eu", User: "k", Password: "p"}, true, map[string]string{
			"POST api.porkbun.com/api/json/v3/dns/retrieveByNameType/example.eu/A": `400 {"status":"ERROR","message":"Invalid API key. (001)"}`}, []string{}, "Invalid API key"},
	} {
		x.name.IPv6 = !x.only4
		if x.name.Provider == "custom" {
			x.name.IPv6 = false
		}
		if err := x.name.Check(); err != nil {
			t.Errorf("%s: %v", x.name.Host, err)
		}
		u := Update{Name: x.name, V4: v4}
		if x.name.IPv6 {
			u.V6 = v6
		}
		f := &fakes{answers: x.answers}
		err := Send(context.Background(), u, f)
		if (err == nil) != (x.err == "") || err != nil && !strings.Contains(err.Error(), x.err) {
			t.Errorf("%s %s: %v, want %q\n%s", x.name.Provider, x.name.Host, err, x.err, strings.Join(f.got, "\n"))
		}
		if x.want == nil {
			if len(f.got) != len(x.answers) {
				t.Errorf("%s: %q", x.name.Provider, f.got)
			}
		} else if got := slices.DeleteFunc(slices.Clone(f.got), func(s string) bool { return strings.HasPrefix(s, "GET ") || strings.Contains(s, "/retrieve") }); !slices.Equal(got, x.want) {
			t.Errorf("%s: %q\nwant %q", x.name.Provider, got, x.want)
		}
		for _, h := range f.header {
			if h.Get("User-Agent") != Agent {
				t.Error("the router does not say who it is")
			}
		}
	}
}

// An error is shown to people and stays in files: no key may be in it.
func TestNoSecretsInErrors(t *testing.T) {
	for _, n := range []Name{
		{Provider: "duckdns", Host: "me.duckdns.org", Password: "SECRET"},
		{Provider: "custom", Host: "a.example.eu", URL: "https://dyn.example/SECRET?a={ip}"},
		{Provider: "dynv6", Host: "a.dynv6.net", Password: "SECRET"},
	} {
		for _, f := range []*fakes{{fail: errors.New("broken")}, {}, {answers: map[string]string{"GET dynv6.com/api/update?ipv4=203.0.113.7&token=SECRET&zone=a.dynv6.net": "400 bad token SECRET"}}} {
			err := Send(context.Background(), Update{Name: n, V4: v4}, f)
			if err == nil || strings.Contains(err.Error(), "SECRET") {
				t.Errorf("%s: %v", n.Provider, err)
			}
		}
	}
}

func TestCheck(t *testing.T) {
	ok := Name{Provider: "noip", Host: "a.ddns.net", User: "u", Password: "p"}
	for want, f := range map[string]func(*Name){
		"not known":        func(n *Name) { n.Provider = "x" },
		"must be complete": func(n *Name) { n.Host = "router" },
		"in lower case":    func(n *Name) { n.Host = "A.ddns.net" },
		"user is missing":  func(n *Name) { n.User = "" },
		"key is missing":   func(n *Name) { n.Password = "" },
		"only for":         func(n *Name) { n.URL = "https://x.example/{ip}" },
		"cannot be sent":   func(n *Name) { n.User = "a\r\nb" },
		"no IPv6":          func(n *Name) { n.Provider, n.IPv6 = "inwx", true },
		"needs no user":    func(n *Name) { n.Provider = "desec" },
		"name belongs to":  func(n *Name) { n.Provider = "namecheap" },
		".duckdns.org":     func(n *Name) { n.Provider, n.User = "duckdns", "" },
		"start with https": func(n *Name) { n.Provider, n.URL = "custom", "http://x.example/{ip}" },
		"needs {ip}":       func(n *Name) { n.Provider, n.URL = "custom", "https://x.example/" },
		"their own fields": func(n *Name) { n.Provider, n.URL = "custom", "https://a:b@x.example/{ip}" },
		"belong together":  func(n *Name) { n.Provider, n.URL = "custom", "https://x.example/{ip6}" },
		"or neither":       func(n *Name) { n.Provider, n.URL, n.User = "custom", "https://x.example/{ip}", "" },
	} {
		n := ok
		f(&n)
		if err := n.Check(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("want %q, got %v", want, err)
		}
	}
	if err := ok.Check(); err != nil {
		t.Error(err)
	}
}

func TestRounds(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	var sent []string
	var fail error
	open := func() *Updater {
		u := Open(dir)
		u.Send = func(_ context.Context, x Update) error {
			sent = append(sent, fmt.Sprint(x.Host, " ", x.V4, " ", x.V6))
			return fail
		}
		u.Outside = func(_ context.Context, wan string) (netip.Addr, error) {
			return netip.MustParseAddr("198.51.100.9"), nil
		}
		return u
	}
	u := open()
	names := []Name{{Host: "a.example.eu", Provider: "noip", Password: "p"}}
	one := Line{Name: "wan1", Up: true, V4: v4, V6: v6}
	two := Line{Name: "wan2", Up: true, V4: netip.MustParseAddr("198.51.100.2")}
	step := func(after time.Duration, wantState string, wantSent []string, lines ...Line) []string {
		t.Helper()
		now, sent = now.Add(after), nil
		stuck := u.Round(context.Background(), now, names, lines)
		if s := u.States(); len(s) != 1 || s[0].State != wantState || !slices.Equal(sent, wantSent) {
			t.Errorf("%+v, sent %q; want %s, %q", s, sent, wantState, wantSent)
		}
		return stuck
	}
	first := []string{"a.example.eu 203.0.113.7 invalid IP"}
	step(0, OK, first, one, two)
	step(time.Hour, OK, nil, one, two) // nothing changed: nobody is told
	u = open()
	step(time.Hour, OK, nil, one, two) // nor after a restart
	step(28*24*time.Hour, OK, first, one, two)
	// The first connection drops, and comes back within the same minute.
	down := one
	down.Up = false
	step(time.Hour, OK, []string{"a.example.eu 198.51.100.2 invalid IP"}, down, two)
	step(20*time.Second, Waiting, nil, one, two)
	step(time.Minute, OK, first, one, two)
	step(time.Minute, Offline, nil, down)
	// Failures wait longer each time, and are told once after an hour.
	fail = &Temporary{Text: "no answer"}
	moved := one
	moved.V4 = netip.MustParseAddr("203.0.113.8")
	next := []string{"a.example.eu 203.0.113.8 invalid IP"}
	step(time.Hour, Retrying, next, moved)
	step(30*time.Second, Retrying, nil, moved)
	step(time.Minute, Retrying, next, moved)
	step(time.Minute, Retrying, nil, moved)
	if s := step(2*time.Hour, Retrying, next, moved); !slices.Equal(s, []string{"a.example.eu"}) {
		t.Error("nobody is told", s)
	}
	if s := step(2*time.Hour, Retrying, next, moved); s != nil {
		t.Error("told twice")
	}
	fail = nil
	step(2*time.Hour, OK, next, moved)
	// A refusal ends it, also after a restart, until someone asks or changes the settings.
	fail = &Refused{"no"}
	if s := step(time.Hour, Stopped, first, one); len(s) != 1 {
		t.Error("nobody is told of a refusal")
	}
	u = open()
	step(48*time.Hour, Stopped, nil, one)
	fail = nil
	if u.Again("b.example.eu") || !u.Again("a.example.eu") {
		t.Error("again")
	}
	step(time.Second, OK, first, one)
	fail = &Refused{"no"}
	step(time.Hour, Stopped, next, moved)
	fail, names[0].Password = nil, "new"
	step(time.Hour, OK, next, moved)
	// Shared, or behind another router.
	shared, behind := one, one
	shared.V4, behind.V4 = netip.MustParseAddr("100.70.0.1"), netip.MustParseAddr("192.168.1.2")
	step(time.Hour, Shared, nil, shared)
	step(time.Hour, OK, []string{"a.example.eu 198.51.100.9 invalid IP"}, behind)
	if !u.States()[0].Outside {
		t.Error("it does not say that it asked outside")
	}
	// Only the chosen connection counts.
	names[0].WAN = "wan2"
	step(time.Hour, Offline, nil, one)
	step(time.Hour, OK, []string{"a.example.eu 198.51.100.2 invalid IP"}, one, two)
	// With IPv6, a shared IPv4 address does not matter.
	names[0].WAN, names[0].IPv6 = "", true
	step(time.Hour, OK, []string{"a.example.eu invalid IP 2001:db8::7"}, shared)
	names = nil
	u.Round(context.Background(), now, nil, nil)
	if len(u.kept) != 0 || len(open().kept) != 0 {
		t.Error("a name that is gone is still kept")
	}
}
