package suricata

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Source is ET Open, the free rules of Proofpoint's Emerging Threats, for
// Suricata 8. Never a paid feed: those need a code, and this has none.
var Source = "https://rules.emergingthreats.net/open/suricata-8.0.0"

const (
	maxArchive  = 64 << 20
	maxUnpacked = 512 << 20 // ET Open has about 60 MB
)

// skipped are files of ET Open that a router at home or in a small office does
// not need, and that would cost memory: rules that only inform ("someone looked
// up a dynamic DNS name"), hunting rules that are often wrong, retired rules,
// and rules on chat, games and Tor, which are choices, not attacks.
var skipped = []string{"emerging-info", "emerging-hunting", "emerging-dyn_dns", "emerging-retired", "emerging-deleted",
	"emerging-ja3", "emerging-games", "emerging-chat", "emerging-inappropriate", "tor"}

// stopped are the kinds of rules that block in IPS mode: malware, its servers,
// attacks and stolen logins. The others only tell, so that a wrong rule cannot
// cut off something harmless, such as a game or an app that is merely unusual.
var stopped = []string{"trojan-activity", "domain-c2", "command-and-control", "exploit-kit", "web-application-attack",
	"attempted-admin", "attempted-user", "successful-admin", "successful-user", "shellcode-detect", "credential-theft",
	"targeted-activity"}

// inside are rules that also fire on what devices at home do all day: looking for
// a TV or a speaker (SSDP), asking it to tell what changes (UPnP), and asking for
// an open port (NAT-PMP). The rules mean strangers on the internet, but ET Open
// writes "any", or $EXTERNAL_NET, which is "any" here so that attacks between your
// own devices are found. They stay, but not for your own networks at this end.
// Found by running all of ET Open on recordings of normal SSDP, UPnP, NAT-PMP,
// mDNS and DHCP, on 24 December 2026. mDNS and DHCP set off none.
var inside = map[int]int{
	2019102: source,      // a search for everything, taken for a scan before a flood
	2064797: source,      // every search that gets an answer, taken for an attack: IPS mode would stop it
	2030272: source,      // asking a speaker or TV for its news
	2101384: source,      // a device that says to another one that it is there
	2019490: destination, // answers to who asked for a port, taken for answers to the internet
	2019491: destination,
	2019492: destination,
}

// games are rules that only say that somebody plays, which ET Open has outside
// of its file for games: Steam (two rules) and WildTangent.
var games = []int{2028650, 2028651, 2021384}

// harmless makes a rule tell with the lowest priority if it only says which
// program somebody uses, such as a torrent client, Tor or Dropbox. ET Open calls
// that a "policy violation", which Suricata ranks as high as malware: right for a
// company that forbids it, a false alarm at home. Not the others of that kind,
// such as phishing.
func harmless(rule string) string {
	m := classRe.FindStringSubmatch(rule)
	if m == nil || strings.TrimSpace(m[1]) != "policy-violation" || !informsRe.MatchString(rule) {
		return rule
	}
	i := strings.LastIndexByte(rule, ')')
	if i < 0 {
		return rule
	}
	return strings.TrimRight(rule[:i], " ") + " priority:3;)" + rule[i+1:]
}

// Where the address is in a rule: "alert udp SOURCE port -> DESTINATION port (".
const source, destination = 2, 5

// outside makes one of those rules skip your own networks. If ET Open changes
// what it says there, it is left as it is.
func outside(rule string) string {
	at, ok := inside[sid(rule)]
	if !ok {
		return rule
	}
	f := strings.SplitN(rule, " ", 8)
	if len(f) < 8 || f[4] != "->" {
		return rule
	}
	switch f[at] {
	case "any", "$EXTERNAL_NET":
		f[at] = "!$OWN_NET"
	default:
		f[at] = strings.Replace(f[at], ",$EXTERNAL_NET]", ",!$OWN_NET]", 1)
	}
	return strings.Join(f, " ")
}

var (
	sidRe     = regexp.MustCompile(`[;(]\s*sid\s*:\s*(\d+)\s*;`)
	classRe   = regexp.MustCompile(`[;(]\s*classtype\s*:\s*([^;]+);`)
	informsRe = regexp.MustCompile(`signature_severity Informational|msg\s*:\s*"(?:ET|GPL) P2P `)
	countRe   = regexp.MustCompile(`(\d+) rules successfully loaded, (\d+) rules failed`)
	bypassRe  = regexp.MustCompile(`[;(]\s*bypass\s*;`)
	versionRe = regexp.MustCompile(`^[0-9A-Za-z.-]{1,32}$`)
)

var (
	flowSetRe   = regexp.MustCompile(`flowbits\s*:\s*set\s*,\s*([^;]+);`)
	flowCheckRe = regexp.MustCompile(`flowbits\s*:\s*(?:isset|isnotset)\s*,\s*([^;]+);`)
)

