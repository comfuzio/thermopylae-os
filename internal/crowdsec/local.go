package crowdsec

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// What the router may do in CrowdSec's list itself: lift a block, or block an
// address by hand. For that it logs in as CrowdSec's own log reader does, with
// the login that Run leaves in RunDir for thermo-netd.

const (
	// Manual is the reason of blocks made by hand. They are never shared.
	Manual = "thermopylae/manual"
	// EnrollFile holds a key of the CrowdSec console for the next start, written
	// by thermo-netd and deleted by it once Run has answered in RunDir/enroll.
	EnrollFile = "/run/thermopylae/crowdsec-enroll"
)

// login reads "name: value" lines, as cscli writes them.
func login(b []byte) (user, password string) {
	for _, l := range strings.Split(string(b), "\n") {
		k, v, _ := strings.Cut(l, ":")
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		switch strings.TrimSpace(k) {
		case "login":
			user = v
		case "password":
			password = v
		}
	}
	return user, password
}

// local asks CrowdSec's own interface on its socket, logged in as the router.
func local(ctx context.Context, dir, method, path string, body any, out any) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	c := http.Client{Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, "unix", filepath.Join(dir, "lapi.sock"))
	}}}
	do := func(method, path, token string, body, out any) error {
		var in io.Reader
		if body != nil {
			b, err := json.Marshal(body)
			if err != nil {
				return err
			}
			in = bytes.NewReader(b)
		}
		q, err := http.NewRequestWithContext(ctx, method, "http://localhost"+path, in)
		if err != nil {
			return err
		}
		q.Header.Set("Content-Type", "application/json")
		q.Header.Set("User-Agent", "thermo-netd/1")
		if token != "" {
			q.Header.Set("Authorization", "Bearer "+token)
		}
		r, err := c.Do(q)
		if err != nil {
			return errors.New("CrowdSec does not answer, please try again in a moment")
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if r.StatusCode/100 != 2 {
			var e struct{ Message string }
			json.Unmarshal(b, &e)
			return fmt.Errorf("CrowdSec answered: %s %s", r.Status, e.Message)
		}
		if out != nil {
			return json.Unmarshal(b, out)
		}
		return nil
	}
	raw, err := os.ReadFile(filepath.Join(dir, "machine"))
	user, password := login(raw)
	if err != nil || user == "" {
		return errors.New("CrowdSec is still starting, please try again in a moment")
	}
	var t struct{ Token string }
	if err := do("POST", "/v1/watchers/login", "", map[string]any{"machine_id": user, "password": password, "scenarios": []string{}}, &t); err != nil {
		return err
	}
	return do(method, path, t.Token, body, out)
}

func scope(p netip.Prefix) (name, value string) {
	if p.IsSingleIP() {
		return "Ip", p.Addr().String()
	}
	return "Range", p.String()
}

// Lift ends every block of this address or network, also those of the shared
// list. CrowdSec blocks again whom it notices again.
func Lift(ctx context.Context, dir string, p netip.Prefix) error {
	s, v := scope(p)
	q := url.Values{strings.ToLower(s): {v}}
	return local(ctx, dir, "DELETE", "/v1/decisions?"+q.Encode(), nil, nil)
}

// Ban blocks an address or network by hand, for this long.
func Ban(ctx context.Context, dir string, p netip.Prefix, d time.Duration, now time.Time) error {
	s, v := scope(p)
	at := now.UTC().Format(time.RFC3339)
	source := map[string]any{"scope": s, "value": v}
	if s == "Ip" {
		source["ip"] = v
	} else {
		source["range"] = v
	}
	alert := map[string]any{
		"scenario": Manual, "scenario_hash": "", "scenario_version": "", "message": "blocked on the router by hand",
		"capacity": 0, "leakspeed": "0", "events_count": 1, "events": []any{}, "simulated": false, "remediation": true,
		"start_at": at, "stop_at": at, "source": source,
		"decisions": []map[string]any{{"duration": d.String(), "origin": "cscli", "scenario": Manual, "scope": s, "type": "ban", "value": v}},
	}
	return local(ctx, dir, "POST", "/v1/alerts", []any{alert}, nil)
}

// Console tells whether the router is in the CrowdSec console: "" if not.
func Console(dir string) string {
	b, _ := os.ReadFile(filepath.Join(dir, "console"))
	return strings.TrimSpace(string(b))
}

// EnrollAnswer is what Run did with a key of the console: "ok", or why not;
// "" while it has not tried yet. An answer from before since is to an
// earlier key: thermo-netd cannot remove it, the folder is CrowdSec's.
func EnrollAnswer(dir string, since time.Time) string {
	f := filepath.Join(dir, "enroll")
	if i, err := os.Stat(f); err != nil || i.ModTime().Before(since) {
		return ""
	}
	b, _ := os.ReadFile(f)
	return strings.TrimSpace(string(b))
}
