package netd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/comfuzio/thermopylae-os/internal/config"
)

// fakeZeroTier is ZeroTier's local API, with networks the test controls.
type fakeZeroTier struct {
	mu   sync.Mutex
	nets map[string]map[string]any
	log  []string
}

func (f *fakeZeroTier) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("X-ZT1-Auth") != "secret" {
		http.Error(w, "no", 401)
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/network/")
	switch {
	case r.URL.Path == "/status":
		json.NewEncoder(w).Encode(map[string]any{"address": "a1b2c3d4e5", "online": true})
	case r.URL.Path == "/network" && r.Method == "GET":
		out := []map[string]any{}
		for _, n := range f.nets {
			out = append(out, n)
		}
		json.NewEncoder(w).Encode(out)
	case r.Method == "POST":
		f.log = append(f.log, "join "+id)
		var set map[string]any
		json.NewDecoder(r.Body).Decode(&set)
		n := f.nets[id]
		if n == nil {
			n = map[string]any{"id": id, "status": "REQUESTING_CONFIGURATION", "portDeviceName": "zt-office", "assignedAddresses": []string{}, "routes": []any{}}
			f.nets[id] = n
		}
		for k, v := range set {
			n[k] = v
		}
	case r.Method == "DELETE":
		f.log = append(f.log, "leave "+id)
		delete(f.nets, id)
	}
}

func (f *fakeZeroTier) set(id string, k string, v any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nets[id][k] = v
}

func TestZeroTier(t *testing.T) {
	dir := t.TempDir()
	zerotierToken = filepath.Join(dir, "token")
	os.WriteFile(zerotierToken, []byte("secret\n"), 0o600)
	f := &fakeZeroTier{nets: map[string]map[string]any{"0000000000000099": {"id": "0000000000000099", "status": "OK"}}}
	srv := httptest.NewServer(f)
	defer srv.Close()
	zerotierAPI = srv.URL

	const id = "8056c2e21c000001"
	c := &config.Config{ZeroTier: []config.ZeroTierNet{{Name: "office", ID: id, Range: netip.MustParsePrefix("10.147.17.0/24")}}}
	if got := string(zerotierDevices(c)); got != id+"=zt-office\n" {
		t.Errorf("devicemap: %q", got)
	}
	r := &zerotierRun{left: map[string]string{}, renamed: map[string]bool{}}
	step := func() ZeroTierNetwork {
		t.Helper()
		s, err := r.step(c)
		if err != nil || s.Node != "a1b2c3d4e5" || len(s.Networks) != 1 {
			t.Fatalf("%v %+v", err, s)
		}
		return s.Networks[0]
	}

	// An old network is left, the configured one joined, without anything global.
	if n := step(); n.State != "joining" {
		t.Errorf("%+v", n)
	}
	if strings.Join(f.log, ",") != "leave 0000000000000099,join "+id || f.nets[id]["allowGlobal"] != false || f.nets[id]["allowDNS"] != false || f.nets[id]["allowManaged"] != true {
		t.Errorf("%v %v", f.log, f.nets[id])
	}
	f.set(id, "status", "ACCESS_DENIED")
	if n := step(); n.State != "approval" {
		t.Errorf("%+v", n)
	}
	// Approved: its address, and a route through the router itself to one of your networks.
	f.set(id, "status", "OK")
	f.set(id, "assignedAddresses", []string{"10.147.17.5/24", "fd80::1/88"})
	f.set(id, "routes", []map[string]any{{"target": "10.147.17.0/24", "via": nil}, {"target": "10.0.10.0/24", "via": "10.147.17.5"}})
	if n := step(); n.State != "up" || n.Address != "10.147.17.5" || n.Problem != "" {
		t.Errorf("%+v", n)
	}
	// Its settings changed behind the router's back: set again.
	f.set(id, "allowDefault", true)
	step()
	if f.nets[id]["allowDefault"] != false {
		t.Error("allowDefault stays on")
	}
	// A route elsewhere: the router leaves, and stays out.
	f.set(id, "routes", []map[string]any{{"target": "10.0.10.0/25", "via": "10.147.17.9"}})
	n := step()
	if n.State != "left" || !strings.Contains(n.Problem, "a route to 10.0.10.0/25") || f.nets[id] != nil {
		t.Errorf("%+v %v", n, f.nets[id])
	}
	if n := step(); n.State != "left" || f.nets[id] != nil {
		t.Errorf("joined again: %+v", n)
	}
}

func TestZeroTierMisplaced(t *testing.T) {
	z := &config.ZeroTierNet{Name: "office", Range: netip.MustParsePrefix("10.147.17.0/24")}
	for _, x := range []struct {
		addr, want string
	}{
		{"10.147.17.5/24", ""},
		{"10.147.17.5/28", ""},
		{"10.147.18.5/24", "the address 10.147.18.0/24"},
		{"10.147.17.5/16", "the address 10.147.0.0/16"},
	} {
		n := &ztNetwork{AssignedAddresses: []string{x.addr}}
		if got := n.misplaced(z); (x.want == "") != (got == "") || !strings.Contains(got, x.want) {
			t.Errorf("%s: %q", x.addr, got)
		}
	}
}
