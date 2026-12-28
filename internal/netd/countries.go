package netd

// Countries: which may reach what is open, and which your networks cannot
// reach. The rules are in compile.CountryTable, the data in package countries.

import (
	"encoding/json"
	"fmt"
	"log"
	"net/netip"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/compile"
	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/countries"
	"github.com/comfuzio/thermopylae-os/internal/rpc"
)

// CountriesStatus is what the rules about countries do.
type CountriesStatus struct {
	Data       CountryData           `json:"data"`
	Continents []countries.Continent `json:"continents"`
	Rules      []CountryRuleStatus   `json:"rules"`
	// Refused are the last ones, of the last hour, latest first.
	Refused []CountryRefusal `json:"refused"`
}

type CountryData struct {
	countries.Result
	Ready     bool `json:"ready"`     // there is data
	Countries int  `json:"countries"` // that it knows
}

type CountryRuleStatus struct {
	compile.CountryRule
	Refused int64 `json:"refused"` // connections since the rules were last loaded
}

type CountryRefusal struct {
	Time     time.Time  `json:"time"`
	Address  netip.Addr `json:"address"` // on the internet
	Country  string     `json:"country,omitempty"`
	Device   netip.Addr `json:"device,omitzero"` // of yours that wanted to go there; missing: it came in
	Protocol string     `json:"protocol"`
	Port     int        `json:"port"`
}

// whereabouts tells in which country an address is, until done is called.
func whereabouts() (where func(netip.Addr) string, done func()) {
	data, err := countries.Open(countries.Dir)
	if err != nil {
		return func(netip.Addr) string { return "" }, func() {}
	}
	return data.Country, data.Close
}

// ranges reads the addresses of some countries. Without data there are none.
func ranges(codes []string) (v4, v6 []countries.Range) {
	data, err := countries.Open(countries.Dir)
	if err != nil {
		if !os.IsNotExist(err) {
			log.Print(err)
		}
		return nil, nil
	}
	defer data.Close()
	if v4, v6, err = data.Ranges(codes); err != nil {
		log.Print(err)
	}
	return v4, v6
}

// countryState changes with the data.
func countryState() string {
	i, err := os.Stat(countries.Dir + "/countries.data")
	if err != nil {
		return ""
	}
	return fmt.Sprint(i.ModTime().UnixNano())
}

// byCountry loads the rules, if they or the data changed: with many countries
// that takes a second. The caller holds the lock.
func (d *Daemon) byCountry(c *config.Config) error {
	// Without the ranges, the text is small.
	none := func([]string) (v4, v6 []countries.Range) { return nil, nil }
	key := compile.CountryTable(c, none) + countryState()
	if key == d.abroad {
		return nil
	}
	if err := nft(compile.CountryTable(c, ranges)); err != nil {
		return fmt.Errorf("countries: %w", err)
	}
	d.abroad = key
	return nil
}

// refreshCountries takes in new data. The caller holds the lock.
func (d *Daemon) refreshCountries() {
	if err := d.byCountry(d.cfg); err != nil {
		log.Print(err)
	}
}

// countriesFit refuses a choice of countries that would fill the memory. A range
// takes about 700 bytes of the kernel; a twentieth of the memory may go there.
func countriesFit(c *config.Config) error {
	room, n := memoryMB("MemTotal")<<20/20/700, 0
	seen := map[string]bool{}
	for _, r := range compile.CountryRules(c) {
		if key := strings.Join(r.Codes, " "); !seen[key] {
			seen[key] = true
			v4, v6 := ranges(r.Codes)
			n += len(v4) + len(v6)
		}
	}
	if n > room {
		return fmt.Errorf("countries: your choice has %d ranges of addresses, and the memory of this router has room for %d. Choose fewer countries, or the same ones in more places", n, room)
	}
	return nil
}

// wantCountries tells thermo-countries whether to download, and what must be in it.
func wantCountries(c *config.Config) error {
	text := ""
	if c.UsesCountries() {
		text = "fetch\n" + strings.Join(c.CountryCodes(), "\n") + "\n"
	}
	_, err := writeFile(countries.Wanted, []byte(text))
	if err == nil && text != "" && countryState() == "" {
		service("start", "thermo-countries.service")
	}
	return err
}

// UpdateCountries looks for new data now, also if no rule uses it.
func (d *Daemon) UpdateCountries() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.cfg == nil || !d.cfg.UsesCountries() {
		if _, err := writeFile(countries.Wanted, []byte("fetch\n")); err != nil {
			return err
		}
	}
	return service("start", "thermo-countries.service")
}

