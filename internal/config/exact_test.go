package config

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// Go would read these as the fields they look like; nobody else would.
func TestExactNames(t *testing.T) {
	raw, err := os.ReadFile("testdata/full.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := Exact(raw); err != nil {
		t.Fatal(err)
	}
	full := string(raw)
	for _, x := range []struct{ old, new, want string }{
		{`"management": true`, `"Management": true`, `unknown field "networks[0].Management"`},
		{`"hostname": `, `"Forwards": [], "hostname": `, `unknown field "Forwards"`},
		{`"port": 8443`, `"ſort": 8443`, `unknown field "forwards[0].ſort"`},
		{`"start": "10.0.10.100"`, `"ſtart": "10.0.10.100"`, `unknown field "networks[0].dhcp.ſtart"`},
		{`"to_port":`, `"TO_PORT":`, `unknown field "forwards[0].TO_PORT"`},
		{`"hostname": `, `"hostname": "x", "hostname": `, `"hostname" appears twice`},
		{`"management": true`, `"management": false, "management": true`, `"networks[0].management" appears twice`},
		{`"vlan": 20`, `"vlan": 20, "vlan": 20`, `"networks[1].vlan" appears twice`},
	} {
		changed := strings.Replace(full, x.old, x.new, 1)
		if changed == full {
			t.Fatalf("%q is not in full.json", x.old)
		}
		err := Exact([]byte(changed))
		if err == nil || !strings.Contains(err.Error(), x.want) {
			t.Errorf("%s: got %v, want %q", x.new, err, x.want)
		}
		if _, err := Parse([]byte(changed)); err == nil {
			t.Errorf("%s: Parse accepts it", x.new)
		}
	}
	// A container's variables have names of their own choice, but not twice.
	env := `{"version":1,"hostname":"a","ports":[],"networks":[],"wans":[],"containers":[{"name":"c","env":{"Tz":"1","TZ":"2"}}]}`
	if err := Exact([]byte(env)); err != nil {
		t.Error(err)
	}
	if err := Exact([]byte(strings.Replace(env, `"Tz"`, `"TZ"`, 1))); err == nil || !strings.Contains(err.Error(), `"containers[0].env.TZ" appears twice`) {
		t.Errorf("a variable twice: %v", err)
	}
}

func TestFields(t *testing.T) {
	f := Fields()
	for _, want := range []string{"hostname", "networks[].management", "networks[].dhcp.start", "containers[].env{}", "alerts.channels[].events[]", "wans[].check[]"} {
		if !strings.Contains("\n"+strings.Join(f, "\n")+"\n", "\n"+want+"\n") {
			t.Errorf("%s is missing from %v", want, f)
		}
	}
}

// The web interface's test of its list of changes covers every field. It
// reads them from this file: THERMO_FIELDS=write go test ./internal/config
// writes it anew after a change here.
func TestFieldsFile(t *testing.T) {
	const file = "../../web/tests/unit/config-fields.json"
	b, _ := json.MarshalIndent(Fields(), "", "  ")
	b = append(b, '\n')
	if os.Getenv("THERMO_FIELDS") == "write" {
		if err := os.WriteFile(file, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if old, err := os.ReadFile(file); err != nil || string(old) != string(b) {
		t.Errorf("%s is not up to date (%v): THERMO_FIELDS=write go test ./internal/config, then cover the new fields in diff.ts", file, err)
	}
}
