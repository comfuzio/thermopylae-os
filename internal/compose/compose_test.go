package compose

import (
	"encoding/json"
	"net/netip"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/comfuzio/thermopylae-os/internal/config"
)

func router() *config.Config {
	return &config.Config{
		Networks: []config.Network{
			{Name: "lan", VLAN: 10, Address: netip.MustParsePrefix("10.0.10.1/24"), Management: true},
			{Name: "apps", Kind: config.KindContainers, Address: netip.MustParsePrefix("10.89.0.1/24")},
		},
		Containers: []config.Container{{Name: "web", Image: "docker.io/library/nginx", Network: "apps", Address: netip.MustParseAddr("10.89.0.2")}},
	}
}

const file = `# A home service
version: "3.8"
services:
  web:   # taken: becomes web2
    image: nginx:1.27
    ports:
      - "8080:80"
      - 443:443
      - "127.0.0.1:53:53/udp"
    volumes:
      - html:/usr/share/nginx/html:ro
      - ./conf.d:/etc/nginx/conf.d
    environment:
      TZ: Europe/Athens
      GREETING: 'it''s "fine"'
    restart: unless-stopped
    deploy:
      resources:
        limits: {memory: 128M, cpus: '0.5'}
  db:
    image: ghcr.io/example/db@sha256:` + "0123456789012345678901234567890123456789012345678901234567890123" + `
    command: ["serve", "--port", "5432"]
    environment:
      - USER=app
      - PASSWORD
    mem_limit: 1g
    shm_size: 256mb
    depends_on: [web]
volumes:
  html: {}
`

func TestConvert(t *testing.T) {
	r, err := Convert([]byte(file), router(), "")
	if err != nil {
		t.Fatal(err)
	}
	got, _ := json.MarshalIndent(r, "", " ")
	if len(r.Containers) != 2 {
		t.Fatalf("%s", got)
	}
	w, d := r.Containers[0], r.Containers[1]
	want := config.Container{Name: "web2", Image: "docker.io/library/nginx:1.27", Network: "apps", Address: netip.MustParseAddr("10.89.0.3"),
		Ports: []string{"80/tcp", "443/tcp", "53/udp"}, From: []string{"lan"},
		Env:     map[string]string{"TZ": "Europe/Athens", "GREETING": `it's "fine"`},
		Volumes: []string{"html:/usr/share/nginx/html:ro", "conf_d:/etc/nginx/conf.d"}, MemoryMB: 128, CPUs: 0.5}
	if !reflect.DeepEqual(w, want) {
		t.Errorf("web:\n%+v\nwant\n%+v", w, want)
	}
	if d.Image != "ghcr.io/example/db@sha256:0123456789012345678901234567890123456789012345678901234567890123" || d.MemoryMB != 1024 || d.ShmMB != 256 ||
		!reflect.DeepEqual(d.Command, []string{"serve", "--port", "5432"}) || d.Env["USER"] != "app" || d.Address != netip.MustParseAddr("10.89.0.4") || d.From != nil {
		t.Errorf("db: %+v", d)
	}
	notes := strings.Join(r.Notes, "\n")
	for _, s := range []string{"web2: the folder ./conf.d", "db: left out: depends_on", "PASSWORD", "reached from lan at 10.89.0.3"} {
		if !strings.Contains(notes, s) {
			t.Errorf("notes lack %q:\n%s", s, notes)
		}
	}
	// What it makes is a valid configuration.
	raw, err := os.ReadFile("../config/testdata/full.json")
	if err != nil {
		t.Fatal(err)
	}
	c, err := config.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if r, err = Convert([]byte(file), c, "apps"); err != nil {
		t.Fatal(err)
	}
	c.Containers = append(c.Containers, r.Containers...)
	if _, err := config.Parse(c.JSON()); err != nil {
		t.Error(err)
	}
}

func TestRefused(t *testing.T) {
	for _, s := range []string{
		"services:\n  a:\n    image: x\n    privileged: true\n",
		"services:\n  a:\n    image: x\n    network_mode: host\n",
		"services:\n  a:\n    image: x\n    volumes:\n      - /var/run/docker.sock:/var/run/docker.sock\n",
		"services:\n  a:\n    build: .\n",
		"services:\n  a:\n    image: x\n    command: |\n      run\n",
		"services:\n  a: &x\n    image: x\n",
		"services:\n\ta:\n",
		"nothing: here\n",
		"services:\n  a:\n    image: -ea.b/c\n    command: [\"--privileged\", \"--volume=/:/host\", \"localhost/evil:1\"]\n",
		"services:\n  a:\n    image: x\n   bad: indent\n",
	} {
		if _, err := Convert([]byte(s), router(), ""); err == nil {
			t.Errorf("accepted:\n%s", s)
		}
	}
	if _, err := Convert([]byte("services:\n  a:\n    image: x\n"), &config.Config{}, ""); err == nil || !strings.Contains(err.Error(), "no network for containers") {
		t.Error(err)
	}
}

