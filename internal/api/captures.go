package api

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/capture"
	"github.com/comfuzio/thermopylae-os/internal/netd"
	"github.com/comfuzio/thermopylae-os/internal/rpc"
)

// captureFile is where a recording is. Tests replace it.
var captureFile = capture.File

func (s *Server) captureRoutes(private *http.ServeMux) {
	private.HandleFunc("GET /api/captures", func(w http.ResponseWriter, r *http.Request) {
		var c netd.Captures
		err := s.Call(rpc.NetdAPI, "captures", nil, &c, quick)
		answer(w, &c, err)
	})
	private.HandleFunc("POST /api/captures", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			capture.Wish
			Own bool `json:"own"` // also the connection of this page
		}
		if !read(w, r, &q) {
			return
		}
		q.Client, q.Router = netip.Addr{}, netip.Addr{}
		if !q.Own {
			q.Client, q.Router = connection(r)
		}
		answer(w, nil, s.Call(rpc.NetdAPI, "capture", q.Wish, nil, time.Minute))
	})
	private.HandleFunc("POST /api/captures/stop", func(w http.ResponseWriter, r *http.Request) {
		answer(w, nil, s.Call(rpc.NetdAPI, "capture-stop", nil, nil, time.Minute))
	})
	private.HandleFunc("DELETE /api/captures/{id}", func(w http.ResponseWriter, r *http.Request) {
		answer(w, nil, s.Call(rpc.NetdAPI, "capture-delete", r.PathValue("id"), nil, time.Minute))
	})
	private.HandleFunc("GET /api/captures/{file}", func(w http.ResponseWriter, r *http.Request) {
		id, ok := strings.CutSuffix(r.PathValue("file"), ".pcap")
		path, err := captureFile(id)
		if !ok || err != nil {
			fail(w, http.StatusNotFound, "there is no such recording")
			return
		}
		f, err := os.Open(path)
		if err != nil {
			fail(w, http.StatusNotFound, "there is no such recording, it may have been deleted")
			return
		}
		defer f.Close()
		// A large file takes longer than other answers may.
		http.NewResponseController(w).SetWriteDeadline(time.Now().Add(time.Hour))
		w.Header().Set("Content-Type", "application/vnd.tcpdump.pcap")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="capture-%s.pcap"`, id))
		http.ServeContent(w, r, "", time.Time{}, f)
	})
}

// connection is the two ends of the connection that a request came over.
func connection(r *http.Request) (client, router netip.Addr) {
	c, err1 := netip.ParseAddrPort(r.RemoteAddr)
	here, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	if err1 != nil || !ok {
		return
	}
	l, err := netip.ParseAddrPort(here.String())
	if err != nil {
		return
	}
	return c.Addr().Unmap().WithZone(""), l.Addr().Unmap().WithZone("")
}