// Countries tells what the rules do.
func (d *Daemon) Countries() *CountriesStatus {
	d.mu.Lock()
	c := d.cfg
	d.mu.Unlock()
	s := &CountriesStatus{Continents: countries.Continents, Rules: []CountryRuleStatus{}, Refused: []CountryRefusal{}}
	s.Data.Result = countries.Last(countries.Dir)
	where := func(netip.Addr) string { return "" }
	if data, err := countries.Open(countries.Dir); err == nil {
		defer data.Close()
		n, _ := data.Count()
		s.Data.Ready, s.Data.Countries, where = true, len(n), data.Country
	}
	if c == nil {
		return s
	}
	rules := compile.CountryRules(c)
	if len(rules) == 0 {
		return s
	}
	out, err := run("", "nft", "-j", "list", "counters", "table", "inet", "thermopylae_countries")
	if err != nil {
		return s
	}
	count := counters(out)
	for i, r := range rules {
		s.Rules = append(s.Rules, CountryRuleStatus{r, count[r.Counter(i)]})
	}
	for _, set := range []string{compile.CountryIn, compile.CountryOut} {
		for _, f := range []string{"_4", "_6"} {
			if out, err := run("", "nft", "-j", "list", "set", "inet", "thermopylae_countries", set+f); err == nil {
				s.Refused = append(s.Refused, refusals(out, time.Now())...)
			}
		}
	}
	slices.SortFunc(s.Refused, func(a, b CountryRefusal) int { return b.Time.Compare(a.Time) })
	s.Refused = s.Refused[:min(len(s.Refused), 100)]
	for i := range s.Refused {
		s.Refused[i].Country = where(s.Refused[i].Address)
	}
	return s
}

// counters reads the packets of each counter.
func counters(b []byte) map[string]int64 {
	var l struct {
		All []struct {
			Counter struct {
				Name    string `json:"name"`
				Packets int64  `json:"packets"`
			} `json:"counter"`
		} `json:"nftables"`
	}
	json.Unmarshal(b, &l)
	out := map[string]int64{}
	for _, x := range l.All {
		out[x.Counter.Name] = x.Counter.Packets
	}
	return out
}

// refusals reads the elements of a set as nft writes it: when each was refused
// follows from how long it stays.
func refusals(b []byte, now time.Time) (out []CountryRefusal) {
	var l struct {
		All []struct {
			Set struct {
				Timeout int64 `json:"timeout"`
				Elem    []struct {
					Elem struct {
						Val struct {
							Concat []any `json:"concat"`
						} `json:"val"`
						Expires int64 `json:"expires"`
					} `json:"elem"`
				} `json:"elem"`
			} `json:"set"`
		} `json:"nftables"`
	}
	if err := json.Unmarshal(b, &l); err != nil {
		return nil
	}
	for _, x := range l.All {
		for _, e := range x.Set.Elem {
			v := e.Elem.Val.Concat
			if len(v) != 3 && len(v) != 4 {
				continue
			}
			r := CountryRefusal{Time: now.Add(-time.Duration(x.Set.Timeout-e.Elem.Expires) * time.Second).UTC().Truncate(time.Second)}
			address := func(v any) netip.Addr { a, _ := netip.ParseAddr(fmt.Sprint(v)); return a }
			if len(v) == 4 {
				r.Device, v = address(v[0]), v[1:]
			}
			port, _ := v[2].(float64)
			r.Address, r.Protocol, r.Port = address(v[0]), fmt.Sprint(v[1]), int(port)
			if r.Address.IsValid() {
				out = append(out, r)
			}
		}
	}
	return out
}

// CountryAnswer says where an address is, and which rules refuse it.
type CountryAnswer struct {
	Address netip.Addr            `json:"address"`
	Country string                `json:"country,omitempty"` // empty: in none, or not known
	Never   bool                  `json:"never"`             // the rules do not look at it
	Refused []compile.CountryRule `json:"refused"`           // by these
}

// Country looks an address up.
func (d *Daemon) Country(address string) (*CountryAnswer, error) {
	a, err := netip.ParseAddr(strings.TrimSpace(address))
	if err != nil || a.Zone() != "" {
		return nil, &rpc.Error{Text: fmt.Sprintf("%q is not an address, such as 198.51.100.7", address), Code: 422}
	}
	data, err := countries.Open(countries.Dir)
	if err != nil {
		return nil, &rpc.Error{Text: "the router has no data about countries yet", Code: 409}
	}
	defer data.Close()
	x := &CountryAnswer{Address: a.Unmap(), Refused: []compile.CountryRule{}}
	x.Country = data.Country(x.Address)
	d.mu.Lock()
	c := d.cfg
	d.mu.Unlock()
	if c == nil {
		return x, nil
	}
	x.Never = slices.ContainsFunc(compile.CountryAllow(c), func(p netip.Prefix) bool { return p.Contains(x.Address) })
	for _, r := range compile.CountryRules(c) {
		if !x.Never && r.Refuses(x.Country) {
			x.Refused = append(x.Refused, r)
		}
	}
	return x, nil
}