func sid(rule string) int {
	if m := sidRe.FindStringSubmatch(rule); m != nil {
		n, _ := strconv.Atoi(m[1])
		return n
	}
	return 0
}

// pro tells whether a rule is from ET Pro. ET Open has none of them, and we
// keep it that way.
func pro(sid int) bool { return sid >= 2800000 && sid < 2900000 }

// Unpack takes the rules out of ET Open's archive into dir: the rules in one
// file, without those we skip, and the two files that explain them.
func Unpack(r io.Reader, dir string) (int, error) {
	z, err := gzip.NewReader(io.LimitReader(r, maxArchive))
	if err != nil {
		return 0, errors.New("the archive of rules is damaged")
	}
	t := tar.NewReader(io.LimitReader(z, maxUnpacked))
	all, err := os.Create(filepath.Join(dir, "all.rules"))
	if err != nil {
		return 0, err
	}
	defer all.Close()
	w := bufio.NewWriter(all)
	n, extra := 0, map[string]bool{}
	setters, checked := map[string][]string{}, map[string]bool{}
	for {
		h, err := t.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return 0, errors.New("the archive of rules is damaged")
		}
		name := path.Base(h.Name)
		if h.Typeflag != tar.TypeReg {
			continue
		}
		if name == "classification.config" || name == "reference.config" {
			f, err := os.Create(filepath.Join(dir, name))
			if err != nil {
				return 0, err
			}
			_, err = io.Copy(f, io.LimitReader(t, 1<<20))
			f.Close()
			if err != nil {
				return 0, errors.New("the archive of rules is damaged")
			}
			extra[name] = true
			continue
		}
		if !strings.HasSuffix(name, ".rules") {
			continue
		}
		skip := slices.Contains(skipped, strings.TrimSuffix(name, ".rules"))
		s := bufio.NewScanner(t)
		s.Buffer(make([]byte, 64<<10), 1<<20)
		for s.Scan() {
			line := strings.TrimSpace(s.Text())
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			if id := sid(line); id == 0 || pro(id) {
				continue
			}
			if line = watching(line); line == "" {
				continue
			}
			if skip {
				for _, m := range flowSetRe.FindAllStringSubmatch(line, -1) {
					setters[strings.TrimSpace(m[1])] = append(setters[strings.TrimSpace(m[1])], line)
				}
				continue
			}
			for _, m := range flowCheckRe.FindAllStringSubmatch(line, -1) {
				for _, bit := range strings.Split(m[1], "|") {
					checked[strings.TrimSpace(bit)] = true
				}
			}
			w.WriteString(line + "\n")
			n++
		}
		if s.Err() != nil {
			return 0, errors.New("the archive of rules is damaged")
		}
	}
	// A rule we keep may need a mark that a rule we skip sets. That one stays,
	// but silent.
	added := map[string]bool{}
	for bit := range checked {
		for _, line := range setters[bit] {
			if !added[line] {
				added[line] = true
				w.WriteString(silent(line) + "\n")
			}
		}
	}
	if err := w.Flush(); err != nil {
		return 0, err
	}
	// Without them, the package has its own.
	for _, f := range []string{"classification.config", "reference.config"} {
		if !extra[f] {
			if err := copyFile(filepath.Join(programs, f), filepath.Join(dir, f)); err != nil {
				return 0, err
			}
		}
	}
	if n == 0 {
		return 0, errors.New("there are no rules in the archive")
	}
	return n, os.WriteFile(filepath.Join(dir, "threshold.config"), nil, 0o640)
}

// watching returns a rule as one that only tells: what stops a connection is
// up to Prepare alone. ET Open has only such rules. Any other would do what it
// likes, also in IDS mode: "drop" and "reject" cut off traffic, "pass" and
// "bypass" hide it from all the other rules. The first become alerts, the
// others are left out ("").
func watching(rule string) string {
	action, rest, _ := strings.Cut(rule, " ")
	switch action {
	case "alert", "drop", "reject", "rejectsrc", "rejectdst", "rejectboth":
		if !bypassRe.MatchString(rest) {
			return "alert " + rest
		}
	}
	return ""
}

// silent makes a rule set its marks without telling.
func silent(rule string) string {
	if strings.Contains(rule, "noalert") {
		return rule
	}
	i := strings.LastIndexByte(rule, ')')
	if i < 0 {
		return rule
	}
	return strings.TrimRight(rule[:i], " ") + " noalert;)" + rule[i+1:]
}

func copyFile(from, to string) error {
	b, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	return os.WriteFile(to, b, 0o640)
}

