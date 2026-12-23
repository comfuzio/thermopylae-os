package compose

import (
	"errors"
	"fmt"
	"math"
	"net/netip"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/graphics"
)

// Result is what a compose file becomes, and what the administrator should know.
type Result struct {
	Containers []config.Container `json:"containers"`
	Notes      []string           `json:"notes"`
}

// Refused would give a container power over the router, or needs what the router does not have.
var refused = map[string]string{
	"privileged":   "it would give the container full power over the router",
	"cap_add":      "it would give the container more rights on the router",
	"pid":          "it would share the router's processes",
	"ipc":          "it would share the router's memory",
	"userns_mode":  "it would run the container as root of the router",
	"security_opt": "it would weaken the container's walls",
	"network_mode": "containers run in their own network on the router",
	"sysctls":      "it would change the router's kernel settings",
	"build":        "images cannot be built on the router: name an image instead",
	"extends":      "it is not supported: please copy the settings into the service",
	"env_file":     "it is not supported: please write the variables under environment",
	"entrypoint":   "it is not supported yet: please put the whole command under command",
	"configs":      "it is not supported",
	"secrets":      "it is not supported: please use environment",
	"volumes_from": "it is not supported",
}

// Left out, because it does not matter here or the router does it its own way.
var ignored = map[string]bool{
	"container_name": false, "image": false, "command": false, "environment": false, "ports": false, "volumes": false,
	"mem_limit": false, "shm_size": false, "cpus": false, "deploy": false, "restart": false, "devices": false, "group_add": false,
	"depends_on": true, "networks": true, "healthcheck": true, "labels": true, "logging": true, "hostname": true,
	"stop_grace_period": true, "stop_signal": true, "tty": true, "stdin_open": true, "expose": true, "init": true,
	"working_dir": true, "user": true, "ulimits": true, "dns": true, "extra_hosts": true, "domainname": true,
	"mem_reservation": true, "tmpfs": true, "platform": true, "pull_policy": true, "profiles": true,
}

// Convert reads a compose file and makes containers for the network named, or
// the first network for containers, with free addresses.
func Convert(src []byte, c *config.Config, network string) (*Result, error) {
	var n *config.Network
	for i := range c.Networks {
		x := &c.Networks[i]
		if x.Containers() && (network == "" || x.Name == network) {
			n = x
			break
		}
	}
	if n == nil {
		if network != "" {
			return nil, fmt.Errorf("%q is not a network for containers", network)
		}
		return nil, errors.New("there is no network for containers yet: add one first")
	}
	doc, err := parseYAML(string(src))
	if err != nil {
		return nil, err
	}
	root, ok := doc.(*Map)
	if !ok {
		return nil, errors.New("this is not a compose file: it has no services")
	}
	sv, _ := root.Get("services")
	services, ok := sv.(*Map)
	if !ok || len(services.Keys) == 0 {
		return nil, errors.New("this is not a compose file: it has no services")
	}
	r := &Result{Containers: []config.Container{}, Notes: []string{}}
	for _, k := range root.Keys {
		if !slices.Contains([]string{"services", "version", "name", "volumes", "networks"}, k) {
			r.Notes = append(r.Notes, fmt.Sprintf("left out: %s", k))
		}
	}
	taken := map[netip.Addr]bool{n.Gateway(): true}
	names := map[string]bool{}
	for _, x := range c.Containers {
		taken[x.Address], names[x.Name] = true, true
	}
	next := n.Address.Masked().Addr().Next()
	var manage []string
	for _, x := range c.Networks {
		if x.Management && !x.Containers() {
			manage = append(manage, x.Name)
		}
	}
	var errs []error
	for _, key := range services.Keys {
		s, ok := services.Values[key].(*Map)
		if !ok {
			errs = append(errs, fmt.Errorf("service %s: expected its settings", key))
			continue
		}
		x, notes, err := service(key, s)
		if err != nil {
			errs = append(errs, fmt.Errorf("service %s: %w", key, err))
			continue
		}
		x.Name = freeName(x.Name, names)
		names[x.Name] = true
		for taken[next] {
			next = next.Next()
		}
		if !n.Address.Contains(next.Next()) {
			errs = append(errs, fmt.Errorf("service %s: there is no free address left in %s", key, n.Address.Masked()))
			continue
		}
		x.Network, x.Address = n.Name, next
		taken[next] = true
		if len(x.Ports) > 0 {
			x.From = manage
			notes = append(notes, fmt.Sprintf("its ports %s can be reached from %s at %s, and from nowhere else", strings.Join(x.Ports, ", "), orNone(manage), x.Address))
		}
		for _, t := range notes {
			r.Notes = append(r.Notes, x.Name+": "+t)
		}
		r.Containers = append(r.Containers, *x)
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return r, nil
}

func orNone(l []string) string {
	if len(l) == 0 {
		return "no network yet"
	}
	return strings.Join(l, ", ")
}

func freeName(name string, taken map[string]bool) string {
	if !taken[name] {
		return name
	}
	for i := 2; ; i++ {
		if n := fmt.Sprintf("%.*s%d", 22, name, i); !taken[n] {
			return n
		}
	}
}

// label makes a name the configuration accepts.
func label(s string) string {
	s = strings.ToLower(s)
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		default:
			b.WriteRune('_')
		}
	}
	out := strings.Trim(b.String(), "_")
	if out == "" || out[0] < 'a' || out[0] > 'z' {
		out = "c" + out
	}
	return out[:min(len(out), 20)]
}

