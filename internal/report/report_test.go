package report

import (
	"os"
	"strings"
	"testing"

	"github.com/comfuzio/thermopylae-os/internal/config"
)

func full(t *testing.T) *config.Config {
	raw, err := os.ReadFile("../config/testdata/full.json")
	if err != nil {
		t.Fatal(err)
	}
	c, err := config.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestSecrets(t *testing.T) {
	c := full(t)
	c.WANs[1].Addressing, c.WANs[1].Username, c.WANs[1].Password = "pppoe", "me@isp", `p"w &1`
	c.Alerts.Channels = append(c.Alerts.Channels, config.AlertChannel{Name: "bot", Type: "telegram", Token: "123456:" + strings.Repeat("Ab1", 12)}, config.AlertChannel{Name: "m", Type: "email", Password: "cat"})
	got := strings.Join(Secrets(c), "|")
	for _, want := range []string{`p"w &1`, c.VPNs[0].PrivateKey, "https://discord.com/api/webhooks/1/example", "123456:", "cat"} {
		if !strings.Contains(got, want) {
			t.Errorf("%s lacks %s", got, want)
		}
	}
	text := string(c.JSON()) + "\nlogin me@isp with p%22w+%261 failed, p\"w &1, cat, concatenate, bot" + strings.Repeat("Ab1", 12)
	for _, hide := range []bool{false, true} {
		s := New(hide, c).Clean(text)
		for _, x := range Secrets(c) {
			if x != "cat" && strings.Contains(s, x) {
				t.Errorf("%q is still there", x)
			}
		}
		for _, x := range []string{"me@isp", "p%22w", `p\"w`, "Ab1Ab1", " cat,"} {
			if strings.Contains(s, x) {
				t.Errorf("%q is still there: %s", x, s)
			}
		}
		if !strings.Contains(s, "concatenate") {
			t.Error("a short password changed other words")
		}
	}
}

func TestContainers(t *testing.T) {
	c := full(t)
	c.Containers = []config.Container{{Name: "db", Image: "docker.io/library/db:1", Env: map[string]string{"POSTGRES_PASSWORD": "container-Secret", "PIN": "4711", "DEBUG": "1"},
		Command: []string{"serve", "--admin=other-Secret", "--pin", "0815"}}}
	s := New(false, c).Clean(string(Config(c).JSON()) + "\n1 container failed: container-Secret and other-Secret are wrong")
	for _, x := range []string{"container-Secret", "other-Secret", "4711", "0815"} {
		if strings.Contains(s, x) {
			t.Errorf("%q is still there: %s", x, s)
		}
	}
	if !strings.Contains(s, "POSTGRES_PASSWORD") || !strings.Contains(s, "1 container failed") {
		t.Error("too much is gone", s)
	}
	if c.Containers[0].Env["PIN"] != "4711" || c.Containers[0].Command[0] != "serve" {
		t.Error("the configuration itself changed")
	}
}

func TestPatterns(t *testing.T) {
	c := New(false)
	for in, want := range map[string]string{
		"key YNXtAzepDqRv9H52osJVDQnznT5AM11eCC3ESpwSt04= end":              "key [key removed] end",
		`{"auth_key": "a b\"c", "x": 1}`:                                    `{"auth_key": [removed], "x": 1}`,
		"usb 1-1: SerialNumber: 4C530001, Product=2, SerialNumber=3":        "usb 1-1: SerialNumber: [removed], Product=2, SerialNumber=3",
		"password=hunter2 user=ann":                                         "password=[removed] user=ann",
		"Authorization: Bearer abcdefgh.ijk":                                "Authorization: Bearer [removed]",
		"open https://login.tailscale.com/a/12ab34 now":                     "open [link removed] now",
		"https://ann:pw@example.org/x":                                      "https://[removed]@example.org/x",
		"tskey-auth-kAbc-123 nodekey:0123456789abcdef01":                    "[removed] [removed]",
		"-----BEGIN PRIVATE KEY-----\nabc\ndef\n-----END PRIVATE KEY-----!": "[removed]!",
		"-----BEGIN OPENSSH PRIVATE KEY-----\nabc":                          "[removed]",
		"jwt eyJhbGciOi.eyJzdWIi.sig-1":                                     "jwt [removed]",
		"a \x1b[31mred\x1b[0m\x07 word":                                     "a red word",
		"id 0123456789abcdef0123456789abcdef0123456789":                     "id [removed]",
		"systemd-networkd-wait-online-of-a-very-long-name-1.service":        "systemd-networkd-wait-online-of-a-very-long-name-1.service",
		"192.0.2.7 02:00:00:00:00:01 ann@example.org":                       "192.0.2.7 02:00:00:00:00:01 ann@example.org",
	} {
		if got := c.Clean(in); got != want {
			t.Errorf("%q gave %q, want %q", in, got, want)
		}
	}
}

func TestHide(t *testing.T) {
	x := full(t)
	c := New(true, x)
	c.Name("anns-phone", "tv")
	for _, x := range [][2]string{
		{"10.0.10.5 from 198.51.100.2 and 9.9.9.9, mask 255.255.255.0", "10.0.10.5 from [public address 1] and 9.9.9.9, mask 255.255.255.0"},
		{"198.51.100.2 again, 100.64.1.1", "[public address 1] again, 100.64.1.1"},
		{"cid=[01:02:AA:00:00:00:01], 02-aa-00-00-00-01", "cid=[[hardware address 1]], [hardware address 2]"},
		{"at 12:34:56 2001:db8::7/64 and ::1, ff02::1, fd00::5", "at 12:34:56 [IPv6 address 1]/64 and ::1, ff02::1, fd00::5"},
		{"fe80::aa:ff:fe00:1 fe80::1 2001:db8:1::/48", "[IPv6 address 2] fe80::1 [IPv6 address 3]/48"},
		{"ann@example.org 9.9.9.9@dns.quad9.net thermo-wan-dhcp@w1.service", "[mail address 1] 9.9.9.9@dns.quad9.net thermo-wan-dhcp@w1.service"},
		{"Anns-Phone, tv, vpn.example.com:51820, pass, password", "[name], tv, [name]:51820, [name], password"},
		{"00:00:00:00:00:00 brd ff:ff:ff:ff:ff:ff", "00:00:00:00:00:00 brd ff:ff:ff:ff:ff:ff"},
		{"gate.tail12.ts.net", "[name]"},
	} {
		if got := c.Clean(x[0]); got != x[1] {
			t.Errorf("%q gave %q, want %q", x[0], got, x[1])
		}
	}
}

func TestOwnNetBirdServer(t *testing.T) {
	c := full(t)
	c.NetBird = &config.NetBird{ManagementURL: "https://nb.ann.example:8443/"}
	text := "\"management_url\": \"https://nb.ann.example:8443/\"\nconnecting to rels://nb.ann.example:443"
	if s := New(true, c).Clean(text); strings.Contains(s, "ann") {
		t.Error("the server's name is still there: ", s)
	}
	if s := New(false, c).Clean(text); s != text {
		t.Error("a full report keeps it: ", s)
	}
}

// What is blocked, and who uses the WireGuard server.
func TestBlockingAndPeers(t *testing.T) {
	c := full(t)
	_, own := config.NewKeys()
	c.WireGuard = config.WireGuards{{Name: "annas-work", Host: "home.example.net", PrivateKey: "server-private-key-0001", Peers: []config.Peer{{Name: "annas-phone", Reach: config.ReachAll, PublicKey: own, PresharedKey: "peer-preshared-key-0001"}}}}
	c.DNS.Blocking = &config.Blocking{Lists: []config.BlockList{{Name: "mine", URL: "https://lists.example.org/get/0123456789abcdef"}}, Block: []string{"dating.example"}, Allow: []string{"clinic.example"}}
	text := string(Config(c).JSON()) + "\nresolve dating.example, clinic.example for annas-phone on annas-work at home.example.net with server-private-key-0001 peer-preshared-key-0001"
	out := New(true, c).Clean(text)
	for _, bad := range []string{"dating", "clinic", "annas-phone", "annas-work", "home.example.net", "0123456789abcdef", "server-private", "peer-preshared"} {
		if strings.Contains(out, bad) {
			t.Errorf("%s is still there:\n%s", bad, out)
		}
	}
}
