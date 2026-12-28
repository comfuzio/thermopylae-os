package countries

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const small = `0.0.0.0,0.255.255.255,ZZ
1.0.0.0,1.0.0.255,AU
1.0.1.0,1.0.3.255,GR
1.0.4.0,1.0.4.255,DE
2.0.0.0,2.255.255.255,GR
"223.0.0.0","223.255.255.255","FR"
::,1fff:ffff:ffff:ffff:ffff:ffff:ffff:ffff,ZZ
2001:db8::,2001:db8:0:ffff:ffff:ffff:ffff:ffff,GR
2001:db8:1::,2001:db8:1:ffff:ffff:ffff:ffff:ffff,DE
`

func use(t *testing.T) (dir string) {
	dir = t.TempDir()
	w, i, s := Wanted, Import, Source
	Wanted, Import = filepath.Join(dir, "wanted"), filepath.Join(dir, "import")
	t.Cleanup(func() { Wanted, Import, Source = w, i, s })
	return dir
}

func TestContinents(t *testing.T) {
	seen, n := map[string]string{}, 0
	for _, c := range Continents {
		for _, x := range c.Codes {
			if c.Name == "eu" {
				if seen[x] != "europe" {
					t.Errorf("%s is in the EU, but in %q", x, seen[x])
				}
				continue
			}
			if seen[x] != "" || len(x) != 2 {
				t.Errorf("%s is in %s and %s", x, seen[x], c.Name)
			}
			seen[x] = c.Name
			n++
		}
	}
	if n != 250 { // 249 of ISO 3166, and Kosovo
		t.Errorf("%d countries", n)
	}
}

func TestData(t *testing.T) {
	dir := use(t)
	os.WriteFile(Import, []byte(small), 0o600)
	if err := Update(dir, time.Now()); err != nil {
		t.Fatal(err)
	}
	d, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	for a, want := range map[string]string{
		"0.0.0.1": "", "1.0.0.0": "AU", "1.0.0.255": "AU", "1.0.1.0": "GR", "1.0.4.9": "DE", "1.0.5.0": "", "2.7.7.7": "GR", "223.255.255.255": "FR", "224.0.0.1": "",
		"::1": "", "2001:db8::1": "GR", "2001:db8:1::1": "DE", "2001:db8:2::1": "", "::ffff:2.7.7.7": "GR", "ffff::1": "",
	} {
		if is := d.Country(netip.MustParseAddr(a)); is != want {
			t.Errorf("%s is in %q, not in %q", a, is, want)
		}
	}
	v4, v6, err := d.Ranges([]string{"GR", "AU", "DE"})
	if is := fmt.Sprint(v4, v6, err); is != "[1.0.0.0-1.0.4.255 2.0.0.0-2.255.255.255] [2001:db8::-2001:db8:1:ffff:ffff:ffff:ffff:ffff] <nil>" {
		t.Errorf("neighbours do not become one: %s", is)
	}
	var none *Data
	if a, b, err := none.Ranges([]string{"GR"}); a != nil || b != nil || err != nil || none.Country(netip.MustParseAddr("2.7.7.7")) != "" {
		t.Error("no data is not empty")
	}
}

// Damaged, empty and shrunken data each keep the old one.
func TestKeep(t *testing.T) {
	dir := use(t)
	os.WriteFile(Wanted, []byte("fetch\nFR\n"), 0o600)
	os.WriteFile(Import, []byte(small), 0o600)
	if err := Update(dir, time.Now()); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{
		"empty": "", "a web page": "<html><body>no</body></html>", "no country": "1.0.0.0,1.0.0.255,ZZ\n", "not in order": "2.0.0.0,2.0.0.255,FR\n1.0.0.0,1.0.0.255,FR\n",
		"over each other": "1.0.0.0,1.0.0.255,FR\n1.0.0.9,1.0.1.255,FR\n", "backwards": "2.0.0.9,2.0.0.0,FR\n", "both families": "1.0.0.0,::1,FR\n",
		"without FR": "1.0.0.0,1.0.0.255,GR\n", "broken off": "\x1f\x8b\x08\x00abc",
	} {
		os.WriteFile(Import, []byte(text), 0o600)
		if err := Update(dir, time.Now()); err == nil || Last(dir).Error == "" {
			t.Errorf("%s: was taken", name)
		}
		d, err := Open(dir)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if d.Country(netip.MustParseAddr("223.1.1.1")) != "FR" {
			t.Errorf("%s: the old data is gone", name)
		}
		d.Close()
	}
}

