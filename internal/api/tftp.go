package api

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/foreign"
	"github.com/comfuzio/thermopylae-os/internal/netd"
	"github.com/comfuzio/thermopylae-os/internal/rpc"
	"github.com/comfuzio/thermopylae-os/internal/tftp"
)

// Files for IP phones and other devices. This process stores them; the TFTP
// server, another one, only reads them.

// files is where they are. Tests replace it, and the list of requests.
var (
	files       = &tftp.Store{Dir: tftp.Dir, Free: tftp.Free}
	tftpLogFile = tftp.LogFile
)

const uploads = "/api/tftp/files/"

// TFTP is all that the page about files shows.
type TFTP struct {
	netd.TFTPStatus
	Files []tftp.File `json:"files"`
	// The limits: bytes of one file, and of all.
	MostFile int64 `json:"most_file"`
	MostAll  int64 `json:"most_all"`
	// Requests of devices, the newest first.
	Requests []tftp.Request `json:"requests"`
}

func (s *Server) tftpRoutes(private *http.ServeMux) {
	private.HandleFunc("GET /api/tftp", func(w http.ResponseWriter, r *http.Request) {
		v := TFTP{MostFile: tftp.MostFile, MostAll: tftp.MostAll, Requests: []tftp.Request{}}
		err := s.Call(rpc.NetdAPI, "tftp", nil, &v.TFTPStatus, quick)
		if err == nil {
			v.Files, err = files.List()
		}
		var asked []tftp.Request
		foreign.ReadJSON(tftpLogFile, &asked)
		for i := range asked {
			v.Requests = append(v.Requests, asked[len(asked)-1-i])
		}
		answer(w, &v, err)
	})
	private.HandleFunc("POST /api/tftp", func(w http.ResponseWriter, r *http.Request) {
		var q netd.TFTPWish
		if read(w, r, &q) {
			answer(w, nil, s.Call(rpc.NetdAPI, "tftp-set", q, nil, time.Minute))
		}
	})
	private.HandleFunc("PUT "+uploads+"{name...}", func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength > tftp.MostFile {
			w.Header().Set("Connection", "close")
		}
		stored(w, files.Put(r.PathValue("name"), &patient{r.Body, http.NewResponseController(w)}))
	})
	private.HandleFunc("DELETE "+uploads+"{name...}", func(w http.ResponseWriter, r *http.Request) {
		stored(w, files.Delete(r.PathValue("name")))
	})
	private.HandleFunc("DELETE /api/tftp/files", func(w http.ResponseWriter, r *http.Request) { stored(w, files.Clear()) })
	private.HandleFunc("POST /api/tftp/unzip", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Name string `json:"name"`
		}
		if !read(w, r, &q) {
			return
		}
		http.NewResponseController(w).SetWriteDeadline(time.Now().Add(15 * time.Minute))
		n, err := files.Unzip(q.Name)
		if err != nil {
			stored(w, err)
			return
		}
		answer(w, map[string]int{"files": n}, nil)
	})
}

// isUpload tells whether a request may be as large as a file.
func isUpload(r *http.Request) bool {
	return r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, uploads)
}

func stored(w http.ResponseWriter, err error) {
	var no *tftp.Refused
	var large *http.MaxBytesError
	switch {
	case errors.As(err, &no):
		err = &rpc.Error{Text: no.Text, Code: http.StatusUnprocessableEntity}
	case errors.As(err, &large):
		err = &rpc.Error{Text: "the file is too large", Code: http.StatusRequestEntityTooLarge}
	case errors.Is(err, tftp.Busy):
		err = &rpc.Error{Text: err.Error(), Code: http.StatusConflict}
	}
	answer(w, nil, err)
}

// patient reads a large body: it may take long, but not stand still.
type patient struct {
	r io.Reader
	c *http.ResponseController
}

func (p *patient) Read(b []byte) (int, error) {
	p.c.SetReadDeadline(time.Now().Add(30 * time.Second))
	return p.r.Read(b)
}
