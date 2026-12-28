#!/usr/bin/env python3
"""PPPoE: login, VLAN, packet size, reconnecting, failover, secrets.
Usage: test_pppoe.py <raw dev image>"""
import copy, json, sys, time
from router_lab import CONF, W1, Lab
from vm import step

lab = Lab(sys.argv[1], "pppoe")
vm, put, write, status, wait, sources, wans = lab.vm, lab.put, lab.write, lab.status, lab.wait, lab.sources, lab.wans
SECRET = 'p "a\\ss# wörd'
A, B = "198.18.5.10", "198.18.5.20"


def wan2(): return next(w for w in status()["wans"] if w["port"] == "wan2")
def conf(**more):
    c = copy.deepcopy(CONF); w = c["wans"][1]
    for k in ("address", "gateway"): del w[k]
    w.update({"addressing": "pppoe", "username": "user@isp", "password": SECRET, "down_kbit": 300000, "up_kbit": 300000}, **more)
    return c
def ours(tens):  # the provider gives each login the next address
    a = wan2()["address"].removesuffix("/32"); assert a.startswith(f"198.18.5.{tens}") and len(a) == 11, a; return a
def mtu(): return int(vm.run("cat /sys/class/net/ppp.2/mtu"))
def passes(size):  # a packet of this size, unbroken, from the PC through wan2
    return vm.run(f"ip netns exec pc ping -c1 -W2 -M do -s {size - 28} 192.0.2.50", check=False)[0] == 0


