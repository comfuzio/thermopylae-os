package netd

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/store"
)

func TestCakeArguments(t *testing.T) {
	for _, c := range []struct {
		w        config.WAN
		up, down string
	}{
		{config.WAN{Addressing: "dhcp", DownKbit: 100000, UpKbit: 20000},
			"bandwidth 19000kbit diffserv4 dual-srchost nat overhead 38 mpu 84 noatm",
			"bandwidth 90000kbit besteffort dual-dsthost nat ingress overhead 38 mpu 84 noatm"},
		{config.WAN{Addressing: "pppoe", VLAN: 835, DownKbit: 50000, UpKbit: 5000, Queues: &config.Queues{Link: "vdsl"}},
			"bandwidth 4750kbit diffserv4 dual-srchost nat overhead 34 ptm", ""},
		{config.WAN{Addressing: "pppoe", DownKbit: 24000, UpKbit: 1000, Queues: &config.Queues{Link: "adsl"}},
			"bandwidth 950kbit diffserv4 dual-srchost nat overhead 40 atm", ""},
		{config.WAN{Addressing: "dhcp", VLAN: 10, DownKbit: 1000000, UpKbit: 50000, Queues: &config.Queues{Link: "docsis"}},
			"bandwidth 47500kbit diffserv4 dual-srchost nat overhead 22 mpu 64 noatm", ""},
	} {
		up, down := cake(c.w)
		if strings.Join(up, " ") != c.up || (c.down != "" && strings.Join(down, " ") != c.down) {
			t.Errorf("%+v:\n%s\n%s", c.w, up, down)
		}
	}
}

func TestQueuesAreNotPartOfThePlan(t *testing.T) {
	w := config.WAN{Port: "wan1", Path: 1, Addressing: "dhcp", DownKbit: 100000, UpKbit: 20000}
	p := wanPlan(&w)
	w.DownKbit, w.UpKbit, w.Queues = 50000, 10000, &config.Queues{Off: true, Link: "vdsl"}
	if wanPlan(&w) != p {
		t.Error("new speeds would interrupt the connection:", p, wanPlan(&w))
	}
}

func TestPingTimes(t *testing.T) {
	out := `PING 9.9.9.9 (9.9.9.9) from 198.51.100.2 wan1: 56(84) bytes of data.
64 bytes from 9.9.9.9: icmp_seq=1 ttl=59 time=12.4 ms
64 bytes from 9.9.9.9: icmp_seq=2 ttl=59 time=210 ms
From 198.51.100.1 icmp_seq=3 Destination Host Unreachable

--- 9.9.9.9 ping statistics ---
rtt min/avg/max/mdev = 12.4/111.2/210.0/98.8 ms
`
	if got := pingTimes(out); len(got) != 2 || got[0] != 12.4 || got[1] != 210 {
		t.Error(got)
	}
}

// The load moves data both ways and counts it, until it is told to stop.
func TestLoad(t *testing.T) {
	var got atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "GET" && r.URL.Path == "/__down":
			n, _ := strconv.Atoi(r.URL.Query().Get("bytes"))
			w.Header().Set("Content-Length", strconv.Itoa(n))
			io.CopyN(w, &zeros{left: n, n: new(atomic.Int64)}, int64(n))
		case r.Method == "POST" && r.URL.Path == "/__up":
			n, _ := io.Copy(io.Discard, r.Body)
			got.Add(n)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	for name, load := range map[string]func(context.Context, *http.Client, string, *atomic.Int64) error{"download": download, "upload": upload} {
		var n atomic.Int64
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		err := load(ctx, srv.Client(), srv.URL, &n)
		cancel()
		if n.Load() < 1<<20 || (err != nil && ctx.Err() == nil) {
			t.Errorf("%s: %d bytes, %v", name, n.Load(), err)
		}
	}
	if got.Load() == 0 {
		t.Error("nothing arrived")
	}
	var n atomic.Int64
	if err := download(context.Background(), srv.Client(), srv.URL+"/nothing", &n); err == nil {
		t.Error("a server without the test must fail")
	}
}

func TestQueueTestServer(t *testing.T) {
	d := New(store.Store{Dir: t.TempDir()})
	for _, s := range []string{"ftp://x", "https://user@x", "https://x/path", "https://x?q", "https://"} {
		if _, err := d.TestQueues(QueueTestArgs{WAN: "wan1", Server: s}); err == nil || !strings.Contains(err.Error(), "server") {
			t.Error(s, err)
		}
	}
	if _, err := d.TestQueues(QueueTestArgs{WAN: "wan1"}); err == nil || !strings.Contains(err.Error(), "no internet connection") {
		t.Error(err)
	}
}
