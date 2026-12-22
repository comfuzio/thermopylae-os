#!/usr/bin/env python3
"""Smart queues: a slow line with a long queue at the provider, the delay under load
without and with CAKE, PPPoE on a VLAN with priority, several WANs, off and on again.
Usage: test_queues.py <raw dev image>"""
import copy, json, sys
from router_lab import CONF, Lab
from vm import step

lab = Lab(sys.argv[1], "queues")
vm, write, status, wait, wans = lab.vm, lab.write, lab.status, lab.wait, lab.wans
DOWN, UP = 20, 5   # Mbit/s of the slow line
SECRET = "pppoe-secret"


def apply(name, c): vm.run(f"thermo apply {write(name, c)} && thermo confirm", timeout=120)
def qdiscs(dev): return vm.run(f"tc qdisc show dev {dev} 2>&1 || true")
def measure(wan):
    t = json.loads(vm.run(f"thermo queues test -json -server http://100.64.9.2:8080 {wan}", timeout=120).splitlines()[-1])
    t["more_down"], t["more_up"] = t["down_ms"] - t["idle_ms"], t["up_ms"] - t["idle_ms"]
    print(json.dumps(t)); return t
def session():  # what changes when the PPPoE connection starts again
    return vm.run("cat /sys/class/net/ppp.2/ifindex; systemctl show -P MainPID thermo-pppoe@wan2").split()
def mirred(dev): return vm.run(f"tc filter show dev {dev} ingress").count("mirred")


conf = copy.deepcopy(CONF); conf["rules"], conf["groups"] = [], []
w1 = conf["wans"][0]; del w1["down_kbit"], w1["up_kbit"]
try:
    assert lab.up() == "running"; lab.install()
    step(f"a slow line, {DOWN}/{UP} Mbit/s, with a long queue at the provider, and a speed test server")
    vm.run(f"/root/lab slow {DOWN} {UP}; /root/lab speed")
    apply("plain", conf); wans("wan1", "wan2", "wan3")
    assert "cake" not in qdiscs("wan1") and "ifb" not in vm.run("ip -br link"), "no speeds, no queues"

    step("the delay under load without smart queues")
    before = measure("wan1")
    assert not before["shaped"] and before["idle_ms"] < 20, before
    assert before["more_down"] > 150 and before["more_up"] > 150, "the lab must show bufferbloat"
    assert 0.6 * DOWN * 1000 < before["down_kbit"] < 1.1 * DOWN * 1000 and 0.6 * UP * 1000 < before["up_kbit"] < 1.1 * UP * 1000, before

    step("smart queues on: the delay hardly grows, and most of the speed stays")
    w1.update({"down_kbit": DOWN * 1000, "up_kbit": UP * 1000})
    apply("shaped", conf)
    q = qdiscs("wan1") + qdiscs("ifb1"); print(q)
    assert q.count("cake") == 2 and "bandwidth 4750Kbit" in q and "bandwidth 18Mbit" in q and "overhead 38" in q, q
    after = measure("wan1"); assert after["shaped"]
    print(f"more delay while downloading: {before['more_down']:.0f} -> {after['more_down']:.0f} ms, uploading: {before['more_up']:.0f} -> {after['more_up']:.0f} ms")
    assert after["more_down"] < 40 and after["more_up"] < 40, after
    assert after["more_down"] < before["more_down"] / 4 and after["more_up"] < before["more_up"] / 4
    assert after["down_kbit"] > 0.7 * DOWN * 1000 and after["up_kbit"] > 0.7 * UP * 1000, after
    shown = vm.run("thermo queues"); print(shown)
    assert "smart queues off" in shown and "smart queues on" in shown, "both results stay"

    step("PPPoE on VLAN 7 with priority 5, a VDSL line, next to the first WAN")
    vm.run(f"/root/lab pppoe {SECRET} 7 1500 198.18.5.10")
    w2 = conf["wans"][1]
    for k in ("address", "gateway"): del w2[k]
    w2.update({"addressing": "pppoe", "username": "user@isp", "password": SECRET, "vlan": 7, "pbit": 5,
               "down_kbit": 100000, "up_kbit": 40000, "queues": {"link": "vdsl"}})
    apply("pppoe", conf); wans("wan1", "wan2", "wan3")
    wait("queues on the new connection", lambda: "cake" in qdiscs("ppp.2"))
    q = qdiscs("ppp.2") + qdiscs("ifb2"); print(q)
    assert q.count("cake") == 2 and "overhead 34" in q and "ptm" in q and "bandwidth 38Mbit" in q, q   # 22 + 8 PPPoE + 4 VLAN
    assert "cake" in qdiscs("wan1") and "cake" in qdiscs("ifb1"), "the other WAN keeps its queues"
    # No filter: this kernel refuses tcpdump's for PPPoE in a VLAN, and then nothing is captured.
    vm.run("ip netns exec isp timeout 8 tcpdump --immediate-mode -e -n -l -Q in -i w2 > /root/cap 2>/root/cap.err & sleep 2; "
           "ping -c 8 -i 0.2 -I ppp.2 -m 2 192.0.2.1 >/dev/null; wait", timeout=60)
    cap = [l for l in vm.run("cat /root/cap").splitlines() if "PPPoE" in l]; print("\n".join(cap[:3]))
    assert sum("echo request" in l for l in cap) >= 8 and all("vlan 7, p 5" in l for l in cap), "the priority stays on the wire under CAKE"
    t = measure("wan2"); assert t["shaped"] and t["down_kbit"] > 1000, t

    step("new speeds and another line do not interrupt the connection")
    was = session(); w2.update({"down_kbit": 50000, "up_kbit": 10000, "queues": {"link": "ethernet"}})
    apply("speeds", conf)
    q = qdiscs("ppp.2") + qdiscs("ifb2"); print(q)
    assert "bandwidth 9500Kbit" in q and "bandwidth 45Mbit" in q and "overhead 50" in q and "ptm" not in q, q
    assert session() == was and mirred("ppp.2") == 1, "the same connection, with one redirect"

    step("off for one WAN leaves the other alone, and keeps its speeds")
    w2["queues"] = {"off": True}; apply("off", conf)
    assert "cake" not in qdiscs("ppp.2") and "ifb2" not in vm.run("ip -br link") and mirred("ppp.2") == 0
    assert "cake" in qdiscs("wan1") and "cake" in qdiscs("ifb1") and session() == was
    assert json.loads(vm.run("thermo show"))["wans"][1]["down_kbit"] == 50000

    step("on again, and the daemon restarts")
    del w2["queues"]; apply("again", conf)
    vm.run("systemctl restart thermo-netd"); wait("netd", lambda: status()["mode"] == "normal", 60)
    apply("restarted", conf)
    for dev in ("wan1", "ppp.2"):
        assert "cake" in qdiscs(dev) and mirred(dev) == 1, dev
    ifbs = vm.run("echo /sys/class/net/ifb*").split()   # `ip` and `ls` colour names on a console
    assert ifbs == ["/sys/class/net/ifb1", "/sys/class/net/ifb2"], ifbs

    step("a WAN without speeds has no queues")
    del w1["down_kbit"], w1["up_kbit"]; apply("none", conf)
    assert "cake" not in qdiscs("wan1") and mirred("wan1") == 0 and "ifb1" not in vm.run("ip -br link")
    assert "cake" in qdiscs("ppp.2")
    print("SMART QUEUES PASSED")
finally:
    vm.kill()
