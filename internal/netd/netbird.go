package netd

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/rpc"
)

// NetBird runs with its own firewall, routes and DNS switched off, so that
// ours stay the only ones, and without SSH, VNC, remote jobs or IPv6. Its
// server cannot change these: they are set over the local socket, read back
// after every start and after every login, and if one is not as we set it,
// NetBird is stopped. It connects only after that check.

const netbirdUnit = "thermo-netbird.service"

var (
	netbirdSocket = "/run/netbird/netbird.sock"
	// netbirdPID tells which start of the program this is; "" or "0": none.
	netbirdPID = func() string {
		out, _ := run("", "systemctl", "show", "-P", "MainPID", netbirdUnit)
		return strings.TrimSpace(string(out))
	}
	netbirdLeftovers = leftovers
)

const netbirdMTU = 1280

// NetBirdStatus is what NetBird says about itself.
type NetBirdStatus struct {
	State   string `json:"state"` // starting, login, connecting, up, stopped
	Name    string `json:"name,omitempty"`
	Address string `json:"address,omitempty"`
	Devices int    `json:"devices"` // other peers connected
	// LoginURL is a secret: whoever opens it decides whose network this is.
	LoginURL string `json:"login_url,omitempty"`
	Problem  string `json:"problem,omitempty"` // why it was stopped, or what fails
}

// netbirdSwitch is one setting we decide: its field in SetConfigRequest, in
// GetConfigResponse, in the running configuration of StatusResponse (0: not
// there), and its value.
type netbirdSwitch struct {
	name              string
	set, get, running int
	value             bool
}

var netbirdSwitches = []netbirdSwitch{
	{"its own firewall off", 16, 0, 0, true}, // neither GetConfig nor the status tell: see leftovers
	{"its own DNS settings off", 15, 17, 5, true},
	{"routes from its server off", 13, 18, 6, true},
	{"acting as a router for its server off", 14, 19, 7, true},
	{"inbound connections blocked in NetBird itself", 20, 15, 9, true},
	{"IPv6 off", 35, 27, 8, true},
	{"connecting only when the router says so", 9, 9, 0, true},
	{"NetBird SSH off", 10, 10, 13, false},
	{"NetBird SSH as root off", 29, 21, 14, false},
	{"NetBird SSH file transfer off", 30, 24, 15, false},
	{"NetBird SSH local port forwarding off", 31, 22, 16, false},
	{"NetBird SSH remote port forwarding off", 32, 23, 17, false},
	{"remote desktop (VNC) off", 39, 30, 19, false},
	{"remote jobs off", 38, 29, 0, false},
	{"Rosenpass off", 5, 11, 11, false},
	{"network monitor off", 12, 16, 4, false},
}

// netbirdWant is what the configuration asks of NetBird.
type netbirdWant struct {
	server, name string
	from         netip.Prefix // where its addresses must be
}

func netbirdWanted(c *config.Config) netbirdWant {
	w := netbirdWant{server: config.NetBirdCloud, name: c.Hostname, from: c.NetBirdRange()}
	if b := c.NetBird; b != nil {
		if b.ManagementURL != "" {
			w.server = strings.TrimSuffix(b.ManagementURL, "/")
		}
		if b.Hostname != "" {
			w.name = b.Hostname
		}
	}
	return w
}

// misplaced tells what is wrong with the address and the size of the network
// that the server gave this router, or "". Elsewhere it could take over the
// addresses of your own networks or of Tailscale, and our firewall would not
// let anybody in.
func (w netbirdWant) misplaced(address string) string {
	p, err := netip.ParsePrefix(address)
	if a, e := netip.ParseAddr(address); e == nil {
		p, err = netip.PrefixFrom(a, a.BitLen()), nil
	}
	if err == nil && p.Bits() >= w.from.Bits() && w.from.Contains(p.Addr()) {
		return ""
	}
	if err == nil {
		address = p.Masked().String()
	}
	return fmt.Sprintf("its network uses the addresses %s, and the router expects them in %s: enter the range that NetBird's dashboard shows under Settings, Networks", address, w.from)
}

// profile names the profile and the user in every request: the default one, as root.
func profile(m *pb, profileField, userField int) *pb {
	return m.str(profileField, "default").str(userField, "root")
}

func (w netbirdWant) setConfig() *pb {
	m := profile(&pb{}, 2, 1).str(3, w.server)
	for _, s := range netbirdSwitches {
		m.flag(s.set, s.value)
	}
	return m.num(28, netbirdMTU)
}

