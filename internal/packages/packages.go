// Package packages installs optional programs. Each is one read-only, signed
// disk image that systemd shows to that program's own service and to nothing
// else, so a package can neither replace nor disturb the rest of the router.
// SPDX-License-Identifier: AGPL-3.0-or-later
package packages

import (
	"bufio"
	"bytes"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/keys"
)

const (
	Dir     = "/var/lib/thermopylae/packages" // NAME/VERSION/NAME.raw, and index.json
	RunDir  = "/run/thermopylae/packages"     // NAME: link to the version in use; NAME.json: progress
	urlFile = "/usr/share/thermopylae/packages-url"
	maxSize = 1 << 30
)

// Info is what people should know before they install a package.
type Info struct {
	Name     string `json:"name"`
	Title    string `json:"title"`
	About    string `json:"about"`
	Service  string `json:"service"` // whom it talks to, and where that is
	License  string `json:"license"`
	MemoryMB int    `json:"memory_mb"` // measured, with a few devices
	Unit     string `json:"-"`
	State    string `json:"-"` // its data, kept when the package is removed
}

// Known lists the packages this version of the router can run.
var Known = []Info{{
	Name: "tailscale", Title: "Tailscale",
	About:    "Reach this router and your networks from anywhere, without opening a port.",
	Service:  "Tailscale Inc., Canada and USA, or your own Headscale server",
	License:  "BSD-3-Clause",
	MemoryMB: 50, Unit: "thermo-tailscale.service", State: "/var/lib/tailscale",
}, {
	Name: "netbird", Title: "NetBird",
	About:    "Reach this router and your networks from anywhere through NetBird, without opening a port.",
	Service:  "NetBird GmbH, Germany (where it hosts is not confirmed), or your own NetBird server",
	License:  "BSD-3-Clause",
	MemoryMB: 90, Unit: "thermo-netbird.service", State: "/var/lib/netbird",
}, {
	Name: "zerotier", Title: "ZeroTier",
	About:    "Put this router in ZeroTier networks, to reach it and your networks from anywhere, without opening a port.",
	Service:  "ZeroTier Inc., USA, or your own ZeroTier controller",
	License:  "MPL-2.0",
	MemoryMB: 30, Unit: "thermo-zerotier.service", State: "/var/lib/zerotier-one",
}, {
	Name: "crowdsec", Title: "CrowdSec",
	About:    "Notices who looks for a way into this router from the internet, and keeps them out. If you like, also whom others noticed.",
	Service:  "Nobody at first. If you turn on the shared list: CrowdSec SAS, France (where it hosts is not confirmed)",
	License:  "MIT",
	MemoryMB: 150, Unit: "thermo-crowdsec.service", State: "/var/lib/crowdsec",
}, {
	Name: "suricata", Title: "Suricata",
	About:    "Looks into the traffic of your networks for known attacks and malware, and tells you. If you like, it also stops them.",
	Service:  "Nobody but the free rules of Emerging Threats (ET Open, Proofpoint Inc., USA), fetched once a day",
	License:  "GPL-2.0-only; rules BSD and GPL-2.0",
	MemoryMB: 500, Unit: "thermo-suricata.service", State: "/var/lib/suricata",
}, {
	Name: "zabbix", Title: "Zabbix agent",
	About:    "Tells your Zabbix server how the router is: its internet connections, VPNs, temperature, space, and updates that wait.",
	Service:  "Nobody but your own Zabbix server",
	License:  "AGPL-3.0-only; OpenSSL Apache-2.0; PCRE2 BSD-3-Clause",
	MemoryMB: 15, Unit: "thermo-zabbix.service", State: "/var/lib/zabbix",
}, {
	Name: "beszel", Title: "Beszel agent",
	About:    "Shows this router in your Beszel hub: processor, memory, space, temperature, and the traffic of each port.",
	Service:  "Nobody but your own Beszel hub",
	License:  "MIT",
	MemoryMB: 20, Unit: "thermo-beszel.service", State: "/var/lib/beszel",
}}

func Find(name string) *Info {
	i := slices.IndexFunc(Known, func(p Info) bool { return p.Name == name })
	if i < 0 {
		return nil
	}
	return &Known[i]
}

var Version = regexp.MustCompile(`^[0-9][0-9A-Za-z.]{0,30}$`)

// Image is where a version of a package lives.
func Image(name, version string) string { return filepath.Join(Dir, name, version, name+".raw") }

// Present tells whether a checked image of this version is on the router.
func Present(name, version string) bool {
	i, err := os.Stat(Image(name, version))
	return err == nil && i.Mode().IsRegular()
}

