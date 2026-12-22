package crowdsec

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A copy of CrowdSec's own interface on its socket: what the router asks of it.
func fakeLAPI(t *testing.T) (dir string, asked *[]string) {
	dir = t.TempDir()
	l, err := net.Listen("unix", filepath.Join(dir, "lapi.sock"))
	if err != nil {
		t.Skip("no unix sockets here:", err)
	}
	var log []string
	s := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		log = append(log, r.Method+" "+r.URL.RequestURI()+" "+r.Header.Get("Authorization")+" "+string(b))
		switch {
		case r.URL.Path == "/v1/watchers/login":
			var q struct{ MachineID, Password string }
			json.Unmarshal(b, &struct {
				M *string `json:"machine_id"`
				P *string `json:"password"`
			}{&q.MachineID, &q.Password})
			if q.MachineID != "router" || q.Password != "secret" {
				w.WriteHeader(401)
				return
			}
			w.Write([]byte(`{"code":200,"token":"jwt"}`))
		case r.Header.Get("Authorization") != "Bearer jwt":
			w.WriteHeader(401)
		case r.Method == "DELETE" && r.URL.Path == "/v1/decisions":
			w.Write([]byte(`{"nbDeleted":"1"}`))
		case r.Method == "POST" && r.URL.Path == "/v1/alerts":
			w.WriteHeader(201)
			w.Write([]byte(`["1"]`))
		default:
			w.WriteHeader(404)
		}
	})}
	go s.Serve(l)
	t.Cleanup(func() { s.Close() })
	return dir, &log
}

func TestLocal(t *testing.T) {
	dir, asked := fakeLAPI(t)
	ctx := context.Background()
	ip, net24 := netip.MustParsePrefix("203.0.113.66/32"), netip.MustParsePrefix("198.51.100.0/24")
	if err := Lift(ctx, dir, ip); err == nil || !strings.Contains(err.Error(), "starting") {
		t.Error("without a login:", err)
	}
	os.WriteFile(filepath.Join(dir, "machine"), []byte("url: /run/crowdsec/lapi.sock\nlogin: router\npassword: secret\n"), 0o600)
	if err := Lift(ctx, dir, ip); err != nil {
		t.Fatal(err)
	}
	if err := Lift(ctx, dir, net24); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	if err := Ban(ctx, dir, ip, 4*time.Hour, now); err != nil {
		t.Fatal(err)
	}
	if err := Ban(ctx, dir, net24, 24*time.Hour, now); err != nil {
		t.Fatal(err)
	}
	all := strings.Join(*asked, "\n")
	for _, want := range []string{
		"DELETE /v1/decisions?ip=203.0.113.66 Bearer jwt",
		"DELETE /v1/decisions?range=198.51.100.0%2F24 Bearer jwt",
		`"decisions":[{"duration":"4h0m0s","origin":"cscli","scenario":"thermopylae/manual","scope":"Ip","type":"ban","value":"203.0.113.66"}]`,
		`"source":{"ip":"203.0.113.66","scope":"Ip","value":"203.0.113.66"}`,
		`"source":{"range":"198.51.100.0/24","scope":"Range","value":"198.51.100.0/24"}`,
		`"start_at":"2026-12-22T10:00:00Z"`,
	} {
		if !strings.Contains(all, want) {
			t.Errorf("not asked: %s\n%s", want, all)
		}
	}
	os.WriteFile(filepath.Join(dir, "machine"), []byte("login: router\npassword: wrong\n"), 0o600)
	if err := Lift(ctx, dir, ip); err == nil || !strings.Contains(err.Error(), "401") {
		t.Error("a wrong login:", err)
	}
	// What it decided is in a block of its list as made here.
	b := Blocks{}
	b.Merge([]byte(`{"new":[{"id":1,"scope":"Ip","value":"203.0.113.66","duration":"4h","type":"ban","origin":"cscli","scenario":"thermopylae/manual"}]}`), now)
	if !b[1].Local || b[1].Reason != Manual {
		t.Error("a block by hand is not shown as this router's:", b)
	}
}

func TestEnrollAnswer(t *testing.T) {
	dir := t.TempDir()
	if a := EnrollAnswer(dir, time.Time{}); a != "" {
		t.Fatalf("no answer yet: %q", a)
	}
	if err := os.WriteFile(filepath.Join(dir, "enroll"), []byte("The console did not accept this key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if a := EnrollAnswer(dir, time.Now().Add(time.Minute)); a != "" {
		t.Fatalf("an answer to an earlier key counted: %q", a)
	}
	if a := EnrollAnswer(dir, time.Now().Add(-time.Minute)); a != "The console did not accept this key" {
		t.Fatalf("answer: %q", a)
	}
}
