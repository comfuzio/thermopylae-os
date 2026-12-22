package crowdsec

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const programs = "/usr/lib/thermopylae-packages/crowdsec"

// files are CrowdSec's settings. Nothing of it listens on the network, and it
// only reads what the firewall refused. Nobody can give it orders from outside,
// except the CrowdSec console on a paid plan, once the router joined it: then
// the console can block and unblock too, within the same limits.
// In the console, the lists chosen there come too.
func files(s Settings, conf, data string, console bool) map[string]string {
	online := ""
	if s.Community != "off" {
		online = fmt.Sprintf(`    online_client:
      credentials_path: %s/online.yaml
      sharing: %t
      pull: { community: true, blocklists: %t }
`, data, s.Community == "share", console)
	}
	var never strings.Builder
	for _, p := range s.Never {
		fmt.Fprintf(&never, "    - %q\n", p)
	}
	return map[string]string{
		"config.yaml": fmt.Sprintf(`common: { log_media: stdout, log_level: info }
config_paths:
  config_dir: %[1]s
  data_dir: %[2]s
  simulation_path: %[1]s/simulation.yaml
  hub_dir: %[1]s/hub
  index_path: %[1]s/hub/.index.json
  notification_dir: %[1]s/notifications
  plugin_dir: %[1]s/plugins
crowdsec_service: { acquisition_path: %[1]s/acquis.yaml, parser_routines: 1 }
cscli: { output: raw, color: "no" }
db_config: { type: sqlite, db_path: %[2]s/crowdsec.db, use_wal: true, log_level: warning, flush: { max_items: 1000, max_age: 7d } }
api:
  client: { credentials_path: %[2]s/local.yaml }
  server:
    enable: true
    log_level: warning
    listen_socket: %[3]s/lapi.sock
    profiles_path: %[1]s/profiles.yaml
    console_path: %[1]s/console.yaml
    disable_usage_metrics_export: true
%[4]sprometheus: { enabled: false }
pprof: { enabled: false }
`, conf, data, RunDir, online),
		"simulation.yaml": "simulation: false\n",
		// Only whole, unchanged rules of CrowdSec's own count when sharing.
		"console.yaml": "share_manual_decisions: false\nshare_custom: false\nshare_tainted: false\nshare_context: false\nconsole_management: false\n",
		// Not with --grep: if nothing matches at the start, journalctl then stays silent for good.
		// CrowdSec's rule takes the refused connections from the kernel's messages.
		"acquis.yaml": "source: journalctl\njournalctl_filter: [\"_TRANSPORT=kernel\"]\nlabels: { type: syslog }\n",
		"profiles.yaml": `name: block
filters: ['Alert.Remediation == true && Alert.GetScope() in ["Ip", "Range"]']
decisions: [{ type: ban, duration: 4h }]
on_success: break
`,
		"parsers/s02-enrich/never.yaml": "name: thermopylae/never\ndescription: \"Never block or report these\"\nwhitelist:\n  reason: \"set on the router\"\n  cidr:\n" + never.String(),
	}
}

