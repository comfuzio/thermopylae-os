package netd

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/store"
)

// newer gives a stored generation a setting that this version does not know.
func newer(t *testing.T, s store.Store, gen int) {
	t.Helper()
	dir := filepath.Join(s.Dir, "gen", strconv.Itoa(gen))
	var conf map[string]any
	var sums map[string]string
	for name, v := range map[string]any{"config.json": &conf, "manifest.json": &sums} {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(b, v); err != nil {
			t.Fatal(err)
		}
	}
	conf["from_a_newer_version"] = true
	b, _ := json.Marshal(conf)
	sum := sha256.Sum256(b)
	sums["config.json"] = hex.EncodeToString(sum[:])
	m, _ := json.Marshal(sums)
	if err := errors.Join(os.WriteFile(filepath.Join(dir, "config.json"), b, 0o600), os.WriteFile(filepath.Join(dir, "manifest.json"), m, 0o600)); err != nil {
		t.Fatal(err)
	}
}

// Whoever goes back to an older version keeps a network, however many changes
// were made with settings that it does not know.
func TestStart(t *testing.T) {
	const count = 12
	conf := `{"version":1,"ports":[{"name":"lan1","mac":"02:00:00:00:00:02","role":"lan","network":"lan"},{"name":"wan1","mac":"02:00:00:00:00:01","role":"wan"}],"wans":[{"port":"wan1","path":1,"addressing":"dhcp"}],"networks":[{"name":"lan","vlan":10,"address":"10.0.10.1/24","management":true}]}`
	fails := errors.New("does not work")
	for _, c := range []struct {
		name    string
		unknown int   // the newest ones, with a setting nobody knows
		broken  []int // understood, but they fail
		gone    []int // in the history, not on the disk
		tried   []int
		mode    string // of the last one tried
		ok      bool
		last    bool // whether the rescue has something to start from
	}{
		{name: "all is well", tried: []int{12}, mode: "normal", ok: true, last: true},
		{name: "three are from a newer version", unknown: 3, tried: []int{9}, mode: "recovery", ok: true, last: true},
		{name: "four are", unknown: 4, tried: []int{8}, mode: "recovery", ok: true, last: true},
		{name: "all but the oldest are", unknown: 11, tried: []int{1}, mode: "recovery", ok: true, last: true},
		{name: "all are", unknown: 12},
		{name: "some are and some were deleted", unknown: 5, gone: []int{7, 6, 5}, tried: []int{4}, mode: "recovery", ok: true, last: true},
		{name: "one that fails", unknown: 5, broken: []int{7}, tried: []int{7, 6}, mode: "recovery", ok: true, last: true},
		{name: "four that fail are enough", unknown: 5, broken: []int{7, 6, 5, 4, 3}, tried: []int{7, 6, 5, 4}, mode: "recovery", last: true},
		{name: "the confirmed one is gone", gone: []int{12}, tried: []int{11}, mode: "recovery", ok: true, last: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			parsed, err := config.Parse([]byte(conf))
			if err != nil {
				t.Fatal(err)
			}
			d := &Daemon{Store: store.Store{Dir: t.TempDir()}}
			for i := 1; i <= count; i++ {
				gen, err := d.Store.Write(parsed)
				if err != nil {
					t.Fatal(err)
				}
				if err := errors.Join(d.Store.SetConfirmed(gen), d.Store.Log(store.Event{From: gen - 1, To: gen, Result: "confirmed"})); err != nil {
					t.Fatal(err)
				}
				if i > count-c.unknown {
					newer(t, d.Store, gen)
				}
			}
			for _, gen := range c.gone {
				if err := os.RemoveAll(filepath.Join(d.Store.Dir, "gen", strconv.Itoa(gen))); err != nil {
					t.Fatal(err)
				}
			}
			var tried []int
			var mode string
			last, ok := d.start(d.Store.Confirmed(), func(gen int, m string, _ *config.Config, _ map[string][]byte) error {
				tried, mode = append(tried, gen), m
				if slices.Contains(c.broken, gen) {
					return fails
				}
				return nil
			})
			if !slices.Equal(tried, c.tried) || mode != c.mode || ok != c.ok || (last != nil) != c.last {
				t.Errorf("tried %v, mode %q, ok %v, last %v; want %v, %q, %v, %v", tried, mode, ok, last != nil, c.tried, c.mode, c.ok, c.last)
			}
		})
	}
}
