#!/usr/bin/env python3
"""WireGuard as a path: import, kill-switch, DNS, failover of the tunnel itself, reboot.
Usage: test_vpn.py <raw dev image>"""
import json, sys, time
from router_lab import CONF, W1, W2, Lab
from vm import step

lab = Lab(sys.argv[1], "vpn"); vm = lab.vm
VPN, VPN_DNS = "10.64.0.2", "198.18.0.1"
leaks = lambda: int(vm.run("/root/lab leaks"))
dns = lambda ns, gw: vm.run(f"/root/lab ask {ns} {gw}", timeout=30).splitlines()[-1]
vpn_up = lambda: {v["name"]: v["up"] for v in lab.status()["vpns"] or []}

try:
    step("a router with two WANs, and IoT bound to the first")
    lab.up(); lab.install(); good = lab.write("good", CONF)
    vm.run(f"thermo apply {good} && thermo confirm"); lab.wans("wan1", "wan2", "wan3")
    vm.run("/root/lab dhcp pc", timeout=60); vm.run("/root/lab dhcp iot", timeout=60)
    assert lab.sources("iot") == {W1: 40}
    iot = vm.run("ip -n iot -j -4 a show eth0 | jq -r '.[0].addr_info[0].local'")
    vm.run("ip netns exec isp ncat -lk 81 </dev/null >/dev/null 2>&1 & sleep 1; (sleep 900 | ip netns exec iot ncat 192.0.2.1 81 >/dev/null 2>&1) &")
    lab.wait("a connection that stays open", lambda: "mark=1" in vm.run(f"conntrack -L -s {iot} -p tcp --dport 81 2>/dev/null"))

    step("import a provider file for the IoT network")
    print(vm.run("cat /root/provider.conf | sed 's/Key = .*/Key = .../'"))
    print(vm.run("thermo vpn import -for iot sweden /root/provider.conf")); print(vm.run("thermo confirm"))
    lab.wait("the tunnel", lambda: vpn_up() == {"sweden": True}); print(vm.run("thermo status | tail -3"))
    assert "mark=1" not in vm.run(f"conntrack -L -s {iot} 2>/dev/null || true"), "an old connection still uses the WAN"
    s = lab.sources("iot"); print("iot", s); assert s == {VPN: 40}
    s = lab.sources("pc"); print("pc", s); assert set(s) == {W1, W2}
    print("DNS answers: iot", dns("iot", "10.0.20.1"), "| pc", dns("pc", "10.0.10.1"))
    assert dns("iot", "10.0.20.1") == VPN_DNS and dns("pc", "10.0.10.1") != VPN_DNS

    step("keys stay secret")
    key = vm.run("sed -n 's/^PrivateKey = //p' /root/provider.conf")
    assert key not in vm.run("thermo show") and '"private_key": "hidden"' in vm.run("thermo show")
    assert vm.run(f"grep -rlF '{key}' /run/thermopylae; journalctl -b | grep -cF '{key}'", check=False)[1] == "0"
    vm.run("thermo show > /root/edit.json; thermo apply /root/edit.json && thermo confirm")
    assert lab.sources("iot") == {VPN: 40}, "a shown and reapplied configuration lost its key"

    step("kill-switch: the provider fails")
    vm.run("/root/lab watch-leaks"); vm.run("ip -n vps link set wg0 down")
    s = lab.sources("iot"); print("at once: iot", s); assert s == {"none": 40}
    lab.wait("detection", lambda: not vpn_up()["sweden"])
    s = lab.sources("iot"); print("later: iot", s, "| DNS", dns("iot", "10.0.20.1")); assert s == {"none": 40}
    assert dns("iot", "10.0.20.1") == "none"
    print("packets that escaped:", leaks()); assert leaks() == 0
    s = lab.sources("pc"); assert set(s) == {W1, W2}; n = leaks(); print("the counter works, the PC makes it", n); assert n > 0
    vm.run("ip -n vps link set wg0 up; ip -n vps route add local 192.0.2.0/24 dev lo 2>/dev/null || true"); lab.wait("the tunnel", lambda: vpn_up()["sweden"])
    assert lab.sources("iot") == {VPN: 40}

    step("kill-switch: the interface disappears, and comes back by itself")
    vm.run("/root/lab watch-leaks; ip link del sweden")
    s = lab.sources("iot"); print("iot", s, "escaped:", leaks()); assert leaks() == 0 and set(s) <= {"none", VPN}
    lab.wait("repair", lambda: lab.sources("iot") == {VPN: 40}, 40)

    step("the WAN under the tunnel fails: the tunnel moves to the other one")
    vm.run("/root/lab watch-leaks; ip -n isp addr del 198.51.100.1/24 dev w1"); t = time.time()
    lab.wans("wan2", "wan3"); lab.wait("the tunnel", lambda: lab.sources("iot") == {VPN: 40}, 40)
    print(f"works again after {time.time()-t:.0f} s; provider sees {vm.run('ip netns exec vps wg show wg0 endpoints | cut -f2')}; escaped: {leaks()}")
    assert leaks() == 0 and "203.0.113.2" in vm.run("ip netns exec vps wg show wg0 endpoints")
    vm.run("ip -n isp addr add 198.51.100.1/24 dev w1"); lab.wans("wan1", "wan2", "wan3")

    step("a server given by name, one WAN for the tunnel, and a group")
    vm.run("echo '100.64.9.2 se1.vpn.example' >> /etc/hosts")
    vm.run("""thermo show | jq '.vpns[0] += {"endpoint":"se1.vpn.example:51820","via":"wan2"} | .groups += [{"name":"secret","members":[{"wan":"sweden"}]}] | .rules[0].via="secret"' > /root/named.json""")
    vm.run("thermo apply /root/named.json && thermo confirm"); lab.wait("the tunnel", lambda: vpn_up()["sweden"] and lab.sources("iot") == {VPN: 40})
    assert "203.0.113.2" in vm.run("ip netns exec vps wg show wg0 endpoints") and dns("iot", "10.0.20.1") == VPN_DNS

    step("a network on the addresses of the tunnel: refused, with both named")
    vm.run("""thermo show | jq '(.networks[] | select(.name=="iot")) |= (.address="10.64.0.1/24" | del(.dhcp))' > /root/clash.json""")
    said = vm.run("thermo check /root/clash.json 2>&1", check=False)[1]; print(said)
    assert f"network iot (10.64.0.0/24) and VPN sweden ({VPN}) overlap: change the address of network iot" in said

    step("the daemon crashes, then the router restarts")
    vm.run("systemctl kill -s KILL thermo-netd"); assert lab.sources("iot") == {VPN: 40}
    lab.wait("netd", lambda: vpn_up()["sweden"]); assert lab.sources("iot") == {VPN: 40}
    vm.run("sync"); vm.kill(); assert lab.up() == "running"
    vm.run("/root/lab dhcp iot", timeout=60); lab.wait("the tunnel", lambda: vpn_up()["sweden"])
    s = lab.sources("iot"); print("iot", s, "escaped since boot:", leaks()); assert s == {VPN: 40} and leaks() == 0

    step("removing the VPN, undone by the guard's rollback")
    vm.run(f"thermo apply {good}"); assert not vpn_up() and lab.sources("iot") == {W1: 40}
    assert "sweden" not in vm.run("ip -br link")
    vm.run("thermo rollback"); lab.wait("the tunnel", lambda: vpn_up() == {"sweden": True} and lab.sources("iot") == {VPN: 40})
    print("VPN TEST PASSED")
finally:
    vm.kill()
