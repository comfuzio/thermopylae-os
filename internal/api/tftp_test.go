package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/comfuzio/thermopylae-os/internal/tftp"
)

func TestTFTP(t *testing.T) {
	was, wasLog := files, tftpLogFile
	defer func() { files, tftpLogFile = was, wasLog }()
	files = &tftp.Store{Dir: t.TempDir(), Free: func(string) (int64, error) { return 100 << 30, nil }}
	tftpLogFile = filepath.Join(t.TempDir(), "requests.json")
	os.WriteFile(tftpLogFile, []byte(`[{"address":"10.0.30.5","file":"a","result":"sent"},{"address":"10.0.30.5","file":"b","result":"missing"}]`), 0o600)

	f, _, b := start(t)
	large := strings.Repeat("x", 3<<20) // more than any other request may have
	b.want(401, "GET", "/api/tftp", "")
	b.want(401, "PUT", "/api/tftp/files/a", large)
	b.want(401, "DELETE", "/api/tftp/files", "")
	b.want(401, "DELETE", "/api/tftp/files/a", "")
	b.want(401, "POST", "/api/tftp/unzip", `{"name":"a"}`)
	b.want(204, "POST", "/api/login", right)

	b.want(204, "PUT", "/api/tftp/files/Ringtones/a%20b.raw", large)
	b.want(204, "PUT", "/api/tftp/files/x.cnf", "1")
	var v TFTP
	if err := json.Unmarshal([]byte(b.want(200, "GET", "/api/tftp", "")), &v); err != nil {
		t.Fatal(err)
	}
	if len(v.Files) != 2 || v.Files[0].Name != "Ringtones/a b.raw" || v.Files[0].Size != 3<<20 || v.MostFile != 500<<20 {
		t.Errorf("%+v", v)
	}
	if len(v.Requests) != 2 || v.Requests[0].File != "b" {
		t.Errorf("the newest is not first: %+v", v.Requests)
	}
	for _, name := range []string{"..%2f..%2fetc%2fx", "%2fetc%2fx", ".new", "a%5cb", "a%00", ""} {
		b.want(422, "PUT", "/api/tftp/files/"+name, "x")
	}
	b.want(422, "POST", "/api/tftp/unzip", `{"name":"x.cnf"}`)
	b.want(400, "POST", "/api/tftp/unzip", `{"file":"x.cnf"}`)
	b.want(422, "DELETE", "/api/tftp/files/absent", "")
	b.want(204, "DELETE", "/api/tftp/files/x.cnf", "")
	b.want(204, "DELETE", "/api/tftp/files", "")
	if l, err := files.List(); err != nil || len(l) != 0 {
		t.Error(l, err)
	}
	b.want(204, "POST", "/api/tftp", `{"on":true,"minutes":60}`)
	if f.asked != `tftp-set {"on":true,"minutes":60}` {
		t.Error(f.asked)
	}
	// Only a file may be large.
	b.want(400, "POST", "/api/tftp", `{"on":true,"minutes":60`+strings.Repeat(" ", 2<<20)+"}")
}
