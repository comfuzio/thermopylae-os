#!/usr/bin/env python3
"""IPv6: delegated prefixes, addresses for devices, safety, failover, a new prefix, VPNs, a VLAN.
Usage: test_ipv6.py <raw dev image>"""
import copy, ipaddress, json, sys, time
from router_lab import CONF, Lab
from vm import step

lab = Lab(sys.argv[1], "ipv6")
vm, write, status, wait, wans = lab.vm, lab.write, lab.status, lab.wait, lab.wans
A, B = "2001:db8:a00::/56", "2001:db8:b00::/56"   # what each provider delegates first
VPN6 = "fc00:bbbb:bbbb:bb01::2"


def conf(**more):
    c = copy.deepcopy(CONF)
    for w in c["wans"][:2]:
        w["ipv6"] = "auto"
    c["networks"][0]["ipv6"] = {"subnet": 1}   # lan
    c["networks"][1]["ipv6"] = {"subnet": 2}   # iot, bound to wan1 by the rule "private"
    c.update(more)
    return c
def wan(port): return next(w for w in status()["wans"] if w["port"] == port)
def net(name): return next(n for n in status()["networks"] if n["name"] == name)
def sub(prefix, n): return str(list(ipaddress.ip_network(prefix).subnets(new_prefix=64))[n])
def addrs(ns):
    """{address: preferred?} of a device, as it configured itself from the announcements."""
    out = json.loads(vm.run(f"ip -n {ns} -j -6 addr show dev eth0 scope global") or "[]")
    # Deprecated prefixes are announced with one second, see compile.Radvd.
    return {a["local"]: a.get("preferred_life_time", 0) > 1 for x in out for a in x.get("addr_info", []) if "local" in a and not a.get("tentative")}
def addr_in(ns, prefix, preferred=None):
    got = [a for a, p in addrs(ns).items() if ipaddress.ip_address(a) in ipaddress.ip_network(prefix) and preferred in (None, p)]
    return got[0] if got else None
def from6(ns, src=""):
    out = vm.run(f"/root/lab from6 {ns} {src}", timeout=90).splitlines()[-1]
    return {k: int(v) for k, v in (x.split("=") for x in out.split())}
def foreign(): return [int(x) for x in vm.run("/root/lab foreign").split()]
def clean():
    """No provider saw a foreign source address."""
    f = foreign(); assert f[:2] == [0, 0], (f, vm.run("/root/lab foreign-who"))
def alone(ns, src=""):
    """from6 for a namespace whose IPv6 must not reach the internet through a provider."""
    before = foreign()[2]; s = from6(ns, src)
    assert foreign()[2] == before, f"IPv6 of {ns} left past the tunnel"
    return s
def inside(counts, prefix): return all(k != "none" and ipaddress.ip_address(k) in ipaddress.ip_network(prefix) for k in counts)
def same_host(a, prefix):
    """The address a gets with another /64 in front: what prefix translation does."""
    return str(ipaddress.ip_network(prefix)[int(ipaddress.ip_address(a)) & (2**64 - 1)])


