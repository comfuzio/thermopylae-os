// Package countries knows in which country an address is, from the free data of
// DB-IP. thermo-countries downloads it once a month, but only for a router that
// uses it. SPDX-License-Identifier: AGPL-3.0-or-later
package countries

import (
	"bufio"
	"bytes"
	"cmp"
	"compress/gzip"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/comfuzio/thermopylae-os/internal/foreign"
)

// Continent is a shortcut to choose countries by. The configuration never
// stores one, so that new data cannot change what somebody chose.
type Continent struct {
	Name  string   `json:"name"`
	Codes []string `json:"codes"`
}

// Continents have every country once. "eu" repeats those of the European Union.
var Continents = []Continent{
	{"europe", strings.Fields("AD AL AT AX BA BE BG BY CH CY CZ DE DK EE ES FI FO FR GB GG GI GR HR HU IE IM IS IT JE LI LT LU LV MC MD ME MK MT NL NO PL PT RO RS RU SE SI SJ SK SM UA VA XK")},
	{"africa", strings.Fields("AO BF BI BJ BW CD CF CG CI CM CV DJ DZ EG EH ER ET GA GH GM GN GQ GW KE KM LR LS LY MA MG ML MR MU MW MZ NA NE NG RE RW SC SD SH SL SN SO SS ST SZ TD TG TN TZ UG YT ZA ZM ZW")},
	{"asia", strings.Fields("AE AF AM AZ BD BH BN BT CN GE HK ID IL IN IO IQ IR JO JP KG KH KP KR KW KZ LA LB LK MM MN MO MV MY NP OM PH PK PS QA SA SG SY TH TJ TL TM TR TW UZ VN YE")},
	{"north_america", strings.Fields("AG AI AW BB BL BM BQ BS BZ CA CR CU CW DM DO GD GL GP GT HN HT JM KN KY LC MF MQ MS MX NI PA PM PR SV SX TC TT US VC VG VI")},
	{"south_america", strings.Fields("AR BO BR CL CO EC FK GF GY PE PY SR UY VE")},
	{"oceania", strings.Fields("AS AU CC CK CX FJ FM GU KI MH MP NC NF NR NU NZ PF PG PN PW SB TK TO TV UM VU WF WS")},
	{"antarctica", strings.Fields("AQ BV GS HM TF")},
	{"eu", strings.Fields("AT BE BG CY CZ DE DK EE ES FI FR GR HR HU IE IT LT LU LV MT NL PL PT RO SE SI SK")},
}

var known = func() map[string]bool {
	m := map[string]bool{}
	for _, c := range Continents {
		for _, x := range c.Codes {
			m[x] = true
		}
	}
	return m
}()

// Known tells whether this is the code of a country: two capital letters, as in ISO 3166.
func Known(code string) bool { return known[code] }

// Range is a part of the addresses, with both ends in it.
type Range struct{ First, Last netip.Addr }

func (r Range) String() string {
	if r.First == r.Last {
		return r.First.String()
	}
	return r.First.String() + "-" + r.Last.String()
}

// The data as it is kept: a line with the head, then all IPv4 and all IPv6
// ranges in order, each with its two ends and its country. So a country is
// found without reading more than a few parts of the file.
const (
	magic = "thermo-countries 1 "
	size4 = 4 + 4 + 2
	size6 = 16 + 16 + 2
	// most is far above what there is: 370,000 and 350,000 at the end of 2026.
	most = 3_000_000
)

type head struct {
	Month string `json:"month"` // empty for a file that somebody put here
	V4    int    `json:"v4"`
	V6    int    `json:"v6"`
}

// pack reads DB-IP's table, "first,last,country" on each line, and writes it in
// our form. It also returns how many ranges each country has.
func pack(r io.Reader, month string) ([]byte, map[string]int, error) {
	in := csv.NewReader(r)
	in.FieldsPerRecord, in.ReuseRecord = 3, true
	var v4, v6 bytes.Buffer
	n := map[string]int{}
	h := head{Month: month}
	var last [2]netip.Addr
	for {
		f, err := in.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, nil, fmt.Errorf("this is not a table of countries: %w", err)
		}
		a, err1 := netip.ParseAddr(f[0])
		b, err2 := netip.ParseAddr(f[1])
		line, _ := in.FieldPos(0)
		if err1 != nil || err2 != nil || a.Is4() != b.Is4() || a.Zone() != "" || b.Zone() != "" || b.Less(a) || len(f[2]) != 2 {
			return nil, nil, fmt.Errorf("line %d is not a range with its country", line)
		}
		i, out := 0, &v4
		if a.Is6() {
			i, out = 1, &v6
		}
		if last[i].IsValid() && !last[i].Less(a) {
			return nil, nil, fmt.Errorf("line %d is not in order", line)
		}
		last[i] = b
		if !Known(f[2]) { // ZZ: reserved, private and the like
			continue
		}
		out.Write(a.AsSlice())
		out.Write(b.AsSlice())
		out.WriteString(f[2])
		n[f[2]]++
		if i == 0 {
			h.V4++
		} else {
			h.V6++
		}
		if h.V4+h.V6 > most {
			return nil, nil, errors.New("there are far too many ranges")
		}
	}
	if len(n) == 0 {
		return nil, nil, errors.New("there is no country in it")
	}
	j, _ := json.Marshal(h)
	return slices.Concat([]byte(magic), j, []byte("\n"), v4.Bytes(), v6.Bytes()), n, nil
}

