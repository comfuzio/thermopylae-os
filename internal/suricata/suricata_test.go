package suricata

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/md5"
	"encoding/hex"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	ruleA = `alert http any any -> any any (msg:"ET MALWARE Test"; content:"evil"; classtype:trojan-activity; sid:2000001; rev:1;)`
	ruleB = `alert dns any any -> any any (msg:"ET INFO Lookup"; dns.query; content:"x"; classtype:misc-activity; sid:2000002; rev:1;)`
	ruleP = `alert tcp any any -> any any (msg:"ET PRO"; classtype:trojan-activity; sid:2800001; rev:1;)`
	ruleI = `alert tcp any any -> any any (msg:"ET INFO Skipped"; classtype:misc-activity; sid:2000003; rev:1;)`
)

func archive(t testing.TB, files map[string]string) []byte {
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	w := tar.NewWriter(z)
	w.WriteHeader(&tar.Header{Name: "rules/", Typeflag: tar.TypeDir, Mode: 0o755})
	for _, name := range slices.Sorted(maps.Keys(files)) { // always in the same order
		text := files[name]
		if err := w.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(text)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(text))
	}
	w.Close()
	z.Close()
	return b.Bytes()
}

func etOpen(t testing.TB) []byte {
	return archive(t, map[string]string{
		"rules/emerging-malware.rules": "# a comment\n" + ruleA + "\n\n#" + ruleB + "\n" + ruleB + "\n" + ruleP + "\n",
		"rules/emerging-info.rules":    ruleI + "\n",
		"rules/classification.config":  "config classification: trojan-activity,A Network Trojan was detected, 1\n",
		"rules/reference.config":       "config reference: url http://\n",
		"rules/LICENSE":                "BSD",
	})
}

func TestUnpack(t *testing.T) {
	dir := t.TempDir()
	n, err := Unpack(bytes.NewReader(etOpen(t)), dir)
	if err != nil || n != 2 {
		t.Fatal(n, err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "all.rules"))
	if string(b) != ruleA+"\n"+ruleB+"\n" {
		t.Errorf("rules: %q", b)
	}
	for _, f := range []string{"classification.config", "reference.config", "threshold.config"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Error(err)
		}
	}
	if _, err := Unpack(bytes.NewReader([]byte("not an archive")), t.TempDir()); err == nil {
		t.Error("a damaged archive was taken")
	}
	if _, err := Unpack(bytes.NewReader(archive(t, map[string]string{"rules/emerging-info.rules": ruleI + "\n", "rules/classification.config": "x", "rules/reference.config": "x"})), t.TempDir()); err == nil {
		t.Error("an archive without rules was taken")
	}
}

func TestFlowbits(t *testing.T) {
	set := `alert http any any -> any any (msg:"ET INFO Sets"; flowbits:set,ET.x; classtype:misc-activity; sid:2000004; rev:1;)`
	other := `alert http any any -> any any (msg:"ET INFO Sets other"; flowbits:set,ET.y; classtype:misc-activity; sid:2000005; rev:1;)`
	uses := `alert http any any -> any any (msg:"ET MALWARE Uses"; flowbits:isset,ET.x; classtype:trojan-activity; sid:2000006; rev:1;)`
	dir := t.TempDir()
	if _, err := Unpack(bytes.NewReader(archive(t, map[string]string{"rules/emerging-info.rules": set + "\n" + other + "\n", "rules/emerging-malware.rules": uses + "\n",
		"rules/classification.config": "x", "rules/reference.config": "x"})), dir); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "all.rules"))
	want := uses + "\n" + strings.TrimSuffix(set, ")") + " noalert;)\n"
	if string(b) != want {
		t.Errorf("%s\nwanted\n%s", b, want)
	}
}

// Only Prepare decides what stops a connection, never the rule file.
func TestUnpackActions(t *testing.T) {
	rule := func(action, more string, id string) string {
		return action + ` ip any any -> any any (msg:"all"; ` + more + `sid:` + id + `; rev:1;)`
	}
	in := []string{rule("drop", "", "1"), rule("reject", "", "2"), rule("rejectboth", "", "3"), rule("pass", "", "4"),
		rule("config", "", "5"), rule("alert", "bypass; ", "6"), rule("alert", "", "7"), "drop\tip any any -> any any (sid:8;)"}
	dir := t.TempDir()
	n, err := Unpack(bytes.NewReader(archive(t, map[string]string{"rules/emerging-malware.rules": strings.Join(in, "\n") + "\n",
		"rules/classification.config": "x", "rules/reference.config": "x"})), dir)
	b, _ := os.ReadFile(filepath.Join(dir, "all.rules"))
	want := rule("alert", "", "1") + "\n" + rule("alert", "", "2") + "\n" + rule("alert", "", "3") + "\n" + rule("alert", "", "7") + "\n"
	if err != nil || n != 4 || string(b) != want {
		t.Errorf("%d %v\n%s", n, err, b)
	}
}

