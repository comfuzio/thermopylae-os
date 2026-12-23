package tools

import "testing"

// The answer of a DNS server that somebody else runs.
func FuzzDNSAnswer(f *testing.F) {
	f.Add([]byte("\x12\x34\x81\x80\x00\x01\x00\x01\x00\x00\x00\x00\x04" + "test\x07" + "example\x00\x00\x01\x00\x01\xc0\x0c\x00\x01\x00\x01\x00\x00\x00\x3c\x00\x04\xc6\x12\x00\x01"))
	f.Add([]byte("\x12\x34\x81\x80\x00\x00\x00\x01\x00\x00\x00\x00\xc0\x0c\x00\x05\x00\x01\x00\x00\x00\x3c\x00\x02\xc0\x0c")) // a name that points at itself
	f.Fuzz(func(t *testing.T, m []byte) {
		a, err := parseAnswer(m, 0x1234)
		if err != nil {
			return
		}
		for _, r := range a.Records {
			for _, c := range r.Value {
				if c < ' ' || c == 0x7f {
					t.Fatalf("a control character got through: %q", r.Value)
				}
			}
		}
	})
}
