package guard

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// SystemClock reads /proc. /proc/uptime counts CLOCK_BOOTTIME, which wall-clock
// changes (NTP, a wrong RTC, an admin) do not move.
type SystemClock struct{}

func (SystemClock) Uptime() (time.Duration, error) {
	raw, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0, err
	}
	f := strings.Fields(string(raw))
	if len(f) == 0 {
		return 0, fmt.Errorf("/proc/uptime: unexpected %q", raw)
	}
	s, err := strconv.ParseFloat(f[0], 64)
	if err != nil {
		return 0, err
	}
	return time.Duration(s * float64(time.Second)), nil
}

func (SystemClock) BootID() (string, error) {
	raw, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	return strings.TrimSpace(string(raw)), err
}

// NftApplier loads a generation's ruleset.nft with nft. nftables swaps a
// ruleset file atomically, so a failed load leaves the previous rules in place.
//
// Links, addresses and routes belong to thermo-netd, which does not exist yet.
// Until it does, reverting restores the firewall only.
type NftApplier struct {
	Nft           string // path to nft; "nft" if empty
	RescueRuleset string // e.g. /usr/share/thermopylae/boot.nft
}

func (a NftApplier) Apply(dir string) error {
	return a.load(filepath.Join(dir, "ruleset.nft"))
}

func (a NftApplier) Rescue() error {
	if a.RescueRuleset == "" {
		return fmt.Errorf("no rescue ruleset configured")
	}
	return a.load(a.RescueRuleset)
}

func (a NftApplier) load(file string) error {
	nft := a.Nft
	if nft == "" {
		nft = "nft"
	}
	out, err := exec.Command(nft, "-f", file).CombinedOutput()
	if err != nil {
		return fmt.Errorf("nft -f %s: %v: %s", file, err, strings.TrimSpace(string(out)))
	}
	return nil
}
