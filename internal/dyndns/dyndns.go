// Package dyndns keeps names on the internet pointing at this router while its
// address changes: which services it knows, how each is told, and when.
// SPDX-License-Identifier: AGPL-3.0-or-later
package dyndns

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Name is one name that follows the router's internet address.
type Name struct {
	Host     string `json:"host"`     // home.example.eu
	Provider string `json:"provider"` // see Providers
	User     string `json:"user,omitempty"`
	// Password is a secret: the service's password, token or key.
	Password string `json:"password,omitempty"`
	// URL is for "custom": an https address with {host}, {ip} and {ip6}. It is
	// a secret, too: many services put their key into it.
	URL string `json:"url,omitempty"`
	// WAN is the connection whose address the name gets. Empty: the one in use,
	// so the name moves when another connection takes over.
	WAN string `json:"wan,omitempty"`
	// IPv6 also keeps the AAAA record. Without it, that record is left alone.
	IPv6 bool `json:"ipv6,omitempty"`
}

// Update is what a service is told. An address that is not valid is left alone.
type Update struct {
	Name
	V4, V6 netip.Addr
}

type provider struct {
	user bool // needs a user besides the password
	v6   bool
	send func(context.Context, *client, Update) error
}

// providers are the services, each checked against its own documentation in
// December 2026. They answer, but only some were tried with a real account.
var providers = map[string]provider{
	"cloudflare": {v6: true, send: each(cloudflare)},
	"custom":     {v6: true, send: custom},
	"desec":      {v6: true, send: desec},
	"duckdns":    {v6: true, send: duckdns},
	"dyn":        {user: true, v6: true, send: classic("https://members.dyndns.org/nic/update", list)},
	"dynu":       {user: true, v6: true, send: dynu},
	"dynv6":      {v6: true, send: dynv6},
	"gandi":      {v6: true, send: each(gandi)},
	"he":         {v6: true, send: each(hurricane)},
	"hetzner":    {v6: true, send: each(hetzner)},
	"infomaniak": {user: true, v6: true, send: classic("https://infomaniak.com/nic/update", single)},
	"inwx":       {user: true, send: classic("https://dyndns.inwx.com/nic/update", single)},
	"ipv64":      {v6: true, send: ipv64},
	"namecheap":  {user: true, send: namecheap},
	"noip":       {user: true, v6: true, send: classic("https://dynupdate.no-ip.com/nic/update", list)},
	"ovh":        {user: true, v6: true, send: classic("https://dns.eu.ovhapis.com/nic/update?system=dyndns", single)},
	"porkbun":    {user: true, v6: true, send: each(porkbun)},
	"strato":     {user: true, v6: true, send: classic("https://dyndns.strato.com/nic/update", list)},
}

