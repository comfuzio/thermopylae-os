#!/usr/bin/env python3
"""The fast path: known connections skip the rules, and nothing that must be looked at does.
Usage: test_fast.py <raw dev image>"""
import copy, json, sys, time
from router_lab import CONF, W1, Lab
from vm import step

lab = Lab(sys.argv[1], "fast"); vm, wait = lab.vm, lab.wait
SECRET = "fast-secret"
FAST = "conntrack -L -f %s 2>/dev/null | grep OFFLOAD | cat"


def apply(name, c): vm.run(f"thermo apply {lab.write(name, c)} && thermo confirm", timeout=90)
def fast(family="ipv4", what=""): return [x for x in vm.run(FAST % family).splitlines() if "OFFLOAD" in x and what in x]
def slow(): return int(vm.run("nft -j list chain inet watch f | jq '[.nftables[].rule.expr[]?.counter.packets // empty] | add' | cat").splitlines()[-1])
def speed(ns, to, *more, seconds=4):
    """Mbit/s, packets that went through the rules, and connections on the fast path meanwhile."""
    before = slow(); vm.run(f"ip netns exec {ns} iperf3 -J -t {seconds} -c {to} {' '.join(more)} > /root/i.json 2>&1 & sleep {seconds - 2}; {FAST % ('ipv6' if ':' in to else 'ipv4')} > /root/f.txt; wait", timeout=60)
    mbit = float(vm.run("jq '.end.sum_received.bits_per_second // .end.sum.bits_per_second // 0 | . / 1e6 | floor' /root/i.json | cat").splitlines()[-1])
    seen = int(vm.run("grep -c OFFLOAD /root/f.txt; true").splitlines()[-1]); return mbit, slow() - before, seen


conf = copy.deepcopy(CONF)
for w in conf["wans"]: w.pop("down_kbit", None); w.pop("up_kbit", None)
conf["groups"] = []; conf["rules"] = [{"network": "iot", "via": "wan1"}, {"network": "lan", "dest": "192.0.2.32/27", "via": "wan2"}, {"network": "lan", "dest": "192.0.2.0/27", "via": "wan1"}]
conf["forwards"] = [{"wan": "wan1", "protocol": "tcp", "port": 5201, "to": "10.0.10.50", "to_port": 5201}]

