#!/usr/bin/env python3
"""A changed rule ends the open connections it refuses, and an emergency ends all but the administrator's.
Usage: test_emergency.py <raw dev image>"""
import copy, json, sys
from router_lab import CONF, W1, Lab
from vm import step

lab = Lab(sys.argv[1], "emergency"); vm, wait = lab.vm, lab.wait
PASSWORD = "lab-Password-1"


def apply(name, c, confirm=True): vm.run(f"thermo apply {lab.write(name, c)}" + (" && thermo confirm" if confirm else ""), timeout=90)
def opens(ns, a, port): return vm.run(f"/root/lab open {ns} {a} {port}").splitlines()[-1] == "yes"
def last(name): return (vm.run(f"tail -n 1 /root/hold-{name}.log 2>/dev/null; true").splitlines() or [""])[-1]


def hold(name, ns, to, port=7000):
    """A connection that stays open; once a second it notes whether the other end still answers."""
    vm.run(f"systemctl stop hold-{name} 2>/dev/null; systemctl reset-failed hold-{name} 2>/dev/null; rm -f /root/hold-{name}.log; "
           f"systemd-run -q --unit hold-{name} ip netns exec {ns} python3 /root/hold.py {to} {port} /root/hold-{name}.log")
    wait(f"{name}: {ns} talks to {to}", lambda: last(name) == "ok")


def goes_on(*names):
    for n in names:
        l = vm.run(f"tail -n 3 /root/hold-{n}.log").split(); assert l == ["ok"] * 3, f"{n} was cut: {l}"


def call(method, path, body=None, ns="pc", jar="jar", host="10.0.10.1"):
    data = f"-H 'Content-Type: application/json' -d '{json.dumps(body)}'" if body is not None else ""
    out = vm.run(f"ip netns exec {ns} curl -sk -m 40 -b /root/{jar} -c /root/{jar} -X {method} {data} -w '\\n%{{http_code}}' https://{host}{path}; true", timeout=60).splitlines()
    return int(out[-1]), "\n".join(out[:-1])


conf = copy.deepcopy(CONF); conf["rules"] = []; conf["firewall"] = [{"from": "lan", "to": "iot", "action": "accept"}]
conf["forwards"] = [{"wan": "wan1", "protocol": "tcp", "port": 7001, "to": "10.0.10.50", "to_port": 7000}]
rule = {"from": "iot", "to": "internet", "protocol": "tcp", "ports": ["7000"], "action": "drop"}

