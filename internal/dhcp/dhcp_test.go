package dhcp

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const head = "address,hwaddr,client_id,valid_lifetime,expire,subnet_id,fqdn_fwd,fqdn_rev,hostname,state,user_context,pool_id\n"

var now = time.Unix(1_800_000_000, 0)

func row(ip, mac string, end int) string {
	return fmt.Sprintf("%s,02:00:00:00:00:%s,,3600,%d,10,0,0,a&#x2cb,0,,0\n", ip, mac, now.Unix()+int64(end))
}

func base(pool string, held ...string) []byte {
	r := []map[string]string{}
	for i := 0; i < len(held); i += 2 {
		r = append(r, map[string]string{"hw-address": "02:00:00:00:00:" + held[i], "ip-address": held[i+1]})
	}
	b, _ := json.Marshal(map[string]any{"Dhcp4": map[string]any{"subnet4": []any{map[string]any{
		"id": 10, "subnet": "10.0.10.0/24", "pools": []any{map[string]string{"pool": pool}}, "reservations": r}}}})
	return b
}

func held(t *testing.T, b []byte) string {
	var c struct {
		Dhcp4 struct {
			Subnet4 []struct {
				ID           int
				Reservations []struct {
					MAC string `json:"hw-address"`
					IP  string `json:"ip-address"`
				}
			}
		}
	}
	if err := json.Unmarshal(b, &c); err != nil || c.Dhcp4.Subnet4[0].ID != 10 {
		t.Fatal(err, string(b))
	}
	out := []string{}
	for _, r := range c.Dhcp4.Subnet4[0].Reservations {
		out = append(out, r.MAC[15:]+"="+r.IP)
	}
	return strings.Join(out, " ")
}

func TestPrepare(t *testing.T) {
	leases := head + row("10.0.10.100", "0a", 900) + row("10.0.10.101", "0b", 900) + row("10.0.10.102", "0c", -5) + row("192.168.1.9", "0d", 900)
	for _, x := range []struct {
		name, pool, text string
		held             []string
		want             string
	}{
		{"nothing changed", "10.0.10.100 - 10.0.10.200", leases, nil, ""},
		{"a fixed address moves its device by itself", "10.0.10.100 - 10.0.10.200", leases, []string{"0a", "10.0.10.50"}, "0a=10.0.10.50"},
		{"another range", "10.0.10.200 - 10.0.10.210", leases, nil, "0a=10.0.10.200 0b=10.0.10.201"},
		{"another range with one address held already", "10.0.10.200 - 10.0.10.210", leases, []string{"0a", "10.0.10.200"}, "0a=10.0.10.200 0b=10.0.10.201"},
		{"a range that is too small", "10.0.10.200 - 10.0.10.200", leases, nil, "0a=10.0.10.200"},
		{"an address that is now held for another device", "10.0.10.100 - 10.0.10.200", leases, []string{"0c", "10.0.10.100"}, "0c=10.0.10.100 0a=10.0.10.102"},
		{"moved already, with the old record still there", "10.0.10.200 - 10.0.10.210", leases + row("10.0.10.205", "0a", 900), nil, "0b=10.0.10.200"},
		{"ended by the server", "10.0.10.200 - 10.0.10.210", leases + strings.Replace(row("10.0.10.100", "0a", 0), ",3600,", ",0,", 1) + strings.Replace(row("10.0.10.101", "0b", 900), ",0,,0\n", ",1,,0\n", 1), nil, ""},
	} {
		b, _, err := prepare(base(x.pool, x.held...), Current(now, "", x.text))
		if err != nil {
			t.Fatal(err)
		}
		if got := held(t, b); got != x.want {
			t.Errorf("%s: got %q, want %q", x.name, got, x.want)
		}
	}
	if _, _, err := prepare([]byte("{"), nil); err == nil {
		t.Error("no error for a damaged file")
	}
}

func TestForget(t *testing.T) {
	text := head + row("10.0.10.100", "0a", 900) + row("10.0.10.101", "0b", 3600+900) + row("10.0.10.102", "0c", 900)
	leases := Current(now, text)
	w := Wish{At: now, Addresses: []netip.Addr{netip.MustParseAddr("10.0.10.100"), netip.MustParseAddr("10.0.10.101")}}
	// 0b came after the wish, so it stays.
	stay, records := forget(leases, strings.Split(strings.TrimSpace(head), ","), w)
	if len(stay) != 2 || strings.Count(records, "\n") != 1 || !strings.HasPrefix(records, "10.0.10.100,") {
		t.Fatal(stay, records)
	}
	if want := fmt.Sprint(leases[0].Start.Unix()); !strings.Contains(records, ",0,"+want+",") {
		t.Errorf("%s ends later than it began, %s", records, want) // the list of devices goes by the end
	}
	if again := Current(now, text+records); len(again) != 2 || again[0].MAC != "02:00:00:00:00:0b" {
		t.Error(again)
	}
	if l := Current(now, text+"10.0.10.103,02:00"); len(l) != 3 {
		t.Error("a line that is still being written", l)
	}
}

func FuzzLeases(f *testing.F) {
	f.Add(head + row("10.0.10.100", "0a", 900))
	f.Fuzz(func(t *testing.T, text string) {
		l := Current(now, text)
		forget(l, strings.Split(strings.TrimSpace(head), ","), Wish{At: now})
		prepare(base("10.0.10.200 - 10.0.10.210"), l)
	})
}

func TestRepair(t *testing.T) {
	good, zeros := row("10.0.10.100", "0a", 900), strings.Repeat("\x00", 4096)
	old := strings.Join(columns[:9], ",") + "\n"
	for _, x := range []struct{ name, text, want string }{
		{"empty", "", ""},
		{"good", head + good, head + good},
		{"an older version of Kea", old, old},
		{"a newer one", strings.TrimSpace(head) + ",more\n", strings.TrimSpace(head) + ",more\n"},
		{"an empty line first", "\n" + head + good, "\n" + head + good},
		{"damaged records are for Kea", head + zeros + "\n" + good + "10.0", head + zeros + "\n" + good + "10.0"},
		{"zeros", zeros, head},
		{"zeros, then records", zeros + "\n" + head + good, head + good},
		{"a cut first line", head[:40], head},
		{"a first line cut in a later column", head[:85], head},
		{"no first line", good + "junk\n10.0.10.7,02\n", head + good},
		{"other columns", "address,foo,bar\n", head},
	} {
		got, damaged := repair(x.text)
		if got != x.want || damaged != (x.text != x.want) {
			t.Errorf("%s: %v %.200q", x.name, damaged, got)
		}
	}
	f := filepath.Join(t.TempDir(), "leases")
	for _, end := range []string{"", ".2"} {
		if err := os.WriteFile(f+end, []byte(zeros), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := repairFiles(f); err != nil {
		t.Fatal(err)
	}
	for end, want := range map[string]string{"": head, ".2": head, ".bad": zeros, ".2.bad": zeros} {
		if b, err := os.ReadFile(f + end); string(b) != want {
			t.Errorf("%s: %v %.100q", end, err, b)
		}
	}
	if _, err := os.Stat(f + ".1"); err == nil {
		t.Error("a file that was not there")
	}
}
