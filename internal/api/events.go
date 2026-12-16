package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/netd"
	"github.com/comfuzio/thermopylae-os/internal/rpc"
)

type rate struct {
	RX uint64 `json:"rx_bps"` // bits per second
	TX uint64 `json:"tx_bps"`
}

// counters reads the bytes received and sent by each interface.
func counters(text string) map[string][2]uint64 {
	out := map[string][2]uint64{}
	for line := range strings.Lines(text) {
		name, rest, ok := strings.Cut(line, ":")
		f := strings.Fields(rest)
		if !ok || len(f) < 9 {
			continue
		}
		rx, _ := strconv.ParseUint(f[0], 10, 64)
		tx, _ := strconv.ParseUint(f[8], 10, 64)
		out[strings.TrimSpace(name)] = [2]uint64{rx, tx}
	}
	return out
}

// rates covers the ports and VPNs of st. A counter that went backwards belongs
// to an interface that was created again.
func rates(st *Status, old, now map[string][2]uint64, seconds float64) map[string]rate {
	names := []string{}
	for _, p := range st.Ports {
		names = append(names, p.Name)
	}
	for _, v := range st.VPNs {
		names = append(names, v.Name)
	}
	out := map[string]rate{}
	for _, n := range names {
		a, had := old[n]
		b, has := now[n]
		if !had || !has || b[0] < a[0] || b[1] < a[1] || seconds <= 0 {
			out[n] = rate{}
			continue
		}
		out[n] = rate{uint64(float64(b[0]-a[0]) * 8 / seconds), uint64(float64(b[1]-a[1]) * 8 / seconds)}
	}
	return out
}

// events streams status changes, throughput and messages until the browser
// leaves or the session ends.
func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	select {
	case s.streams <- struct{}{}:
		defer func() { <-s.streams }()
	default:
		fail(w, http.StatusServiceUnavailable, "too many open pages")
		return
	}
	out := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream")
	put := func(name, id string, v any) bool {
		b, _ := json.Marshal(v)
		if id != "" {
			id = "id: " + id + "\n"
		}
		out.SetWriteDeadline(time.Now().Add(15 * time.Second))
		_, err := fmt.Fprintf(w, "%sevent: %s\ndata: %s\n\n", id, name, b)
		return err == nil && out.Flush() == nil
	}

	// A browser that reconnects says which message it saw last.
	seen, _ := strconv.ParseInt(r.Header.Get("Last-Event-ID"), 10, 64)
	var sent *Status
	var before map[string][2]uint64
	var at time.Time
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for n := 0; ; n++ {
		if n%2 == 0 {
			age := 1500 * time.Millisecond // several open pages share one question
			if n == 0 {
				age = 0 // the page may have been opened right after a change
			}
			st, err := s.status(age)
			if err == nil && changed(sent, st) {
				if !put("status", "", st) {
					return
				}
				sent = st
			}
			var l []netd.Event
			if s.Call(rpc.NetdAPI, "events", seen, &l, quick) == nil {
				for _, e := range l {
					if !put("event", fmt.Sprint(e.ID), e) {
						return
					}
					seen = e.ID
				}
			}
		}
		if b, err := os.ReadFile("/proc/net/dev"); err == nil && sent != nil {
			now, t := counters(string(b)), time.Now()
			if before != nil && !put("traffic", "", rates(sent, before, now, t.Sub(at).Seconds())) {
				return
			}
			before, at = now, t
		}
		select {
		case <-r.Context().Done():
			return
		case <-tick.C:
		}
		if !s.sessions.valid(r) {
			return
		}
	}
}

// changed ignores the countdown, which the browser runs by itself.
func changed(a, b *Status) bool {
	if a == nil {
		return true
	}
	x, y := *a, *b
	x.Left, y.Left = 0, 0
	return !reflect.DeepEqual(x, y)
}