try:
    assert lab.up() == "running"; lab.install(); vm.run(f"useradd -m -G wheel admin; echo 'admin:{PASSWORD}' | chpasswd")
    apply("start", conf); lab.wans("wan1", "wan2", "wan3")
    vm.run("/root/lab dhcp pc", timeout=60); vm.run("/root/lab dhcp iot", timeout=60); vm.run("ip -n pc addr add 10.0.10.50/24 dev eth0")
    iot = vm.run("ip -n iot -j -4 a show eth0 | jq -r '.[0].addr_info[0].local'").splitlines()[-1]
    pc = vm.run("ip -n pc -j -4 a show eth0 | jq -r '.[0].addr_info[0].local'").splitlines()[-1]
    lab.put("/root/hold.py", """import socket, sys, time
s = socket.create_connection((sys.argv[1], int(sys.argv[2])), 5); s.settimeout(2)
with open(sys.argv[3], "a", buffering=1) as f:
    while True:
        try: s.sendall(b"x"); f.write("ok\\n" if s.recv(99) else "closed\\n")
        except OSError: f.write("dead\\n")
        time.sleep(1)""")
    for ns in ("isp", "pc", "iot"): vm.run(f"systemd-run -q --unit echo-{ns} ip netns exec {ns} ncat -lk 7000 -e /bin/cat")

    step("a new rule ends the open connections it refuses, and no others")
    hold("iot-out", "iot", "192.0.2.5"); hold("pc-out", "pc", "192.0.2.5"); hold("pc-iot", "pc", iot); hold("inward", "isp", W1, 7001)
    blocked = copy.deepcopy(conf); blocked["firewall"].insert(0, rule); apply("blocked", blocked)
    wait("the connection ends", lambda: last("iot-out") == "dead", 10); goes_on("pc-out", "pc-iot", "inward")
    assert not opens("iot", "192.0.2.5", 7000) and opens("iot", "192.0.2.5", 80)
    print(vm.run("journalctl -u thermo-netd -o cat --no-pager | grep 'open connection'"))

    step("so does removing a port forward, and a rule between networks")
    less = copy.deepcopy(blocked); less["forwards"] = []; less["firewall"] = [rule]; apply("less", less)
    wait("both end", lambda: last("inward") == "dead" and last("pc-iot") == "dead", 10); goes_on("pc-out")

    step("the undo ends what the undone change allowed")
    apply("again", conf, confirm=False); hold("iot-out", "iot", "192.0.2.5"); hold("inward", "isp", W1, 7001)
    wait("the undo", lambda: vm.run("thermo show | grep -c 7001; true").splitlines()[-1] == "0", 120)
    wait("both end", lambda: last("inward") == "dead" and last("iot-out") == "dead", 10); goes_on("pc-out")

    step("an emergency: only the device that asks stays, and only with the router")
    apply("open", conf); hold("iot-out", "iot", "192.0.2.5"); hold("inward", "isp", W1, 7001); hold("pc-iot", "pc", iot); goes_on("pc-out")
    assert call("POST", "/api/login", {"user": "admin", "password": PASSWORD})[0] == 204
    assert call("POST", "/api/login", {"user": "admin", "password": PASSWORD}, jar="other")[0] == 204
    assert opens("iot", "10.0.20.1", 53) and opens("pc", "10.0.10.1", 22)
    code, text = call("POST", "/api/emergency", {"on": True}); assert code == 204, text
    def closed():
        wait("everything ends", lambda: all(last(n) == "dead" for n in ("iot-out", "inward", "pc-iot", "pc-out")), 15)
        assert not opens("iot", "192.0.2.5", 80) and not opens("pc", "192.0.2.5", 80) and not opens("isp", W1, 7001) and not opens("pc", iot, 7000)
        assert not opens("iot", "10.0.20.1", 53), "another device still reaches the router"
        assert opens("pc", "10.0.10.1", 22) and opens("pc", "10.0.10.1", 443), "the administrator is shut out"
    closed()
    assert call("GET", "/api/status", jar="other")[0] == 401, "another login is still valid"
    code, text = call("GET", "/api/status"); e = json.loads(text)["emergency"]; print(e); assert e["keeps"] == pc
    print(vm.run("thermo status | head -2")); assert "emergency" in vm.run("thermo alerts | cat").lower()
    # The router's own connections go on: its health checks see the WANs.
    vm.run("sleep 12"); lab.wans("wan1", "wan2", "wan3")
    # Another change does not open it.
    c = copy.deepcopy(conf); c["hostname"] = "gate2"; apply("name", c); closed()
    # A device that changes its address is still the same device.
    vm.run("ip -n pc addr add 10.0.10.77/24 dev eth0"); assert vm.run("ip netns exec pc curl -sk --interface 10.0.10.77 -o /dev/null -w '%{http_code}' https://10.0.10.1/").splitlines()[-1].endswith("200")
    assert "may not manage" in vm.run(f"thermo emergency on -keep {iot} 2>&1", check=False)[1]
    assert "who should stay" in vm.run("thermo emergency on 2>&1", check=False)[1]

    step("it lasts through a restart")
    mac = vm.run("ip netns exec pc cat /sys/class/net/eth0/address").splitlines()[-1]
    vm.reboot(); vm.login(); vm.wait_booted(); vm.run("dmesg -n 1")
    wait("the router is up", lambda: lab.status().get("emergency"))
    vm.run("/root/lab dhcp pc", timeout=60); vm.run("/root/lab dhcp iot", timeout=60)
    assert not opens("iot", "192.0.2.5", 80) and not opens("pc", "192.0.2.5", 80) and not opens("iot", "10.0.20.1", 53)
    assert not opens("pc", "10.0.10.1", 443), "the lab gave the PC another hardware address, so it is a stranger"
    vm.run(f"ip -n pc link set eth0 address {mac}"); wait("the administrator gets in", lambda: opens("pc", "10.0.10.1", 443))

    step("nobody but the console, and the end")
    vm.run("thermo emergency on -console"); assert not opens("pc", "10.0.10.1", 443)
    print(vm.run("thermo emergency off")); lab.wans("wan1", "wan2", "wan3")
    assert opens("iot", "192.0.2.5", 80) and opens("pc", "192.0.2.5", 80) and opens("iot", "10.0.20.1", 53) and opens("pc", "10.0.10.1", 443)
    assert "emergency" not in lab.status() and vm.run("nft list tables | grep -c emergency || true").splitlines()[-1] == "0"
    assert vm.run("ls /var/lib/thermopylae/emergency.json 2>/dev/null; true").strip() == ""
    print("EMERGENCY TEST PASSED")
finally:
    vm.kill()