func TestPrepare(t *testing.T) {
	dir := t.TempDir()
	from, to := filepath.Join(dir, "all.rules"), filepath.Join(dir, "run.rules")
	os.WriteFile(from, []byte(ruleA+"\n"+ruleB+"\n"), 0o600)
	for _, c := range []struct {
		s    Settings
		want string
	}{
		{Settings{Mode: "ids"}, ruleA + "\n" + ruleB + "\n"},
		{Settings{Mode: "ips"}, "drop" + strings.TrimPrefix(ruleA, "alert") + "\n" + ruleB + "\n"},
		{Settings{Mode: "ips", Ignore: []int{2000001}}, ruleB + "\n"},
	} {
		if err := Prepare(dir, to, c.s); err != nil {
			t.Fatal(err)
		}
		if b, _ := os.ReadFile(to); string(b) != c.want {
			t.Errorf("%+v:\n%s", c.s, b)
		}
	}
}

// Normal searches of your own devices are no attack; the same from outside is.
func TestOutside(t *testing.T) {
	for rule, want := range map[string]string{
		`alert udp any any -> $HOME_NET 1900 (msg:"SSDP scan"; sid:2019102; rev:1;)`:                      `alert udp !$OWN_NET any -> $HOME_NET 1900 (msg:"SSDP scan"; sid:2019102; rev:1;)`,
		`alert http $EXTERNAL_NET any -> $HOME_NET any (msg:"SUBSCRIBE"; sid:2030272; rev:3;)`:            `alert http !$OWN_NET any -> $HOME_NET any (msg:"SUBSCRIBE"; sid:2030272; rev:3;)`,
		`alert udp $HOME_NET 5351 -> $EXTERNAL_NET any (msg:"NAT-PMP"; sid:2019491; rev:2;)`:              `alert udp $HOME_NET 5351 -> !$OWN_NET any (msg:"NAT-PMP"; sid:2019491; rev:2;)`,
		`alert udp $HOME_NET 5351 -> [!224.0.0.1,$EXTERNAL_NET] any (msg:"NAT-PMP"; sid:2019490; rev:3;)`: `alert udp $HOME_NET 5351 -> [!224.0.0.1,!$OWN_NET] any (msg:"NAT-PMP"; sid:2019490; rev:3;)`,
		// Any other rule, and one that ET Open has changed, stay as they are.
		`alert udp any any -> $HOME_NET 1900 (msg:"other"; sid:2032326; rev:2;)`:       "",
		`alert udp 192.0.2.0/24 any -> any 1900 (msg:"SSDP"; sid:2019102; rev:2;)`:     "",
		`alert udp any any <> $HOME_NET 1900 (msg:"both ways"; sid:2019102; rev:3;)`:   "",
		`alert udp [any, any] any -> $HOME_NET 1900 (msg:"list"; sid:2019102; rev:4;)`: "",
	} {
		if want == "" {
			want = rule
		}
		if got := outside(rule); got != want {
			t.Errorf("%s\n%s", got, want)
		}
	}
}