try:
    assert lab.up() == "running"; lab.install()
    step("providers that give an address but no prefix: the status says why the networks have no IPv6")
    vm.run("/root/lab v6 && /root/lab v6-noprefix w1 w2")
    vm.run(f"thermo apply {write('v6', conf())} && thermo confirm"); wans("wan1", "wan2", "wan3")
    wait("addresses without prefixes", lambda: all(wan(w).get("address6") and not wan(w).get("prefix6") for w in ("wan1", "wan2")), 90)
    wait("the reason", lambda: net("lan").get("no_ipv6") == "the provider gave an address but no prefix", 60)
    shown = vm.run("thermo status"); print(shown)
    assert "none: the provider gave an address but no prefix. If this router is behind another router" in shown

    step("two providers that delegate a /56 each")
    vm.run("/root/lab v6-servers w1 w2 2001:db8:a00:: 2001:db8:b00:: && systemctl restart thermo-wan-dhcp6@wan1 thermo-wan-dhcp6@wan2")
    wait("prefixes", lambda: wan("wan1").get("prefix6") == A and wan("wan2").get("prefix6") == B, 60)
    print(vm.run("thermo status")); print(json.dumps(status()["networks"]))
    assert set(net("lan")["ipv6"]) == {sub(A, 1), sub(B, 1)} and set(net("iot")["ipv6"]) == {sub(A, 2), sub(B, 2)}
    assert vm.run("ip -c=never -6 -br addr show dev br0.10 scope global").count("::1/64") == 2

    step("devices take addresses from both, and the IoT network prefers its only WAN")
    wait("PC addresses", lambda: addr_in("pc", sub(A, 1), True) and addr_in("pc", sub(B, 1), True), 60)
    wait("IoT address", lambda: addr_in("iot", sub(A, 2), True), 60)
    print("pc", addrs("pc"), "iot", addrs("iot"))
    # wan2's prefix is announced as deprecated there, so devices make no address from it.
    assert not addr_in("iot", sub(B, 2), True), "the IoT network must not prefer wan2's prefix"
    pa, pb = addr_in("pc", sub(A, 1)), addr_in("pc", sub(B, 1))
    ia, ib = addr_in("iot", sub(A, 2)), sub(B, 2).replace("::/64", "::77")
    vm.run(f"ip -n iot addr add {ib}/64 dev eth0 nodad preferred_lft 0")  # one that a device kept, say
    assert "default via fe80::" in vm.run("ip -c=never -n pc -6 route")

    step("each source prefix leaves through its own provider")
    for src in (pa, pb):
        s = from6("pc", src); print(src, s); assert s == {src: 40}
    s = from6("iot"); print("iot", s); assert s == {ia: 40}
    s = from6("iot", ib); print("iot from the other prefix", s); assert s == {same_host(ib, sub(A, 2)): 40}, "translated to wan1's prefix"
    clean()

    step("closed from the internet; networks apart; no foreign sources")
    vm.run("ip netns exec pc ncat -6 -lk 8080 </dev/null >/dev/null 2>&1 & ip netns exec iot ncat -6 -lk 8080 </dev/null >/dev/null 2>&1 &"); time.sleep(1)
    assert vm.run(f"/root/lab open pc {pa} 8080") == "yes", "the listener itself works"
    # The IoT device also sits on the LAN through the trunk's untagged network, so only the PC can show separation.
    for ns, to in (("isp", pa), ("isp", pb), ("isp", ia), ("pc", ia)):
        assert vm.run(f"/root/lab open {ns} {to} 8080") == "no", f"{ns} reaches {to}"
    router6 = wan("wan1").get("address6", "").split("/")[0]
    if router6:
        assert vm.run(f"/root/lab open isp {router6} 22") == "no", "the internet must not reach SSH"
    spoof = sub(A, 2).replace("::/64", "::99")
    vm.run(f"ip -n pc addr add {spoof}/64 dev eth0 nodad")
    s = from6("pc", spoof); print("spoofed", s); assert s == {"none": 40}
    vm.run(f"ip -n pc addr del {spoof}/64 dev eth0")

    step("failover: wan1 stops working")
    vm.run("ip -n isp addr del 198.51.100.1/24 dev w1"); t = time.time(); wans("wan2", "wan3")
    print(f"noticed after {time.time()-t:.0f} s")
    wait("wan1's prefix deprecated", lambda: addr_in("pc", sub(A, 1), False) and addr_in("pc", sub(B, 1), True), 60)
    s = from6("pc", pa); print("pc, old source", s); assert s == {same_host(pa, sub(B, 1)): 40}
    s = from6("pc"); print("pc", s); assert s == {pb: 40}
    s = from6("iot"); print("iot", s); assert s == {"none": 40}, "a rule for one WAN must not use another"
    clean()
    vm.run("ip -n isp addr add 198.51.100.1/24 dev w1"); wans("wan1", "wan2", "wan3")
    wait("wan1's prefix preferred again", lambda: addr_in("pc", sub(A, 1), True), 60)
    s = from6("iot"); print("iot back", s); assert s == {ia: 40}

    step("the second provider changes the prefix")
    vm.run("/root/lab v6-servers w1 w2 2001:db8:a00:: 2001:db8:b01:: && systemctl restart thermo-wan-dhcp6@wan2")
    B2 = "2001:db8:b01::/56"
    wait("the new prefix", lambda: wan("wan2").get("prefix6") == B2, 60); print(json.dumps(status()["networks"]))
    assert sub(B, 1) in net("lan")["ipv6"], "the old prefix is announced for a while, deprecated"
    wait("PC addresses", lambda: addr_in("pc", sub(B2, 1), True) and addr_in("pc", sub(B, 1), False), 60)
    pb2 = addr_in("pc", sub(B2, 1))
    s = from6("pc", pb2); print("new", s); assert s == {pb2: 40}
    s = from6("pc", pb); print("old", s); assert s == {same_host(pb, sub(B2, 1)): 40}
    clean()

    step("the provider keeps the address but delegates a /60, and then a /56 again")
    for length in (60, 56):
        vm.run(f"/root/lab v6-servers w1 w2 2001:db8:a00:: 2001:db8:b01:: {length} && systemctl restart thermo-wan-dhcp6@wan2")
        wait(f"the /{length}", lambda: wan("wan2").get("prefix6") == f"2001:db8:b01::/{length}" and wan("wan2").get("up6"), 60)
        st = status(); print(json.dumps(st["networks"])); assert st["mode"] == "normal" and st["gen"] == st["confirmed"], st
        assert "trying again" not in vm.run("journalctl -b -u thermo-netd -o cat --no-pager"), "an IPv6 update failed"
        s = from6("pc", pb2); print(length, s); assert s == {pb2: 40}  # subnet 1 is the same /64 in both
        clean()
    step("the second provider takes its prefix back: it comes once more, with a lifetime of 0")
    vm.run("/root/lab v6-noprefix w1 w2 && systemctl restart thermo-wan-dhcp6@wan2")
    wait("no prefix from wan2", lambda: not wan("wan2").get("prefix6") and wan("wan2").get("address6"), 60); print(json.dumps(status()["networks"]))
    wait("PC addresses", lambda: addr_in("pc", sub(A, 1), True) and addr_in("pc", sub(B2, 1), False), 60)
    s = from6("pc"); print("pc", s); assert s == {addr_in("pc", sub(A, 1)): 40}
    clean()
    vm.run("/root/lab v6-servers w1 w2 2001:db8:a00:: 2001:db8:b01:: && systemctl restart thermo-wan-dhcp6@wan2")
    wait("the prefix again", lambda: wan("wan2").get("prefix6") == B2 and addr_in("pc", sub(B2, 1), True), 60)
    assert "failed to read config" not in vm.run("journalctl -b -u thermo-ra -o cat --no-pager"), "radvd refused its configuration"

    vm.run("thermo show > /root/now.json && thermo apply /root/now.json && thermo confirm")
    assert status()["mode"] == "normal", "a new configuration must still apply"


    step("the IoT network through a VPN that carries IPv6")
    print(vm.run("thermo vpn import -for iot sweden /root/provider.conf")); vm.run("thermo confirm")
    assert '"address6": "fc00:bbbb:bbbb:bb01::2"' in vm.run("thermo show")
    wait("the tunnel", lambda: status()["vpns"][0]["up"], 30)
    s = alone("iot"); print("iot", s); assert s == {VPN6: 40}
    s = from6("pc"); print("pc", s); assert inside(s, B2) or inside(s, A)

    step("the tunnel goes down: nothing leaves another way")
    vm.run("ip -n vps link set wg0 down"); wait("tunnel down", lambda: not status()["vpns"][0]["up"], 30)
    s = alone("iot"); print("iot", s); assert s == {"none": 40}
    vm.run("ip -n vps link set wg0 up"); wait("tunnel up", lambda: status()["vpns"][0]["up"], 30)

    step("a VPN without IPv6: the network gets none")
    c = json.loads(vm.run("thermo show")); del c["vpns"][0]["address6"]
    vm.run(f"thermo apply {write('no6', c)} && thermo confirm")
    print(net("iot")); assert "has no IPv6" in net("iot").get("no_ipv6", "") and net("iot")["ipv6"] == []
    assert vm.run("ip -c=never -6 -br addr show dev br0.20 scope global") == ""
    s = alone("iot", addr_in("iot", sub(A, 2)) or ""); print("iot", s); assert s == {"none": 40}
    s = from6("pc"); print("pc", s); assert "none" not in s

    step("a device that uses the VPN by its IPv4 address takes its network's IPv6 away")
    c["rules"] = [{"source": "10.0.10.0/25", "via": "sweden"}] + c["rules"]
    vm.run(f"thermo apply {write('device', c)} && thermo confirm")
    print(net("lan")); assert "by their IPv4 address" in net("lan").get("no_ipv6", "")

    step("a change that turns IPv6 off is undone if nobody confirms it")
    vm.run(f"thermo apply {write('back', conf())} && thermo confirm"); wait("lan IPv6", lambda: len(net("lan")["ipv6"]) >= 2, 60)
    off = conf(); off["networks"][0].pop("ipv6"); vm.run(f"thermo apply -t 30 {write('off', off)}")
    assert net("lan")["ipv6"] == []
    wait("undone", lambda: status()["gen"] == status()["confirmed"], 60)
    wait("lan IPv6 back", lambda: len(net("lan")["ipv6"]) >= 2, 60)

    step("a fixed /64, sent on over a private link, as the Proxmox tool does")
    P = "2001:db8:a99:1::/64"
    vm.run("ip -n isp addr add fd5f:41c5:9e07::1/64 dev w1 nodad && ip -n isp -6 route add 2001:db8:a99:1::/64 via fd5f:41c5:9e07::2 dev w1")
    fixed = conf(); fixed["wans"][0].update(ipv6="static", address6="fd5f:41c5:9e07::2/64", gateway6="fd5f:41c5:9e07::1", prefix6=P)
    fixed["networks"][0]["ipv6"] = {"subnet": 0}; fixed["networks"][1].pop("ipv6")
    vm.run(f"thermo apply {write('fixed', fixed)} && thermo confirm"); wans("wan1", "wan2", "wan3")
    w = wan("wan1"); print(w); assert (w["prefix6"], w["address6"], w["up6"]) == (P, "fd5f:41c5:9e07::2/64", True)
    assert net("lan")["ipv6"][0] == P, net("lan")
    wait("PC address", lambda: addr_in("pc", P, True), 60)
    pf = addr_in("pc", P); s = from6("pc", pf); print(s); assert s == {pf: 40}
    clean(); assert "fe80::" in vm.run("ip -c=never -6 -br addr show dev wan1"), "without it, nobody finds the gateway"
    wait("the router itself, with its address in the LAN", lambda: "src 2001:db8:a99:1::1 " in vm.run("ip -c=never -6 route get 2001:db8:ffff::1"), 30); vm.run("ping -6 -c 2 -W 3 2001:db8:ffff::1")  # the router itself, with its address in the LAN
    ra = vm.run("cat /run/thermopylae/services/radvd.conf"); block = ra[ra.index(f"prefix {P}"):]; block = block[:block.index("};")]
    assert "AdvValidLifetime 86400;" in block and "DecrementLifetimes off;" in block, block
    vm.run("systemctl restart thermo-netd"); wait("the router", lambda: wan("wan1").get("up6"), 60)
    assert vm.run("ip -c=never -6 -br addr show dev wan1").count("fd5f:41c5:9e07::2/64") == 1
    s = from6("pc", pf); print("after a restart", s); assert s == {pf: 40}
    assert block in vm.run("cat /run/thermopylae/services/radvd.conf"), "a fixed subnet is announced as before"

    step("back to what the provider announces: the fixed values are gone")
    vm.run(f"thermo apply {write('auto', conf())} && thermo confirm"); wait("wan1's prefix", lambda: wan("wan1").get("prefix6") == A, 60)
    assert "fd5f:41c5:9e07::2/64" not in vm.run("ip -c=never -6 -br addr show dev wan1")
    wait("PC addresses", lambda: addr_in("pc", sub(A, 1), True) and not addr_in("pc", P, True), 60)

    step("the second provider on VLAN 7, with IPv6 on it")
    vm.run("/root/lab dhcp-vlan 7 && /root/lab v6 w2v")
    tagged = conf(); w = tagged["wans"][1]; del w["address"], w["gateway"]; w.update(addressing="dhcp", vlan=7)
    vm.run(f"thermo apply {write('tagged', tagged)} && thermo confirm"); wans("wan1", "wan2", "wan3")
    wait("prefix over the VLAN", lambda: wan("wan2").get("prefix6") == B, 60); print(wan("wan2"))
    wait("PC address", lambda: addr_in("pc", sub(B, 1), True), 60)
    pb = addr_in("pc", sub(B, 1)); s = from6("pc", pb); print(s); assert s == {pb: 40}
    clean()

    step("the second provider over PPPoE, with IPv6 on the session")
    C = "2001:db8:c00::/56"
    vm.run("/root/lab pppoe secret 0 1500 198.18.5.10 v6 && /root/lab v6-servers w1 w2 2001:db8:a00:: 2001:db8:b00::")
    ppp = conf(); w = ppp["wans"][1]; del w["address"], w["gateway"]; w.update(addressing="pppoe", username="user@isp", password="secret")
    vm.run(f"thermo apply {write('ppp', ppp)} && thermo confirm"); wans("wan1", "wan2", "wan3")
    wait("prefix over PPPoE", lambda: wan("wan2").get("prefix6") == C, 90); print(wan("wan2"))
    wait("PC address", lambda: addr_in("pc", sub(C, 1), True), 60)
    pc6 = addr_in("pc", sub(C, 1)); s = from6("pc", pc6); print(s); assert s == {pc6: 40}

    step("the PPPoE session ends: its prefix leaves through the other provider, translated")
    vm.run("/root/lab pppoe-stop"); wans("wan1", "wan3")
    s = from6("pc", pc6); print(s); assert s == {same_host(pc6, sub(A, 1)): 40}
    clean()
    vm.run("/root/lab pppoe secret 0 1500 198.18.5.10 v6"); wans("wan1", "wan2", "wan3")
    wait("the prefix again", lambda: wan("wan2").get("prefix6") == C, 90)
    wait("PC address preferred again", lambda: addr_in("pc", sub(C, 1), True), 60)
    s = from6("pc", pc6); print(s); assert s == {pc6: 40}
    print("IPV6 TEST PASSED")
finally:
    vm.kill()