// unzip opens the table, compressed or not.
func unzip(b []byte) (io.Reader, error) {
	if !bytes.HasPrefix(b, []byte{0x1f, 0x8b}) {
		return bytes.NewReader(b), nil
	}
	z, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	return io.LimitReader(z, 256<<20), nil
}

// Data is the stored file, open. A less trusted user wrote it, so nothing in it
// is taken for granted.
type Data struct {
	Month  string
	V4, V6 int
	f      *os.File
	start  int64
}

func file(dir string) string { return filepath.Join(dir, "countries.data") }

// Open opens the data in dir.
func Open(dir string) (*Data, error) {
	f, err := foreign.Open(file(dir))
	if err != nil {
		return nil, err
	}
	d, err := read(f)
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("the data about countries is damaged: %w", err)
	}
	return d, nil
}

func read(f *os.File) (*Data, error) {
	top := make([]byte, 200)
	n, err := f.ReadAt(top, 0)
	if err != nil && err != io.EOF {
		return nil, err
	}
	line, _, ok := bytes.Cut(top[:n], []byte("\n"))
	j, right := bytes.CutPrefix(line, []byte(magic))
	var h head
	if !ok || !right || json.Unmarshal(j, &h) != nil {
		return nil, errors.New("its head is wrong")
	}
	s, err := f.Stat()
	if err != nil {
		return nil, err
	}
	d := &Data{h.Month, h.V4, h.V6, f, int64(len(line) + 1)}
	if h.V4 < 0 || h.V6 < 0 || h.V4 > most || h.V6 > most || s.Size() != d.start+int64(h.V4)*size4+int64(h.V6)*size6 {
		return nil, errors.New("its size is wrong")
	}
	return d, nil
}

func (d *Data) Close() { d.f.Close() }

// part tells where the ranges of a family are.
func (d *Data) part(v4 bool) (at int64, n, size int) {
	if v4 {
		return d.start, d.V4, size4
	}
	return d.start + int64(d.V4)*size4, d.V6, size6
}

func entry(b []byte) (r Range, code string) {
	n := (len(b) - 2) / 2
	r.First, _ = netip.AddrFromSlice(b[:n])
	r.Last, _ = netip.AddrFromSlice(b[n : 2*n])
	if code = string(b[2*n:]); !Known(code) {
		code = ""
	}
	return r, code
}

// Country is the code of the country an address is in, or empty.
func (d *Data) Country(a netip.Addr) string {
	a = a.Unmap().WithZone("")
	if d == nil || !a.IsValid() {
		return ""
	}
	at, n, size := d.part(a.Is4())
	b := make([]byte, size)
	get := func(i int) (Range, string) {
		if _, err := d.f.ReadAt(b, at+int64(i)*int64(size)); err != nil {
			return Range{}, ""
		}
		return entry(b)
	}
	i := sort.Search(n, func(i int) bool { r, _ := get(i); return a.Less(r.First) }) - 1
	if i < 0 {
		return ""
	}
	if r, code := get(i); !r.First.IsValid() || a.Less(r.First) || r.Last.Less(a) {
		return ""
	} else {
		return code
	}
}

// Ranges are the addresses of these countries. Neighbours become one range, so
// nearly all countries together are not many more than a few.
func (d *Data) Ranges(codes []string) (v4, v6 []Range, err error) {
	if d == nil {
		return nil, nil, nil
	}
	want := map[string]bool{}
	for _, c := range codes {
		want[c] = true
	}
	for i, out := range []*[]Range{&v4, &v6} {
		at, n, size := d.part(i == 0)
		in := bufio.NewReaderSize(io.NewSectionReader(d.f, at, int64(n)*int64(size)), 1<<16)
		b := make([]byte, size)
		var before netip.Addr
		for range n {
			if _, err := io.ReadFull(in, b); err != nil {
				return nil, nil, err
			}
			r, code := entry(b)
			if r.Last.Less(r.First) || before.IsValid() && !before.Less(r.First) {
				return nil, nil, errors.New("the data about countries is damaged: it is not in order")
			}
			before = r.Last
			if !want[code] || code == "" {
				continue
			}
			if l := *out; len(l) > 0 && l[len(l)-1].Last.Next() == r.First {
				l[len(l)-1].Last = r.Last
			} else {
				*out = append(l, r)
			}
		}
	}
	return v4, v6, nil
}

// Count is how many ranges each country has.
func (d *Data) Count() (map[string]int, error) {
	n := map[string]int{}
	for i := range 2 {
		at, all, size := d.part(i == 0)
		in := bufio.NewReaderSize(io.NewSectionReader(d.f, at, int64(all)*int64(size)), 1<<16)
		b := make([]byte, size)
		for range all {
			if _, err := io.ReadFull(in, b); err != nil {
				return nil, err
			}
			if _, code := entry(b); code != "" {
				n[code]++
			}
		}
	}
	return n, nil
}

// Sorted is a list of codes in order and without doubles.
func Sorted(codes []string) []string {
	l := slices.Clone(codes)
	slices.SortFunc(l, cmp.Compare[string])
	return slices.Compact(l)
}
