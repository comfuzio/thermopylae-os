package netd

import (
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/config"
)

// ControllerStatus is one controller of access points and switches.
type ControllerStatus struct {
	Kind string `json:"kind"`
	// Working: it answers. The first start takes minutes.
	Working bool   `json:"working"`
	Version string `json:"version,omitempty"`
	// Installing a newer UniFi Network, and how the last time ended.
	Installing bool             `json:"installing,omitempty"`
	Installed  *ContainerUpdate `json:"installed,omitempty"`
}

// controllerVersion is what may be shown: the containers write it themselves.
var controllerVersion = regexp.MustCompile(`^[0-9]{1,5}(\.[0-9]{1,6}){1,4}$`)

// controllerClient only wants a sign of life from a container of this router.
// Controllers make their own certificates, so there is nothing to check.
var controllerClient = http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{DisableKeepAlives: true, Proxy: nil, TLSClientConfig: &tls.Config{InsecureSkipVerify: true}},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// askController returns the first bytes of an answer.
func askController(url string) []byte {
	r, err := controllerClient.Get(url)
	if err != nil {
		return nil
	}
	defer r.Body.Close()
	b, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	if err != nil || r.StatusCode != http.StatusOK {
		return nil
	}
	return b
}

func askOmada(a netip.Addr) (working bool, version string) {
	var r struct {
		Result struct {
			Version string `json:"controllerVer"`
		} `json:"result"`
	}
	ok := json.Unmarshal(askController("https://"+a.String()+":8043/api/info"), &r) == nil && r.Result.Version != ""
	return ok, r.Result.Version
}

func askUniFi(a netip.Addr) bool {
	var r struct {
		Meta struct {
			RC string `json:"rc"`
		} `json:"meta"`
	}
	return json.Unmarshal(askController("http://"+a.String()+":8080/status"), &r) == nil && r.Meta.RC == "ok"
}

// unifiData is the folder on the router that UniFi OS Server has as /data.
func unifiData(c *config.Config, x *config.Container) string {
	if k := c.Controller(config.UniFi); k == nil || k.Container != x.Name {
		return ""
	}
	for _, s := range x.Volumes {
		if v, err := config.ParseVolume(s); err == nil && v.Path == "/data" {
			return x.VolumeDir(v)
		}
	}
	return ""
}

// UniFiVersion is the version of UniFi Network in its files. It tells that only
// to itself, and only it may read them: this program cannot, so a small service
// of its own does, see thermo-unifi-version@.service.
func UniFiVersion(data string) string { return readInside(data, "unifi/data/db/version") }

// UniFiVersionFile is where that service writes it.
func UniFiVersionFile(name string) string { return filepath.Join(ContainerRun, name+".version") }

// readInside reads a small file of a container, which cannot lead out of its folder.
func readInside(dir, name string) string {
	f, err := os.OpenInRoot(dir, name)
	if err != nil {
		return ""
	}
	defer f.Close()
	if i, err := f.Stat(); err != nil || !i.Mode().IsRegular() {
		return ""
	}
	b, _ := io.ReadAll(io.LimitReader(f, 100))
	return strings.TrimSpace(string(b))
}

// WatchControllers looks after them, every few seconds.
func (d *Daemon) WatchControllers() {
	d.mu.Lock()
	c, before := d.cfg, d.controllers
	d.mu.Unlock()
	if c == nil {
		return
	}
	d.checkTunnel(c)
	var out []ControllerStatus
	for _, k := range c.Controllers {
		s, x := ControllerStatus{Kind: k.Kind}, c.Container(k.Container)
		if !x.Stopped {
			if k.Kind == config.UniFi {
				if s.Working = askUniFi(x.Address); s.Working {
					b, err := os.ReadFile(UniFiVersionFile(x.Name))
					// It may be another version each time it starts, and only then.
					if err != nil || !slices.ContainsFunc(before, func(b ControllerStatus) bool { return b.Kind == k.Kind && b.Working }) {
						service("start", "thermo-unifi-version@"+x.Name+".service")
					}
					s.Version = string(b)
				}
			} else {
				s.Working, s.Version = askOmada(x.Address)
			}
		}
		if !controllerVersion.MatchString(s.Version) {
			s.Version = ""
		}
		if k.Kind == config.UniFi {
			p := unitProperties([]string{unifiUnit(x.Name)})[unifiUnit(x.Name)]
			s.Installing = p["ActiveState"] == "activating"
			var r ContainerUpdate
			if b, err := os.ReadFile(UniFiResult(x.Name)); err == nil && json.Unmarshal(b, &r) == nil {
				s.Installed = &r
			}
		}
		out = append(out, s)
	}
	d.mu.Lock()
	if d.cfg == c {
		d.controllers = out
	}
	d.mu.Unlock()
}