// Versions lists what is on the router, newest first.
func Versions(name string) []string {
	out := []string{}
	es, _ := os.ReadDir(filepath.Join(Dir, name))
	for _, e := range es {
		if Version.MatchString(e.Name()) && Present(name, e.Name()) {
			out = append(out, e.Name())
		}
	}
	slices.SortFunc(out, func(a, b string) int { return Compare(b, a) })
	return out
}

// Compare orders versions by their numbers: 1.9 is older than 1.10.
func Compare(a, b string) int {
	x, y := strings.Split(a, "."), strings.Split(b, ".")
	for i := range max(len(x), len(y)) {
		var p, q string
		if i < len(x) {
			p = x[i]
		}
		if i < len(y) {
			q = y[i]
		}
		m, e1 := strconv.Atoi(p)
		n, e2 := strconv.Atoi(q)
		if (p == "" || e1 == nil) && (q == "" || e2 == nil) {
			if m != n {
				return m - n
			}
		} else if c := strings.Compare(p, q); c != 0 {
			return c
		}
	}
	return 0
}

// ---- the signed index on the update server

type Index struct {
	Date     time.Time `json:"date"`
	Packages []Entry   `json:"packages"`
	// Unsafe names versions that nobody should use any more: "tailscale 1.2.3".
	Unsafe []string `json:"unsafe,omitempty"`
}

type Entry struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Arch    string `json:"arch"`
	File    string `json:"file"`
	Size    int64  `json:"size"`
	SHA256  string `json:"sha256"`
}

func (i *Index) Find(name string) *Entry {
	if i == nil {
		return nil
	}
	for k, e := range i.Packages {
		if e.Name == name && e.Arch == runtime.GOARCH {
			return &i.Packages[k]
		}
	}
	return nil
}

func (i *Index) IsUnsafe(name, version string) bool {
	return i != nil && slices.Contains(i.Unsafe, name+" "+version)
}

// Verify checks an index against the package certificates the router trusts,
// and reads it. Only a key of the newest generation that is not revoked counts;
// the index's own date only tells whether that generation had expired (see
// internal/keys).
func Verify(trust *keys.Trust, data, sig []byte) (*Index, error) {
	sum := sha256.Sum256(data)
	signer := ""
	for _, k := range trust.PackageKeys() {
		b, _ := pem.Decode([]byte(k.Certificate))
		if b == nil {
			continue
		}
		c, err := x509.ParseCertificate(b.Bytes)
		if err != nil {
			continue
		}
		if p, is := c.PublicKey.(*rsa.PublicKey); is && rsa.VerifyPKCS1v15(p, crypto.SHA256, sum[:], sig) == nil {
			signer = k.SHA256
			break
		}
	}
	if signer == "" {
		return nil, errors.New("the list of packages is not signed with any key this router knows. Look for system updates first: that brings the newest keys")
	}
	i := new(Index)
	if err := json.Unmarshal(data, i); err != nil {
		return nil, fmt.Errorf("the list of packages: %w", err)
	}
	if err := trust.Check(signer, i.Date); err != nil {
		return nil, fmt.Errorf("the list of packages is refused: %w", err)
	}
	for _, e := range i.Packages {
		if !Version.MatchString(e.Version) || e.File != filepath.Base(e.File) || e.Size < 1 || e.Size > maxSize || len(e.SHA256) != 64 {
			return nil, fmt.Errorf("the list of packages has a damaged entry for %q", e.Name)
		}
	}
	return i, nil
}

// Cached is the index as last downloaded, or nil.
func Cached() *Index {
	data, err := os.ReadFile(filepath.Join(Dir, "index.json"))
	if err != nil {
		return nil
	}
	i := new(Index)
	if json.Unmarshal(data, i) != nil {
		return nil
	}
	return i
}

// Supported tells whether this edition can run packages at all.
func Supported() bool { _, err := base(); return err == nil }

// testHost is what development images ask instead of our server: the computer
// that runs the tests, as a virtual machine sees it (see image/mkosi.postinst).
const testHost = "http://10.0.2.2:"

// Development tells whether this is a development image.
func Development() bool { u, err := base(); return err == nil && development(u) }

func development(url string) bool { return strings.HasPrefix(url, testHost) }

func base() (string, error) {
	b, err := os.ReadFile(urlFile)
	if err != nil {
		return "", errors.New("this edition cannot install packages")
	}
	return strings.TrimSpace(string(b)), nil
}

// ErrNotPublished is the update server having nothing at this address yet.
var ErrNotPublished = errors.New("not published")

// retries are the pauses before asking again, after the network failed: just
// after a start, the router's DNS server or connection may not be ready yet.
var retries = []time.Duration{2 * time.Second, 5 * time.Second, 10 * time.Second}