try:
    assert lab.up() == "running"; lab.install()
    vm.run("nft 'table inet watch { chain f { type filter hook forward priority -200; counter; }; }'")
    for ns in ("isp", "pc", "vps"): vm.run(f"systemd-run -q --unit iperf-{ns} ip netns exec {ns} iperf3 -s")
    # Bound to one address, since UDP would answer from another one of the provider's.
    for ip in ("192.0.2.5", "192.0.2.40"): vm.run(f"systemd-run -q --unit iperf-{ip} ip netns exec isp iperf3 -s -p 5202 -B {ip}")
    apply("fast", conf); lab.wans("wan1", "wan2", "wan3"); vm.run("/root/lab dhcp pc", timeout=60); vm.run("/root/lab dhcp iot", timeout=60); vm.run("ip -n pc addr add 10.0.10.50/24 dev eth0")

    step("downloads and uploads skip the rules, on two WANs and between networks")
    for what, args in {"download": ("192.0.2.5", "-R"), "upload": ("192.0.2.5",), "other WAN": ("192.0.2.40", "-R")}.items():
        mbit, packets, seen = speed("pc", *args); print(f"{what}: {mbit:.0f} Mbit/s, {packets} packets through the rules, {seen} connections on the fast path")
        assert mbit > 30 and seen >= 1 and packets < 600, what
    # The kernel trusts a UDP stream after two seconds: a quarter of this one.
    mbit, packets, seen = speed("pc", "192.0.2.5", "-p", "5202", "-R", "-u", "-b", "50M", seconds=8); print(f"UDP: {mbit:.0f} Mbit/s, {packets} packets through the rules, {seen} connections on the fast path")
    assert mbit > 30 and seen >= 1 and packets < 12000, "UDP"
    assert lab.sources("pc")[W1] > 0, "short connections"

    step("a change does not interrupt a connection on the fast path")
    vm.run("/root/lab talk"); wait("it is on the fast path", lambda: fast(what="dport=90"))
    c = copy.deepcopy(conf); c["hostname"] = "gate2"; apply("name", c); time.sleep(3)
    out = vm.run("/root/lab talked"); print(out); assert "order=ok" in out and "connection=open" in out
    assert int(out.split("longest_gap_ms=")[1].split()[0]) < 1500; apply("fast", conf)

    step("a device changes to another port, as a phone between two access points, and its connection goes on")
    vm.run("/root/lab switch"); m = copy.deepcopy(conf); m["ports"].append({"name": "lan2", "mac": "02:00:00:00:00:06", "role": "lan", "network": "lan"}); apply("roam", m)
    # The PC gets both cables, and only one is in use at a time.
    vm.run("""ip -n pc2 link set eth0 name eth9 netns pc; ip netns exec pc sh -c 'M=$(cat /sys/class/net/eth0/address); A=$(ip -4 -br addr show eth0 | tr -s " " | cut -d" " -f3)
      ip link add air address $M type bridge; ip link set air up; ip addr flush dev eth0; ip link set eth0 master air; ip addr add $A dev air; ip route replace default via 10.0.10.1; ip link set eth9 up; ping -c2 -W2 10.0.10.1'""")
    vm.run("/root/lab talk"); wait("it is on the fast path", lambda: fast(what="dport=90"))
    vm.run("ip netns exec pc sh -c 'ip link set eth0 nomaster; ip link set eth9 master air; ping -c1 -W2 10.0.10.1'"); time.sleep(3)
    out = vm.run("/root/lab talked"); print(out); assert "order=ok" in out and "connection=open" in out and int(out.split("longest_gap_ms=")[1].split()[0]) < 2500
    mbit, packets, seen = speed("pc", "192.0.2.5", "-R"); print(f"on the other port: {mbit:.0f} Mbit/s, {packets} packets, {seen}"); assert mbit > 30 and seen >= 1 and packets < 600
    vm.run("ip netns exec pc sh -c 'ip link set eth9 nomaster; ip link set eth0 master air; ping -c1 -W2 10.0.10.1'"); apply("fast", conf)
    vm.run("ip -n pc addr replace 10.0.10.50/24 dev air")

    step("what starts on the internet stays where it can be blocked at any time")
    mbit, packets, seen = speed("isp", W1); print(f"port forward: {mbit:.0f} Mbit/s, {packets} packets, {seen}"); assert mbit > 30 and seen == 0 and packets > 1000

    step("the WAN of a connection on the fast path fails")
    vm.run("/root/lab talk"); wait("it is on the fast path", lambda: fast(what="dport=90")); vm.run("ip -n isp addr del 198.51.100.1/24 dev w1"); lab.wans("wan2", "wan3")
    wait("nothing is left on the dead path", lambda: not fast(what="mark=1 "), 10); vm.run("/root/lab talked")
    vm.run("ip -n isp addr add 198.51.100.1/24 dev w1"); lab.wans("wan1", "wan2", "wan3")
    mbit, packets, seen = speed("pc", "192.0.2.5", "-R"); assert mbit > 30 and seen >= 1, "back on wan1"

    step("a VPN never uses it, and its kill switch holds in the middle of a transfer")
    vm.run("thermo vpn import -for iot sweden /root/provider.conf && thermo confirm", timeout=60); wait("the tunnel", lambda: all(v["up"] for v in lab.status()["vpns"]))
    mbit, packets, seen = speed("iot", "192.0.2.5", "-R"); print(f"VPN: {mbit:.0f} Mbit/s, {packets} packets, {seen}"); assert mbit > 10 and packets > 1000
    assert not fast(what="src=10.0.20."), "a connection of the VPN is on the fast path"
    vm.run("/root/lab watch-leaks; (ip netns exec iot iperf3 -t 8 -c 192.0.2.5 >/dev/null 2>&1 &) ; sleep 3; ip link del sweden; sleep 4", timeout=30)
    leaks = int(vm.run("/root/lab leaks").splitlines()[-1]); print("escaped:", leaks); assert leaks == 0

    step("PPPoE in a VLAN, IPv4 and IPv6")
    p = copy.deepcopy(conf); w = p["wans"][1]; del w["address"], w["gateway"]; w.update(addressing="pppoe", username="user@isp", password=SECRET, vlan=835, ipv6="auto"); p["networks"][0]["ipv6"] = {"subnet": 1}
    vm.run(f"ip -n isp -6 route replace local 2001:db8:ffff::/48 dev lo; /root/lab pppoe {SECRET} 835 1500 198.18.5.10 v6"); apply("pppoe", p); wait("PPPoE", lambda: next(x for x in lab.status()["wans"] if x["port"] == "wan2")["up"], 90)
    for way in ([], ["-R"]):
        mbit, packets, seen = speed("pc", "192.0.2.40", *way); print(f"PPPoE {way}: {mbit:.0f} Mbit/s, {packets} packets, {seen}"); assert mbit > 30 and seen >= 1 and packets < 600
    wait("IPv6 on the PC", lambda: "2001:db8:c00:1:" in vm.run("ip -n pc -6 addr show air | cat"), 60)
    wait("IPv6 to the internet", lambda: " 0% packet loss" in vm.run("ip netns exec pc ping -6 -c2 -W3 2001:db8:ffff::5; true"), 40)
    mbit, packets, seen = speed("pc", "2001:db8:ffff::5", "-R"); print(f"IPv6: {mbit:.0f} Mbit/s, {packets} packets, {seen}"); assert mbit > 30 and seen >= 1

    step("a WAN with a speed limit, and the switch")
    vm.run("/root/lab pppoe-stop; ip -n isp addr add 203.0.113.1/24 dev w2 2>/dev/null; true"); s = copy.deepcopy(conf); s["wans"][0].update(down_kbit=100000, up_kbit=100000); apply("shaped", s); lab.wans("wan1", "wan2", "wan3")
    mbit, packets, seen = speed("pc", "192.0.2.5", "-R"); print(f"shaped: {mbit:.0f} Mbit/s, {packets} packets, {seen}"); assert 60 < mbit < 105 and seen == 0
    on = speed("pc", "192.0.2.40", "-R"); s["fast_path"] = "off"; apply("off", s); off = speed("pc", "192.0.2.40", "-R"); print("on:", on, "off:", off); assert on[2] and off[2] == 0 and off[1] > 1000
    assert "flow add" not in vm.run("nft list table inet thermopylae") and "no fast path" not in vm.run("journalctl -b -u thermo-netd --no-pager -o cat | cat") and not vm.run("journalctl -b -k -p err --no-pager -o cat | grep -iE 'flow|BUG|WARN' ; true").strip()
    print("FAST PATH TEST PASSED")
finally:
    vm.kill()