// controllerStatus has every controller of the configuration, also one that is
// too new to have been asked. The caller holds the lock.
func (d *Daemon) controllerStatus() (out []ControllerStatus) {
	for _, k := range d.cfg.Controllers {
		i := slices.IndexFunc(d.controllers, func(s ControllerStatus) bool { return s.Kind == k.Kind })
		if i < 0 {
			out = append(out, ControllerStatus{Kind: k.Kind})
		} else {
			out = append(out, d.controllers[i])
		}
	}
	return out
}

func unifiUnit(name string) string { return "thermo-unifi-network@" + name + ".service" }

// UniFiResult is the file that says how the last installation ended.
func UniFiResult(name string) string { return filepath.Join(ContainerRun, name+".unifi") }

// UniFi OS Server has UniFi Network in it, and Ubiquiti offers it new major
// versions in stages: a new installation can stay on an old one for weeks. This
// is Ubiquiti's own list of what is released, for the program that installs it.
const unifiList = "https://fw-update.ubnt.com/api/v2/firmware-latest?filter=eq~~product~~unifi&filter=eq~~channel~~release&filter=eq~~platform~~uos-deb13-"

// UniFiRelease is one version of UniFi Network.
type UniFiRelease struct{ Version, URL string }

// NewestUniFi asks Ubiquiti for the newest release for this processor.
func NewestUniFi(arch string) (UniFiRelease, error) {
	client := http.Client{Timeout: 30 * time.Second}
	r, err := client.Get(unifiList + arch)
	if err != nil {
		return UniFiRelease{}, err
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK {
		return UniFiRelease{}, fmt.Errorf("Ubiquiti's server answered %s", r.Status)
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return UniFiRelease{}, err
	}
	return parseUniFi(b)
}

func parseUniFi(b []byte) (UniFiRelease, error) {
	var l struct {
		Embedded struct {
			Firmware []struct {
				Version string `json:"version"`
				Links   struct {
					Data struct {
						Href string `json:"href"`
					} `json:"data"`
				} `json:"_links"`
			} `json:"firmware"`
		} `json:"_embedded"`
	}
	if err := json.Unmarshal(b, &l); err != nil {
		return UniFiRelease{}, fmt.Errorf("Ubiquiti's list of releases: %w", err)
	}
	if len(l.Embedded.Firmware) != 1 {
		return UniFiRelease{}, fmt.Errorf("Ubiquiti's list has %d newest releases, not one", len(l.Embedded.Firmware))
	}
	f := l.Embedded.Firmware[0]
	// "v11.1.65-38186-1": the version, and which build of it.
	v, _, _ := strings.Cut(strings.TrimPrefix(f.Version, "v"), "-")
	u, err := url.Parse(f.Links.Data.Href)
	if !controllerVersion.MatchString(v) || err != nil || u.Scheme != "https" || u.Host != "fw-download.ubnt.com" || !strings.HasSuffix(u.Path, ".deb") {
		return UniFiRelease{}, fmt.Errorf("Ubiquiti's list has a release that is not known here: %.80q", f.Version)
	}
	return UniFiRelease{Version: v, URL: u.String()}, nil
}

// NewerVersion compares two such as 10.6.109 and 11.1.65.
func NewerVersion(a, than string) bool {
	number := func(s string) (out []int) {
		for _, p := range strings.Split(s, ".") {
			n, _ := strconv.Atoi(p)
			out = append(out, n)
		}
		return out
	}
	return slices.Compare(number(a), number(than)) > 0
}