func TestYAML(t *testing.T) {
	v, err := parseYAML("a:\n- 1\n- b: 2\n  c: 'x # y' # comment\n- [p, \"q, r\"]\nd: \"\"\n")
	if err != nil {
		t.Fatal(err)
	}
	m := v.(*Map)
	l := m.Values["a"].([]any)
	if l[0] != "1" || l[1].(*Map).Values["c"] != "x # y" || l[2].([]any)[1] != "q, r" || m.Values["d"] != "" || !reflect.DeepEqual(m.Keys, []string{"a", "d"}) {
		t.Errorf("%#v", m)
	}
	if got := split(`sh -c "echo 'a b'" x`); !reflect.DeepEqual(got, []string{"sh", "-c", "echo 'a b'", "x"}) {
		t.Error(got)
	}
	for in, mb := range map[string]int{"512m": 512, "1g": 1024, "1.5GB": 1536, "268435456": 256, "64Mi": 64} {
		if got, err := megabytes(in, 16); err != nil || got != mb {
			t.Error(in, got, err)
		}
	}
}

func TestSharedMemory(t *testing.T) {
	for _, x := range []struct {
		lines       string
		memory, shm int
		note        bool
	}{
		{"    shm_size: 512mb\n", 768, 512, true}, // as Frigate's example, which sets no limit
		{"    shm_size: 67108864\n    mem_limit: 1g\n", 1024, 64, false},
		{"    shm_size: 8m\n    mem_limit: 128m\n", 128, 8, false},
		{"", 0, 0, false},
	} {
		r, err := Convert([]byte("services:\n  a:\n    image: x\n"+x.lines), router(), "")
		if err != nil {
			t.Fatalf("%q: %v", x.lines, err)
		}
		if c := r.Containers[0]; c.MemoryMB != x.memory || c.ShmMB != x.shm || (len(r.Notes) > 0) != x.note {
			t.Errorf("%q: %d MB, %d MB shared, %q", x.lines, c.MemoryMB, c.ShmMB, r.Notes)
		}
	}
	for _, bad := range []string{"    shm_size: much\n", "    shm_size: 2g\n    mem_limit: 1g\n"} {
		if _, err := Convert([]byte("services:\n  a:\n    image: x\n"+bad), router(), ""); err == nil || !strings.Contains(err.Error(), "shm_size") {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

func TestGraphics(t *testing.T) {
	for in, want := range map[string]bool{
		"    devices:\n      - /dev/dri\n":                                    true,
		"    devices:\n      - /dev/dri:/dev/dri\n":                           true,
		"    devices:\n      - /dev/dri/:/dev/dri/\n":                         true,
		"    devices:\n      - /dev/dri/renderD128\n":                         true,
		"    devices:\n      - /dev/dri/renderD129:/dev/dri/renderD129:rwm\n": true,
		"    devices:\n      - source: /dev/dri\n        target: /dev/dri\n":  true,
		"    devices: []\n": false,
		"":                  false,
	} {
		r, err := Convert([]byte("services:\n  a:\n    image: x\n"+in), router(), "")
		if err != nil {
			t.Errorf("%q: %v", in, err)
			continue
		}
		if r.Containers[0].Graphics != want || strings.Contains(strings.Join(r.Notes, "\n"), "give away the whole router") != want {
			t.Errorf("%q: %+v %q", in, r.Containers[0], r.Notes)
		}
	}
	for in, want := range map[string]string{
		"- /dev/dri/card0":                              "/dev/dri/card0",
		"- /dev/dri/card0:/dev/dri/renderD128":          "/dev/dri/card0",
		"- /dev/dri\n      - /dev/ttyUSB0:/dev/ttyUSB0": "/dev/ttyUSB0",
		"- /dev/apex_0:/dev/apex_0":                     "/dev/apex_0",
		"- /dev/dri/../sda":                             "/dev/dri/../sda",
		"- /dev/dri:/dev/other":                         "same path",
		"- /dev/driver":                                 "/dev/driver",
		"- source: /dev/sda\n        target: /dev/dri":  "/dev/sda",
	} {
		if r, err := Convert([]byte("services:\n  a:\n    image: x\n    devices:\n      "+in+"\n"), router(), ""); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %+v %v", in, r, err)
		}
	}
	// Frigate says that it may need this. It never gets it.
	if _, err := Convert([]byte("services:\n  a:\n    image: x\n    privileged: true\n    devices:\n      - /dev/dri\n"), router(), ""); err == nil || !strings.Contains(err.Error(), "privileged") {
		t.Error(err)
	}
	r, err := Convert([]byte("services:\n  a:\n    image: x\n    group_add:\n      - render\n"), router(), "")
	if err != nil || len(r.Notes) != 1 || !strings.Contains(r.Notes[0], "group_add") || r.Containers[0].Graphics {
		t.Error(r, err)
	}
}
