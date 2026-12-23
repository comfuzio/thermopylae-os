package packages

import "testing"

// The list of files of an update. The version ends up in file names.
func FuzzManifest(f *testing.F) {
	h := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	f.Add([]byte(h + " *thermopylae-os_0.2.0.efi\n" + h + "  thermopylae-os_0.2.0.txt\n"))
	f.Add([]byte(h + " *thermopylae-os_../../x.efi\n"))
	f.Fuzz(func(t *testing.T, b []byte) {
		if v, _, err := newest(b); err == nil && !Version.MatchString(v) {
			t.Errorf("version %q", v)
		}
	})
}
