package packages

import (
	"bytes"
	"crypto/sha256"
	"debug/pe"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/keys"
)

// The router's own system is updated by systemd-sysupdate, which downloads,
// checks and writes a version into the slot that does not run. What is here asks
// the update server whether there is one, and what is new in it, and starts it.

const (
	System        = "system"         // asks; runs like the download of a package
	SystemInstall = "system-install" // installs; see thermo-system-install.service

	systemDir = "/var/lib/thermopylae/update" // available.json
	bootFiles = "/boot/EFI/Linux"
	maxNotes  = 64 << 10

	sysupdateBin = "/usr/libexec/thermopylae/sysupdate" // gpg2, see there
)

// Available is the version on the update server, as last seen.
type Available struct {
	Version string `json:"version"`
	Notes   string `json:"notes"` // what is new, see Changelog; may be empty
}

// LastAvailable returns what the last check found, and when that was.
func LastAvailable() (a Available, checked time.Time) {
	f := filepath.Join(systemDir, "available.json")
	b, err := os.ReadFile(f)
	if err != nil || json.Unmarshal(b, &a) != nil {
		return Available{}, checked
	}
	if i, err := os.Stat(f); err == nil {
		checked = i.ModTime()
	}
	return a, checked
}

func systemURL() (string, error) {
	url, err := base()
	if err != nil {
		return "", errors.New("this edition is not updated from here")
	}
	arch := map[string]string{"amd64": "x86-64", "arm64": "arm64"}[runtime.GOARCH] // as systemd says it
	return strings.TrimSuffix(url, "packages") + arch, nil
}

var bootFile = regexp.MustCompile(`^thermopylae-os_([0-9][0-9A-Za-z.]{0,30})\.efi$`)

// newest finds the newest version in a list of files, and the checksum of its
// notes if it has any.
func newest(manifest []byte) (version, notes string, err error) {
	sums := map[string]string{}
	for _, l := range strings.Split(string(manifest), "\n") {
		sum, file, ok := strings.Cut(l, " ")
		if !ok || len(sum) != 64 {
			continue
		}
		file = strings.TrimLeft(file, " *")
		sums[file] = sum
		if m := bootFile.FindStringSubmatch(file); m != nil && (version == "" || Compare(m[1], version) > 0) {
			version = m[1]
		}
	}
	if version == "" {
		return "", "", errors.New("the update server offers no version")
	}
	return version, sums[notesFile(version)], nil
}

func notesFile(version string) string { return "thermopylae-os_" + version + ".txt" }

// keysURL is the chain of keys, one per channel. See internal/keys.
func keysURL(system string) string { return system[:strings.LastIndex(system, "/")+1] + "keys.json" }

