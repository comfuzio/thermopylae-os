package dyndns

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

func basic(user, password string) map[string]string {
	return map[string]string{"Authorization": "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+password))}
}

// get asks address with q added to its query.
func (c *client) get(ctx context.Context, address string, q url.Values, header map[string]string) (int, http.Header, []byte, error) {
	sep := "?"
	if strings.Contains(address, "?") {
		sep = "&"
	}
	return c.do(ctx, http.MethodGet, address+sep+q.Encode(), header, "")
}

// How the services of the old protocol take two addresses: in one list, or in
// a request for each.
const (
	list   = true
	single = false
)

func (u Update) addresses() (out []string) {
	for _, a := range []netip.Addr{u.V4, u.V6} {
		if a.IsValid() {
			out = append(out, a.String())
		}
	}
	return out
}

// classic is the protocol of dyndns.org.
func classic(address string, together bool) func(context.Context, *client, Update) error {
	return func(ctx context.Context, c *client, u Update) error {
		ips := u.addresses()
		if together {
			ips = []string{strings.Join(ips, ",")}
		}
		for _, ip := range ips {
			st, h, b, err := c.get(ctx, address, url.Values{"hostname": {u.Host}, "myip": {ip}}, basic(u.User, u.Password))
			if err != nil {
				return err
			}
			if err := c.word(st, h, b); err != nil {
				return err
			}
		}
		return nil
	}
}

func dynu(ctx context.Context, c *client, u Update) error {
	q := url.Values{"hostname": {u.Host}, "myip": {"no"}, "myipv6": {"no"}} // no: leave it
	if u.V4.IsValid() {
		q.Set("myip", u.V4.String())
	}
	if u.V6.IsValid() {
		q.Set("myipv6", u.V6.String())
	}
	st, h, b, err := c.get(ctx, "https://api.dynu.com/nic/update", q, basic(u.User, u.Password))
	if err != nil {
		return err
	}
	return c.word(st, h, b)
}

// desec deletes a record whose address is not in the request, unless it is told to keep it.
func desec(ctx context.Context, c *client, u Update) error {
	q := url.Values{"hostname": {u.Host}, "myipv4": {"preserve"}, "myipv6": {"preserve"}}
	if u.V4.IsValid() {
		q.Set("myipv4", u.V4.String())
	}
	if u.V6.IsValid() {
		q.Set("myipv6", u.V6.String())
	}
	st, h, b, err := c.get(ctx, "https://update.dedyn.io/", q, map[string]string{"Authorization": "Token " + u.Password})
	if err != nil {
		return err
	}
	return c.word(st, h, b)
}

func duckdns(ctx context.Context, c *client, u Update) error {
	q := url.Values{"domains": {strings.TrimSuffix(u.Host, ".duckdns.org")}, "token": {u.Password}}
	if u.V4.IsValid() {
		q.Set("ip", u.V4.String())
	}
	if u.V6.IsValid() {
		q.Set("ipv6", u.V6.String())
	}
	st, h, b, err := c.get(ctx, "https://www.duckdns.org/update", q, nil)
	if err != nil {
		return err
	}
	return c.word(st, h, b)
}

func dynv6(ctx context.Context, c *client, u Update) error {
	q := url.Values{"zone": {u.Host}, "token": {u.Password}}
	if u.V4.IsValid() {
		q.Set("ipv4", u.V4.String())
	}
	if u.V6.IsValid() {
		q.Set("ipv6", u.V6.String())
	}
	st, h, b, err := c.get(ctx, "https://dynv6.com/api/update", q, nil)
	if err != nil {
		return err
	}
	return c.verdict(st, h, string(b)) // its words are not documented, the status is enough
}

func ipv64(ctx context.Context, c *client, u Update) error {
	q := url.Values{"domain": {u.Host}, "output": {"min"}}
	if u.V4.IsValid() {
		q.Set("ip", u.V4.String())
	}
	if u.V6.IsValid() {
		q.Set("ip6", u.V6.String())
	}
	st, h, b, err := c.get(ctx, "https://ipv64.net/nic/update", q, basic("none", u.Password))
	if err != nil {
		return err
	}
	return c.word(st, h, b)
}

// namecheap answers in XML that says it is UTF-16 and is not, so only the parts
// that matter are read.
func namecheap(ctx context.Context, c *client, u Update) error {
	if !u.V4.IsValid() {
		return nil
	}
	st, h, b, err := c.get(ctx, "https://dynamicdns.park-your-domain.com/update", url.Values{"host": {label(u.Host, u.User, "@")}, "domain": {u.User}, "password": {u.Password}, "ip": {u.V4.String()}}, nil)
	if err != nil {
		return err
	}
	if err := c.verdict(st, h, ""); err != nil {
		return err
	}
	var a struct {
		Errors *int `xml:"ErrCount"`
		List   struct {
			First string `xml:"Err1"`
		} `xml:"errors"`
	}
	_, x, _ := strings.Cut(string(b), "?>")
	if xml.Unmarshal([]byte(x), &a) != nil || a.Errors == nil {
		return &Refused{"the service gave an answer that the router does not know"}
	}
	if *a.Errors > 0 {
		return &Refused{"the service refused: " + c.clean(a.List.First)}
	}
	return nil
}

func custom(ctx context.Context, c *client, u Update) error {
	ip := func(a netip.Addr) string {
		if a.IsValid() {
			return url.QueryEscape(a.String())
		}
		return ""
	}
	address := strings.NewReplacer("{host}", url.QueryEscape(u.Host), "{ip}", ip(u.V4), "{ip6}", ip(u.V6)).Replace(u.URL)
	c.secrets = append(c.secrets, address)
	var header map[string]string
	if u.User != "" {
		header = basic(u.User, u.Password)
	}
	st, h, b, err := c.do(ctx, http.MethodGet, address, header, "")
	if err != nil {
		return err
	}
	if err := c.word(st, h, b); err != nil {
		// An answer of its own is fine as long as the status is.
		if st < 200 || st > 299 || words[strings.ToLower(strings.Fields(string(b) + " -")[0])] != nil {
			return err
		}
	}
	return nil
}

// each calls send for every address on its own.
func each(send func(ctx context.Context, c *client, u Update, kind, ip string) error) func(context.Context, *client, Update) error {
	return func(ctx context.Context, c *client, u Update) error {
		for _, a := range []netip.Addr{u.V4, u.V6} {
			if !a.IsValid() {
				continue
			}
			kind := "A"
			if a.Is6() {
				kind = "AAAA"
			}
			if err := send(ctx, c, u, kind, a.String()); err != nil {
				return err
			}
		}
		return nil
	}
}

// hurricane takes one address in each request.
func hurricane(ctx context.Context, c *client, u Update, _, ip string) error {
	st, h, b, err := c.get(ctx, "https://dyn.dns.he.net/nic/update", url.Values{"hostname": {u.Host}, "myip": {ip}}, basic(u.Host, u.Password))
	if err != nil {
		return err
	}
	return c.word(st, h, b)
}

// call sends and reads JSON. An answer that is not JSON leaves out as it is.
func (c *client) call(ctx context.Context, method, address string, header map[string]string, in, out any) (int, http.Header, []byte, error) {
	body := ""
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return 0, nil, nil, err
		}
		body = string(b)
		header["Content-Type"] = "application/json"
	}
	st, h, b, err := c.do(ctx, method, address, header, body)
	if err == nil && out != nil {
		json.Unmarshal(b, out)
	}
	return st, h, b, err
}

