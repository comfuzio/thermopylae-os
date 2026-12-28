package netd

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"net/netip"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/config"
)

func TestProtobuf(t *testing.T) {
	m := (&pb{}).str(3, "https://x.eu").flag(16, true).flag(10, false).num(28, 1280).str(300, "far")
	got, err := decode(m.b)
	if err != nil {
		t.Fatal(err)
	}
	if got.str(3) != "https://x.eu" || !got.flag(16) || got.flag(10) || len(got[10]) != 1 || got.num(28) != 1280 || got.str(300) != "far" {
		t.Errorf("%v", got)
	}
	if _, err := decode([]byte{0x1a, 0x05, 'a'}); err == nil {
		t.Error("a field longer than the message")
	}
}

// fakeNetBird answers like NetBird's daemon. It keeps what SetConfig sends,
// unless told to ignore some fields.
type fakeNetBird struct {
	mu      sync.Mutex
	set     msg         // the last SetConfigRequest
	force   map[int]any // SetConfig fields it keeps at its own value
	status  string
	calls   []string
	login   msg
	loginOK bool   // false: it asks for a link
	noLogin string // why Login fails
}

func (f *fakeNetBird) answer(method string, in msg) (*pb, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, method)
	switch method {
	case "SetConfig":
		for n, v := range f.force {
			in[n] = []any{v}
		}
		f.set = in
		return &pb{}, ""
	case "GetConfig":
		out := (&pb{}).str(1, f.set.str(3)).num(8, f.set.num(28))
		for _, s := range netbirdSwitches {
			if s.get != 0 {
				out.flag(s.get, f.set.flag(s.set))
			}
		}
		return out, ""
	case "Status":
		me := (&pb{}).str(1, "100.112.3.4/16").str(4, "gate.netbird.selfhosted.")
		peer := (&pb{}).str(3, "Connected")
		full := (&pb{})
		full.key(3, 2)
		full.b = binary.AppendUvarint(full.b, uint64(len(me.b)))
		full.b = append(full.b, me.b...)
		full.key(4, 2)
		full.b = binary.AppendUvarint(full.b, uint64(len(peer.b)))
		full.b = append(full.b, peer.b...)
		out := (&pb{}).str(1, f.status)
		out.key(2, 2)
		out.b = binary.AppendUvarint(out.b, uint64(len(full.b)))
		out.b = append(out.b, full.b...)
		return out, ""
	case "Up":
		f.status = "Connected"
		return &pb{}, ""
	case "Login":
		f.login = in
		if in.str(1) == "bad-key-123" {
			return nil, "failed registering peer: key bad-key-123 is not valid"
		}
		if f.noLogin != "" {
			f.status = "LoginFailed"
			return nil, f.noLogin
		}
		if f.loginOK || in.str(1) != "" {
			return &pb{}, ""
		}
		return (&pb{}).flag(1, true).str(2, "ABCD").str(4, "https://login.example.eu/device?user_code=ABCD"), ""
	}
	return &pb{}, ""
}

func (f *fakeNetBird) serve(t *testing.T) string {
	sock := filepath.Join(t.TempDir(), "nb.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	var p http.Protocols
	p.SetUnencryptedHTTP2(true)
	srv := &http.Server{Protocols: &p, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Content-Length") != "" || r.ContentLength >= 0 {
			t.Error("a gRPC request declares its length, and NetBird would pass it on to its server")
		}
		b, _ := io.ReadAll(r.Body)
		in, err := decode(b[5:])
		if err != nil {
			t.Error(err)
		}
		method := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		out, fail := f.answer(method, in)
		w.Header().Set("Content-Type", "application/grpc")
		w.Header().Set("Trailer", "Grpc-Status, Grpc-Message")
		if fail != "" {
			w.Header().Set("Grpc-Status", "2")
			w.Header().Set("Grpc-Message", fail)
			return
		}
		body := make([]byte, 5, 5+len(out.b))
		binary.BigEndian.PutUint32(body[1:], uint32(len(out.b)))
		w.Write(append(body, out.b...))
		w.Header().Set("Grpc-Status", "0")
	})}
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })
	return sock
}

func fakeSystem(t *testing.T, pid, left string) {
	oldPID, oldLeft := netbirdPID, netbirdLeftovers
	netbirdPID = func() string { return pid }
	netbirdLeftovers = func() string { return left }
	t.Cleanup(func() { netbirdPID, netbirdLeftovers = oldPID, oldLeft })
}