// sameServer compares two management URLs, with their default ports.
func sameServer(a, b string) bool {
	norm := func(s string) string {
		u, err := url.Parse(s)
		if err != nil {
			return s
		}
		port := u.Port()
		if port == "" {
			port = map[string]string{"https": "443", "http": "80"}[u.Scheme]
		}
		return u.Scheme + "://" + strings.ToLower(u.Hostname()) + ":" + port
	}
	return norm(a) == norm(b)
}

// netbirdCheck reads everything back and tells what is wrong, or "".
func netbirdCheck(ctx context.Context, g *grpcClient, w netbirdWant) (string, error) {
	got, err := g.call(ctx, "GetConfig", profile(&pb{}, 1, 2), 15*time.Second)
	if err != nil {
		return "", err
	}
	var wrong []string
	for _, s := range netbirdSwitches {
		if s.get != 0 && got.flag(s.get) != s.value {
			wrong = append(wrong, s.name)
		}
	}
	if !sameServer(got.str(1), w.server) {
		wrong = append(wrong, "the server "+w.server)
	}
	if got.num(8) != netbirdMTU {
		wrong = append(wrong, fmt.Sprintf("MTU %d", netbirdMTU))
	}
	if n := len(got[28]); n > 0 {
		wrong = append(wrong, "no settings managed by others")
	}
	// Neither GetConfig nor the status tell whether its firewall is off. When
	// it is connected, its firewall would be in the kernel: see leftovers.
	if l := netbirdLeftovers(); l != "" {
		wrong = append(wrong, "nothing of its own in the kernel, but there is "+l)
	}
	if len(wrong) == 0 {
		return "", nil
	}
	return "these settings are not as the router set them: " + strings.Join(wrong, ", "), nil
}

// netbirdRunning checks the configuration NetBird actually runs with.
func netbirdRunning(st msg) string {
	rc := st.sub(6)
	if len(rc) == 0 {
		return "" // an older version that does not tell
	}
	var wrong []string
	for _, s := range netbirdSwitches {
		if s.running != 0 && rc.flag(s.running) != s.value {
			wrong = append(wrong, s.name)
		}
	}
	if len(wrong) == 0 {
		return ""
	}
	return "it runs with other settings than the router set: " + strings.Join(wrong, ", ")
}

// leftovers finds a firewall table, chain or routing rule of NetBird's own.
func leftovers() string {
	out, err := run("", "nft", "list", "tables")
	if err == nil && strings.Contains(" "+strings.Join(strings.Fields(string(out)), " ")+" ", " netbird ") {
		return "a firewall table netbird"
	}
	// With iptables instead of nftables, its chains are NETBIRD-*.
	if out, err := run("", "nft", "list", "chains"); err == nil && strings.Contains(string(out), "chain NETBIRD") {
		return "a firewall chain of NetBird's"
	}
	for _, f := range []string{"-4", "-6"} {
		out, err := run("", "ip", f, "rule", "show")
		if err == nil && (strings.Contains(string(out), "lookup 7120") || strings.Contains(string(out), "lookup netbird")) {
			return "a routing rule for its table 7120"
		}
	}
	return ""
}

// netbird keeps NetBird as configured, and watches it.
func (d *Daemon) netbird(ctx context.Context, w netbirdWant) {
	g := newGRPC(netbirdSocket, "daemon.DaemonService")
	r := &netbirdRun{}
	last := ""
	for {
		s, err := r.step(ctx, g, w)
		text := ""
		if err != nil {
			s = &NetBirdStatus{State: "starting"}
			text = err.Error()
		}
		if text != last && text != "" {
			log.Printf("netbird: %s", text)
		}
		last = text
		d.mu.Lock()
		if ctx.Err() != nil {
			d.mu.Unlock()
			return
		}
		if d.netbirdLink != "" && s.State == "login" {
			s.LoginURL = d.netbirdLink
		}
		if s.State != "login" {
			d.netbirdLink = ""
		}
		if old := d.mesh; old != nil && old.State != s.State {
			switch s.State {
			case "up":
				d.news.add("info", "NetBird is connected as %s", s.Name)
			case "login":
				d.news.add("warning", "NetBird needs you to log in")
			case "stopped":
				d.news.add("error", "NetBird was stopped: %s", s.Problem)
			}
		}
		d.mesh = s
		d.mu.Unlock()
		if s.State == "stopped" {
			// It stays off until the configuration is applied again.
			if err := service("stop", netbirdUnit); err != nil {
				log.Print(err)
			}
			log.Printf("netbird: stopped: %s", s.Problem)
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(3 * time.Second):
		}
	}
}

