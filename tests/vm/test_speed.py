#!/usr/bin/env python3
"""The speed test server, as a browser turns it on, with real iperf3 clients in several networks.
Usage: test_speed.py <raw dev image>"""
import copy, json, re, sys, time
from router_lab import CONF, Lab
from vm import step

lab = Lab(sys.argv[1], "speed"); vm = lab.vm
PASSWORD = "correct horse 1"


def call(method, path, body=None):
    data = ""
    if body is not None:
        lab.put("/root/body", json.dumps(body)); data = "-H 'Content-Type: application/json' --data-binary @/root/body"
    out = vm.run(f"ip netns exec pc curl -sk -m 40 -b /root/jar -c /root/jar -X {method} {data} -w '\\n%{{http_code}}' https://10.0.10.1{path}; true", timeout=60)
    text, _, code = out.rpartition("\n")
    try: return int(code), json.loads(text)
    except ValueError: return int(code), text


def turn(on, minutes=0):
    code, v = call("POST", "/api/speed-server", {"on": on, "minutes": minutes}); assert code == 204, (code, v)


def state(): return call("GET", "/api/speed-server")[1]


def test(ns, to, *more):
    """Mbit/s, or why not."""
    out = vm.run(f"ip netns exec {ns} timeout 15 iperf3 -J --connect-timeout 2000 -t 2 -c {to} {' '.join(more)}; true", timeout=30)
    r = json.loads(out); end = r.get("end", {})
    if r.get("error"): return r["error"]
    return (end.get("sum_received") or end["sum"])["bits_per_second"] / 1e6


def works(*a):
    r = test(*a); print(*a, r); assert isinstance(r, float) and r > 1, r


def refused(*a):
    r = test(*a); print(*a, r); assert isinstance(r, str), r


try:
    assert lab.up() == "running"; lab.install()
    path = lab.write("good", CONF); vm.run(f"thermo apply {path} && thermo confirm"); lab.wans("wan1", "wan2", "wan3")
    vm.run("/root/lab dhcp pc", timeout=60); vm.run("/root/lab dhcp iot", timeout=60)
    vm.run(f"useradd -m -G wheel admin; echo 'admin:{PASSWORD}' | chpasswd")
    code, v = call("POST", "/api/login", {"user": "admin", "password": PASSWORD}); assert code == 204, (code, v)
    router = {p["id"]: p["address"] for p in state()["places"]}; print(router)
    IOT, WAN = router["network:iot"], "198.51.100.2"

    step("off until somebody turns it on")
    assert state()["on"] == [] and vm.run("systemctl is-active thermo-speed; true").strip() == "inactive"; refused("pc", "10.0.10.1")
    for bad in ({"on": ["network:lan"], "minutes": 0}, {"on": ["network:lan"], "minutes": 500}, {"on": ["wan:wan1"], "minutes": 5}):
        assert call("POST", "/api/speed-server", bad)[0] == 422, bad

    step("only for the network that was chosen")
    turn(["network:lan"], 5); lab.wait("it runs", lambda: state()["running"], 10); s = state(); print(s); assert s["on"] == ["network:lan"] and s["port"] == 5201
    lab.wait("it answers", lambda: isinstance(test("pc", "10.0.10.1"), float), 10)
    works("pc", "10.0.10.1", "-R"); works("pc", "10.0.10.1", "-P", "8"); works("pc", "10.0.10.1", "-u", "-b", "20M")
    refused("iot", IOT); refused("iot", "10.0.10.1")
    refused("isp", WAN)

    step("it has no rights")
    p = vm.run("systemctl show -P MainPID thermo-speed").strip(); caps = re.findall(r"^Cap(?:Eff|Prm|Amb|Bnd):\s*(\w+)", vm.run(f"cat /proc/{p}/status"), re.M)
    assert len(caps) == 4 and {int(x, 16) for x in caps} == {0} and vm.run(f"stat -c %U /proc/{p}").strip() == "thermo-speed", caps

    step("another change does not end it")
    other = copy.deepcopy(CONF); other["firewall"] = [{"from": "lan", "to": "iot", "protocol": "tcp", "ports": ["8080"], "action": "accept"}]
    vm.run(f"thermo apply {lab.write('other', other)} && thermo confirm", timeout=90); works("pc", "10.0.10.1"); refused("iot", IOT)

    step("a client that vanishes does not break it")
    vm.run("ip netns exec pc timeout -s KILL 1 iperf3 -t 30 -c 10.0.10.1 >/dev/null 2>&1; true"); lab.wait("the next one", lambda: isinstance(test("pc", "10.0.10.1"), float), 30)

    step("turned off")
    turn([]); assert state()["on"] == []; refused("pc", "10.0.10.1"); assert "timeout" not in vm.run("nft list set inet thermopylae speed_ifs").replace("flags timeout", "")

    step("it ends by itself")
    turn(["network:lan", "network:iot"], 1); start = time.time(); lab.wait("it answers", lambda: isinstance(test("iot", IOT), float), 10); works("pc", "10.0.10.1")
    lab.wait("the end", lambda: vm.run("systemctl is-active thermo-speed; true").strip() == "inactive", 80); print("after", time.time() - start)
    assert state()["on"] == [] and "br0" not in vm.run("nft list set inet thermopylae speed_ifs"); refused("pc", "10.0.10.1")
    assert vm.run("systemctl is-failed thermo-speed; true").strip() != "failed"

    log = vm.run("journalctl -u thermo-speed -u thermo-netd --no-pager -o cat | tail -30"); print(log); assert "panic" not in log and "10.0.10.1" not in vm.run("journalctl -u thermo-speed --no-pager -o cat")
    print("SPEED TEST PASSED")
finally:
    vm.kill()