func noZone(host string) error {
	return &Refused{"the service has no domain for " + host + " that this key may change"}
}

// several: a name with more than one address may be shared with a server
// elsewhere, and the router must not take that away.
func several(kind string) error {
	return &Refused{"the name has several " + kind + " records. Leave one of them, and the router keeps it up to date"}
}

func cloudflare(ctx context.Context, c *client, u Update, kind, ip string) error {
	const api = "https://api.cloudflare.com/client/v4/zones"
	auth := func() map[string]string { return map[string]string{"Authorization": "Bearer " + u.Password} }
	type answer[T any] struct {
		Success bool `json:"success"`
		Errors  []struct {
			Message string `json:"message"`
		} `json:"errors"`
		Result T `json:"result"`
	}
	said := func(errs []struct {
		Message string `json:"message"`
	}) string {
		if len(errs) > 0 {
			return errs[0].Message
		}
		return ""
	}
	zone := ""
	for _, z := range parents(u.Host) {
		var a answer[[]struct {
			ID string `json:"id"`
		}]
		st, h, _, err := c.call(ctx, "GET", api+"?"+url.Values{"name": {z}}.Encode(), auth(), nil, &a)
		if err != nil {
			return err
		}
		if err := c.verdict(st, h, said(a.Errors)); err != nil {
			return err
		}
		if len(a.Result) > 0 {
			zone = a.Result[0].ID
			break
		}
	}
	if zone == "" {
		return noZone(u.Host)
	}
	records := api + "/" + url.PathEscape(zone) + "/dns_records"
	type record struct {
		ID      string `json:"id,omitempty"`
		Type    string `json:"type"`
		Name    string `json:"name"`
		Content string `json:"content"`
		TTL     int    `json:"ttl"`
		Proxied bool   `json:"proxied"`
	}
	var have answer[[]record]
	st, h, _, err := c.call(ctx, "GET", records+"?"+url.Values{"name": {u.Host}, "type": {kind}}.Encode(), auth(), nil, &have)
	if err != nil {
		return err
	}
	if err := c.verdict(st, h, said(have.Errors)); err != nil {
		return err
	}
	method, address, want := "POST", records, record{Type: kind, Name: u.Host, TTL: 60}
	switch {
	case len(have.Result) > 1:
		return several(kind)
	case len(have.Result) == 1 && have.Result[0].Content == ip:
		return nil
	case len(have.Result) == 1:
		// The proxy and the time to live stay as they are.
		want = have.Result[0]
		method, address, want.ID = "PATCH", records+"/"+url.PathEscape(want.ID), ""
	}
	want.Content = ip
	var a answer[json.RawMessage]
	if st, h, _, err = c.call(ctx, method, address, auth(), want, &a); err != nil {
		return err
	}
	if err := c.verdict(st, h, said(a.Errors)); err != nil {
		return err
	}
	if !a.Success {
		return &Refused{"the service refused: " + c.clean(said(a.Errors))}
	}
	return nil
}

