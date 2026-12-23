package attack

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/comfuzio/thermopylae-os/internal/compile"
	"github.com/comfuzio/thermopylae-os/internal/config"
)

// texts calls f for every text in a JSON document, with a way to replace it.
func texts(v any, at string, set func(any), f func(at string, set func(any))) {
	switch v := v.(type) {
	case string:
		f(at, set)
	case []any:
		for i, x := range v {
			texts(x, fmt.Sprintf("%s[%d]", at, i), func(n any) { v[i] = n }, f)
		}
	case map[string]any:
		for k, x := range v {
			texts(x, at+"."+k, func(n any) { v[k] = n }, f)
		}
	}
}

// Every text of a configuration, one after the other, tries to end the line or
// the quotes it is written into. It is refused, or it stays harmless.
func TestHostileTexts(t *testing.T) {
	const mark = "zzmarkzz"
	hostile := []string{
		mark + "\nflush ruleset\n", mark + "\" ; flush ruleset ; \"", mark + "; reboot", mark + "$(reboot)", mark + "`reboot`", mark + "' || reboot '",
		mark + "\x00", mark + "\r\nX: y", "../../" + mark, mark + "}}", mark + " # ", mark + "\\", "-" + mark, mark + "%n", mark + "\u2028",
	}
	// Texts that the example does not have. Each stands for a part of the configuration.
	docs := []string{string(full(t)), `{"version":1,
		"ports":[{"name":"wan1","mac":"02:00:00:00:00:01","role":"wan"},{"name":"wan2","mac":"02:00:00:00:00:02","role":"wan"},{"name":"lan1","mac":"02:00:00:00:00:03","role":"lan","network":"lan"}],
		"networks":[{"name":"lan","vlan":10,"address":"10.0.10.1/24","management":true}],
		"wans":[{"port":"wan1","path":1,"addressing":"pppoe","username":"u","password":"p"},
			{"port":"wan2","path":2,"addressing":"dhcp","dhcp":{"vendor_class":"v","client_id":"c"}}],
		"alerts":{"channels":[{"name":"mail","type":"email","server":"mail.example.com","security":"tls","user":"u","password":"p","from":"a@example.com","to":["b@example.com"],"events":["wan.down"]},
			{"name":"bot","type":"telegram","token":"123456:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA","chat":"12345","events":["wan.down"]}]},
		"packages":[{"name":"netbird","version":"1.0"},{"name":"zerotier","version":"1.0"}],
		"netbird":{"management_url":"https://vpn.example.com","hostname":"gate","networks":["lan"]},
		"zerotier":[{"name":"home","id":"0123456789abcdef","range":"10.147.17.0/24","networks":["lan"]}]}`, `{"version":1,
		"ports":[{"name":"wan1","mac":"02:00:00:00:00:01","role":"wan"},{"name":"lan1","mac":"02:00:00:00:00:03","role":"lan","network":"lan"}],
		"wans":[{"port":"wan1","path":1,"addressing":"dhcp"}],
		"networks":[{"name":"lan","vlan":10,"address":"10.0.10.1/24","management":true}],
		"packages":[{"name":"tailscale","version":"1.0"}],
		"tailscale":{"control_url":"https://vpn.example.com","hostname":"gate","networks":["lan"]}}`}
	for i, d := range docs {
		if _, err := config.Parse([]byte(d)); err != nil {
			t.Fatalf("example %d is not valid itself, so nothing was tested: %v", i, err)
		}
	}
	accepted := map[string]bool{}
	n := 0
	for _, x := range docs {
		for _, h := range hostile {
			var doc any
			json.Unmarshal([]byte(x), &doc)
			var places []string
			texts(doc, "", nil, func(at string, _ func(any)) { places = append(places, at) })
			for _, place := range places {
				var doc any
				json.Unmarshal([]byte(x), &doc)
				texts(doc, "", nil, func(at string, set func(any)) {
					if at == place {
						set(h)
					}
				})
				b, _ := json.Marshal(doc)
				n++
				c, err := config.Parse(b)
				if err != nil {
					continue
				}
				accepted[place] = true
				for name, text := range map[string]string{"nftables": compile.Ruleset(c) + compile.GroupUpdate(c, nil, nil)} {
					if strings.Contains(text, mark) {
						t.Errorf("%s: %q is in the %s rules", place, h, name)
					}
				}
				for name, text := range compile.Files(c) {
					if !strings.Contains(string(text), mark) {
						continue
					}
					if strings.HasSuffix(name, ".json") || json.Valid(text) {
						continue // encoded by encoding/json
					}
					t.Errorf("%s: %q is in %s", place, h, name)
				}
			}
		}
	}
	t.Logf("%d tries; texts that take anything: %v", n, accepted)
}