// What a less trusted user wrote is not believed.
func TestDamaged(t *testing.T) {
	good, _, err := pack(strings.NewReader(small), "")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	open := func(b []byte) (*Data, error) { os.WriteFile(file(dir), b, 0o600); return Open(dir) }
	for name, b := range map[string][]byte{
		"empty": nil, "too short": good[:len(good)-1], "too long": append(bytes.Clone(good), 0), "another file": []byte("hello\n"),
		"a huge number": []byte(magic + `{"v4":3000000000000}` + "\n"), "less than nothing": []byte(magic + `{"v4":-34,"v6":10}` + "\n"),
	} {
		if d, err := open(b); err == nil {
			d.Close()
			t.Errorf("%s: was opened", name)
		}
	}
	// Two entries change places, and a country has a strange name.
	at := bytes.IndexByte(good, '\n') + 1
	bad := bytes.Clone(good)
	copy(bad[at:], good[at+size4:at+2*size4])
	copy(bad[at+size4:], good[at:at+size4])
	d, err := open(bad)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.Ranges([]string{"GR"}); err == nil {
		t.Error("ranges out of order were taken: nftables would refuse them all")
	}
	d.Close()
	bad = bytes.Clone(good)
	copy(bad[at+8:], "};")
	if d, err = open(bad); err != nil {
		t.Fatal(err)
	}
	if c := d.Country(netip.MustParseAddr("1.0.0.1")); c != "" {
		t.Errorf("the country %q", c)
	}
	d.Close()
}

// large is a table as big as a real one, or a part of it.
func large(rows int) []byte {
	var codes []string
	for _, c := range Continents[:7] {
		codes = append(codes, c.Codes...)
	}
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	for i := range rows {
		fmt.Fprintf(z, "%d.%d.%d.0,%d.%d.%d.255,%s\n", 1+i>>16, i>>8&255, i&255, 1+i>>16, i>>8&255, i&255, codes[i%len(codes)])
	}
	for i := range rows {
		fmt.Fprintf(z, "2001:%x:%x::,2001:%x:%x:ffff:ffff:ffff:ffff:ffff,%s\n", 1+i>>16, i&0xffff, 1+i>>16, i&0xffff, codes[i%len(codes)])
	}
	z.Close()
	return b.Bytes()
}

func TestMonths(t *testing.T) {
	dir := use(t)
	files, asked := map[string][]byte{"2026-12": large(60_000)}, []string{}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m := strings.Trim(r.URL.Path, "/")
		asked = append(asked, m)
		if files[m] == nil {
			http.NotFound(w, r)
			return
		}
		w.Write(files[m])
	}))
	defer s.Close()
	Source = s.URL + "/%s"
	at := func(day string) time.Time { x, _ := time.Parse("2006-01-02", day); return x }
	for _, x := range []struct{ day, month, asks string }{
		{"2027-01-01", "2026-12", "[2027-01 2026-12]"}, // this month's is not there yet
		{"2027-01-02", "2026-12", "[2027-01]"},
		{"2027-01-03", "2027-01", "[2027-01]"},
		{"2027-01-31", "2027-01", "[]"}, // once a month is enough
	} {
		if x.day == "2027-01-03" {
			files["2027-01"] = large(61_000)
		}
		asked = []string{}
		if err := Update(dir, at(x.day)); err != nil {
			t.Fatalf("%s: %v", x.day, err)
		}
		if r := Last(dir); r.Month != x.month || r.Error != "" || fmt.Sprint(asked) != x.asks {
			t.Errorf("%s: has %s, asked for %v (%s)", x.day, r.Month, asked, r.Error)
		}
	}
	for month, rows := range map[string]int{"2027-02": 1000, "2027-03": 125_000} {
		files = map[string][]byte{month: large(rows)}
		if err := Update(dir, at(month+"-02")); err == nil || !strings.Contains(err.Error(), "refused") || Last(dir).Month != "2027-01" {
			t.Errorf("%d rows: %v", rows, err)
		}
	}
}