func hetzner(ctx context.Context, c *client, u Update, kind, ip string) error {
	const api = "https://api.hetzner.cloud/v1"
	auth := func() map[string]string { return map[string]string{"Authorization": "Bearer " + u.Password} }
	type problem struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	type value struct {
		Value string `json:"value"`
	}
	zone := ""
	for _, z := range parents(u.Host) {
		var p problem
		st, h, _, err := c.call(ctx, "GET", api+"/zones/"+z, auth(), nil, &p)
		if err != nil {
			return err
		}
		if st == 404 {
			continue
		}
		if err := c.verdict(st, h, p.Error.Message); err != nil {
			return err
		}
		zone = z
		break
	}
	if zone == "" {
		return noZone(u.Host)
	}
	sets, name := api+"/zones/"+zone+"/rrsets", label(u.Host, zone, "@")
	one := sets + "/" + url.PathEscape(name) + "/" + kind
	var have struct {
		problem
		Set struct {
			Records []value `json:"records"`
		} `json:"rrset"`
	}
	st, h, _, err := c.call(ctx, "GET", one, auth(), nil, &have)
	if err != nil {
		return err
	}
	address, body := one+"/actions/set_records", map[string]any{"records": []value{{ip}}}
	switch {
	case st == 404:
		address = sets
		body["name"], body["type"], body["ttl"] = name, kind, 60
	default:
		if err := c.verdict(st, h, have.Error.Message); err != nil {
			return err
		}
		if len(have.Set.Records) > 1 {
			return several(kind)
		}
		if len(have.Set.Records) == 1 && have.Set.Records[0].Value == ip {
			return nil
		}
	}
	type action struct {
		ID     int64  `json:"id"`
		Status string `json:"status"`
		Error  *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	var a struct {
		problem
		Action action `json:"action"`
	}
	if st, h, _, err = c.call(ctx, "POST", address, auth(), body, &a); err != nil {
		return err
	}
	if err := c.verdict(st, h, a.problem.Error.Message); err != nil {
		return err
	}
	// The change is made a moment later.
	for range 10 {
		if a.Action.Status != "running" || a.Action.ID == 0 {
			break
		}
		select {
		case <-ctx.Done():
			return &Temporary{Text: "the service did not finish in time"}
		case <-time.After(pause):
		}
		if st, h, _, err = c.call(ctx, "GET", fmt.Sprintf("%s/actions/%d", api, a.Action.ID), auth(), nil, &a); err != nil {
			return err
		}
		if err := c.verdict(st, h, a.problem.Error.Message); err != nil {
			return err
		}
	}
	if a.Action.Status == "error" {
		m := ""
		if a.Action.Error != nil {
			m = a.Action.Error.Message
		}
		return &Temporary{Text: "the service could not make the change: " + c.clean(m)}
	}
	return nil
}

// pause is how long to wait between looks at a change of Hetzner.
var pause = time.Second

func gandi(ctx context.Context, c *client, u Update, kind, ip string) error {
	const api = "https://api.gandi.net/v5/livedns/domains/"
	auth := func() map[string]string { return map[string]string{"Authorization": "Bearer " + u.Password} }
	type problem struct {
		Message string `json:"message"`
	}
	zone, last := "", error(nil)
	for _, z := range parents(u.Host) {
		var p problem
		st, h, _, err := c.call(ctx, "GET", api+z, auth(), nil, &p)
		if err != nil {
			return err
		}
		if last = c.verdict(st, h, p.Message); last == nil {
			zone = z
			break
		}
		if st != 403 && st != 404 { // a domain of others is forbidden, too
			return last
		}
	}
	if zone == "" {
		return last
	}
	one := api + zone + "/records/" + url.PathEscape(label(u.Host, zone, "@")) + "/" + kind
	var have struct {
		problem
		Values []string `json:"rrset_values"`
		TTL    int      `json:"rrset_ttl"`
	}
	st, h, _, err := c.call(ctx, "GET", one, auth(), nil, &have)
	if err != nil {
		return err
	}
	if st != 404 {
		if err := c.verdict(st, h, have.Message); err != nil {
			return err
		}
	}
	if len(have.Values) > 1 {
		return several(kind)
	}
	if len(have.Values) == 1 && have.Values[0] == ip {
		return nil
	}
	var p problem
	if st, h, _, err = c.call(ctx, "PUT", one, auth(), map[string]any{"rrset_values": []string{ip}, "rrset_ttl": max(have.TTL, 300)}, &p); err != nil {
		return err
	}
	return c.verdict(st, h, p.Message)
}

// porkbun: the user is the API key, the password the secret key.
func porkbun(ctx context.Context, c *client, u Update, kind, ip string) error {
	const api = "https://api.porkbun.com/api/json/v3/dns/"
	auth := func() map[string]string {
		return map[string]string{"X-API-Key": u.User, "X-Secret-API-Key": u.Password}
	}
	type answer struct {
		Status  string `json:"status"`
		Message string `json:"message"`
		Records []struct {
			Content string `json:"content"`
			TTL     string `json:"ttl"`
		} `json:"records"`
	}
	var have answer
	zone, name, last := "", "", error(nil)
	for _, z := range parents(u.Host) {
		have, name = answer{}, label(u.Host, z, "")
		st, h, _, err := c.call(ctx, "POST", strings.TrimSuffix(api+"retrieveByNameType/"+z+"/"+kind+"/"+url.PathEscape(name), "/"), auth(), struct{}{}, &have)
		if err != nil {
			return err
		}
		if st < 300 && have.Status == "SUCCESS" {
			zone = z
			break
		}
		if last = c.verdict(st, h, have.Message); last == nil {
			last = &Refused{"the service refused: " + c.clean(have.Message)}
		}
		if t := (*Temporary)(nil); asTemporary(last, &t) {
			return last
		}
	}
	if zone == "" {
		return last
	}
	if len(have.Records) > 1 {
		return several(kind)
	}
	address, body := "", map[string]string{"content": ip}
	switch {
	case len(have.Records) == 0:
		address, body["name"], body["type"], body["ttl"] = api+"create/"+zone, name, kind, "600"
	case have.Records[0].Content == ip:
		return nil
	default:
		address = strings.TrimSuffix(api+"editByNameType/"+zone+"/"+kind+"/"+url.PathEscape(name), "/")
		if t := have.Records[0].TTL; t != "" {
			body["ttl"] = t
		}
	}
	var a answer
	st, h, _, err := c.call(ctx, "POST", address, auth(), body, &a)
	if err != nil {
		return err
	}
	if err := c.verdict(st, h, a.Message); err != nil {
		return err
	}
	if a.Status != "SUCCESS" {
		return &Refused{"the service refused: " + c.clean(a.Message)}
	}
	return nil
}