func service(key string, s *Map) (*config.Container, []string, error) {
	var notes []string
	for _, k := range s.Keys {
		if why, bad := refused[k]; bad {
			if k == "network_mode" && str(s.Values[k]) == "bridge" {
				continue
			}
			return nil, nil, fmt.Errorf("%s is refused: %s", k, why)
		}
		if skip, known := ignored[k]; skip || !known {
			notes = append(notes, "left out: "+k)
		}
	}
	x := &config.Container{Name: label(key)}
	if v, ok := s.Get("container_name"); ok {
		x.Name = label(str(v))
	}
	graphicsChip, err := devices(get(s, "devices"))
	if err != nil {
		return nil, nil, err
	}
	if x.Graphics = graphicsChip; graphicsChip {
		notes = append(notes, "it asks for the graphics chip. "+graphics.Warning)
	}
	if _, ok := s.Get("group_add"); ok {
		notes = append(notes, "left out: group_add. The router adds the group of the graphics chip itself")
	}
	x.Image = qualify(str(get(s, "image")))
	if x.Image == "" {
		return nil, nil, errors.New("it has no image")
	}
	if !config.ImageName(x.Image) {
		return nil, nil, fmt.Errorf("the image %q is not a valid name", x.Image)
	}
	switch v := get(s, "command").(type) {
	case string:
		x.Command = split(v)
	case []any:
		for _, a := range v {
			x.Command = append(x.Command, str(a))
		}
	}
	switch v := get(s, "environment").(type) {
	case *Map:
		x.Env = map[string]string{}
		for _, k := range v.Keys {
			x.Env[k] = str(v.Values[k])
		}
	case []any:
		x.Env = map[string]string{}
		for _, e := range v {
			k, val, ok := strings.Cut(str(e), "=")
			if !ok {
				notes = append(notes, fmt.Sprintf("left out: %s, which takes its value from your computer", k))
				continue
			}
			x.Env[k] = val
		}
	}
	if l, ok := get(s, "ports").([]any); ok {
		for _, p := range l {
			cp, err := port(p)
			if err != nil {
				return nil, nil, err
			}
			if !slices.Contains(x.Ports, cp) {
				x.Ports = append(x.Ports, cp)
			}
		}
	}
	if l, ok := get(s, "volumes").([]any); ok {
		for _, v := range l {
			vol, note, err := volume(v)
			if err != nil {
				return nil, nil, err
			}
			if note != "" {
				notes = append(notes, note)
			}
			if vol != "" {
				x.Volumes = append(x.Volumes, vol)
			}
		}
	}
	memory, cpus := str(get(s, "mem_limit")), str(get(s, "cpus"))
	if d, ok := get(s, "deploy").(*Map); ok {
		if r, ok := get(d, "resources").(*Map); ok {
			if l, ok := get(r, "limits").(*Map); ok {
				memory = cmp(str(get(l, "memory")), memory)
				cpus = cmp(str(get(l, "cpus")), cpus)
			}
		}
	}
	if memory != "" {
		mb, err := megabytes(memory, 16)
		if err != nil {
			return nil, nil, err
		}
		x.MemoryMB = mb
	}
	if shm := str(get(s, "shm_size")); shm != "" {
		mb, err := megabytes(shm, 1)
		if err != nil {
			return nil, nil, fmt.Errorf("shm_size: %w", err)
		}
		x.ShmMB = mb
		if x.MemoryMB == 0 { // the file sets no limit, and the shared memory counts towards ours
			x.MemoryMB = config.DefaultContainerMemory + mb
			notes = append(notes, fmt.Sprintf("it may use %d MB of memory: %d MB, and its shared memory", x.MemoryMB, config.DefaultContainerMemory))
		} else if mb > x.MemoryMB {
			return nil, nil, fmt.Errorf("shm_size is more than its memory limit, %d MB, and counts towards it", x.MemoryMB)
		}
	}
	if cpus != "" {
		f, err := strconv.ParseFloat(cpus, 64)
		if err != nil || f <= 0 {
			return nil, nil, fmt.Errorf("cpus %q is not a number", cpus)
		}
		x.CPUs = math.Round(f*100) / 100
	}
	if r := str(get(s, "restart")); r == "no" {
		notes = append(notes, "it is started again whenever it stops with an error, although restart says no")
	}
	return x, notes, nil
}