// netbirdRun remembers, for one watch, which start of the program was set
// up and checked, whether it is logged in, and whether its connection was checked.
type netbirdRun struct {
	pid       string
	connected bool
	loggedIn  bool
	asked     time.Time // when we last asked whether it is logged in
	failed    string    // why there was no answer to that
}

// refusal is an answer of the server, while other errors mean that it gave none.
var refusal = regexp.MustCompile(`PermissionDenied|InvalidArgument|NotFound|Unauthenticated|not support SSO`)

func stopped(why string) *NetBirdStatus { return &NetBirdStatus{State: "stopped", Problem: why} }

func (r *netbirdRun) step(ctx context.Context, g *grpcClient, w netbirdWant) (*NetBirdStatus, error) {
	pid := netbirdPID()
	if pid == "" || pid == "0" {
		return &NetBirdStatus{State: "starting"}, nil
	}
	if pid != r.pid {
		// A new start of the program, or a new configuration: set it up and
		// check it before it may connect.
		if err := netbirdConfigure(ctx, g, w); err != nil {
			return nil, err
		}
		if why, err := netbirdCheck(ctx, g, w); err != nil {
			return nil, err
		} else if why != "" {
			return stopped(why), nil
		}
		r.pid, r.connected, r.loggedIn, r.asked, r.failed = pid, false, false, time.Time{}, ""
	}
	st, err := g.call(ctx, "Status", (&pb{}).flag(1, true), 15*time.Second)
	if err != nil {
		return nil, err
	}
	s := &NetBirdStatus{}
	full := st.sub(2)
	me := full.sub(3)
	if len(me) > 0 {
		s.Address, _, _ = strings.Cut(me.str(1), "/")
		s.Name = strings.TrimSuffix(me.str(4), ".")
	}
	for _, p := range full.subs(4) {
		if p.str(3) == "Connected" {
			s.Devices++
		}
	}
	state := st.str(1)
	if state != "Connected" {
		r.connected = false
	}
	switch state {
	case "Connected":
		r.loggedIn = true
		if !r.connected {
			// After every login and every connection: check again.
			why, err := netbirdCheck(ctx, g, w)
			if err != nil {
				return nil, err
			}
			if why == "" {
				why = netbirdRunning(st)
			}
			if why != "" {
				return stopped(why), nil
			}
			r.connected = true
		}
		// The server can give it another address at any time.
		if a := me.str(1); a != "" {
			if why := w.misplaced(a); why != "" {
				return stopped(why), nil
			}
		}
		s.State = "up"
	case "Idle", "LoginFailed":
		// It connects only when we say so, after the checks above, and only
		// once it is logged in: like NetBird's own "netbird up", which asks
		// first. Otherwise it would keep trying to connect without a login.
		// "LoginFailed" is also what it says for good when its server could not
		// be reached, for example because the router started before the internet
		// was there. So that one is asked again, too.
		r.loggedIn = r.loggedIn && state == "Idle"
		if !r.loggedIn && time.Since(r.asked) > 30*time.Second {
			r.asked = time.Now()
			got, err := g.call(ctx, "Login", profile(&pb{}, 30, 31).str(3, w.server).str(9, w.name), 60*time.Second)
			if r.failed = ""; err != nil {
				r.failed = err.Error()
			}
			r.loggedIn = err == nil && !got.flag(1) // else it offers a login link, which we do not show unasked
		}
		if !r.loggedIn {
			if s.State, s.Problem = "connecting", r.failed; r.failed == "" || refusal.MatchString(r.failed) {
				s.State = "login"
			}
			break
		}
		if _, err := g.call(ctx, "Up", profile(&pb{}, 1, 2).flag(4, true), 30*time.Second); err != nil {
			s.Problem = err.Error()
		}
		s.State = "connecting"
	case "Connecting":
		s.State = "connecting"
	case "NeedsLogin", "SessionExpired":
		r.loggedIn = false
		s.State = "login"
	default:
		s.State = "starting"
	}
	if m := full.sub(1); s.State == "connecting" && len(m) > 0 && m.str(3) != "" {
		s.Problem = m.str(3)
	}
	return s, nil
}