// Run sets CrowdSec up and becomes it. systemd starts it as a user without
// any rights, with the package in place.
func Run() (err error) {
	defer func() {
		if err != nil { // thermo-netd shows it
			os.WriteFile(filepath.Join(RunDir, "problem"), []byte(err.Error()), 0o640)
		}
	}()
	raw, err := os.ReadFile(SettingsFile)
	if err != nil {
		return err
	}
	var s Settings
	if err := json.Unmarshal(raw, &s); err != nil {
		return err
	}
	state := os.Getenv("STATE_DIRECTORY")
	if state == "" {
		return fmt.Errorf("only systemd runs this")
	}
	conf, data := filepath.Join(state, "config"), filepath.Join(state, "data")
	// Made anew each time, so nothing of an older version or setting stays.
	if err := os.RemoveAll(conf); err != nil {
		return err
	}
	for _, d := range []string{data, conf + "/plugins", conf + "/notifications"} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return err
		}
	}
	// CrowdSec knows its own rules by links into its hub.
	for _, d := range []string{"/hub", "/patterns"} {
		if err := os.CopyFS(conf+d, os.DirFS(programs+d)); err != nil {
			return err
		}
	}
	rules, _ := filepath.Glob(conf + "/hub/*/*/*/*.yaml") // parsers/STAGE/AUTHOR/NAME
	more, _ := filepath.Glob(conf + "/hub/scenarios/*/*.yaml")
	for _, f := range append(rules, more...) {
		rel, _ := filepath.Rel(conf+"/hub", f)
		to := filepath.Join(conf, filepath.Dir(filepath.Dir(rel)), filepath.Base(f))
		if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
			return err
		}
		if err := os.Symlink(f, to); err != nil {
			return err
		}
	}
	enrolled := data + "/console" // when the router joined the console
	write := func() error {
		_, err := os.Stat(enrolled)
		for name, text := range files(s, conf, data, err == nil && s.Community != "off") {
			f := filepath.Join(conf, name)
			if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
				return err
			}
			if err := os.WriteFile(f, []byte(text), 0o600); err != nil {
				return err
			}
		}
		return nil
	}
	if err := write(); err != nil {
		return err
	}

	var out []byte
	cscli := func(wait time.Duration, args ...string) error {
		c := exec.Command(programs+"/cscli", append([]string{"-c", conf + "/config.yaml"}, args...)...)
		t := time.AfterFunc(wait, func() { c.Process.Kill() })
		defer t.Stop()
		var err error
		out, err = c.CombinedOutput()
		if err != nil {
			log.Printf("cscli %s: %s", args[0], strings.TrimSpace(string(out)))
		}
		return err
	}
	// Without the shared list, also what it left behind goes. The login stays,
	// so that the router does not register once more if the list comes back.
	shared, online := data+"/shared", data+"/online.yaml"
	if s.Community != "off" {
		// An empty login means: not registered yet.
		f, err := os.OpenFile(online, os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		f.Close()
		if err := os.WriteFile(shared, nil, 0o600); err != nil {
			return err
		}
	} else if _, err := os.Stat(shared); err == nil {
		old, _ := filepath.Glob(data + "/crowdsec.db*")
		for _, f := range append(old, data+"/local.yaml", shared) {
			if err := os.Remove(f); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
	}

	// The log reader, and the router, each need a login to the list.
	if _, err := os.Stat(data + "/local.yaml"); err != nil {
		if err := cscli(time.Minute, "machines", "add", "router", "--auto", "--force", "-f", data+"/local.yaml", "-u", RunDir+"/lapi.sock"); err != nil {
			return fmt.Errorf("CrowdSec's database could not be set up")
		}
	}
	key := rand.Text()
	cscli(time.Minute, "bouncers", "delete", "router", "--ignore-missing")
	if err := cscli(time.Minute, "bouncers", "add", "router", "-k", key); err != nil {
		return fmt.Errorf("CrowdSec's database could not be set up")
	}
	if err := os.WriteFile(filepath.Join(RunDir, "key"), []byte(key), 0o640); err != nil {
		return err
	}
	// thermo-netd lifts blocks and blocks by hand with the log reader's login.
	if b, err := os.ReadFile(data + "/local.yaml"); err != nil {
		return err
	} else if err := os.WriteFile(filepath.Join(RunDir, "machine"), b, 0o640); err != nil {
		return err
	}
	if i, err := os.Stat(online); s.Community != "off" && (err != nil || i.Size() == 0) {
		if err := cscli(time.Minute, "capi", "register", "-f", online); err != nil {
			return fmt.Errorf("CrowdSec's server cannot be reached to get the shared list, trying again")
		}
	}
	if b, err := os.ReadFile(EnrollFile); err == nil {
		answer := enroll(s, strings.TrimSpace(string(b)), cscli, &out)
		if answer == "ok" {
			os.WriteFile(enrolled, []byte(time.Now().UTC().Format(time.RFC3339)), 0o600)
		}
		// Enrolling changes CrowdSec's settings: what is shared stays as said here.
		if err := write(); err != nil {
			return err
		}
		os.WriteFile(filepath.Join(RunDir, "enroll"), []byte(answer), 0o640)
	}
	console := ""
	if b, err := os.ReadFile(enrolled); err == nil && s.Community != "off" {
		console = string(b)
	}
	if err := os.WriteFile(filepath.Join(RunDir, "console"), []byte(console), 0o640); err != nil {
		return err
	}
	os.Remove(filepath.Join(RunDir, "problem"))
	return syscall.Exec(programs+"/crowdsec", []string{"crowdsec", "-c", conf + "/config.yaml"}, os.Environ())
}

// enroll joins the CrowdSec console with a key from there: "ok", or why not.
func enroll(s Settings, key string, cscli func(time.Duration, ...string) error, out *[]byte) string {
	if s.Community == "off" {
		return "Turn on the shared list first: the console works through it"
	}
	name, _ := os.Hostname()
	if name == "" {
		name = "router"
	}
	// Without --disable all, it would turn on sharing more than was chosen here.
	if err := cscli(time.Minute, "console", "enroll", key, "--name", name, "--overwrite", "--disable", "all"); err != nil {
		if text := strings.ToLower(string(*out)); strings.Contains(text, "key") || strings.Contains(text, "403") || strings.Contains(text, "forbidden") || strings.Contains(text, "not valid") {
			return "The console did not accept this key"
		}
		return "The console cannot be reached, please try again later"
	}
	return "ok"
}