func TestNetBirdChecksBeforeConnecting(t *testing.T) {
	w := netbirdWanted(&config.Config{Hostname: "gate", NetBird: &config.NetBird{ManagementURL: "https://nb.example.eu/"}})
	if w.server != "https://nb.example.eu" || w.name != "gate" {
		t.Fatal(w)
	}
	for _, x := range []struct {
		name  string
		force map[int]any
		left  string
		want  string
	}{
		{"as set", nil, "", ""},
		{"SSH stays on", map[int]any{10: uint64(1)}, "", "NetBird SSH off"},
		{"DNS stays on", map[int]any{15: uint64(0)}, "", "its own DNS settings off"},
		{"another server", map[int]any{3: []byte("https://api.netbird.io:443")}, "", "the server https://nb.example.eu"},
		{"a firewall of its own", nil, "a firewall table netbird", "a firewall table netbird"},
	} {
		t.Run(x.name, func(t *testing.T) {
			f := &fakeNetBird{status: "Idle", force: x.force, loginOK: true}
			g := newGRPC(f.serve(t), "daemon.DaemonService")
			fakeSystem(t, "41", x.left)
			r := &netbirdRun{}
			s, err := r.step(context.Background(), g, w)
			if err != nil {
				t.Fatal(err)
			}
			if x.want == "" {
				if s.State != "connecting" || !slicesContains(f.calls, "Up") {
					t.Fatalf("%+v %v", s, f.calls)
				}
				if s, _ = r.step(context.Background(), g, w); s.State != "up" || s.Address != "100.112.3.4" || s.Name != "gate.netbird.selfhosted" || s.Devices != 1 {
					t.Errorf("%+v", s)
				}
				return
			}
			if s.State != "stopped" || !strings.Contains(s.Problem, x.want) {
				t.Errorf("got %+v, want stopped because of %q", s, x.want)
			}
			if slicesContains(f.calls, "Up") {
				t.Error("it connected before the check")
			}
		})
	}
}

func TestNetBirdStaysInItsRange(t *testing.T) {
	for _, x := range []struct {
		from string
		ok   bool
	}{{"", true}, {"100.112.0.0/16", true}, {"10.100.0.0/16", false}, {"100.112.3.0/24", false}} { // it has 100.112.3.4/16
		nb := &config.NetBird{}
		if x.from != "" {
			nb.Range = netip.MustParsePrefix(x.from)
		}
		f := &fakeNetBird{status: "Connected", loginOK: true}
		g := newGRPC(f.serve(t), "daemon.DaemonService")
		fakeSystem(t, "41", "")
		s, err := (&netbirdRun{}).step(context.Background(), g, netbirdWanted(&config.Config{NetBird: nb}))
		if err != nil {
			t.Fatal(err)
		}
		if x.ok != (s.State == "up") || !x.ok && (s.State != "stopped" || !strings.Contains(s.Problem, "100.112.0.0/16") || !strings.Contains(s.Problem, x.from)) {
			t.Errorf("%q: %+v", x.from, s)
		}
	}
	if (netbirdWant{from: config.Tailnet}).misplaced("nonsense") == "" {
		t.Error("an address that cannot be read is accepted")
	}
}

func TestNetBirdConnectsOnlyWhenLoggedIn(t *testing.T) {
	f := &fakeNetBird{status: "Idle"}
	g := newGRPC(f.serve(t), "daemon.DaemonService")
	fakeSystem(t, "41", "")
	s, err := (&netbirdRun{}).step(context.Background(), g, netbirdWanted(&config.Config{}))
	if err != nil || s.State != "login" || s.LoginURL != "" || slicesContains(f.calls, "Up") {
		t.Errorf("%+v %v %v", s, err, f.calls)
	}
}

// The router starts before the internet is there, and NetBird gives up.
func TestNetBirdTriesAgain(t *testing.T) {
	f := &fakeNetBird{status: "Idle", loginOK: true, noLogin: "create connection: dial context: context deadline exceeded"}
	g := newGRPC(f.serve(t), "daemon.DaemonService")
	fakeSystem(t, "41", "")
	r, w := &netbirdRun{}, netbirdWanted(&config.Config{})
	step := func(state, problem string, logins int) {
		t.Helper()
		s, err := r.step(context.Background(), g, w)
		n := 0
		for _, c := range f.calls {
			if c == "Login" {
				n++
			}
		}
		if err != nil || s.State != state || !strings.Contains(s.Problem, problem) || n != logins {
			t.Errorf("%+v %v, %d logins", s, err, n)
		}
	}
	step("connecting", "deadline", 1)
	step("connecting", "deadline", 1) // not at once again
	r.asked = time.Time{}
	step("connecting", "deadline", 2)
	f.noLogin = ""
	r.asked = time.Time{}
	step("connecting", "", 3)
	step("up", "", 3)
	// The server does answer, and does not know this router any more.
	f.noLogin, f.status, r.asked = "rpc error: code = PermissionDenied desc = peer is not registered", "LoginFailed", time.Time{}
	step("login", "", 4)
}

func TestNetBirdLoginKeepsNoKey(t *testing.T) {
	f := &fakeNetBird{status: "NeedsLogin"}
	old := netbirdSocket
	netbirdSocket = f.serve(t)
	t.Cleanup(func() { netbirdSocket = old })
	fakeSystem(t, "41", "")
	d := &Daemon{cfg: &config.Config{Hostname: "gate", Packages: []config.Package{{Name: "netbird", Version: "1"}}}}
	err := d.NetBirdLogin("bad-key-123\n")
	if err == nil || strings.Contains(err.Error(), "bad-key-123") || !strings.Contains(err.Error(), "refused") {
		t.Errorf("the key shows in %v", err)
	}
	if f.login.str(1) != "bad-key-123" || f.login.str(9) != "gate" || f.login.str(3) != config.NetBirdCloud {
		t.Errorf("login request %v", f.login)
	}
	err = d.NetBirdLogin("")
	d.mu.Lock()
	if err != nil || d.netbirdLink != "https://login.example.eu/device?user_code=ABCD" {
		t.Errorf("%v %q", err, d.netbirdLink)
	}
	d.mu.Unlock()
	if err := (&Daemon{cfg: &config.Config{}}).NetBirdLogin("k"); err == nil {
		t.Error("login without the package")
	}
}

func slicesContains[T comparable](s []T, v T) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}