try:
    assert lab.up() == "running"; lab.install()
    step("a provider with PPPoE on VLAN 7")
    vm.run(f"/root/lab pppoe '{SECRET}' 7 1500 {A}")
    wrong = conf(vlan=7); wrong["wans"][1]["password"] = "wrong"
    vm.run(f"thermo apply {write('wrong', wrong)} && thermo confirm")
    vm.run("/root/lab dhcp pc", timeout=60); vm.run("/root/lab dhcp iot", timeout=60)
    wait("the reason", lambda: wan2().get("problem") == "the provider refused the user name or password", 40)
    print(vm.run("thermo status")); s = sources("pc"); print("pc", s); assert s == {W1: 40}

    step("the right password, with every awkward character")
    good = write("good", conf(vlan=7)); t = time.time(); vm.run(f"thermo apply {good} && thermo confirm")
    wans("wan1", "wan2", "wan3"); print(f"online after {time.time()-t:.1f} s"); w = wan2(); print(w)
    assert w["gateway"] == "198.18.5.1" and "problem" not in w
    s = sources("pc"); print("pc", s); assert set(s) == {W1, ours(1)}
    s = sources("iot"); print("iot", s); assert s == {W1: 40}

    step("full-size packets, smart queues, and work for every core")
    assert mtu() == 1500, mtu()
    both = copy.deepcopy(conf(vlan=7)); both["rules"] = [{"network": "iot", "via": "private"}, {"network": "lan", "via": "wan2"}]
    both["wans"][1].update(subnets=["198.18.6.8/29"], outgoing=[{"address": "198.18.6.9", "from": ["iot"]}])
    vm.run(f"thermo apply {write('both', both)} && thermo confirm"); wans("wan1", "wan2", "wan3")
    assert passes(1500) and not passes(1501)
    q = vm.run("tc qdisc show dev ppp.2; tc qdisc show dev ifb2"); print(q); assert q.count("cake") == 2 and "overhead 50" in q  # Ethernet 38, PPPoE 8, VLAN 4
    assert vm.run("cat /sys/class/net/wan2/queues/rx-0/rps_cpus") != "0" or vm.run("nproc") == "1"

    step("the password stays secret")
    assert "wörd" not in vm.run("thermo show") and '"hidden"' in vm.run("thermo show")
    for where in ("ps ax -o args", "journalctl -b --no-pager | grep -v 'sudo\\|/root/lab'", "cat /run/thermopylae/applied.json", "find /run/thermopylae -type f -perm /044 -exec cat {} +"):
        assert "wörd" not in vm.run(where), where
    assert vm.run("stat -c %a /run/thermopylae/ppp/wan2") == "600"
    n = status()["gen"]; vm.run("thermo show > /root/shown.json; thermo apply /root/shown.json && thermo confirm")
    assert status()["gen"] == n + 1; wans("wan1", "wan2", "wan3")

    step("the provider goes away and comes back with another address")
    vm.run("/root/lab pppoe-stop"); t = time.time(); wans("wan1", "wan3"); print(f"noticed after {time.time()-t:.0f} s")
    s = sources("pc"); print("pc", s); assert s == {"none": 40}, "a rule for one WAN must not use another"
    vm.run(f"/root/lab pppoe '{SECRET}' 7 1500 {B}"); t = time.time(); wait("wan2", lambda: wan2()["up"], 60)
    print(f"online after {time.time()-t:.0f} s"); s = sources("pc"); print("pc", s); assert s == {ours(2): 40}
    assert "cake" in vm.run("tc qdisc show dev ppp.2"), "the new interface needs its queues, too"
    extra = vm.run("ip -c=never -4 addr show dev ppp.2"); assert "198.18.6.9/32 scope link" in extra, f"the new interface needs the extra address, too: {extra}"

    step("crashes of either side")
    vm.run("systemctl kill -s KILL thermo-pppoe@wan2"); wait("reconnect", lambda: wan2()["up"] and "none" not in sources("pc"), 60)
    vm.run("systemctl kill -s KILL thermo-netd thermo-pppoe@wan2"); wait("netd and pppd", lambda: wan2()["up"], 60)
    s = sources("pc"); print("pc", s); assert len(s) == 1 and "none" not in s
    assert status()["mode"] == "normal", "lost the configuration"
    # A crash can also leave the address of the last connection on file while the next one is still being made.
    vm.run("cp /run/thermopylae/wan/wan2.json /root/old.json; systemctl stop thermo-pppoe@wan2"); wait("the end of it", lambda: not wan2()["up"])
    vm.run("systemctl stop thermo-netd; cp /root/old.json /run/thermopylae/wan/wan2.json; ip link add ppp.2 type dummy; systemctl start thermo-netd")
    w = wan2(); print(w); assert not w["up"] and not w["address"], "an old address is no connection"
    vm.run("ip link del ppp.2; systemctl start thermo-pppoe@wan2"); wait("a real connection", lambda: wan2()["up"], 60)
    s = sources("pc"); print("pc", s); assert len(s) == 1 and "none" not in s
    was = wan2()["address"]; vm.run("for p in $(ip netns pids isp); do [ $(cat /proc/$p/comm) = pppd ] && kill -STOP $p; done; true"); t = time.time()
    wait("a provider that stopped answering", lambda: (w := wan2())["up"] and w["address"] != was, 90); print(f"reconnected after {time.time()-t:.0f} s")
    assert "none" not in sources("pc")

    step("a provider that only takes small packets")
    vm.run(f"/root/lab pppoe '{SECRET}' 0 1492 {A}"); small = copy.deepcopy(both); del small["wans"][1]["vlan"]
    vm.run(f"thermo apply {write('small', small)} && thermo confirm"); wait("wan2", lambda: wan2()["up"], 60)
    print("largest packet", mtu()); assert mtu() == 1492 and passes(1492) and not passes(1493)
    assert "isp.2" not in vm.run("ip -br link"), "the old VLAN is still there"

    step("back to a fixed address; nothing of PPPoE remains")
    vm.run(f"/root/lab pppoe-stop; ip -n isp addr add 203.0.113.1/24 dev w2; thermo apply {write('plain', CONF)} && thermo confirm")
    wans("wan1", "wan2", "wan3")
    left = vm.run("ip -br link; systemctl list-units 'thermo-pppoe@*' --no-legend; ls /run/thermopylae/ppp"); print(left); assert "ppp" not in left.replace("/ppp", "")
    assert vm.run("cat /sys/class/net/wan2/mtu; cat /sys/class/net/wan2/queues/rx-0/rps_cpus").split() == ["1500", "0"]

    step("DHCP on a VLAN")
    vm.run("/root/lab dhcp-vlan 7"); tagged = copy.deepcopy(CONF); w = tagged["wans"][1]; del w["address"], w["gateway"]; w.update(addressing="dhcp", vlan=7)
    vm.run(f"thermo apply {write('tagged', tagged)} && thermo confirm"); wait("wan2", lambda: wan2()["up"], 60); print(wan2())
    s = sources("pc"); print("pc", s); assert set(s) == {W1, "198.18.6.50"}
    print("PPPOE TEST PASSED")
finally:
    vm.kill()
