#!/usr/bin/env python3
"""What the dashboard shows: the load, the services, and which device uses the most traffic.
Usage: test_dashboard.py <raw dev image>"""
import copy, sys, time
from router_lab import CONF, W1, Lab
from vm import step

lab = Lab(sys.argv[1], "dashboard"); vm, wait = lab.vm, lab.wait
conf = copy.deepcopy(CONF)
for w in conf["wans"]: w.pop("down_kbit", None); w.pop("up_kbit", None)
conf["groups"] = []; conf["rules"] = [{"network": "lan", "via": "wan1"}, {"network": "iot", "via": "wan1"}]
conf["forwards"] = [{"wan": "wan1", "protocol": "tcp", "port": 5201, "to": "10.0.10.50", "to_port": 5201}]
conf["firewall"] = [{"from": "lan", "to": "iot", "action": "accept"}]
MB = 1_000_000
mac = lambda ns: vm.run(f"ip netns exec {ns} cat /sys/class/net/eth0/address").splitlines()[-1]
service = lambda name: next(x for x in lab.api("services") if x["name"] == name)


def usage(m):
    """Down and up of a device in MB."""
    d = next((x for x in lab.api("usage", 24)["devices"] if x.get("mac") == m), {"down": 0, "up": 0})
    return d["down"] / MB, d["up"] / MB


def iperf(ns, to, *more):
    """Moves an amount of data, and returns how much arrived, in MB."""
    vm.run(f"ip netns exec {ns} iperf3 -J -c {to} {' '.join(more)} > /root/i.json 2>&1; true", timeout=90)
    return float(vm.run("jq '.end.sum_received.bytes' /root/i.json | cat").splitlines()[-1]) / MB


def moves(who, way, what, move):
    """What move() transferred is counted for the device in this direction (0: down, 1: up): all of it, and at
    most the headers more, about 4 percent. The other direction has only the answers of TCP."""
    time.sleep(11); before = usage(who); mb = move()
    grew = lambda: [now - old for now, old in zip(usage(who), before)]
    try: wait(what, lambda: mb * 0.995 <= grew()[way] <= mb * 1.06 + 2 and grew()[1 - way] < mb * 0.05 + 2, 90)  # a busy router looks once a minute
    finally: print(f"{what}: {mb:.1f} MB arrived, counted {grew()}")


