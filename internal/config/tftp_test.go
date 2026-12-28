package config

import (
	"strings"
	"testing"
)

func TestTFTP(t *testing.T) {
	c := full(t)
	c.TFTP = &TFTP{Networks: []string{"lan", "iot"}}
	c.Network("lan").DHCP.TFTP = "router"
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if got := c.Network("lan").TFTPServer(); got != c.Network("lan").Address.Addr() {
		t.Error(got)
	}
	// Files on another server need nothing here.
	c.TFTP = nil
	c.Network("lan").DHCP.TFTP = "192.0.2.7"
	if err := c.Validate(); err != nil || c.Network("lan").TFTPServer().String() != "192.0.2.7" {
		t.Fatal(err)
	}
	for want, change := range map[string]func(*Config){
		"choose at least one network":    func(c *Config) { c.TFTP = &TFTP{} },
		`"absent" does not exist`:        func(c *Config) { c.TFTP = &TFTP{Networks: []string{"absent"}} },
		`"lan" does not exist, or is`:    func(c *Config) { c.TFTP = &TFTP{Networks: []string{"lan", "lan"}} },
		"a network for containers":       func(c *Config) { c.TFTP = &TFTP{Networks: []string{"apps"}} },
		"add lan to the networks of":     func(c *Config) { c.Network("lan").DHCP.TFTP = "router" },
		"must be router, or the IPv4":    func(c *Config) { c.Network("lan").DHCP.TFTP = "files.example" },
		"tftp in dhcp must be router, o": func(c *Config) { c.Network("lan").DHCP.TFTP = "2001:db8::1" },
		"network lan: tftp in dhcp must": func(c *Config) { c.Network("lan").DHCP.TFTP = "127.0.0.1" },
	} {
		c := full(t)
		change(c)
		if err := c.Validate(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
}