// devices accepts the render node of a graphics chip, alone or with the rest of
// its folder: the router finds the right one itself, and gives nothing else.
func devices(v any) (graphics bool, err error) {
	l, ok := v.([]any)
	if !ok {
		if str(v) == "" { // none, or an empty list
			return false, nil
		}
		return false, errors.New("devices: expected a list")
	}
	for _, d := range l {
		src, dst, mode := "", "", ""
		if m, ok := d.(*Map); ok {
			src, dst, mode = str(get(m, "source")), str(get(m, "target")), str(get(m, "permissions"))
		} else {
			f := strings.SplitN(str(d), ":", 3)
			src = f[0]
			if len(f) > 1 {
				dst = f[1]
			}
			if len(f) > 2 {
				mode = f[2]
			}
		}
		src, dst = strings.TrimSuffix(src, "/"), strings.TrimSuffix(cmp(dst, src), "/")
		switch {
		case src != "/dev/dri" && !renderNode.MatchString(src):
			why := "it would give the container one of the router's devices"
			if strings.HasPrefix(src, "/dev/dri/card") {
				why = "it controls the screen. For the graphics chip, name /dev/dri/renderD128"
			}
			return false, fmt.Errorf("the device %s is refused: %s", src, why)
		case dst != src || strings.Trim(mode, "rwm") != "":
			return false, fmt.Errorf("the device %s is refused: it must have the same path in the container", src)
		}
		graphics = true
	}
	return graphics, nil
}

var renderNode = regexp.MustCompile(`^/dev/dri/renderD[0-9]{1,3}$`)