// apiPaths are all requests in the source of the interface, so a new one cannot be forgotten.
func apiPaths(t *testing.T) (out [][2]string) {
	files, _ := filepath.Glob("../api/*.go")
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		for _, m := range regexp.MustCompile(`"(GET|POST|PUT|DELETE) (/api/[a-z/{}]+)`).FindAllStringSubmatch(string(b), -1) {
			if m[2] != "/api/login" && m[2] != "/api/logout" {
				out = append(out, [2]string{m[1], strings.NewReplacer("{gen}", "1", "{id}", "20260101-000000").Replace(m[2])})
			}
		}
	}
	if len(out) < 25 {
		t.Fatalf("only %d requests found", len(out))
	}
	return out
}

// Without a login, every request except the login itself is refused.
func TestNothingWithoutLogin(t *testing.T) {
	h, _ := server(func(string) bool { return false })
	for _, p := range apiPaths(t) {
		for _, cookie := range []string{"", "__Host-thermo=", "__Host-thermo=AAAAAAAAAAAAAAAAAAAAAAAAAA", "thermo=1"} {
			if a := ask(h, p[0], p[1], cookie, "{}"); a.StatusCode != http.StatusUnauthorized {
				t.Errorf("%s %s with %q: %s", p[0], p[1], cookie, a.Status)
			}
		}
	}
}

// Another website in the same browser. SameSite keeps the cookie at home; this is the second lock.
func TestOtherWebsites(t *testing.T) {
	h, _ := server(func(p string) bool { return p == "right" })
	cookie := login(t, h)
	for _, p := range apiPaths(t) {
		if p[0] == "GET" {
			continue
		}
		for _, head := range [][]string{{"Sec-Fetch-Site", "cross-site"}, {"Sec-Fetch-Site", "same-site"}, {"Origin", "https://evil.test"}, {"Origin", "null"}} {
			if a := ask(h, p[0], p[1], cookie, "{}", head...); a.StatusCode != http.StatusForbidden {
				t.Errorf("%s %s from %v: %s", p[0], p[1], head, a.Status)
			}
		}
	}
}

func TestPathsStayInside(t *testing.T) {
	h, _ := server(func(p string) bool { return p == "right" })
	for _, p := range []string{"/../../../../etc/passwd", "/assets/../../../etc/passwd", "/assets/..\\..\\etc\\passwd", "//etc/passwd", "/./../etc/passwd", "/assets/\x00", "/%2e%2e/etc/passwd"} {
		a := ask(h, "GET", p, "", "")
		b := make([]byte, 100)
		n, _ := a.Body.Read(b)
		if strings.Contains(string(b[:n]), "root:") {
			t.Errorf("%q: %s", p, b[:n])
		}
	}
}

func TestLargeBodies(t *testing.T) {
	h, _ := server(func(p string) bool { return p == "right" })
	cookie := login(t, h)
	big := `{"name":"` + strings.Repeat("a", 2<<20) + `"}`
	deep := strings.Repeat(`{"config":`, 200_000)
	for _, p := range []string{"/api/login", "/api/config", "/api/vpn/parse", "/api/config/check"} {
		for _, body := range []string{big, deep} {
			if a := ask(h, "POST", p, cookie, body); a.StatusCode != http.StatusBadRequest && a.StatusCode != http.StatusRequestEntityTooLarge {
				t.Errorf("%s: %s", p, a.Status)
			}
		}
	}
}
