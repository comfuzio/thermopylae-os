package api

import (
	"net/http"
	"net/netip"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/netd"
	"github.com/comfuzio/thermopylae-os/internal/rpc"
	"github.com/comfuzio/thermopylae-os/internal/tools"
)

func (s *Server) toolRoutes(private *http.ServeMux) {
	private.HandleFunc("GET /api/tools", func(w http.ResponseWriter, r *http.Request) {
		var last *tools.Result
		err := s.Call(rpc.NetdAPI, "tools", nil, &last, quick)
		answer(w, struct {
			Last *tools.Result `json:"last"`
		}{last}, err)
	})
	private.HandleFunc("POST /api/tools", func(w http.ResponseWriter, r *http.Request) {
		var q tools.Wish
		if !read(w, r, &q) {
			return
		}
		q.Client, q.Router = connection(r)
		if q.Client.Is4() != q.Router.Is4() {
			q.Client, q.Router = netip.Addr{}, netip.Addr{}
		}
		answer(w, nil, s.Call(rpc.NetdAPI, "tool", q, nil, time.Minute))
	})
	private.HandleFunc("GET /api/speed-server", func(w http.ResponseWriter, r *http.Request) {
		var v netd.SpeedTest
		err := s.Call(rpc.NetdAPI, "speed-server", nil, &v, quick)
		answer(w, &v, err)
	})
	private.HandleFunc("POST /api/speed-server", func(w http.ResponseWriter, r *http.Request) {
		var q netd.SpeedWish
		if read(w, r, &q) {
			answer(w, nil, s.Call(rpc.NetdAPI, "speed-server-set", q, nil, time.Minute))
		}
	})
	private.HandleFunc("POST /api/dhcp/clear", func(w http.ResponseWriter, r *http.Request) {
		var q netd.DHCPWish
		if read(w, r, &q) {
			var v netd.DHCPDone
			err := s.Call(rpc.NetdAPI, "dhcp-clear", q, &v, time.Minute)
			answer(w, &v, err)
		}
	})
	private.HandleFunc("POST /api/report", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Hide *bool `json:"hide"`
		}
		if !read(w, r, &q) {
			return
		}
		var p netd.Report
		err := s.Call(rpc.NetdAPI, "report", q.Hide == nil || *q.Hide, &p, 2*time.Minute)
		answer(w, &p, err)
	})
	private.HandleFunc("POST /api/tools/stop", func(w http.ResponseWriter, r *http.Request) {
		answer(w, nil, s.Call(rpc.NetdAPI, "tool-stop", nil, nil, time.Minute))
	})
}