// Providers are the names of the services, sorted.
func Providers() []string {
	out := make([]string, 0, len(providers))
	for k := range providers {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

var hostRe = regexp.MustCompile(`^(\*\.)?([a-z0-9_]([a-z0-9_-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]{0,61}[a-z0-9]$`)

// Check says what is wrong with a name's settings, apart from its WAN.
func (n Name) Check() error {
	p, ok := providers[n.Provider]
	custom := n.Provider == "custom"
	switch {
	case !ok:
		return fmt.Errorf("the service %q is not known; it can be %s", n.Provider, strings.Join(Providers(), ", "))
	case len(n.Host) > 253 || !hostRe.MatchString(n.Host):
		return fmt.Errorf("the name must be complete and in lower case, like home.example.eu")
	case n.IPv6 && !p.v6:
		return fmt.Errorf("this service takes no IPv6 address")
	case !custom && n.URL != "":
		return fmt.Errorf("url is only for the service custom")
	case !custom && n.Password == "":
		return fmt.Errorf("the password, token or key is missing")
	case p.user && n.User == "":
		return fmt.Errorf("the user is missing")
	case !p.user && !custom && n.User != "":
		return fmt.Errorf("this service needs no user")
	case custom && (n.User == "") != (n.Password == ""):
		return fmt.Errorf("give both a user and a password, or neither")
	case strings.ContainsFunc(n.User+n.Password, func(r rune) bool { return r < ' ' || r == 127 }):
		return fmt.Errorf("the user or password has characters that cannot be sent")
	case n.Provider == "namecheap" && n.Host != n.User && !strings.HasSuffix(n.Host, "."+n.User):
		return fmt.Errorf("the user for Namecheap is the domain that the name belongs to, like example.com")
	case n.Provider == "duckdns" && !strings.HasSuffix(n.Host, ".duckdns.org"):
		return fmt.Errorf("a name of DuckDNS ends in .duckdns.org")
	}
	if !custom {
		return nil
	}
	u, err := url.Parse(strings.NewReplacer("{host}", "h", "{ip}", "i", "{ip6}", "i").Replace(n.URL))
	switch {
	case err != nil || u.Host == "" || u.Scheme != "https":
		return fmt.Errorf("the address of the service must start with https://")
	case u.User != nil:
		return fmt.Errorf("put the user and the password into their own fields, not into the address")
	case !strings.Contains(n.URL, "{ip}") && !strings.Contains(n.URL, "{ip6}"):
		return fmt.Errorf("the address of the service needs {ip} or {ip6} where the router's address goes")
	case n.IPv6 != strings.Contains(n.URL, "{ip6}"):
		return fmt.Errorf("IPv6 and {ip6} in the address of the service belong together")
	}
	return nil
}

// Refused is an answer that asking again does not change: the router stops
// until the settings change or someone asks for another try. Services block
// clients that go on.
type Refused struct{ Text string }

func (e *Refused) Error() string { return e.Text }

// Temporary is a failure worth another try, at the earliest After from now.
type Temporary struct {
	Text  string
	After time.Duration
}

func (e *Temporary) Error() string { return e.Text }

// client talks to one service. Nothing that it returns holds a secret.
type client struct {
	http    *http.Client
	secrets []string
}

// Agent is how the router introduces itself. Some services want the product,
// its version and where to complain, and block clients without.
var Agent = "thermopylae-os Router/1 https://thermopylae-os.eu"

// Send tells the service of u. rt is nil outside tests.
func Send(ctx context.Context, u Update, rt http.RoundTripper) error {
	p, ok := providers[u.Provider]
	if !ok {
		return &Refused{"the service is not known"}
	}
	if u.IPv6 && u.V6.IsValid() || u.V4.IsValid() {
		c := &client{secrets: []string{u.Password, url.QueryEscape(u.Password), u.URL}, http: &http.Client{Transport: rt, Timeout: 30 * time.Second,
			// A login must not follow a redirect to somebody else.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
		return p.send(ctx, c, u)
	}
	return nil
}

// do sends one request and returns the status and the start of the answer.
func (c *client) do(ctx context.Context, method, address string, header map[string]string, body string) (int, http.Header, []byte, error) {
	r, err := http.NewRequestWithContext(ctx, method, address, strings.NewReader(body))
	if err != nil {
		return 0, nil, nil, &Refused{"the address of the service is not valid"}
	}
	r.Header.Set("User-Agent", Agent)
	for k, v := range header {
		r.Header.Set(k, v)
	}
	a, err := c.http.Do(r)
	if err != nil {
		// The client's own error holds the whole address, with the key in it.
		if u := (*url.Error)(nil); errors.As(err, &u) {
			err = u.Err
		}
		return 0, nil, nil, &Temporary{Text: "cannot reach the service: " + c.clean(err.Error())}
	}
	defer a.Body.Close()
	b, err := io.ReadAll(io.LimitReader(a.Body, 1<<20))
	if err != nil {
		return 0, nil, nil, &Temporary{Text: "the answer of the service broke off"}
	}
	return a.StatusCode, a.Header, b, nil
}

// clean makes an answer fit to show: one short line, without secrets.
func (c *client) clean(s string) string {
	for _, x := range c.secrets {
		if len(x) > 3 { // shorter ones are in every other word
			s = strings.ReplaceAll(s, x, "…")
		}
	}
	s = strings.Join(strings.FieldsFunc(s, func(r rune) bool { return r <= ' ' || r == 127 || r == 0xfffd }), " ")
	if r := []rune(s); len(r) > 200 {
		s = string(r[:200]) + "…"
	}
	return s
}

// verdict turns a status that is no success into an error.
func (c *client) verdict(status int, h http.Header, said string) error {
	said = c.clean(said)
	switch {
	case status >= 200 && status < 300:
		return nil
	case status == http.StatusTooManyRequests:
		s, _ := strconv.Atoi(h.Get("Retry-After"))
		return &Temporary{"the service asks to wait", time.Duration(min(max(s, 0), 86400)) * time.Second}
	case status >= 500:
		return &Temporary{Text: fmt.Sprintf("the service has trouble (%d)", status), After: 30 * time.Minute}
	case status == 401 || status == 403:
		return &Refused{"the service does not accept the login: " + cmp.Or(said, strconv.Itoa(status))}
	case status >= 300 && status < 400:
		return &Refused{fmt.Sprintf("the service sent the router elsewhere (%d), which it does not follow", status)}
	}
	return &Refused{"the service refused: " + cmp.Or(said, strconv.Itoa(status))}
}

// words are the answers of the old protocol that most services copied from
// dyndns.org.
var words = map[string]error{
	"badauth":     &Refused{"the service does not accept the login"},
	"badagent":    &Refused{"the service does not accept this router as a client"},
	"nohost":      &Refused{"the service does not know this name in your account"},
	"notfqdn":     &Refused{"the service says that the name is not complete"},
	"numhost":     &Refused{"too many names at once"},
	"abuse":       &Refused{"the service blocked this name, because it was updated too often. Unblock it there"},
	"!donator":    &Refused{"the service does this only for paying customers"},
	"!yours":      &Refused{"the name belongs to somebody else"},
	"unknown":     &Refused{"the service does not understand the request"},
	"badsys":      &Refused{"the service does not understand the request"},
	"fail":        &Refused{"the service refused the update"},
	"ko":          &Refused{"the service does not accept the name or the token"},
	"911":         &Temporary{"the service has trouble", 30 * time.Minute},
	"dnserr":      &Temporary{"the service has trouble with its DNS", 30 * time.Minute},
	"servererror": &Temporary{"the service has trouble", 30 * time.Minute},
}

// word judges an answer that starts with one of the words above, or good or nochg.
func (c *client) word(status int, h http.Header, body []byte) error {
	first := ""
	if f := strings.Fields(string(body)); len(f) > 0 {
		first = strings.ToLower(f[0])
	}
	if status == 401 || status == 403 { // INWX says dnserr for a wrong password
		return words["badauth"]
	}
	if err := words[first]; err != nil {
		return err
	}
	if err := c.verdict(status, h, string(body)); err != nil {
		return err
	}
	if first == "good" || first == "nochg" || first == "ok" {
		return nil
	}
	return &Refused{"the service gave an answer that the router does not know: " + cmp.Or(c.clean(string(body)), "nothing")}
}

// parents are the domains a name can belong to, the longest first.
func parents(host string) (out []string) {
	host = strings.TrimPrefix(host, "*.")
	for strings.Contains(host, ".") {
		out = append(out, host)
		_, host, _ = strings.Cut(host, ".")
	}
	return out
}

// label is the part of a name before its domain.
func label(host, zone, apex string) string {
	if host == zone {
		return apex
	}
	return strings.TrimSuffix(host, "."+zone)
}
