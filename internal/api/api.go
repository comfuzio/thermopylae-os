// Package api is the HTTPS server behind the web interface. It runs without any
// privileges: it can only ask thermo-netd and thermo-guard for the few things
// listed here, and cannot read stored keys or the password file.
// SPDX-License-Identifier: AGPL-3.0-or-later
package api

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/netip"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/alerts"
	"github.com/comfuzio/thermopylae-os/internal/compose"
	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/dyndns"
	"github.com/comfuzio/thermopylae-os/internal/guard"
	"github.com/comfuzio/thermopylae-os/internal/load"
	"github.com/comfuzio/thermopylae-os/internal/netd"
	"github.com/comfuzio/thermopylae-os/internal/ping"
	"github.com/comfuzio/thermopylae-os/internal/rpc"
	"github.com/comfuzio/thermopylae-os/internal/store"
	"github.com/comfuzio/thermopylae-os/internal/terminal"
	"github.com/comfuzio/thermopylae-os/internal/tftp"
	"github.com/comfuzio/thermopylae-os/internal/traffic"
	"github.com/comfuzio/thermopylae-os/internal/zabbix"
)

const (
	quick = 30 * time.Second
	slow  = 6 * time.Minute // applying, and going back if that fails
)

type Server struct {
	Web fs.FS // the built web interface
	// Call reaches the other daemons. Tests replace it.
	Call func(socket, op string, args, out any, timeout time.Duration) error

	// Shell opens a terminal. Tests replace it.
	Shell func(terminal.Open) (*terminal.Client, error)

	sessions  sessions
	streams   chan struct{} // limits open event streams
	terminals terminals

	mu       sync.Mutex
	cached   *Status
	cachedAt time.Time
}

// Pending is an open change without its nonce: only whoever made the change
// gets that, as proof that they still reach the router.
type Pending struct {
	From int `json:"from"`
	To   int `json:"to"`
}

type Status struct {
	netd.Status
	Pending *Pending `json:"pending"`
	Left    float64  `json:"left"`
}

func New(web fs.FS) *Server {
	return &Server{Web: web, Call: rpc.Call, Shell: terminal.Dial, terminals: terminals{alone: time.Minute, open: map[string]*shell{}}, streams: make(chan struct{}, 20),
		sessions: sessions{open: map[string]*session{}, failed: map[string]*failures{}, busy: map[string]bool{}, known: map[string]time.Time{},
			checking: make(chan struct{}, 2), reserved: make(chan struct{}, 1)}}
}