func get(url string, limit int64) ([]byte, error) {
	c := http.Client{Timeout: 30 * time.Second}
	r, err := c.Get(url)
	for _, wait := range retries {
		if err == nil {
			break
		}
		time.Sleep(wait)
		r, err = c.Get(url)
	}
	if err != nil {
		return nil, err
	}
	defer r.Body.Close()
	if r.StatusCode == http.StatusNotFound {
		return nil, ErrNotPublished
	}
	if r.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the update server answered: %s", r.Status)
	}
	return io.ReadAll(io.LimitReader(r.Body, limit))
}

// ---- downloading, as a user without any rights

// Progress is what a running or failed download says about itself.
type Progress struct {
	Busy  bool   `json:"busy"`
	Done  int64  `json:"done,omitempty"`
	Size  int64  `json:"size,omitempty"`
	Error string `json:"error,omitempty"`
}

// Directories of the unit thermo-package-fetch@, followed by the name.
const (
	fetchRun   = "/run/thermopylae-fetch-"
	fetchCache = "/var/cache/thermopylae-fetch-"
)

func write(dir, name string, p Progress) {
	b, _ := json.Marshal(p)
	os.MkdirAll(dir, 0o755)
	tmp := filepath.Join(dir, "."+name)
	if os.WriteFile(tmp, b, 0o644) == nil {
		os.Rename(tmp, filepath.Join(dir, name))
	}
}

func readProgress(file string) (p Progress) {
	if b, err := os.ReadFile(file); err == nil {
		json.Unmarshal(b, &p)
	}
	return p
}

// Report says how a download stands. Only root can.
func Report(name string, p Progress) { write(RunDir, name+".json", p) }

// Current is how the download of a package stands, or how the last one ended.
func Current(name string) Progress {
	p := readProgress(filepath.Join(RunDir, name+".json"))
	if p.Busy && name != SystemInstall { // which reports for itself
		f := readProgress(filepath.Join(fetchRun+name, "progress"))
		p.Done, p.Size = f.Done, f.Size
	}
	return p
}

type counter struct {
	dir        string
	done, size int64
	told       time.Time
}

func (c *counter) Write(b []byte) (int, error) {
	c.done += int64(len(b))
	if time.Since(c.told) > time.Second/2 {
		c.told = time.Now()
		write(c.dir, "progress", Progress{Busy: true, Done: c.done, Size: c.size})
	}
	return len(b), nil
}

// Fetch downloads the index and, unless name is "index", the package in it; or,
// for "system", what there is to know about a new version of the router. It trusts
// nothing it gets, and nothing here is trusted: see Accept.
func Fetch(name, cache, run string) (err error) {
	write(run, "progress", Progress{Busy: true})
	defer func() {
		if err != nil {
			write(run, "progress", Progress{Error: err.Error()})
		}
	}()
	if name == System {
		return fetchSystem(cache)
	}
	url, err := base()
	if err != nil {
		return err
	}
	data, err := get(url+"/index.json", 1<<20)
	if errors.Is(err, ErrNotPublished) {
		return errors.New("the update server offers no packages for this router yet")
	}
	if err != nil {
		return err
	}
	sig, err := get(url+"/index.json.sig", 64<<10)
	if err != nil {
		return err
	}
	trust, err := keys.Load()
	if err != nil {
		return err
	}
	i, err := Verify(trust, data, sig)
	if err != nil {
		return err
	}
	for f, b := range map[string][]byte{"index.json": data, "index.json.sig": sig} {
		if err := os.WriteFile(filepath.Join(cache, f), b, 0o644); err != nil {
			return err
		}
	}
	if name == "index" {
		return nil
	}
	e := i.Find(name)
	if e == nil {
		return fmt.Errorf("%s is not offered for this kind of processor", name)
	}
	if Present(name, e.Version) {
		return nil
	}
	c := http.Client{Timeout: time.Hour}
	r, err := c.Get(url + "/" + e.File)
	if err != nil {
		return err
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK {
		return fmt.Errorf("the update server answered: %s", r.Status)
	}
	f, err := os.Create(filepath.Join(cache, "image"))
	if err != nil {
		return err
	}
	defer f.Close()
	sum, n := sha256.New(), &counter{dir: run, size: e.Size}
	if _, err := io.Copy(io.MultiWriter(f, sum, n), io.LimitReader(r.Body, e.Size+1)); err != nil {
		return err
	}
	if n.done != e.Size || hex.EncodeToString(sum.Sum(nil)) != e.SHA256 {
		return errors.New("the download is damaged")
	}
	return nil
}

// ---- checking and storing, as root

// Accept checks and stores what Fetch left behind.
func Accept(name string) error {
	cache := fetchCache + name
	if name == System {
		return acceptSystem(cache, systemDir, keys.Refresh)
	}
	defer os.Remove(filepath.Join(cache, "image")) // ours is a copy
	data, err := os.ReadFile(filepath.Join(cache, "index.json"))
	if err != nil {
		return err
	}
	sig, err := os.ReadFile(filepath.Join(cache, "index.json.sig"))
	if err != nil {
		return err
	}
	trust, err := keys.Load()
	if err != nil {
		return err
	}
	i, err := Verify(trust, data, sig)
	if err != nil {
		return err
	}
	// Or someone could hide updates and warnings by repeating an old list.
	if old := Cached(); old != nil && i.Date.Before(old.Date) {
		return errors.New("the update server sent an older list of packages than before")
	}
	if err := os.MkdirAll(Dir, 0o755); err != nil {
		return err
	}
	tmp := filepath.Join(Dir, ".index.json")
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, filepath.Join(Dir, "index.json")); err != nil || name == "index" {
		return err
	}
	e := i.Find(name)
	if e == nil || Find(name) == nil {
		return fmt.Errorf("%s is not offered", name)
	}
	if Present(name, e.Version) {
		return nil
	}
	f, err := os.Open(filepath.Join(cache, "image"))
	if err != nil {
		return err
	}
	defer f.Close()
	if err := put(name, io.LimitReader(f, maxSize)); err != nil {
		return err
	}
	got, err := accept(name)
	if err == nil && got != e.Version {
		err = fmt.Errorf("the download holds version %s instead of %s", got, e.Version)
	}
	return err
}

