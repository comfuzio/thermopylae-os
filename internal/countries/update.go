package countries

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/foreign"
)

// Dir is where the data is kept. thermo-netd only reads it.
const Dir = "/var/lib/thermopylae-countries"

var (
	// Wanted is written by thermo-netd: the countries in use, one on each line,
	// after a line "fetch". Without it, nothing is downloaded.
	Wanted = "/run/thermopylae/countries"
	// Import is a table that the administrator brought, taken instead of the download.
	Import = "/run/thermopylae/countries-import"
	// Source is DB-IP's free table, under CC BY 4.0. It has a new one each month.
	Source = "https://download.db-ip.com/free/dbip-country-lite-%s.csv.gz"
)

// Result is what the last update did.
type Result struct {
	Month   string    `json:"month,omitempty"`  // of the data in use; empty if it came from a file
	Updated time.Time `json:"updated,omitzero"` // when the data in use came
	Tried   time.Time `json:"tried,omitzero"`   // the last attempt
	Error   string    `json:"error,omitempty"`  // why that failed; the data in use stays
}

func results(dir string) string { return filepath.Join(dir, "result.json") }

// Last reads what the last update did.
func Last(dir string) (r Result) {
	foreign.ReadJSON(results(dir), &r)
	return r
}

// Codes reads which countries are in use.
func Codes() (codes []string) {
	b, _ := os.ReadFile(Wanted)
	for _, f := range strings.Fields(string(b)) {
		if Known(f) {
			codes = append(codes, f)
		}
	}
	return codes
}

var errNone = errors.New("DB-IP has no data for this month")

func download(month string) ([]byte, error) {
	c := http.Client{Timeout: 5 * time.Minute, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) >= 10 || via[0].URL.Scheme == "https" && r.URL.Scheme != "https" {
			return errors.New("the address leads somewhere else")
		}
		return nil
	}}
	r, err := c.Get(fmt.Sprintf(Source, month))
	if err != nil {
		return nil, err
	}
	defer r.Body.Close()
	switch {
	case r.StatusCode == http.StatusNotFound:
		return nil, errNone
	case r.StatusCode != http.StatusOK:
		return nil, errors.New("DB-IP answered " + r.Status)
	}
	const limit = 64 << 20
	b, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err == nil && len(b) > limit {
		err = errors.New("the file is larger than 64 MB")
	}
	return b, err
}

// fine tells whether new data may take the place of the old. old is nil if there is none.
func fine(old *Data, now map[string]int, v4, v6 int, wanted []string, byHand bool) error {
	if !byHand && (len(now) < 200 || v4 < 50_000 || v6 < 50_000) {
		return fmt.Errorf("refused: it has only %d countries and %d ranges", len(now), v4+v6)
	}
	if old == nil {
		return nil
	}
	if before := old.V4 + old.V6; !byHand && old.Month != "" && (2*(v4+v6) < before || v4+v6 > 2*before) {
		return fmt.Errorf("refused: it has %d ranges, and the data in use %d", v4+v6, before)
	}
	had, err := old.Count()
	if err != nil {
		return nil // the old is damaged: anything is better
	}
	for _, c := range wanted {
		if had[c] > 0 && now[c] == 0 {
			return fmt.Errorf("refused: %s, which you use, is missing in it", c)
		}
	}
	return nil
}

// Update gets new data, if there is some that is newer than what is in dir.
// Whatever goes wrong, the data in use stays.
func Update(dir string, now time.Time) error {
	res := Last(dir)
	old, err := Open(dir)
	if err == nil {
		defer old.Close()
		res.Month = old.Month
	} else {
		old, res.Month, res.Updated = nil, "", time.Time{}
	}
	res.Tried = now.UTC().Truncate(time.Second)
	done := func(err error) error {
		res.Error = ""
		if err != nil {
			res.Error = err.Error()
		}
		b, _ := json.Marshal(res)
		return errors.Join(err, replace(results(dir), b))
	}

	month, byHand := now.UTC().Format("2006-01"), false
	b, err := os.ReadFile(Import)
	if err == nil {
		month, byHand = "", true
	} else if !errors.Is(err, os.ErrNotExist) {
		return done(err)
	} else {
		if res.Month == month {
			return done(nil) // DB-IP hears from us once a month
		}
		if b, err = download(month); errors.Is(err, errNone) {
			// The new one can take some hours, or a day.
			month = now.UTC().AddDate(0, 0, -now.UTC().Day()).Format("2006-01")
			if res.Month == month {
				return done(nil)
			}
			b, err = download(month)
		}
		if err != nil {
			return done(err)
		}
	}
	in, err := unzip(b)
	if err != nil {
		return done(err)
	}
	out, count, err := pack(in, month)
	if err != nil {
		return done(err)
	}
	var h head
	line, _, _ := strings.Cut(string(out[len(magic):min(len(out), 200)]), "\n")
	json.Unmarshal([]byte(line), &h)
	if err := fine(old, count, h.V4, h.V6, Codes(), byHand); err != nil {
		return done(err)
	}
	if err := replace(file(dir), out); err != nil {
		return done(err)
	}
	res.Month, res.Updated = month, res.Tried
	return done(nil)
}

// replace writes a file so that a reader never sees half of it.
func replace(name string, b []byte) error {
	tmp := filepath.Join(filepath.Dir(name), "."+filepath.Base(name))
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, name)
}