// Prepare writes the rules Suricata runs with: without those turned off and
// those on games, some of them not for what your own devices do (see inside) or
// with a low priority (see harmless), and in IPS mode with "drop" for the kinds
// of rules that stop a connection.
func Prepare(from, to string, s Settings) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(to + ".new")
	if err != nil {
		return err
	}
	defer out.Close()
	w := bufio.NewWriter(out)
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		if id := sid(line); slices.Contains(s.Ignore, id) || slices.Contains(games, id) {
			continue
		}
		line = harmless(outside(line))
		if s.Mode == "ips" && strings.HasPrefix(line, "alert ") {
			if m := classRe.FindStringSubmatch(line); m != nil && slices.Contains(stopped, strings.TrimSpace(m[1])) {
				line = "drop" + strings.TrimPrefix(line, "alert")
			}
		}
		w.WriteString(line + "\n")
	}
	if err := errors.Join(sc.Err(), w.Flush(), out.Close()); err != nil {
		return err
	}
	return os.Rename(to+".new", to)
}

// Test loads a set of rules the way Suricata will, and counts what it read. On
// its own, -T fails for a single rule that it cannot read, and one mistake at
// the source would stop all updates: how many are too many is up to good.
func Test(ctx context.Context, dir string) (loaded, failed int, err error) {
	run, err := os.MkdirTemp(dir, "test-")
	if err != nil {
		return 0, 0, err
	}
	defer os.RemoveAll(run)
	conf := filepath.Join(run, "suricata.yaml")
	rules := filepath.Join(dir, "all.rules")
	if err := os.WriteFile(conf, []byte(Config(Settings{Mode: "ips"}, rules, dir, run)), 0o640); err != nil {
		return 0, 0, err
	}
	c := exec.CommandContext(ctx, programs+"/suricata", "-T", "-v", "-c", conf, "--set", "engine.init-failure-fatal=0", "-S", rules, "-l", run)
	c.Env = environ()
	out, err := c.CombinedOutput()
	m := countRe.FindSubmatch(out)
	if m != nil {
		loaded, _ = strconv.Atoi(string(m[1]))
		failed, _ = strconv.Atoi(string(m[2]))
	}
	switch {
	case ctx.Err() != nil:
		return 0, 0, errors.New("Suricata took too long to read the rules")
	case err != nil && strings.Contains(err.Error(), "killed"):
		return 0, 0, errors.New("there is not enough memory to read the rules")
	case err == nil && m == nil && strings.Contains(string(out), "no rules were loaded"):
		return 0, 0, nil
	case err != nil || m == nil:
		tail := strings.TrimSpace(string(out))
		if i := strings.LastIndexByte(tail, '\n'); i >= 0 {
			tail = tail[i+1:]
		}
		return 0, 0, fmt.Errorf("Suricata cannot read the rules: %s", tail)
	}
	return loaded, failed, nil
}

// good decides whether a new set may replace the one in use: Suricata reads
// nearly all of it, and it is not much smaller, as a cut-off download would be.
func good(loaded, failed int, old *RuleSet) error {
	switch {
	case loaded == 0:
		return errors.New("Suricata read none of the new rules")
	case failed*10 > loaded+failed:
		return fmt.Errorf("Suricata could not read %d of the %d new rules", failed, loaded+failed)
	case old != nil && old.Version != "file" && loaded*2 < old.Rules:
		return fmt.Errorf("the new set has only %d rules, the one in use %d", loaded, old.Rules)
	}
	return nil
}

// ---- getting the rules

func get(ctx context.Context, url string, limit int64) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	r, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	r.Header.Set("User-Agent", "thermopylae-os")
	a, err := http.DefaultClient.Do(r)
	if err != nil {
		return nil, errors.New("the server of the rules cannot be reached")
	}
	defer a.Body.Close()
	if a.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the server of the rules answered: %s", a.Status)
	}
	b, err := io.ReadAll(io.LimitReader(a.Body, limit+1))
	if err == nil && int64(len(b)) > limit {
		err = errors.New("the rules are larger than expected")
	}
	return b, err
}

// download gets ET Open, unless the router has its latest version already.
func download(ctx context.Context, current *RuleSet) (version string, archive []byte, err error) {
	v, err := get(ctx, Source+"/version.txt", 100)
	if err != nil {
		return "", nil, err
	}
	version = strings.TrimSpace(string(v))
	if !versionRe.MatchString(version) {
		return "", nil, errors.New("the server of the rules answered with nonsense")
	}
	if current != nil && current.Version == version {
		return version, nil, nil
	}
	sum, err := get(ctx, Source+"/emerging.rules.tar.gz.md5", 100)
	if err != nil {
		return "", nil, err
	}
	archive, err = get(ctx, Source+"/emerging.rules.tar.gz", maxArchive)
	if err != nil {
		return "", nil, err
	}
	// Only against a damaged download: the connection itself is encrypted.
	h, f := md5.Sum(archive), strings.Fields(string(sum))
	if len(f) == 0 || hex.EncodeToString(h[:]) != strings.ToLower(f[0]) {
		return "", nil, errors.New("the rules arrived damaged")
	}
	return version, archive, nil
}