// fetchSystem downloads the list of files, its signature, the notes, and the
// chain of keys.
func fetchSystem(cache string) error {
	url, err := systemURL()
	if err != nil {
		return err
	}
	files := map[string][]byte{}
	// Optional: until the first statement about keys, none is published.
	if files["keys.json"], err = get(keysURL(url), 4<<20); err != nil && !errors.Is(err, ErrNotPublished) {
		return err
	}
	for _, f := range []string{"SHA256SUMS", "SHA256SUMS.gpg"} {
		if files[f], err = get(url+"/"+f, 1<<20); errors.Is(err, ErrNotPublished) {
			return errors.New("the update server offers no version for this router yet")
		} else if err != nil {
			return err
		}
	}
	version, sum, err := newest(files["SHA256SUMS"])
	if err != nil {
		return err
	}
	files["notes"] = nil
	if sum != "" {
		if files["notes"], err = get(url+"/"+notesFile(version), maxNotes); err != nil {
			return err
		}
	}
	for f, b := range files {
		if err := os.WriteFile(filepath.Join(cache, f), b, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// acceptSystem checks what fetchSystem left in cache, and remembers it in dir.
// First it follows the chain of keys as far as it goes.
func acceptSystem(cache, dir string, refresh func(chain []byte) (*keys.Trust, error)) error {
	// Read once: the download's user cannot change them between check and use.
	files := map[string][]byte{}
	chain, _ := os.ReadFile(filepath.Join(cache, "keys.json"))
	trust, err := refresh(chain)
	if err != nil {
		return err
	}
	for _, f := range []string{"SHA256SUMS", "SHA256SUMS.gpg", "notes"} {
		if files[f], err = os.ReadFile(filepath.Join(cache, f)); err != nil {
			return err
		}
	}
	a := Available{}
	version, sum, err := newest(files["SHA256SUMS"])
	if err != nil {
		return err
	}
	if err := trust.VerifyManifest(files["SHA256SUMS"], files["SHA256SUMS.gpg"]); err != nil {
		return fmt.Errorf("version %s on the update server is refused: %w", version, err)
	}
	a.Version = version
	if sum != "" {
		if got := sha256.Sum256(files["notes"]); hex.EncodeToString(got[:]) != sum {
			return errors.New("the notes about the new version are damaged")
		}
		a.Notes = strings.TrimSpace(string(files["notes"]))
	}
	b, err := json.Marshal(a)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp := filepath.Join(dir, ".available.json")
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, "available.json"))
}

// InstallSystem runs systemd-sysupdate, which checks the signature and every
// file again, and passes its progress on.
func InstallSystem(running string) (err error) {
	defer func() {
		if err != nil {
			Report(SystemInstall, Progress{Busy: true, Error: err.Error()})
		}
	}()
	a, _ := LastAvailable()
	if !Version.MatchString(a.Version) {
		return errors.New("no version is known, please look for updates first")
	}
	Report(SystemInstall, Progress{Busy: true})
	t, err := os.MkdirTemp("", "install")
	if err != nil {
		return err
	}
	defer os.RemoveAll(t)
	socket := filepath.Join(t, "notify")
	l, err := net.ListenPacket("unixgram", socket)
	if err != nil {
		return err
	}
	defer l.Close()
	go func() {
		b := make([]byte, 4096)
		for {
			n, _, err := l.ReadFrom(b)
			if err != nil {
				return
			}
			if p := percent(b[:n]); p >= 0 {
				Report(SystemInstall, Progress{Busy: true, Done: int64(p), Size: 100})
			}
		}
	}()
	TidySystem(running)
	c := exec.Command("/usr/lib/systemd/systemd-sysupdate", "update", a.Version)
	// Its own gpg2 first: the one that does not mind a router's clock that is behind.
	c.Env = append(os.Environ(), "NOTIFY_SOCKET="+socket, "PATH="+sysupdateBin+":/usr/bin:/usr/sbin")
	c.Stdout, c.Stderr = os.Stdout, os.Stderr
	if err := c.Run(); err != nil {
		return errors.New("the installation failed, and nothing has changed. Details: journalctl -u thermo-system-install")
	}
	if ready, _ := SystemSlots(""); Compare(ready, a.Version) != 0 {
		return fmt.Errorf("version %s was not installed. Details: journalctl -u thermo-system-install", a.Version)
	}
	// Otherwise the last file would only be on the disk half a minute later, and
	// somebody who is told "installed" may pull the plug right away.
	syscall.Sync()
	return nil
}

// TidySystem clears away what an installation left behind that a power cut
// interrupted: systemd-sysupdate would install nothing while it is there.
func TidySystem(running string) {
	dropCut(bootFiles, running)
	c := exec.Command("/usr/lib/systemd/systemd-sysupdate", "vacuum")
	c.Stdout, c.Stderr = os.Stdout, os.Stderr
	if err := c.Run(); err != nil {
		log.Printf("clearing away unfinished updates: %v", err)
	}
}

// dropCut removes the boot files of newer versions that were not written to
// their end. The boot loader leaves them out, so the version would be ready
// for ever and never start.
func dropCut(dir, running string) {
	es, _ := os.ReadDir(dir)
	for _, e := range es {
		m := bootEntry.FindStringSubmatch(e.Name())
		if m == nil || Compare(m[1], running) <= 0 {
			continue
		}
		f := filepath.Join(dir, e.Name())
		if err := whole(f); err != nil {
			log.Printf("version %s was not written completely, it is removed: %v", m[1], err)
			if err := os.Remove(f); err != nil {
				log.Print(err)
			}
		}
	}
}

// whole tells whether an EFI program has everything its header promises. An
// error of the disk is not one of the file, so that is not told.
func whole(file string) error {
	r, err := os.Open(file)
	if err != nil {
		return nil
	}
	defer r.Close()
	i, err := r.Stat()
	if err != nil {
		return nil
	}
	p, err := pe.NewFile(r)
	if _, broken := errors.AsType[*os.PathError](err); broken {
		return nil
	}
	if err != nil {
		return err
	}
	end := int64(0)
	for _, s := range p.Sections {
		end = max(end, int64(s.Offset)+int64(s.Size))
	}
	h, ok := p.OptionalHeader.(*pe.OptionalHeader64)
	if !ok || len(p.Sections) == 0 {
		return errors.New("it is no EFI program")
	}
	// The signature stands behind the sections, and its address is one in the file.
	c := h.DataDirectory[pe.IMAGE_DIRECTORY_ENTRY_SECURITY]
	end = max(end, int64(c.VirtualAddress)+int64(c.Size))
	if i.Size() < end {
		return fmt.Errorf("%d of %d bytes", i.Size(), end)
	}
	return nil
}

// percent reads the progress out of a message of systemd-sysupdate, or -1.
func percent(msg []byte) int {
	for _, l := range bytes.Split(msg, []byte("\n")) {
		if v, ok := bytes.CutPrefix(l, []byte("X_SYSUPDATE_PROGRESS=")); ok {
			if n, err := strconv.Atoi(string(v)); err == nil && n >= 0 && n <= 100 {
				return n
			}
		}
	}
	return -1
}

// SystemSlots looks at the versions that the boot loader knows. Of those newer
// than the running one, ready is the one that starts next, and failed the one
// that used up its three tries.
func SystemSlots(running string) (ready, failed string) {
	es, _ := os.ReadDir(bootFiles)
	var names []string
	for _, e := range es {
		names = append(names, e.Name())
	}
	return slots(names, running)
}

var bootEntry = regexp.MustCompile(`^thermopylae-os_([0-9][0-9A-Za-z.]{0,30}?)(?:\+(\d+)(?:-\d+)?)?\.efi$`)

func slots(names []string, running string) (ready, failed string) {
	for _, n := range names {
		m := bootEntry.FindStringSubmatch(n)
		if m == nil || Compare(m[1], running) <= 0 {
			continue
		}
		to := &ready
		if m[2] != "" && strings.Trim(m[2], "0") == "" {
			to = &failed
		}
		if *to == "" || Compare(m[1], *to) > 0 {
			*to = m[1]
		}
	}
	return ready, failed
}
