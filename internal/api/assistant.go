package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/assistant"
	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/netd"
	"github.com/comfuzio/thermopylae-os/internal/rpc"
)

// The assistant. This process builds what may leave the router, from a
// configuration that has no secrets in it, and checks what comes back.
// thermo-assistant keeps the key and talks to the provider; it sends a question
// only after the owner saw it, byte for byte.

var listClients = clients // tests replace it

const askTime = 6 * time.Minute // big local models are slow

func (s *Server) assistantRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/assistant", func(w http.ResponseWriter, r *http.Request) {
		var st assistant.Status
		answer(w, &st, s.Call(rpc.Assistant, "status", nil, &st, quick))
	})
	mux.HandleFunc("POST /api/assistant/settings", func(w http.ResponseWriter, r *http.Request) {
		var c assistant.Change
		if !read(w, r, &c) {
			return
		}
		var st assistant.Status
		answer(w, &st, s.Call(rpc.Assistant, "settings", c, &st, quick))
	})
	mux.HandleFunc("POST /api/assistant/models", func(w http.ResponseWriter, r *http.Request) {
		l := []string{}
		err := s.Call(rpc.Assistant, "models", nil, &l, 2*time.Minute)
		answer(w, l, err)
	})
	mux.HandleFunc("POST /api/assistant/preview", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Question string `json:"question"`
			Devices  bool   `json:"devices"` // the owner chose to send the devices' names
		}
		if !read(w, r, &q) {
			return
		}
		sum, _, err := s.summary(q.Devices)
		if err != nil {
			answer(w, nil, err)
			return
		}
		b, _ := assistant.Marshal(sum)
		var p assistant.Preview
		answer(w, &p, s.Call(rpc.Assistant, "preview", assistant.Question{Text: q.Question, Context: b}, &p, quick))
	})
	mux.HandleFunc("POST /api/assistant/ask", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			ID string `json:"id"`
		}
		if !read(w, r, &q) {
			return
		}
		var reply assistant.Reply
		if err := s.Call(rpc.Assistant, "send", q.ID, &reply, askTime); err != nil {
			answer(w, nil, err)
			return
		}
		a := assistant.Read(reply.Text)
		if a.Proposal != nil {
			s.check(a.Proposal)
		}
		answer(w, a, nil)
	})
}

// summary is what the assistant may learn: the configuration without secrets
// and personal addresses, the state of the connections, and the devices' names
// if the owner wants.
func (s *Server) summary(devices bool) (*assistant.Summary, *netd.Configuration, error) {
	var c netd.Configuration
	if err := s.Call(rpc.NetdAPI, "config", 0, &c, quick); err != nil {
		return nil, nil, err
	}
	st, err := s.status(5 * time.Second)
	if err != nil {
		return nil, nil, err
	}
	conf, _, err := assistant.Redact(c.Config)
	if err != nil {
		return nil, nil, err
	}
	sum := &assistant.Summary{Configuration: conf, Status: assistant.SummaryStatus{
		Generation: c.Gen, Mode: st.Mode, Pending: st.Pending != nil, WANs: []assistant.LinkStatus{}, VPNs: []assistant.LinkStatus{}}}
	if st.System != nil {
		sum.Status.Version = st.System.Version
	}
	for _, x := range st.WANs {
		sum.Status.WANs = append(sum.Status.WANs, assistant.LinkStatus{Name: x.Name, Up: x.Up, Service: x.Service, Problem: assistant.Clean(x.Problem, 200)})
	}
	for _, x := range st.VPNs {
		sum.Status.VPNs = append(sum.Status.VPNs, assistant.LinkStatus{Name: x.Name, Up: x.Up})
	}
	if devices {
		l, err := listClients(c.Config)
		if err != nil {
			return nil, nil, err
		}
		var d []assistant.Device
		for _, x := range l {
			d = append(d, assistant.Device{Name: x.Hostname, IP: x.IP.String(), Network: x.Network})
		}
		sum.Untrusted = assistant.Devices(d)
	}
	return sum, &c, nil
}

// check turns a proposal into a configuration the review page can show, or
// says why the router would refuse it. It is never applied here.
func (s *Server) check(p *assistant.Proposal) {
	var c netd.Configuration
	if err := s.Call(rpc.NetdAPI, "config", 0, &c, quick); err != nil {
		p.Config, p.Problem = nil, "the router could not check this proposal"
		return
	}
	p.Gen = c.Gen
	// As the AI wrote it: putting the placeholders back reads it into a map,
	// where a key that appears twice is lost.
	if err := config.Exact(p.Config); err != nil {
		p.Config, p.Problem = nil, "This proposal cannot be used: "+err.Error()
		return
	}
	// Before the placeholders become your own values again.
	if l := assistant.Secrets(p.Config); l != nil {
		p.Config, p.Problem = nil, "This proposal sets passwords or keys ("+strings.Join(l, ", ")+"), which only you may enter. Nothing of it is used."
		return
	}
	_, ph, err := assistant.Redact(c.Config)
	if err == nil {
		p.Config, err = assistant.Restore(p.Config, ph)
	}
	if err == nil {
		p.Config, err = parsed(p.Config)
	}
	if err != nil {
		p.Config, p.Problem = nil, "This proposal cannot be used: "+err.Error()
		return
	}
	if err := s.Call(rpc.NetdAPI, "check", p.Config, nil, quick); err != nil {
		if e, ok := err.(*rpc.Error); ok {
			p.Problem = e.Text
		} else {
			p.Problem = "the router could not check this proposal"
		}
	}
}

// parsed is the proposal as the router reads it, which is what the review
// shows. Names that the router would read in another way than the web
// interface, such as "Management" or a key twice, are refused first.
func parsed(raw json.RawMessage) (json.RawMessage, error) {
	if err := config.Exact(raw); err != nil {
		return nil, err
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	var c config.Config
	if err := d.Decode(&c); err != nil {
		return nil, err
	}
	return assistant.Marshal(&c)
}