// Playing and sharing files is no malware.
func TestHarmless(t *testing.T) {
	const torrent = `alert udp $HOME_NET any -> $EXTERNAL_NET any (msg:"ET P2P BitTorrent DHT ping request"; content:"x"; classtype:policy-violation; sid:2008581; rev:5; metadata:confidence High, signature_severity Informational;)`
	for rule, want := range map[string]string{
		torrent: strings.TrimSuffix(torrent, ")") + " priority:3;)",
		`alert tcp any any -> any any (msg:"GPL P2P BitTorrent transfer"; classtype:policy-violation; sid:2102181; metadata:signature_severity Unknown;)`: `alert tcp any any -> any any (msg:"GPL P2P BitTorrent transfer"; classtype:policy-violation; sid:2102181; metadata:signature_severity Unknown; priority:3;)`,
		// These stay as they are.
		`alert tcp any any -> any any (msg:"ET PHISHING x"; classtype:policy-violation; sid:1; metadata:signature_severity Major;)`:       "",
		`alert tcp any any -> any any (msg:"ET MALWARE x"; classtype:trojan-activity; sid:2; metadata:signature_severity Informational;)`: "",
		`alert tcp any any -> any any (msg:"ET P2P Phatbot"; classtype:trojan-activity; sid:3;)`:                                          "",
	} {
		if want == "" {
			want = rule
		}
		if got := harmless(rule); got != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	}
	dir := t.TempDir()
	steam := `alert http any any -> any any (msg:"ET USER_AGENTS Steam HTTP Client User-Agent"; classtype:policy-violation; sid:2028651; rev:3;)`
	if err := os.WriteFile(dir+"/all.rules", []byte(steam+"\n"+torrent+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Prepare(dir, dir+"/run", Settings{Mode: "ips", Kinds: map[string]string{"torrents": "tell"}}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(dir + "/run")
	if got := string(b); strings.Contains(got, "Steam") || !strings.HasPrefix(got, "alert ") || !strings.Contains(got, " priority:3;)") {
		t.Error(got)
	}
}

// Kinds of traffic are a choice, malware is not, and a rule that only makes a
// note for another one never stops anything.
func TestKinds(t *testing.T) {
	r := func(msg, class, more, sid string) string {
		return `alert tcp any any -> any any (msg:"` + msg + `"; ` + more + `classtype:` + class + `; sid:` + sid + `; rev:1;)`
	}
	mal, evil := r("ET MALWARE x", "trojan-activity", "flowbits:isset,ET.chat; ", "1"), r("ET P2P Phatbot", "trojan-activity", "", "2")
	note := r("ET MALWARE x (set)", "trojan-activity", "flowbits:set,ET.m; flowbits:noalert; ", "3")
	torrent, torP2P := r("ET P2P BitTorrent", "policy-violation", "", "4"), r("ET P2P TOR 1.0", "policy-violation", "", "5")
	bit := r("ET P2P Marks", "policy-violation", "flowbits:set,ET.p; ", "6")
	tor, game, chat := r("ET TOR Known Relay", "misc-attack", "", "7"), r("ET GAMES Minecraft", "policy-violation", "", "8"), r("GPL CHAT IRC", "misc-activity", "flowbits:set,ET.chat; ", "9")
	dir := t.TempDir()
	if n, err := Unpack(bytes.NewReader(archive(t, map[string]string{"rules/emerging-malware.rules": mal + "\n" + note + "\n", "rules/emerging-p2p.rules": evil + "\n" + torrent + "\n" + torP2P + "\n" + bit + "\n",
		"rules/tor.rules": tor + "\n", "rules/emerging-games.rules": game + "\n", "rules/emerging-chat.rules": chat + "\n",
		"rules/classification.config": "x", "rules/reference.config": "x"})), dir); err != nil || n != 6 {
		t.Fatal(n, err)
	}
	stop := func(r string) string { return "drop" + strings.TrimPrefix(r, "alert") }
	quiet := func(r string) string { return strings.TrimSuffix(r, ")") + " noalert;)" }
	for name, c := range map[string]struct {
		s    Settings
		want []string
	}{
		"nothing asked, ids": {Settings{Mode: "ids"}, []string{mal, note, evil, quiet(bit), quiet(chat)}},
		"by default, ips":    {Settings{Mode: "ips", Kinds: map[string]string{"torrents": "tell"}}, []string{stop(mal), note, stop(evil), low(torrent), low(bit), quiet(chat)}},
		"everything stops": {Settings{Mode: "ips", Kinds: map[string]string{"torrents": "stop", "tor": "stop", "games": "stop", "chat": "stop"}},
			[]string{stop(low(tor)), stop(low(game)), stop(low(chat)), stop(mal), note, stop(evil), stop(low(torrent)), stop(low(torP2P)), stop(low(bit))}},
		"Tor and chat tell": {Settings{Mode: "ids", Kinds: map[string]string{"torrents": "off", "tor": "tell", "chat": "tell"}, Ignore: []int{7}},
			[]string{low(chat), mal, note, evil, low(torP2P), quiet(bit)}},
	} {
		if err := Prepare(dir, dir+"/run", c.s); err != nil {
			t.Fatal(err)
		}
		if b, _ := os.ReadFile(dir + "/run"); string(b) != strings.Join(c.want, "\n")+"\n" {
			t.Errorf("%s:\n%s\nwant\n%s", name, b, strings.Join(c.want, "\n"))
		}
	}
	// A set from before has no files for the kinds.
	for _, f := range []string{"tor", "games", "chat"} {
		os.Remove(filepath.Join(dir, f+".rules"))
	}
	if err := Prepare(dir, dir+"/run", Settings{Mode: "ids", Kinds: map[string]string{"tor": "tell"}}); err != nil {
		t.Error(err)
	}
}

func TestGood(t *testing.T) {
	old := &RuleSet{Version: "100", Rules: 30000}
	for _, c := range []struct {
		loaded, failed int
		old            *RuleSet
		ok             bool
	}{
		{30000, 10, old, true}, {16000, 0, old, true}, {14000, 0, old, false}, {0, 0, nil, false},
		{900, 101, nil, false}, {900, 100, nil, true}, {10, 0, &RuleSet{Version: "file", Rules: 30000}, true},
	} {
		if err := good(c.loaded, c.failed, c.old); (err == nil) != c.ok {
			t.Errorf("%+v: %v", c, err)
		}
	}
}

func TestTake(t *testing.T) {
	s := &Status{Alerts: []Alert{}}
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	alert := func(at time.Time, src string, action string) []byte {
		return []byte(`{"timestamp":"` + at.Format("2006-01-02T15:04:05.000000+0000") + `","event_type":"alert","src_ip":"` + src +
			`","src_port":40000,"dest_ip":"192.0.2.1","dest_port":80,"proto":"TCP","alert":{"action":"` + action +
			`","signature_id":2000001,"signature":"ET MALWARE Test","category":"A Network Trojan was detected","severity":1}}`)
	}
	if !s.Take(alert(now, "10.0.10.5", "allowed"), now) || len(s.Alerts) != 1 {
		t.Fatal(s.Alerts)
	}
	a := s.Alerts[0]
	if a.From != "10.0.10.5" || a.To != "192.0.2.1:80" || a.Blocked || a.Severity != 1 || a.SID != 2000001 || a.ID == 0 || !a.Time.Equal(now) {
		t.Errorf("%+v", a)
	}
	s.Take(alert(now.Add(time.Minute), "10.0.10.5", "allowed"), now)
	if len(s.Alerts) != 1 || s.Alerts[0].Count != 2 || s.Alerts[0].ID != a.ID || !s.Alerts[0].First.Equal(now) {
		t.Errorf("not counted up: %+v", s.Alerts)
	}
	s.Take(alert(now.Add(2*time.Minute), "10.0.10.6", "blocked"), now)
	s.Take(alert(now.Add(20*time.Minute), "10.0.10.5", "allowed"), now)
	if len(s.Alerts) != 3 || !s.Alerts[1].Blocked || s.Alerts[0].ID <= s.Alerts[1].ID || s.Last != s.Alerts[0].ID {
		t.Errorf("%+v", s.Alerts)
	}
	for i := range MaxAlerts + 10 {
		s.Take(alert(now, "10.1.0."+string(rune('0'+i%10))+string(rune('0'+i/10%10))+"", "allowed"), now)
	}
	if len(s.Alerts) > MaxAlerts {
		t.Error(len(s.Alerts))
	}
	s.Take(bytes.Replace(alert(now, "10.0.10.9", "allowed"), []byte("ET MALWARE Test"), []byte(`x \u001b[31mred\u0007 \u009b1m`), 1), now)
	if r := s.Alerts[0].Rule; r != "x [31mred 1m" {
		t.Errorf("this can control a terminal: %q", r)
	}
	if !s.Take([]byte(`{"event_type":"stats","stats":{"capture":{"kernel_packets":120,"kernel_drops":3},"decoder":{"pkts":100},"ips":{"blocked":7}}}`), now) ||
		s.Packets != 120 || s.Missed != 3 || s.Blocked != 7 {
		t.Errorf("%+v", s)
	}
	if s.Take([]byte(`{"event_type":"flow"}`), now) || s.Take([]byte(`nonsense`), now) {
		t.Error("took what it should not")
	}
}

func TestConfig(t *testing.T) {
	ids := Config(Settings{Mode: "ids", Devices: []string{"br0.10", "br0.20"}, Home: []netip.Prefix{netip.MustParsePrefix("192.168.1.1/24"), netip.MustParsePrefix("203.0.113.0/24")}}, "/r/run.rules", "/r/set", "/run/suricata")
	for _, want := range []string{"interface: br0.10", "cluster-id: 91", `HOME_NET: "[10.0.0.0/8,172.16.0.0/12,192.168.0.0/16,100.64.0.0/10,fc00::/7,fe80::/10,203.0.113.0/24]"`,
		`OWN_NET: "[fc00::/7,fe80::/10,192.168.1.0/24,203.0.113.0/24]"`, "rule-files: [ /r/run.rules ]", "filename: /run/suricata/eve.sock", "profile: low", "classification-file: /r/set/classification.config"} {
		if !strings.Contains(ids, want) {
			t.Errorf("no %q in\n%s", want, ids)
		}
	}
	if strings.Contains(ids, "nfq:") {
		t.Error("nfq in IDS mode")
	}
	if !strings.Contains(ids, `bpf-filter: "not multicast"`) {
		t.Error("the filter")
	}
	if c := Config(Settings{Mode: "ids", Devices: []string{"br0.10"}, Except: []string{"02:00:00:00:00:01", "02:00:00:00:00:02"}}, "/r", "/s", "/run"); !strings.Contains(c, `bpf-filter: "not multicast and not ether host 02:00:00:00:00:01 and not ether host 02:00:00:00:00:02"`) {
		t.Error(c)
	}
	ips := Config(Settings{Mode: "ips"}, "/r", "/s", "/run")
	if !strings.Contains(ips, "bypass-mark: 0x40000000") || strings.Contains(ips, "af-packet") {
		t.Error(ips)
	}
	if c := command(Settings{Mode: "ips"}, "x"); strings.Join(c[len(c)-4:], " ") != "-q 0 -q 1" {
		t.Error(c)
	}
}

func TestDownload(t *testing.T) {
	body := etOpen(t)
	sum := md5.Sum(body)
	md5s := hex.EncodeToString(sum[:])
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/open/version.txt":
			w.Write([]byte("11362\n"))
		case "/open/emerging.rules.tar.gz.md5":
			w.Write([]byte(md5s))
		case "/open/emerging.rules.tar.gz":
			w.Write(body)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	old := Source
	defer func() { Source = old }()
	Source = srv.URL + "/open"
	v, b, err := download(context.Background(), nil)
	if err != nil || v != "11362" || !bytes.Equal(b, body) {
		t.Fatal(v, len(b), err)
	}
	if v, b, err := download(context.Background(), &RuleSet{Version: "11362", Kinds: true}); err != nil || b != nil || v != "11362" {
		t.Error("the same version again", err)
	}
	if _, b, _ := download(context.Background(), &RuleSet{Version: "11362"}); b == nil {
		t.Error("a set from before there were kinds of traffic must be fetched again")
	}
	md5s = "0123"
	if _, _, err := download(context.Background(), nil); err == nil || !strings.Contains(err.Error(), "damaged") {
		t.Error(err)
	}
	Source = srv.URL + "/gone"
	if _, _, err := download(context.Background(), nil); err == nil {
		t.Error("no error without a server")
	}
}

// TestUpdate needs Suricata itself: SURICATA=path to the package's directory.
// Without it, a stand-in that answers like Suricata does.
func TestUpdate(t *testing.T) {
	state := t.TempDir()
	t.Setenv("STATE_DIRECTORY", state)
	old := programs
	defer func() { programs = old }()
	if p := os.Getenv("SURICATA"); p != "" {
		programs = p
	} else {
		programs = t.TempDir()
		os.WriteFile(filepath.Join(programs, "suricata"), []byte("#!/bin/sh\necho \"1 rule files processed. $(grep -c . \"$8\") rules successfully loaded, 0 rules failed, 0 rules skipped\"\n"), 0o755)
		os.WriteFile(filepath.Join(programs, "classification.config"), nil, 0o644)
		os.WriteFile(filepath.Join(programs, "reference.config"), nil, 0o644)
	}
	load := func(b []byte) Update {
		os.WriteFile(filepath.Join(state, "import.tar.gz"), b, 0o600)
		if err := RunRules(); err != nil {
			t.Fatal(err)
		}
		var u Update
		Read(filepath.Join(state, "update.json"), &u)
		return u
	}
	u := load(etOpen(t))
	if u.Problem != "" || u.Current == nil || u.Current.Rules != 2 || u.Current.Version != "file" {
		t.Fatalf("%+v %+v", u, u.Current)
	}
	set, dir := Current(state)
	if set == nil || filepath.Dir(dir) != filepath.Join(state, "rules") {
		t.Fatal(set, dir)
	}
	// A damaged archive changes nothing.
	u = load([]byte("broken"))
	if u.Problem == "" || u.Current == nil || u.Current.Rules != 2 {
		t.Errorf("%+v", u)
	}
	if _, now := Current(state); now != dir {
		t.Error("the last good set was replaced")
	}
	// A newer set replaces it; only one older set stays.
	time.Sleep(1100 * time.Millisecond)
	load(etOpen(t))
	time.Sleep(1100 * time.Millisecond)
	load(etOpen(t))
	sets, _ := filepath.Glob(filepath.Join(state, "rules", "file-*"))
	if len(sets) != 2 {
		t.Error(sets)
	}
}
