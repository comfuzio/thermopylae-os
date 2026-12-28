package netd

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/packages"
	"github.com/comfuzio/thermopylae-os/internal/rpc"
)

// PackageStatus is one package, installed or not.
type PackageStatus struct {
	packages.Info
	Version  string            `json:"version"`  // the configuration asks for; empty: not installed
	Versions []string          `json:"versions"` // on the router, newest first
	Latest   string            `json:"latest"`   // on the update server, when last asked
	Size     int64             `json:"size"`     // of the latest
	Unsafe   []string          `json:"unsafe"`   // of those on the router
	Data     bool              `json:"data"`     // it has left data, such as keys
	Problem  string            `json:"problem,omitempty"`
	Fetch    packages.Progress `json:"fetch"`
}

type PackagesStatus struct {
	Supported bool              `json:"supported"`
	Packages  []PackageStatus   `json:"packages"`
	Checked   string            `json:"checked"` // date of the list from the update server
	Refresh   packages.Progress `json:"refresh"`
	FreeMB    int               `json:"free_mb"` // memory programs could still use
	// A development image outside our tests: nobody answers there. See noUpdates.
	Development bool `json:"development,omitempty"`
}

// packages starts and stops programs. Whatever goes wrong with one of them is
// reported, and never a reason to undo the configuration.
func (d *Daemon) packages(c *config.Config) {
	d.missing = map[string]string{}
	for _, p := range packages.Known {
		link := filepath.Join(packages.RunDir, p.Name)
		have, _ := os.Readlink(link)
		version := c.Package(p.Name)
		if version != "" && !packages.Present(p.Name, version) {
			d.missing[p.Name] = fmt.Sprintf("version %s is not on this router, please install it again", version)
			d.news.add("error", "%s does not run: version %s is not on this router", p.Title, version)
			version = ""
		}
		if version == "" {
			if have != "" {
				// The link stays: stopping goes on in the background and needs it.
				if err := service("stop", p.Unit); err != nil {
					log.Print(err)
				}
			}
			continue
		}
		want, verb := filepath.Dir(packages.Image(p.Name, version)), "start"
		if have != want {
			verb = "restart"
			if err := relink(want, link); err != nil {
				log.Print(err)
				continue
			}
		}
		if err := service(verb, p.Unit); err != nil {
			log.Print(err)
		}
	}
}

func relink(target, link string) error {
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		return err
	}
	os.Remove(link + ".new")
	if err := os.Symlink(target, link+".new"); err != nil {
		return err
	}
	return os.Rename(link+".new", link)
}

// havePackages refuses a configuration with a package that was never fetched.
func havePackages(c *config.Config) error {
	var errs []error
	for _, p := range c.Packages {
		if !packages.Present(p.Name, p.Version) {
			errs = append(errs, fmt.Errorf("package %s %s is not on this router yet, please install it first", p.Name, p.Version))
		}
	}
	return errors.Join(errs...)
}

// Packages lists what there is, for the console and the web interface.
func (d *Daemon) Packages() *PackagesStatus {
	d.mu.Lock()
	c, missing := d.cfg, d.missing
	d.mu.Unlock()
	index := packages.Cached()
	out := &PackagesStatus{Supported: packages.Supported(), Packages: []PackageStatus{}, Refresh: packages.Current("index"), FreeMB: availableMB(), Development: noUpdates()}
	if index != nil {
		out.Checked = index.Date.Format("2006-01-02")
	}
	for _, p := range packages.Known {
		s := PackageStatus{Info: p, Versions: packages.Versions(p.Name), Unsafe: []string{}, Problem: missing[p.Name], Fetch: packages.Current(p.Name)}
		if c != nil {
			s.Version = c.Package(p.Name)
		}
		if e := index.Find(p.Name); e != nil {
			s.Latest, s.Size = e.Version, e.Size
		}
		for _, v := range s.Versions {
			if index.IsUnsafe(p.Name, v) {
				s.Unsafe = append(s.Unsafe, v)
			}
		}
		_, err := os.Stat(p.State)
		s.Data = err == nil
		out.Packages = append(out.Packages, s)
	}
	return out
}

func availableMB() int { return memoryMB("MemAvailable") }

func memoryMB(what string) int {
	b, _ := os.ReadFile("/proc/meminfo")
	for _, l := range strings.Split(string(b), "\n") {
		var kb int
		if _, err := fmt.Sscanf(l, what+": %d kB", &kb); err == nil {
			return kb / 1024
		}
	}
	return 0
}

func unknownPackage(name string) error {
	return &rpc.Error{Text: fmt.Sprintf("there is no package %q", name), Code: 404}
}

// FetchPackage downloads the latest version in the background; "index" only
// asks what there is. Neither changes what runs.
func (d *Daemon) FetchPackage(name string) error {
	if name == packages.System {
		return unknownPackage(name)
	}
	return d.fetch(name)
}

func (d *Daemon) fetch(name string) error {
	if name != "index" && name != packages.System && packages.Find(name) == nil {
		return unknownPackage(name)
	}
	if noUpdates() {
		return &rpc.Error{Text: "this is a development image, which gets no updates. For updates, install a release", Code: 409}
	}
	if !packages.Supported() {
		return &rpc.Error{Text: "this edition cannot install packages", Code: 409}
	}
	if packages.Current(name).Busy {
		return nil
	}
	packages.Report(name, packages.Progress{Busy: true})
	if err := service("start", "thermo-package-fetch@"+name+".service"); err != nil {
		packages.Report(name, packages.Progress{Error: "the download could not start"})
		return err
	}
	return nil
}

// WipePackage deletes the data of a package that is not installed any more.
func (d *Daemon) WipePackage(name string) error {
	if packages.Find(name) == nil {
		return unknownPackage(name)
	}
	if p, err := d.Store.Pending(); err != nil || p != nil {
		return &rpc.Error{Text: "a change is still waiting for confirmation, and undoing it could bring the package back", Code: 409}
	}
	d.mu.Lock()
	installed := d.cfg != nil && d.cfg.Package(name) != ""
	d.mu.Unlock()
	if installed {
		return &rpc.Error{Text: "this package is installed, please remove it first", Code: 409}
	}
	_, err := run("", "systemctl", "start", "thermo-package-wipe@"+name+".service")
	return err
}
