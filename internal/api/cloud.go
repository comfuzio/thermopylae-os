package api

import (
	"net/http"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/cloud"
	"github.com/comfuzio/thermopylae-os/internal/netd"
	"github.com/comfuzio/thermopylae-os/internal/rpc"
)

// CloudStatus is the link to the cloud, and what the cloud gets or would get.
type CloudStatus struct {
	netd.CloudSettings
	cloud.Status
}

func (s *Server) cloudRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/cloud", func(w http.ResponseWriter, r *http.Request) {
		var c CloudStatus
		err := s.Call(rpc.NetdAPI, "cloud", nil, &c.CloudSettings, quick)
		if err == nil && c.Supported {
			err = s.Call(rpc.Cloud, "status", nil, &c.Status, quick)
		}
		answer(w, &c, err)
	})
	mux.HandleFunc("POST /api/cloud/link", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Code    string `json:"code"`
			Updates bool   `json:"updates"` // the cloud may start updates
		}
		if !read(w, r, &q) {
			return
		}
		var c cloud.Status
		err := s.Call(rpc.Cloud, "status", nil, &c, quick)
		if err == nil && !c.Linked { // else it is refused, and must not change this
			err = s.Call(rpc.NetdAPI, "cloud-updates", q.Updates, nil, quick)
		}
		if err == nil {
			err = s.Call(rpc.Cloud, "link", q.Code, nil, 2*time.Minute)
		}
		answer(w, nil, err)
	})
	mux.HandleFunc("POST /api/cloud/unlink", func(w http.ResponseWriter, r *http.Request) {
		var u cloud.Unlinked
		err := s.Call(rpc.Cloud, "unlink", nil, &u, time.Minute)
		if err == nil {
			err = s.Call(rpc.NetdAPI, "cloud-updates", false, nil, quick)
		}
		answer(w, &u, err)
	})
	mux.HandleFunc("POST /api/cloud/updates", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			On bool `json:"on"`
		}
		if read(w, r, &q) {
			answer(w, nil, s.Call(rpc.NetdAPI, "cloud-updates", q.On, nil, quick))
		}
	})
}