// Done records how a download ended.
func Done(name string, ok bool) {
	p := Progress{}
	if !ok {
		p.Error = Current(name).Error
		if p.Error == "" {
			p.Error = readProgress(filepath.Join(fetchRun+name, "progress")).Error
		}
		if p.Error == "" {
			unit := "thermo-package-fetch@" + name
			if name == SystemInstall {
				unit = "thermo-system-install"
			}
			p.Error = "this did not work, see: journalctl -u " + unit
		}
	}
	Report(name, p)
}

// stage is where an image waits until it has been checked.
func stage(name string) string { return filepath.Join(Dir, ".new", name, name+".raw") }

// Add takes an image from a file, for routers without internet.
func Add(name, file string) (version string, err error) {
	f, err := os.Open(file)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if err := put(name, io.LimitReader(f, maxSize)); err != nil {
		return "", err
	}
	return accept(name)
}

func put(name string, r io.Reader) error {
	os.RemoveAll(filepath.Dir(stage(name)))
	if err := os.MkdirAll(filepath.Dir(stage(name)), 0o755); err != nil {
		return err
	}
	f, err := os.Create(stage(name))
	if err != nil {
		return err
	}
	_, err = io.Copy(f, r)
	if err == nil {
		err = f.Sync()
	}
	return errors.Join(err, f.Close())
}

// Start runs a unit and waits for it. Tests replace it.
var Start func(unit string) error

// accept has systemd check the signature, and every byte, in a service without
// any rights. It is the same check as each time the package starts.
func accept(name string) (version string, err error) {
	defer os.RemoveAll(filepath.Dir(stage(name)))
	release := filepath.Join(RunDir, name+".release") // what the check prints
	if err := os.MkdirAll(RunDir, 0o755); err != nil {
		return "", err
	}
	if err := Start("thermo-package-check@" + name + ".service"); err != nil {
		return "", fmt.Errorf("%s is refused: it is damaged, or not signed with our keys", name)
	}
	b, err := os.ReadFile(release)
	if err != nil {
		return "", err
	}
	version = releaseVersion(b)
	if !Version.MatchString(version) {
		return "", errors.New("the package does not name its version")
	}
	dir := filepath.Dir(Image(name, version))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	if err := os.Rename(stage(name), Image(name, version)); err != nil {
		return "", err
	}
	return version, nil
}

func releaseVersion(b []byte) string {
	s := bufio.NewScanner(bytes.NewReader(b))
	for s.Scan() {
		if v, ok := strings.CutPrefix(s.Text(), "PACKAGE_VERSION="); ok {
			return v
		}
	}
	return ""
}

// Check runs inside the checking service, where systemd has put the package
// over /usr, for this process only. Reading everything makes the kernel verify everything.
func Check(name string, out io.Writer) error {
	root := filepath.Join("/usr/lib/thermopylae-packages", name)
	files := 0
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		defer f.Close()
		files++
		_, err = io.Copy(io.Discard, f)
		return err
	})
	if err != nil {
		return err
	}
	if files == 0 {
		return errors.New("the package is empty")
	}
	b, err := os.ReadFile("/usr/lib/extension-release.d/extension-release." + name)
	if err != nil {
		return err
	}
	_, err = out.Write(b)
	return err
}

// Prune deletes versions that neither keep names nor are the newest.
func Prune(name string, keep ...string) {
	for i, v := range Versions(name) {
		if i > 0 && !slices.Contains(keep, v) {
			os.RemoveAll(filepath.Dir(Image(name, v)))
		}
	}
}
