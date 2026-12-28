package netd

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/alerts"
	"github.com/comfuzio/thermopylae-os/internal/compile"
	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/rpc"
)

// An emergency closes the router at once for everybody except one device. It
// lasts until somebody ends it, also through a restart.

// Emergency is one that goes on.
type Emergency struct {
	Since time.Time  `json:"since"`
	Keeps netip.Addr `json:"keeps,omitzero"` // the administrator; missing: only the console
	keep  compile.Keep
}

type storedEmergency struct {
	Since time.Time    `json:"since"`
	Keeps netip.Addr   `json:"keeps,omitzero"`
	Keep  compile.Keep `json:"keep"`
}

// EmergencyWish starts one, or ends it.
type EmergencyWish struct {
	On bool `json:"on"`
	// Address is the administrator's. Without one, Console must be set: then
	// nobody can reach the router over the network.
	Address string `json:"address,omitempty"`
	Console bool   `json:"console,omitempty"`
}

func (d *Daemon) emergencyFile() string { return filepath.Join(d.Store.Dir, "emergency.json") }

// resumeEmergency closes the router again after a restart, before anything else.
func (d *Daemon) resumeEmergency() {
	b, err := os.ReadFile(d.emergencyFile())
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	var s storedEmergency
	if err == nil {
		err = json.Unmarshal(b, &s)
	}
	if err != nil {
		// Closed for everybody is safer than open; the console can end it.
		log.Printf("emergency: %v: only the console is left", err)
		s = storedEmergency{Since: time.Now().UTC()}
	}
	if err := nft(compile.Emergency(s.Keep)); err != nil {
		log.Printf("emergency: %v", err)
		return
	}
	d.emergency = &Emergency{Since: s.Since, Keeps: s.Keeps, keep: s.Keep}
}

// Emergency starts or ends one.
func (d *Daemon) Emergency(w EmergencyWish) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !w.On {
		return d.endEmergency()
	}
	if d.cfg == nil {
		return &rpc.Error{Text: "the router has no configuration yet, and is closed", Code: 409}
	}
	s := storedEmergency{Since: time.Now().UTC().Truncate(time.Second)}
	if w.Address != "" {
		a, err := netip.ParseAddr(w.Address)
		if err != nil {
			return &rpc.Error{Text: fmt.Sprintf("%q is not an address", w.Address), Code: 400}
		}
		s.Keeps = a.WithZone("").Unmap()
		if s.Keep, err = d.keeping(s.Keeps); err != nil {
			return err
		}
	} else if !w.Console {
		return &rpc.Error{Text: "say which address stays connected, or that only the console should be left", Code: 400}
	}
	if d.emergency != nil {
		s.Since = d.emergency.Since
	}
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	// The rules first: from here on nothing gets through any more.
	if err := nft(compile.Emergency(s.Keep)); err != nil {
		return err
	}
	fresh := d.emergency == nil
	d.emergency = &Emergency{Since: s.Since, Keeps: s.Keeps, keep: s.Keep}
	d.fastPath(d.cfg) // connections there do not meet the rules
	d.endOthers(s.Keep)
	if _, err := writeFileMode(d.emergencyFile(), b, 0o600); err != nil {
		log.Printf("emergency: it will not last through a restart: %v", err)
	}
	if fresh {
		who := "only the console is left"
		if s.Keeps.IsValid() {
			who = fmt.Sprintf("only %s stays connected", s.Keeps)
		}
		log.Printf("emergency: %s", who)
		d.news.alert("warning", alerts.Emergency, "", "Emergency: every connection was cut, %s", who)
	}
	return nil
}

func (d *Daemon) endEmergency() error {
	if d.emergency == nil {
		return nil
	}
	if err := os.Remove(d.emergencyFile()); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err // or it would come back with the next restart
	}
	if err := nft(compile.NoEmergency); err != nil {
		return err
	}
	d.emergency = nil
	if d.cfg != nil {
		d.fastPath(d.cfg)
	}
	log.Print("emergency: over")
	d.news.alert("info", alerts.Emergency, "", "The emergency is over, the router works as configured again")
	return nil
}

// keeping finds out how an address reaches the router.
func (d *Daemon) keeping(a netip.Addr) (k compile.Keep, err error) {
	out, err := run("", "ip", "-j", "route", "get", a.String())
	var r []struct {
		Dev string `json:"dev"`
	}
	if err == nil {
		err = json.Unmarshal(out, &r)
	}
	if err != nil || len(r) == 0 {
		return k, &rpc.Error{Text: fmt.Sprintf("the router does not know the way to %s", a), Code: 422}
	}
	k = compile.Keep{Dev: r[0].Dev, Addresses: []netip.Addr{a}}
	if slices.ContainsFunc(d.cfg.Networks, func(n config.Network) bool { return n.Management && n.Dev() == k.Dev }) {
		k.MAC, k.Addresses = neighbour(k.Dev, a)
		return k, nil
	}
	for _, s := range d.cfg.Servers() {
		if s.Dev() == k.Dev {
			k.Port = s.Port
			for _, p := range s.Peers {
				if six := s.Address6(p.Address); a == p.Address || a == six {
					k.Addresses = []netip.Addr{p.Address, six}
				}
			}
			return k, nil
		}
	}
	if compile.Manages(d.cfg, k.Dev) {
		return k, nil // the VPN's own connections are the router's
	}
	return k, &rpc.Error{Text: fmt.Sprintf("%s may not manage this router, so it cannot be the one that stays connected", a), Code: 422}
}

// neighbour returns the hardware address of a device, and all its addresses.
func neighbour(dev string, a netip.Addr) (string, []netip.Addr) {
	out, err := run("", "ip", "-j", "neigh", "show", "dev", dev)
	var l []struct {
		IP  string `json:"dst"`
		MAC string `json:"lladdr"`
	}
	if err != nil || json.Unmarshal(out, &l) != nil {
		return "", []netip.Addr{a}
	}
	mac := ""
	for _, n := range l {
		if n.IP == a.String() {
			mac = n.MAC
		}
	}
	all := []netip.Addr{a}
	for _, n := range l {
		if ip, err := netip.ParseAddr(n.IP); err == nil && mac != "" && n.MAC == mac && ip != a {
			all = append(all, ip)
		}
	}
	return mac, all
}

// endOthers forgets every connection except those of the administrator and the
// router's own. They get no further anyway; this way they do not go on later.
func (d *Daemon) endOthers(k compile.Keep) {
	own := map[netip.Addr]bool{}
	if out, err := run("", "ip", "-j", "addr"); err == nil {
		var l []struct {
			Info []struct {
				Local string `json:"local"`
			} `json:"addr_info"`
		}
		json.Unmarshal(out, &l)
		for _, x := range l {
			for _, i := range x.Info {
				if a, err := netip.ParseAddr(i.Local); err == nil {
					own[a] = true
				}
			}
		}
	}
	all := connections()
	if err := endConnections(others(all, own, k)); err != nil {
		log.Printf("emergency: %v", err)
	}
}

func others(all []tracked, own map[netip.Addr]bool, k compile.Keep) []tracked {
	return slices.DeleteFunc(slices.Clone(all), func(x tracked) bool {
		return own[x.From] || own[x.To] && slices.Contains(k.Addresses, x.From) ||
			k.Port > 0 && x.Protocol == "udp" && own[x.To] && x.Port == k.Port
	})
}
