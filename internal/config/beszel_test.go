package config

import (
	"strings"
	"testing"
)

func TestBeszel(t *testing.T) {
	key, token := "ssh-ed25519 "+strings.Repeat("A", 68), "0b6e3c1a-aaaa-4bbb-8ccc-1234567890ab"
	base := func(hub, key, token string) string {
		return `{"version":1,"hostname":"gate","ports":[{"name":"wan1","mac":"02:00:00:00:00:01","role":"wan"},{"name":"lan1","mac":"02:00:00:00:00:02","role":"lan","network":"lan"}],
		"networks":[{"name":"lan","vlan":10,"address":"10.0.10.1/24","management":true}],"wans":[{"port":"wan1","path":1,"addressing":"dhcp"}],"packages":[{"name":"beszel","version":"0.22.0"}],
		"beszel":{"hub":"` + hub + `","key":"` + key + `","token":"` + token + `"}}`
	}
	const good = "https://beszel.example.org"
	for _, x := range []struct{ hub, key, token, want string }{
		{good, key, token, ""},
		{"https://example.org:8443/beszel", key, token, ""},
		{"http://10.0.10.5:8090", key, token, ""},
		{"http://100.70.1.2:8090", key, token, ""},
		{"http://beszel:8090", key, token, ""},
		{"https://192.0.2.7", key, token, ""},
		{"http://192.0.2.7:8090", key, token, "needs https"},
		{"10.0.10.5:8090", key, token, "hub must be"},
		{"ftp://10.0.10.5", key, token, "hub must be"},
		{"https://a:b@example.org", key, token, "hub must be"},
		{"https://example.org?x=1", key, token, "hub must be"},
		{`https://example.org/a\nKEY=b`, key, token, "hub must be"},
		{"https://example.org/%0aKEY=b", key, token, "hub must be"},
		{"http://127.0.0.1:8090", key, token, "hub must be"},
		{"http://10.0.10.5:99999", key, token, "hub must be"},
		{good, key + `\nNICS=x`, token, "public key"},
		{good, "ssh-rsa AAAA", token, "public key"},
		{good, key, "a b c d e f", "token must be"},
		{good, key, "hidden", "enter it again"},
	} {
		_, err := Parse([]byte(base(x.hub, x.key, x.token)))
		if err == nil && x.want != "" || err != nil && (x.want == "" || !strings.Contains(err.Error(), x.want)) {
			t.Errorf("%s: %v, want %q", x.hub, err, x.want)
		}
	}
	c, err := Parse([]byte(base(good, key, token)))
	if err != nil {
		t.Fatal(err)
	}
	shown := c.WithoutSecrets()
	if shown.Beszel.Token != Hidden || c.Beszel.Token != token || strings.Contains(string(shown.JSON()), token) {
		t.Fatal("the token is not hidden, or was lost")
	}
	if back, err := ParseWith(shown.JSON(), c); err != nil || back.Beszel.Token != token {
		t.Fatal("the token did not come back:", err)
	}
	// Whoever changes the hub must not get the token of the old one that way.
	shown.Beszel.Hub = "https://other.example.org"
	if _, err := ParseWith(shown.JSON(), c); err == nil || !strings.Contains(err.Error(), "enter it again") {
		t.Fatal("the token would go to another hub:", err)
	}
}
