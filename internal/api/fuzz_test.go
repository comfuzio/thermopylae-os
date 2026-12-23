package api

import (
	"net/netip"
	"testing"
	"time"
)

// Kea's file has the names that devices give themselves.
func FuzzLeases(f *testing.F) {
	f.Add("address,hwaddr,client_id,valid_lifetime,expire,subnet_id,fqdn_fwd,fqdn_rev,hostname,state,user_context,pool_id\n10.0.10.100,02:00:00:00:00:03,,3600,4000000000,10,0,0,<b>x</b>&#x2c$(reboot),0,,0\n")
	f.Fuzz(func(t *testing.T, s string) { leases(s, time.Now(), map[netip.Addr]lease{}) })
}
