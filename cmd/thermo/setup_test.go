package main

import "testing"

func TestHasAdministrator(t *testing.T) {
	const passwd = "root:x:0:0::/root:/bin/bash\nnobody:x:65534:65534::/:/bin/sh\nanna:x:1000:1000::/var/home/anna:/bin/bash\n"
	const wheel, root = "wheel:x:10:anna\n", "root:$y$abc:1::::::\n"
	for name, c := range map[string]struct {
		passwd, shadow, group string
		want                  bool
	}{
		"nobody yet":                     {passwd[:60], root, "wheel:x:10:\n", false},
		"with a password":                {passwd, root + "anna:$y$j9T$abc:1::::::\n", wheel, true},
		"one of several in the group":    {passwd, "anna:$y$j9T$abc:1::::::\n", "adm:x:4:\nwheel:x:10:bert,anna\n", true},
		"only an SSH key, locked":        {passwd, root + "anna:!:1::::::\n", wheel, false},
		"locked, with an old password":   {passwd, "anna:!$y$j9T$abc:1::::::\n", wheel, false},
		"no password possible":           {passwd, "anna:*:1::::::\n", wheel, false},
		"empty password":                 {passwd, "anna::1::::::\n", wheel, false},
		"not in shadow":                  {passwd, root, wheel, false},
		"may not manage the router":      {passwd, "anna:$y$j9T$abc:1::::::\n", "wheel:x:10:\n", false},
		"a similar name is in the group": {passwd, "anna:$y$j9T$abc:1::::::\n", "wheel:x:10:annabel\n", false},
	} {
		if got := hasAdministrator(c.passwd, c.shadow, c.group); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}