// netbirdConfigure sets our switches. If the server changed, it disconnects
// first: the new server knows nothing about this router.
func netbirdConfigure(ctx context.Context, g *grpcClient, w netbirdWant) error {
	got, err := g.call(ctx, "GetConfig", profile(&pb{}, 1, 2), 15*time.Second)
	if err != nil {
		return err
	}
	if got.str(1) != "" && !sameServer(got.str(1), w.server) {
		if _, err := g.call(ctx, "Down", nil, 30*time.Second); err != nil {
			log.Print("netbird: ", err)
		}
	}
	_, err = g.call(ctx, "SetConfig", w.setConfig(), 15*time.Second)
	return err
}

// NetBirdLogin logs in with a setup key, which is used once and never kept or
// logged, or else with a link that shows up in the status.
func (d *Daemon) NetBirdLogin(key string) error {
	d.mu.Lock()
	c := d.cfg
	d.mu.Unlock()
	if c == nil || c.Package("netbird") == "" {
		return &rpc.Error{Text: "NetBird is not installed", Code: 409}
	}
	key = strings.TrimSpace(key)
	hide := func(err error) string {
		t := err.Error()
		if key != "" {
			t = strings.ReplaceAll(t, key, "…")
		}
		return t
	}
	w := netbirdWanted(c)
	g := newGRPC(netbirdSocket, "daemon.DaemonService")
	ctx := context.Background()
	if err := netbirdConfigure(ctx, g, w); err != nil {
		log.Print("netbird: ", err)
		return &rpc.Error{Text: "NetBird is still starting, please try again in a moment", Code: 409}
	}
	if why, err := netbirdCheck(ctx, g, w); err != nil || why != "" {
		if err != nil {
			why = err.Error()
		}
		return &rpc.Error{Text: "NetBird is not set up as it must be, so it may not log in: " + why, Code: 409}
	}
	q := profile(&pb{}, 30, 31).str(3, w.server).str(9, w.name)
	if key != "" {
		q.str(1, key)
	}
	got, err := g.call(ctx, "Login", q, 60*time.Second)
	if err != nil {
		return &rpc.Error{Text: "NetBird refused this: " + hide(err)}
	}
	if !got.flag(1) { // logged in already, or with the key
		_, err := g.call(ctx, "Up", profile(&pb{}, 1, 2).flag(4, true), 30*time.Second)
		if err != nil && !strings.Contains(err.Error(), "already in progress") {
			return &rpc.Error{Text: "NetBird could not connect: " + hide(err)}
		}
		return nil
	}
	link := got.str(4)
	if link == "" {
		link = got.str(3)
	}
	// The server sends this, and people will click on it.
	if !strings.HasPrefix(link, "https://") && !strings.HasPrefix(link, "http://") {
		return &rpc.Error{Text: "NetBird's server sent no usable login link"}
	}
	d.mu.Lock()
	d.netbirdLink = link
	if d.mesh != nil && d.mesh.State == "login" {
		s := *d.mesh // a copy: someone may be reading the old one
		s.LoginURL = link
		d.mesh = &s
	}
	d.mu.Unlock()
	code := got.str(2)
	go func() {
		// Until someone logs in, or the link expires.
		_, err := g.call(context.Background(), "WaitSSOLogin", (&pb{}).str(1, code).str(2, w.name), 30*time.Minute)
		d.mu.Lock()
		if d.netbirdLink == link {
			d.netbirdLink = ""
		}
		d.mu.Unlock()
		if err != nil {
			log.Print("netbird: the login did not finish: ", err)
			return
		}
		if _, err := g.call(context.Background(), "Up", profile(&pb{}, 1, 2).flag(4, true), 30*time.Second); err != nil {
			log.Print("netbird: ", err)
		}
	}()
	return nil
}

// NetBirdLogout leaves the NetBird network. The server forgets this router.
func (d *Daemon) NetBirdLogout() error {
	g := newGRPC(netbirdSocket, "daemon.DaemonService")
	ctx := context.Background()
	if _, err := g.call(ctx, "Down", nil, 30*time.Second); err != nil {
		var ge *grpcError
		if !errors.As(err, &ge) {
			return &rpc.Error{Text: "NetBird could not log out: " + err.Error()}
		}
	}
	if _, err := g.call(ctx, "Logout", profile(&pb{}, 1, 2), 30*time.Second); err != nil {
		return &rpc.Error{Text: "NetBird could not log out: " + err.Error()}
	}
	return nil
}