func (s *Server) Handler() http.Handler {
	private := http.NewServeMux()
	private.HandleFunc("GET /api/status", func(w http.ResponseWriter, r *http.Request) {
		st, err := s.status(0)
		if err == nil && st.Pending != nil {
			// An open connection can outlive a change that blocks new ones. So the
			// page has to connect again, and proves that this still works.
			w.Header().Set("Connection", "close")
		}
		answer(w, st, err)
	})
	private.HandleFunc("GET /api/config", func(w http.ResponseWriter, r *http.Request) { s.config(w, 0) })
	private.HandleFunc("GET /api/config/{gen}", func(w http.ResponseWriter, r *http.Request) {
		gen, err := strconv.Atoi(r.PathValue("gen"))
		if err != nil || gen < 1 {
			fail(w, http.StatusNotFound, "there is no such configuration")
			return
		}
		s.config(w, gen)
	})
	private.HandleFunc("POST /api/config", s.commit)
	private.HandleFunc("POST /api/config/check", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Config json.RawMessage `json:"config"`
		}
		if read(w, r, &q) {
			answer(w, nil, s.Call(rpc.NetdAPI, "check", q.Config, nil, quick))
		}
	})
	private.HandleFunc("POST /api/config/confirm", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Nonce string `json:"nonce"`
		}
		if read(w, r, &q) {
			var gen int
			err := s.Call(rpc.GuardAPI, "confirm", q.Nonce, &gen, slow)
			answer(w, map[string]int{"gen": gen}, err)
		}
	})
	private.HandleFunc("POST /api/config/rollback", func(w http.ResponseWriter, r *http.Request) {
		answer(w, nil, s.Call(rpc.GuardAPI, "revert", nil, nil, slow))
	})
	// A settings file: encrypted on the router, so that the secrets in it never
	// pass through here unencrypted on the way out.
	private.HandleFunc("POST /api/settings/export", func(w http.ResponseWriter, r *http.Request) {
		var q netd.SettingsRequest
		if !read(w, r, &q) {
			return
		}
		var f string
		if err := s.Call(rpc.NetdAPI, "export", q, &f, slow); err != nil {
			answer(w, nil, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Disposition", `attachment; filename="thermopylae-settings.json"`)
		w.Header().Set("Cache-Control", "no-store")
		w.Write([]byte(f))
	})
	private.HandleFunc("POST /api/settings/open", func(w http.ResponseWriter, r *http.Request) {
		var q netd.SettingsRequest
		if !read(w, r, &q) {
			return
		}
		var o netd.Opened
		err := s.Call(rpc.NetdAPI, "open", q, &o, slow)
		w.Header().Set("Cache-Control", "no-store")
		answer(w, &o, err)
	})
	private.HandleFunc("GET /api/history", func(w http.ResponseWriter, r *http.Request) {
		h := []store.Event{}
		err := s.Call(rpc.GuardAPI, "history", nil, &h, quick)
		answer(w, h, err)
	})
	private.HandleFunc("GET /api/lists", func(w http.ResponseWriter, r *http.Request) {
		l := []netd.ListStatus{}
		err := s.Call(rpc.NetdAPI, "lists", nil, &l, quick)
		answer(w, l, err)
	})
	private.HandleFunc("GET /api/dns", func(w http.ResponseWriter, r *http.Request) {
		var d netd.DNSStatus
		err := s.Call(rpc.NetdAPI, "dns", nil, &d, quick)
		answer(w, &d, err)
	})
	private.HandleFunc("POST /api/dns/pause", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Minutes int `json:"minutes"` // 0: blocking is on again
		}
		if read(w, r, &q) {
			answer(w, nil, s.Call(rpc.NetdAPI, "dns-pause", q.Minutes, nil, quick))
		}
	})
	private.HandleFunc("POST /api/dns/update", func(w http.ResponseWriter, r *http.Request) {
		answer(w, nil, s.Call(rpc.NetdAPI, "dns-update", nil, nil, quick))
	})
	private.HandleFunc("GET /api/countries", func(w http.ResponseWriter, r *http.Request) {
		var c netd.CountriesStatus
		err := s.Call(rpc.NetdAPI, "countries", nil, &c, quick)
		answer(w, &c, err)
	})
	private.HandleFunc("GET /api/subnets", func(w http.ResponseWriter, r *http.Request) {
		var x netd.SubnetsStatus
		err := s.Call(rpc.NetdAPI, "subnets", nil, &x, quick)
		answer(w, &x, err)
	})
	private.HandleFunc("POST /api/countries/find", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Address string `json:"address"`
		}
		if read(w, r, &q) {
			var c netd.CountryAnswer
			err := s.Call(rpc.NetdAPI, "country", q.Address, &c, quick)
			answer(w, &c, err)
		}
	})
	private.HandleFunc("POST /api/countries/update", func(w http.ResponseWriter, r *http.Request) {
		answer(w, nil, s.Call(rpc.NetdAPI, "countries-update", nil, nil, quick))
	})
	private.HandleFunc("GET /api/clients", func(w http.ResponseWriter, r *http.Request) {
		var c netd.Configuration
		if err := s.Call(rpc.NetdAPI, "config", 0, &c, quick); err != nil {
			answer(w, nil, err)
			return
		}
		l, err := clients(c.Config)
		me, _ := netip.ParseAddr(address(r))
		for i := range l {
			l[i].You = l[i].IP == me.Unmap()
		}
		answer(w, l, err)
	})
	// hours is how far back a request wants to look; netd refuses what makes no sense.
	hours := func(r *http.Request) int {
		n, err := strconv.Atoi(cmp.Or(r.URL.Query().Get("hours"), "24"))
		if err != nil || n == 0 {
			return -1
		}
		return n
	}
	private.HandleFunc("POST /api/statistics/clear", func(w http.ResponseWriter, r *http.Request) {
		answer(w, nil, s.Call(rpc.NetdAPI, "statistics-clear", nil, nil, quick))
	})
	private.HandleFunc("GET /api/load", func(w http.ResponseWriter, r *http.Request) {
		var h load.History
		err := s.Call(rpc.NetdAPI, "load", hours(r), &h, quick)
		answer(w, h, err)
	})
	private.HandleFunc("GET /api/services", func(w http.ResponseWriter, r *http.Request) {
		l := []netd.ServiceState{}
		err := s.Call(rpc.NetdAPI, "services", nil, &l, quick)
		answer(w, l, err)
	})
	private.HandleFunc("POST /api/services", func(w http.ResponseWriter, r *http.Request) {
		var q netd.ServiceWish
		if read(w, r, &q) {
			answer(w, nil, s.Call(rpc.NetdAPI, "service", q, nil, quick))
		}
	})
	// The router is under attack: only the device that asks stays connected, and
	// only its login stays valid.
	private.HandleFunc("POST /api/emergency", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			On bool `json:"on"`
		}
		if !read(w, r, &q) {
			return
		}
		err := s.Call(rpc.NetdAPI, "emergency", netd.EmergencyWish{On: q.On, Address: address(r)}, nil, slow)
		if err == nil && q.On {
			s.sessions.only(r)
		}
		answer(w, nil, err)
	})
	private.HandleFunc("GET /api/usage", func(w http.ResponseWriter, r *http.Request) {
		var u *traffic.Usage
		err := s.Call(rpc.NetdAPI, "usage", hours(r), &u, quick)
		answer(w, u, err)
	})
	private.HandleFunc("GET /api/vpn-devices", func(w http.ResponseWriter, r *http.Request) {
		l := []netd.VPNDevices{}
		err := s.Call(rpc.NetdAPI, "vpn-devices", nil, &l, quick)
		answer(w, l, err)
	})
	private.HandleFunc("GET /api/map", func(w http.ResponseWriter, r *http.Request) {
		var m *netd.MapResult
		err := s.Call(rpc.NetdAPI, "map", nil, &m, quick)
		answer(w, m, err)
	})
	private.HandleFunc("GET /api/alerts", func(w http.ResponseWriter, r *http.Request) {
		out := struct {
			Alerts   []alerts.Alert         `json:"alerts"`
			Channels []alerts.ChannelStatus `json:"channels"`
		}{[]alerts.Alert{}, []alerts.ChannelStatus{}}
		err := s.Call(rpc.AlertsAPI, "list", nil, &out, quick)
		answer(w, out, err)
	})
	private.HandleFunc("POST /api/alerts/test", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Channel string `json:"channel"`
		}
		if read(w, r, &q) {
			// It waits for the channel's answer, so the page can show it.
			answer(w, nil, s.Call(rpc.AlertsAPI, "test", q.Channel, nil, slow))
		}
	})
	// Browser notifications: the router's key, and signing a browser up or off.
	private.HandleFunc("POST /api/alerts/push", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Endpoint string `json:"endpoint"`
		}
		if read(w, r, &q) {
			out := struct {
				Key      string   `json:"key"`
				Channels []string `json:"channels"`
			}{}
			err := s.Call(rpc.AlertsAPI, "push", q.Endpoint, &out, quick)
			answer(w, out, err)
		}
	})
	private.HandleFunc("POST /api/alerts/subscribe", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Channel      string          `json:"channel"`
			Subscription json.RawMessage `json:"subscription"` // as the browser gives it
		}
		if read(w, r, &q) {
			answer(w, nil, s.Call(rpc.AlertsAPI, "subscribe", q, nil, quick))
		}
	})
	private.HandleFunc("POST /api/alerts/unsubscribe", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Channel  string `json:"channel"`
			Endpoint string `json:"endpoint"`
		}
		if read(w, r, &q) {
			answer(w, nil, s.Call(rpc.AlertsAPI, "unsubscribe", q, nil, quick))
		}
	})
	private.HandleFunc("GET /api/dyndns", func(w http.ResponseWriter, r *http.Request) {
		l := []dyndns.State{}
		err := s.Call(rpc.AlertsAPI, "dyndns", nil, &l, quick)
		answer(w, l, err)
	})
	private.HandleFunc("POST /api/dyndns/update", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Host string `json:"host"`
		}
		if read(w, r, &q) {
			answer(w, nil, s.Call(rpc.AlertsAPI, "dyndns-update", q.Host, nil, quick))
		}
	})
	private.HandleFunc("GET /api/ping", func(w http.ResponseWriter, r *http.Request) {
		h, err := s.pings(r)
		answer(w, h, err)
	})
	private.HandleFunc("GET /api/ping.csv", func(w http.ResponseWriter, r *http.Request) {
		h, err := s.pings(r)
		if err != nil {
			answer(w, nil, err)
			return
		}
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="ping-`+h.Range+`.csv"`)
		h.CSV(w)
	})
	private.HandleFunc("POST /api/vpn/parse", parseVPN)
	private.HandleFunc("POST /api/containers/compose", parseCompose)
	for path, op := range map[string]string{"restart": "container-restart", "update": "container-update", "unifi": "container-unifi"} {
		private.HandleFunc("POST /api/containers/"+path, func(w http.ResponseWriter, r *http.Request) {
			var q struct {
				Name string `json:"name"`
			}
			if read(w, r, &q) {
				answer(w, nil, s.Call(rpc.NetdAPI, op, q.Name, nil, quick))
			}
		})
	}
	private.HandleFunc("GET /api/disks", func(w http.ResponseWriter, r *http.Request) {
		var l []netd.DiskInfo
		err := s.Call(rpc.NetdAPI, "disks", nil, &l, quick)
		answer(w, l, err)
	})
	// Erases a disk. The page asks for its name first.
	private.HandleFunc("POST /api/disks/prepare", func(w http.ResponseWriter, r *http.Request) {
		var q netd.DiskWish
		if read(w, r, &q) {
			var k config.Disk
			err := s.Call(rpc.NetdAPI, "disk-prepare", q, &k, 3*time.Minute)
			answer(w, &k, err)
		}
	})
	private.HandleFunc("POST /api/disks/leave", func(w http.ResponseWriter, r *http.Request) {
		var q netd.DiskWish
		if read(w, r, &q) {
			answer(w, nil, s.Call(rpc.NetdAPI, "disk-leave", q, nil, quick))
		}
	})
	private.HandleFunc("GET /api/preload", func(w http.ResponseWriter, r *http.Request) {
		var l []netd.PreloadStatus
		err := s.Call(rpc.NetdAPI, "preload", nil, &l, quick)
		answer(w, l, err)
	})
	for _, op := range []string{"games", "start", "stop"} {
		private.HandleFunc("POST /api/preload/"+op, func(w http.ResponseWriter, r *http.Request) {
			var q netd.PreloadWish
			if read(w, r, &q) {
				q.SignedIn = nil // `thermo preload` says that
				answer(w, nil, s.Call(rpc.NetdAPI, "preload-"+op, q, nil, quick))
			}
		})
	}
	private.HandleFunc("GET /api/containers/logs", func(w http.ResponseWriter, r *http.Request) {
		var text string
		err := s.Call(rpc.NetdAPI, "container-logs", r.URL.Query().Get("name"), &text, quick)
		answer(w, map[string]string{"text": text}, err)
	})
	private.HandleFunc("GET /api/wireguard/{server}/{peer}", func(w http.ResponseWriter, r *http.Request) {
		var f netd.PeerFile
		err := s.Call(rpc.NetdAPI, "peer-file", netd.PeerName{Server: r.PathValue("server"), Peer: r.PathValue("peer")}, &f, quick)
		answer(w, &f, err)
	})
	private.HandleFunc("GET /api/packages", func(w http.ResponseWriter, r *http.Request) {
		var p netd.PackagesStatus
		err := s.Call(rpc.NetdAPI, "packages", nil, &p, quick)
		answer(w, &p, err)
	})
	for path, op := range map[string]string{"fetch": "package-fetch", "wipe": "package-wipe"} {
		private.HandleFunc("POST /api/packages/"+path, func(w http.ResponseWriter, r *http.Request) {
			var q struct {
				Name string `json:"name"`
			}
			if read(w, r, &q) {
				answer(w, nil, s.Call(rpc.NetdAPI, op, q.Name, nil, time.Minute))
			}
		})
	}
	private.HandleFunc("GET /api/update", func(w http.ResponseWriter, r *http.Request) {
		var u netd.UpdateStatus
		err := s.Call(rpc.NetdAPI, "update", nil, &u, quick)
		answer(w, &u, err)
	})
	for path, op := range map[string]string{"update/check": "update-check", "update/install": "update-install", "restart": "restart"} {
		private.HandleFunc("POST /api/"+path, func(w http.ResponseWriter, r *http.Request) {
			answer(w, nil, s.Call(rpc.NetdAPI, op, nil, nil, time.Minute))
		})
	}
	private.HandleFunc("POST /api/tailscale/login", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Key string `json:"key"` // an auth key; empty: the status gets a link
		}
		if read(w, r, &q) {
			answer(w, nil, s.Call(rpc.NetdAPI, "tailscale-login", q.Key, nil, time.Minute))
		}
	})
	private.HandleFunc("POST /api/tailscale/logout", func(w http.ResponseWriter, r *http.Request) {
		answer(w, nil, s.Call(rpc.NetdAPI, "tailscale-logout", nil, nil, time.Minute))
	})
	private.HandleFunc("POST /api/netbird/login", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Key string `json:"key"` // a setup key; empty: the status gets a link
		}
		if read(w, r, &q) {
			answer(w, nil, s.Call(rpc.NetdAPI, "netbird-login", q.Key, nil, 2*time.Minute))
		}
	})
	// The template holds nothing of this router, only what to ask for.
	private.HandleFunc("GET /api/zabbix/template", func(w http.ResponseWriter, r *http.Request) {
		active := r.URL.Query().Get("active") == "1"
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Disposition", `attachment; filename="thermopylae-os-zabbix`+map[bool]string{true: "-active"}[active]+`.json"`)
		w.Write(zabbix.Template(active))
	})
	private.HandleFunc("POST /api/suricata/rules", func(w http.ResponseWriter, r *http.Request) {
		answer(w, nil, s.Call(rpc.NetdAPI, "suricata-rules", nil, nil, time.Minute))
	})
	private.HandleFunc("POST /api/netbird/logout", func(w http.ResponseWriter, r *http.Request) {
		answer(w, nil, s.Call(rpc.NetdAPI, "netbird-logout", nil, nil, time.Minute))
	})
	private.HandleFunc("POST /api/crowdsec/block", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Address string `json:"address"`
			Hours   int    `json:"hours"`
		}
		if read(w, r, &q) {
			answer(w, nil, s.Call(rpc.NetdAPI, "crowdsec-block", q, nil, time.Minute))
		}
	})
	private.HandleFunc("POST /api/crowdsec/unblock", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Address string `json:"address"`
		}
		if read(w, r, &q) {
			answer(w, nil, s.Call(rpc.NetdAPI, "crowdsec-unblock", q.Address, nil, time.Minute))
		}
	})
	private.HandleFunc("POST /api/crowdsec/enroll", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Key string `json:"key"` // from the CrowdSec console
		}
		if read(w, r, &q) {
			answer(w, nil, s.Call(rpc.NetdAPI, "crowdsec-enroll", q.Key, nil, 3*time.Minute))
		}
	})
	private.HandleFunc("GET /api/queues/test", func(w http.ResponseWriter, r *http.Request) {
		var q netd.QueueTests
		err := s.Call(rpc.NetdAPI, "queue-tests", nil, &q, quick)
		answer(w, &q, err)
	})
	private.HandleFunc("POST /api/queues/test", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			WAN string `json:"wan"` // the speed test server is always ours to choose
		}
		if read(w, r, &q) {
			var t netd.QueueTest
			err := s.Call(rpc.NetdAPI, "queue-test", netd.QueueTestArgs{WAN: q.WAN}, &t, 2*time.Minute)
			answer(w, &t, err)
		}
	})
	s.cloudRoutes(private)
	s.assistantRoutes(private)
	s.captureRoutes(private)
	s.tftpRoutes(private)
	s.toolRoutes(private)
	private.HandleFunc("POST /api/terminal", s.openTerminal)
	private.HandleFunc("GET /api/terminal/{id}", s.readTerminal)
	private.HandleFunc("POST /api/terminal/{id}", s.writeTerminal)
	private.HandleFunc("DELETE /api/terminal/{id}", s.closeTerminal)
	private.HandleFunc("GET /api/events", s.events)
	private.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		fail(w, http.StatusNotFound, "there is no such request")
	})

	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/login", s.login)
	mux.HandleFunc("POST /api/logout", s.logout)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		if !s.sessions.valid(r) {
			fail(w, http.StatusUnauthorized, "please log in")
			return
		}
		private.ServeHTTP(w, r)
	})
	mux.HandleFunc("/", s.page)

	// Other websites open in the same browser must not be able to send requests.
	origin := http.NewCrossOriginProtection()
	origin.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fail(w, http.StatusForbidden, "this request came from another website")
	}))
	inner := origin.Handler(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			h.Set("Cache-Control", "no-store")
		}
		// Whoever has not logged in cannot make us read more than a name and a password.
		limit := int64(1 << 20)
		switch login := r.Method == http.MethodPost && r.URL.Path == "/api/login"; {
		case login:
			limit = 4 << 10
		case r.ContentLength != 0 && !s.sessions.valid(r):
			// The server reads what is left of a body before and after it answers.
			// Not here: answer at once, and hang up on a slow one.
			h.Set("Connection", "close")
			http.NewResponseController(w).SetReadDeadline(time.Now().Add(time.Second))
			fail(w, http.StatusUnauthorized, "please log in")
			return
		case isUpload(r):
			limit = tftp.MostFile + 1<<10 // the store says it better
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		inner.ServeHTTP(w, r)
	})
}

// ---- answers

func send(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, status int, text string) {
	send(w, status, map[string]string{"error": text})
}

// answer sends v, or nothing if v is nil, or the error. What a daemon refused
// is for the user to read; a daemon that does not answer is our problem.
func answer(w http.ResponseWriter, v any, err error) {
	var refused *rpc.Error
	switch {
	case errors.As(err, &refused):
		status := refused.Code
		if status < 400 || status > 499 {
			status = http.StatusUnprocessableEntity
		}
		fail(w, status, refused.Text)
	case err != nil:
		log.Print(err)
		fail(w, http.StatusServiceUnavailable, "the router is busy or restarting a service, please try again")
	case v == nil:
		w.WriteHeader(http.StatusNoContent)
	default:
		send(w, http.StatusOK, v)
	}
}

func read(w http.ResponseWriter, r *http.Request, v any) bool {
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	err := d.Decode(v)
	if err == nil {
		if _, e := d.Token(); e != io.EOF {
			err = errors.New("text after the end")
		}
	}
	if err != nil {
		fail(w, http.StatusBadRequest, "the request is not valid: "+err.Error())
	}
	return err == nil
}

// ---- configuration

// pings asks for the history of the health check's pings; range is 1h unless said.
func (s *Server) pings(r *http.Request) (*ping.History, error) {
	span := r.URL.Query().Get("range")
	if span == "" {
		span = "1h"
	}
	if _, ok := ping.Ranges[span]; !ok {
		return nil, &rpc.Error{Text: "the range must be one of 1h, 1d, 7d, 30d, 1y", Code: 400}
	}
	var h ping.History
	if err := s.Call(rpc.NetdAPI, "ping", span, &h, quick); err != nil {
		return nil, err
	}
	return &h, nil
}

func (s *Server) config(w http.ResponseWriter, gen int) {
	var c netd.Configuration
	err := s.Call(rpc.NetdAPI, "config", gen, &c, quick)
	answer(w, &c, err)
}

var nonce = regexp.MustCompile(`^[A-Za-z0-9-]{16,64}$`)

func (s *Server) commit(w http.ResponseWriter, r *http.Request) {
	var q struct {
		Base    *int            `json:"base"`
		Config  json.RawMessage `json:"config"`
		Seconds int             `json:"seconds"`
		Nonce   string          `json:"nonce"`
	}
	if !read(w, r, &q) {
		return
	}
	if q.Base == nil || len(q.Config) == 0 {
		fail(w, http.StatusBadRequest, "base and config are needed")
		return
	}
	if q.Nonce != "" && !nonce.MatchString(q.Nonce) {
		fail(w, http.StatusBadRequest, "the nonce must be 16 to 64 letters, digits or -")
		return
	}
	if q.Seconds == 0 {
		q.Seconds = 60
	}
	// The guard checks this again. Asking first avoids storing a useless generation.
	st, err := s.status(0)
	if err != nil {
		answer(w, nil, err)
		return
	}
	var gen int
	switch {
	case st.Pending != nil:
		// Browsers repeat a request by themselves if the connection breaks before
		// the answer, which is exactly what a change can cause. The guard knows by
		// the nonce whether this is the change that is waiting.
		gen = st.Pending.To
	case st.Gen != *q.Base:
		fail(w, http.StatusConflict, guard.Outdated)
		return
	default:
		if err := s.Call(rpc.NetdAPI, "prepare", q.Config, &gen, slow); err != nil {
			answer(w, nil, err)
			return
		}
	}
	var p store.Pending
	if err := s.Call(rpc.GuardAPI, "commit", guard.Request{Gen: gen, Seconds: q.Seconds, Base: q.Base, Nonce: q.Nonce}, &p, slow); err != nil {
		answer(w, nil, err)
		return
	}
	w.Header().Set("Connection", "close") // as for the status during a change
	answer(w, map[string]any{"gen": p.To, "nonce": p.Nonce, "seconds": q.Seconds}, nil)
}

func parseVPN(w http.ResponseWriter, r *http.Request) {
	var q struct {
		Name string `json:"name"`
		Text string `json:"text"`
	}
	if !read(w, r, &q) {
		return
	}
	v, notes, err := config.ImportWireGuard(q.Name, q.Text)
	if err != nil {
		fail(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	b, _ := json.Marshal(v)
	entry := map[string]any{}
	json.Unmarshal(b, &entry)
	delete(entry, "path") // chosen by whoever adds it to a configuration
	if notes == nil {
		notes = []string{}
	}
	answer(w, map[string]any{"vpn": entry, "notes": notes}, nil)
}

// parseCompose turns a compose file into containers for the draft the page
// edits, which may have a network for containers that is not applied yet.
func parseCompose(w http.ResponseWriter, r *http.Request) {
	var q struct {
		Text    string          `json:"text"`
		Network string          `json:"network"`
		Config  json.RawMessage `json:"config"`
	}
	if !read(w, r, &q) {
		return
	}
	var c config.Config
	if err := json.Unmarshal(q.Config, &c); err != nil {
		fail(w, http.StatusBadRequest, "the request is not valid: "+err.Error())
		return
	}
	res, err := compose.Convert([]byte(q.Text), &c, q.Network)
	if err != nil {
		fail(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	answer(w, res, nil)
}

// ---- status

// status asks the daemons, unless an answer younger than maxAge is at hand.
func (s *Server) status(maxAge time.Duration) (*Status, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cached != nil && time.Since(s.cachedAt) < maxAge {
		return s.cached, nil
	}
	st := new(Status)
	if err := s.Call(rpc.NetdAPI, "status", nil, &st.Status, quick); err != nil {
		return nil, err
	}
	var g guard.Status
	if err := s.Call(rpc.GuardAPI, "status", nil, &g, quick); err != nil {
		return nil, err
	}
	if g.Pending != nil {
		st.Pending, st.Left = &Pending{g.Pending.From, g.Pending.To}, g.Left
	}
	s.cached, s.cachedAt = st, time.Now()
	return st, nil
}

// ---- pages

func (s *Server) page(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		fail(w, http.StatusMethodNotAllowed, "there is nothing to send here")
		return
	}
	name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	if strings.HasPrefix(name, "assets/") {
		if _, err := fs.Stat(s.Web, name); err != nil {
			http.NotFound(w, r) // a page from before an update must not get HTML as its script
			return
		}
	}
	if i, err := fs.Stat(s.Web, name); name == "" || err != nil || i.IsDir() {
		name = "index.html" // the pages inside the web interface have addresses, too
	}
	data, err := fs.ReadFile(s.Web, name)
	if err != nil {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusNotFound)
		io.WriteString(w, "This version of thermopylae-os has no web interface yet. Use the console or SSH: sudo thermo\n")
		return
	}
	if strings.HasPrefix(name, "assets/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable") // their names change with their content
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(data))
}

func address(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