func cmp(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func get(m *Map, k string) any { v, _ := m.Get(k); return v }

func str(v any) string { s, _ := v.(string); return s }

// qualify adds Docker Hub to a short name, as Docker does.
func qualify(image string) string {
	if image == "" {
		return ""
	}
	first, _, more := strings.Cut(image, "/")
	if more && (strings.ContainsAny(first, ".:") || first == "localhost") {
		return image
	}
	if !more {
		return "docker.io/library/" + image
	}
	return "docker.io/" + image
}

// port takes the container's side of "8080:80", "127.0.0.1:53:53/udp", "80" or a long form.
func port(p any) (string, error) {
	if m, ok := p.(*Map); ok {
		t, proto := str(get(m, "target")), cmp(str(get(m, "protocol")), "tcp")
		if t == "" {
			return "", errors.New("a port without target")
		}
		return t + "/" + proto, checkPort(t + "/" + proto)
	}
	s := str(p)
	spec, proto, _ := strings.Cut(s, "/")
	if proto == "" {
		proto = "tcp"
	}
	parts := strings.Split(spec, ":")
	out := parts[len(parts)-1] + "/" + proto
	return out, checkPort(out)
}

func checkPort(s string) error {
	if _, err := config.ParseContainerPort(s); err != nil {
		return fmt.Errorf("ports: %w", err)
	}
	return nil
}

// volume keeps named volumes; a folder of the computer becomes an empty volume.
func volume(v any) (string, string, error) {
	var src, dst, mode string
	if m, ok := v.(*Map); ok {
		switch str(get(m, "type")) {
		case "", "volume", "bind":
		default:
			return "", "left out: a volume of the type " + str(get(m, "type")), nil
		}
		src, dst = str(get(m, "source")), str(get(m, "target"))
		if str(get(m, "read_only")) == "true" {
			mode = "ro"
		}
	} else {
		f := strings.Split(str(v), ":")
		switch len(f) {
		case 1:
			dst = f[0]
		case 2:
			src, dst = f[0], f[1]
		case 3:
			src, dst, mode = f[0], f[1], f[2]
		default:
			return "", "", fmt.Errorf("volume %q is not valid", str(v))
		}
	}
	if !strings.HasPrefix(dst, "/") {
		return "", "", fmt.Errorf("volume %q: the path inside the container must be absolute", str(v))
	}
	note := ""
	name := src
	if src == "" { // anonymous: give it a name, so that it is kept
		name = path.Base(dst)
	}
	if strings.HasPrefix(src, "/") || strings.HasPrefix(src, ".") || strings.HasPrefix(src, "~") {
		name = path.Base(src)
		if src == "/var/run/docker.sock" || src == "/run/docker.sock" || strings.HasPrefix(src, "/run/podman") {
			return "", "", errors.New("the Docker socket is refused: it would give the container full power over the router")
		}
		note = fmt.Sprintf("the folder %s of your computer became an empty volume, %s: copy what it needs into it", src, label(name))
	}
	name = label(name)
	out := name + ":" + dst
	if slices.Contains(strings.Split(mode, ","), "ro") {
		out += ":ro"
	}
	if _, err := config.ParseVolume(out); err != nil {
		return "", "", err
	}
	return out, note, nil
}

// megabytes reads "512m", "1g", "1.5GB" or a number of bytes, and gives at least least.
func megabytes(s string, least int) (int, error) {
	t := strings.ToLower(strings.TrimSpace(s))
	t = strings.TrimSuffix(strings.TrimSuffix(t, "b"), "i")
	mult := 1.0 / (1 << 20)
	switch {
	case strings.HasSuffix(t, "k"):
		mult, t = 1.0/1024, t[:len(t)-1]
	case strings.HasSuffix(t, "m"):
		mult, t = 1, t[:len(t)-1]
	case strings.HasSuffix(t, "g"):
		mult, t = 1024, t[:len(t)-1]
	}
	f, err := strconv.ParseFloat(t, 64)
	if err != nil || f <= 0 {
		return 0, fmt.Errorf("memory %q is not valid", s)
	}
	return max(least, int(math.Round(f*mult))), nil
}

// split cuts a command line into words, with quotes as a shell has them.
func split(s string) []string {
	var out []string
	var cur strings.Builder
	var q rune
	in := false
	for _, r := range s {
		switch {
		case q != 0 && r == q:
			q = 0
		case q != 0:
			cur.WriteRune(r)
		case r == '"' || r == '\'':
			q, in = r, true
		case r == ' ' || r == '\t':
			if in {
				out = append(out, cur.String())
				cur.Reset()
				in = false
			}
		default:
			cur.WriteRune(r)
			in = true
		}
	}
	if in {
		out = append(out, cur.String())
	}
	return out
}