try:
    step("a router with two networks")
    assert lab.up() == "running"; lab.install()
    for ns in ("isp", "pc", "iot"): vm.run(f"systemd-run -q --unit iperf-{ns} ip netns exec {ns} iperf3 -s")
    vm.run(f"thermo apply {lab.write('c', conf)} && thermo confirm", timeout=90); lab.wans("wan1", "wan2", "wan3")
    vm.run("/root/lab dhcp pc", timeout=60); vm.run("/root/lab dhcp iot", timeout=60); vm.run("ip -n pc addr add 10.0.10.50/24 dev eth0")
    assert vm.run("sysctl -n net.netfilter.nf_conntrack_acct net.netfilter.nf_conntrack_max").split()[-2:] == ["1", "131072"]
    pc, iot = mac("pc"), mac("iot")

    step("processor and memory")
    wait("two measurements", lambda: lab.api("load")["now"]["measured"]); n = lab.api("load")["now"]; print(n)
    total = int(vm.run("awk '/MemTotal/ {print $2}' /proc/meminfo").split()[-1]) * 1024
    assert n["memory_total"] == total and 0 < n["memory_used"] < total and 0 <= n["cpu"] <= 100 and n["cores"] >= 1 and n["up"] > 5
    assert "temperature" not in n, "a virtual machine has no sensor"
    vm.run("systemd-run -q --unit busy sh -c 'for i in $(seq $(nproc)); do timeout 60 sh -c \"while :; do :; done\" & done; wait'")
    wait("a busy processor", lambda: lab.api("load")["now"]["cpu"] > 80, 40); vm.run("systemctl stop busy")

    step("the services that this configuration needs")
    s = lab.api("services"); print(s); assert {x["name"] for x in s} == {"dns", "dhcp", "undo", "alerts"} and all(x["state"] == "on" for x in s)
    vm.run("systemctl stop thermo-dhcp"); assert service("dhcp")["state"] == "stopped"; vm.run("systemctl start thermo-dhcp")
    wait("dhcp again", lambda: service("dhcp")["state"] == "on" and service("dhcp")["since"])
    vm.run("systemctl kill -s KILL thermo-dns"); wait("it says how often it began again", lambda: service("dns")["state"] == "on" and service("dns").get("restarts", 0) >= 1)

    step("start, stop and restart a service by hand")
    since = service("alerts")["since"]; time.sleep(1.1); lab.api("service", {"name": "alerts", "action": "restart"})
    wait("a new start", lambda: service("alerts")["state"] == "on" and service("alerts")["since"] > since)
    vm.run("thermo service stop dhcp"); wait("dhcp stopped", lambda: service("dhcp")["state"] == "stopped")
    print(vm.run("thermo service")); assert vm.run("systemctl is-system-running", check=False)[1].splitlines()[-1] == "running"
    vm.run("thermo service start dhcp"); wait("dhcp started", lambda: service("dhcp")["state"] == "on"); vm.run("/root/lab dhcp pc", timeout=60); vm.run("ip -n pc addr replace 10.0.10.50/24 dev eth0")
    for args in ("stop undo", "stop wireguard", "stop netd", "mask dns"):
        rc, txt = vm.run(f"thermo service {args}", check=False); print(txt); assert rc != 0, args
    vm.run("thermo service restart undo"); wait("undo again", lambda: service("undo")["state"] == "on")

    step("a download and an upload on the fast path are counted for the device")
    assert sum(usage(pc)) < 2, "traffic of its own"
    vm.run("systemd-run -q sh -c 'sleep 14; conntrack -L 2>/dev/null | grep -c OFFLOAD > /root/off.txt'")
    moves(pc, 0, "download", lambda: iperf("pc", "192.0.2.5", "-R", "-t", "5")); assert int(vm.run("cat /root/off.txt").splitlines()[-1]) >= 1, "not on the fast path"
    moves(pc, 1, "upload", lambda: iperf("pc", "192.0.2.5", "-t", "4"))

    step("through a port forward, for the device behind it")
    moves(pc, 0, "port forward", lambda: iperf("isp", W1, "-n", "60M"))

    step("connections that end between two looks")
    def short():
        mb = sum(iperf("iot", "192.0.2.5", "-R", "-n", "5M") for _ in range(4))
        vm.run("conntrack -D -s $(ip -n iot -j -4 a show eth0 | jq -r '.[0].addr_info[0].local') >/dev/null 2>&1; true"); return mb
    moves(iot, 0, "short connections", short)

    step("not counted: between your own networks, and with the router")
    time.sleep(11); a, b = usage(pc), usage(iot); to = vm.run("ip -n iot -j -4 a show eth0 | jq -r '.[0].addr_info[0].local'").splitlines()[-1]
    assert iperf("pc", to, "-n", "50M") > 40; vm.run("systemd-run -q --unit iperf-router iperf3 -s -p 5299; nft insert rule inet thermopylae input tcp dport 5299 accept; sleep 1"); assert iperf("pc", "10.0.10.1", "-p", "5299", "-n", "50M") > 40
    time.sleep(22); assert usage(pc)[0] - a[0] < 2 and usage(pc)[1] - a[1] < 2 and usage(iot)[0] - b[0] < 2, (a, b, usage(pc), usage(iot))

    step("a restart of netd keeps the sums, and a connection that goes on counts from then")
    a = usage(pc); vm.run("systemctl restart thermo-netd"); lab.wans("wan1", "wan2", "wan3"); b = usage(pc); print(a, b); assert b[0] > 50 and all(x <= y < x + 2 for x, y in zip(a, b))
    f = "/var/lib/thermopylae/statistics.json.gz"; print(vm.run(f"stat -c '%a %U %s' {f}")); assert vm.run(f"stat -c '%a %U' {f}").splitlines()[-1] == "600 root"
    assert "192.0.2.5" not in vm.run(f"zcat {f}; echo"), "with whom a device talks was stored"
    a = usage(pc)[0]; mb = iperf("pc", "192.0.2.5", "-R", "-n", "30M"); wait("counting again", lambda: usage(pc)[0] - a > mb * 0.98, 25)

    step("without the kernel's counting, it says so")
    assert lab.api("usage", 24)["counting"] is True
    vm.run("sysctl -qw net.netfilter.nf_conntrack_acct=0"); assert lab.api("usage", 24)["counting"] is False
    vm.run("sysctl -qw net.netfilter.nf_conntrack_acct=1"); assert lab.api("usage", 24)["counting"] is True

    step("the history has a value each minute")
    wait("a minute", lambda: lab.api("load")["cpu"], 70); h = lab.api("load"); print(h); assert len(h["cpu"]) == len(h["memory"]) == len(h["temperature"]) and h["memory"][-1] > 0 and h["temperature"][-1] is None

    step("the statistics survive a restart of the router, and are cleared on request")
    a, n = usage(pc), len(lab.api("load")["cpu"]); vm.reboot(); vm.login(); vm.wait_booted(); lab.wans("wan1", "wan2", "wan3"); b = usage(pc); print(a, b)
    assert b[0] >= a[0] > 50, "the traffic is lost"
    wait("the load from before", lambda: len(lab.api("load")["cpu"]) >= n, 30); week = lab.api("usage", 168); assert any(d.get("mac") == pc and d["down"] / MB > 50 for d in week["devices"]), week
    vm.run("thermo statistics clear"); assert sum(usage(pc)) < 2 and lab.api("load")["cpu"] == [] and lab.api("usage", 168)["devices"] == []
    vm.run("systemctl restart thermo-netd"); lab.wans("wan1", "wan2", "wan3"); assert sum(usage(pc)) < 2, "it came back from the disk"
    for ns in ("isp", "pc", "iot"): vm.run(f"systemd-run -q --unit iperf-{ns} ip netns exec {ns} iperf3 -s")

    step("a WireGuard device that uses IPv4 and IPv6 is one entry, not two")
    vm.run("/root/lab v6", timeout=90); c = copy.deepcopy(conf); c["wireguard"] = {"peers": [{"name": "phone", "reach": "all"}]}
    for w in c["wans"][:2]: w["ipv6"] = "auto"
    c["networks"][0]["ipv6"] = {"subnet": 1}
    vm.run(f"thermo apply {lab.write('w', c)} && thermo confirm", timeout=90); lab.wans("wan1", "wan2", "wan3")
    wait("a prefix", lambda: any(w.get("prefix6") for w in lab.status()["wans"]), 90)
    vm.run(f"""thermo vpn peer home phone > /root/phone.conf; (set -e
ip netns add phone; ip -n phone link set lo up; ip link add d9 type veth peer name e9; ip link set d9 netns isp name o9; ip -n isp addr add 100.64.10.1/30 dev o9; ip -n isp link set o9 up
ip link set e9 netns phone name eth0; ip -n phone addr add 100.64.10.2/30 dev eth0; ip -n phone link set eth0 up; ip -n phone route add {W1} via 100.64.10.1
ip -n phone link add wg0 type wireguard; grep -v -e '^Address' -e '^DNS' /root/phone.conf > /root/phone.wg; ip netns exec phone wg setconf wg0 /root/phone.wg
ip -n phone addr add 10.100.0.2/32 dev wg0; ip -n phone addr add fd3c:9e4b:1a07::2/128 dev wg0 nodad; ip -n phone link set wg0 up mtu 1420
ip -n phone route add default dev wg0; ip -n phone -6 route add default dev wg0)""")
    wait("the phone", lambda: vm.run("ip netns exec phone ping -c1 -W2 10.100.0.1 >/dev/null", check=False)[0] == 0)
    v4 = iperf("phone", "192.0.2.5", "-R", "-n", "20M"); v6 = iperf("phone", "2001:db8:ffff::5", "-R", "-n", "20M"); print("arrived over IPv4 and IPv6:", v4, v6); assert v4 > 20 and v6 > 20
    phones = lambda: [d for d in lab.api("usage", 24)["devices"] if any(x in ("10.100.0.2", "fd3c:9e4b:1a07::2") for x in d.get("addresses", []))]
    try: wait("both in one entry", lambda: len(phones()) == 1 and phones()[0]["down"] / MB > (v4 + v6) * 0.99, 25)
    finally: print(phones())
    assert sorted(phones()[0]["addresses"]) == ["10.100.0.2", "fd3c:9e4b:1a07::2"]
    assert vm.run("systemctl show -P NRestarts thermo-netd").splitlines()[-1] == "0"
    print(vm.run("systemctl show -p MemoryCurrent -p CPUUsageNSec thermo-netd"))
    print("DASHBOARD TEST PASSED")
finally:
    vm.kill()
