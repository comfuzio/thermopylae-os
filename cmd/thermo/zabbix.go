package main

import (
	"errors"
	"fmt"
	"strings"

	"github.com/comfuzio/thermopylae-os/internal/config"
)

// zabbixCommand shows root what to enter in Zabbix, with the key.
func zabbixCommand(args []string) error {
	if len(args) > 0 {
		return errors.New("usage: thermo zabbix")
	}
	c, _, err := disk.Load(disk.Confirmed())
	if err != nil {
		return rootHint(err)
	}
	z := c.Zabbix
	if z == nil {
		return errors.New("no Zabbix server is set up. See Settings, Packages in the web interface")
	}
	fmt.Printf("Server:        %s\nHost name:     %s\nPSK identity:  %s\nPSK:           %s\n", z.Server, c.ZabbixHost(), c.ZabbixHost(), z.Key)
	if len(z.From) > 0 {
		fmt.Printf("The server may ask on port %d, from: %s\n", config.ZabbixPort, strings.Join(z.From, ", "))
	}
	if z.Send {
		fmt.Printf("The router sends to port %d of the server.\n", config.ZabbixServer)
	}
	return nil
}
