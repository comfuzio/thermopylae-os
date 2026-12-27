#!/usr/bin/env python3
"""Controllers of access points: devices are told where they are, and the containers run with the rights of any other.
Usage: test_controllers.py <raw dev image>   Needs no internet: a small program stands in for both controllers."""
import copy, functools, http.server, os, shutil, sys, threading
from router_lab import CONF, Lab
from ctrimage import build
from vm import step

ROOT = "/work/vm/controllers"
shutil.rmtree(ROOT, ignore_errors=True); os.makedirs(ROOT)
REF = "localhost/thermo-test:1"
build(f"{ROOT}/v1.tar", REF, "1")


class Quiet(http.server.SimpleHTTPRequestHandler):
    def log_message(self, *a): pass


server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), functools.partial(Quiet, directory=ROOT)); threading.Thread(target=server.serve_forever, daemon=True).start()
lab = Lab(sys.argv[1], "controllers"); vm = lab.vm
# What an access point asks when it wants an address: options 43 and 138, too.
ASK = r"""import os, socket, sys
dev = next(d for d in sorted(os.listdir("/sys/class/net")) if d != "lo")
s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); s.settimeout(5)
s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1); s.setsockopt(socket.SOL_SOCKET, socket.SO_BROADCAST, 1); s.setsockopt(socket.SOL_SOCKET, socket.SO_BINDTODEVICE, dev.encode()); s.bind(("", 68))
want = bytes([1, 3, 6, 43, 138]) if sys.argv[1] == "ap" else bytes([1, 3, 6])
s.sendto(b"\1\1\6\0" + b"\x12\x34\x56\x78" + b"\0\0\x80\0" + bytes(16) + b"\2\0\0\0\0\x99" + bytes(202) + b"\x63\x82\x53\x63" + b"\x35\1\1" + b"\x37" + bytes([len(want)]) + want + b"\xff", ("255.255.255.255", 67))
d = s.recv(2000)[240:]
got = {}
while d and d[0] != 255:
    if d[0] == 0: d = d[1:]; continue
    got[d[0]] = d[2:2 + d[1]].hex(); d = d[2 + d[1]:]
print(got.get(3), got.get(43), got.get(138))"""
UNIFI, OMADA = "10.89.0.30", "10.89.0.31"
conf = copy.deepcopy(CONF)
conf["networks"].append({"name": "apps", "kind": "containers", "address": "10.89.0.1/24"})
ct = lambda name, address, port, **more: {"name": name, "image": REF, "network": "apps", "address": address, "command": [name], "ports": [port], "from": ["lan"], "memory_mb": 64, **more}
conf["containers"] = [ct("unifi", UNIFI, "8080", systemd=True, volumes=["data:/data"], env={"UOS_SYSTEM_IP": UNIFI}), ct("omada", OMADA, "29811-29817"), ct("serve", "10.89.0.32", "80")]
conf["controllers"] = [{"kind": "unifi", "container": "unifi", "networks": ["lan"]}, {"kind": "omada", "container": "omada", "networks": ["lan"]}]
ask = lambda ns, who: vm.run(f"ip netns exec {ns} python3 /root/ask-dhcp.py {who}", timeout=30).splitlines()[-1].split()
state = lambda: {x["kind"]: (x["working"], x.get("version")) for x in lab.status().get("controllers", [])}
says = lambda: dict(x.split("=", 1) for x in vm.run(f"curl -fsS -m 5 http://{UNIFI}:8080/").split())

try:
    lab.up(); lab.install(); lab.put("/root/ask-dhcp.py", ASK)
    vm.run(f"thermo apply {lab.write('first', CONF)} && thermo confirm", timeout=120); lab.wans("wan1", "wan2", "wan3")
    vm.run(f"curl -fsS -o /root/v1.tar http://10.0.2.2:{server.server_port}/v1.tar && podman load -q -i /root/v1.tar", timeout=120)
    vm.run(f"thermo apply {lab.write('c', conf)} && thermo confirm", timeout=180); lab.wans("wan1", "wan2", "wan3")
    vm.run("/root/lab dhcp pc", timeout=60); vm.run("/root/lab dhcp iot", timeout=60)

    step("both work, and the router knows their versions")
    lab.wait("the controllers", lambda: state() == {"unifi": (True, "10.6.109"), "omada": (True, "6.4.0.53")}, 90)
    print(state())

    step("an access point is told where they are, in the chosen network only")
    got = ask("pc", "ap"); print(got)
    assert got == ["0a000a01", "01040a59001e", "0a59001f"], got
    assert ask("pc", "phone") == ["0a000a01", "None", "None"], "only who asks is told"
    assert ask("iot", "ap") == ["0a001401", "None", "None"]
    name = vm.run("/root/lab resolve pc 10.0.10.1 unifi").splitlines()[-1]; print(name)
    assert name == UNIFI
    vm.run(f"ip netns exec pc curl -fsS -m 5 http://{UNIFI}:8080/status")
    assert vm.run(f"ip netns exec iot curl -fsS -m 3 http://{UNIFI}:8080/status", check=False)[0], "iot was not chosen"

    step("one with systemd has all users and its own control groups, and no more rights than others")
    x = says(); print(x)
    assert x["chown"] == "<nil>" and x["group"] == "<nil>" and x["ip"] == UNIFI, x
    caps = lambda name: vm.run(f"grep CapEff /proc/$(podman inspect -f '{{{{.State.Pid}}}}' {name})/status").split()[-1]
    assert caps("unifi") == caps("serve"), (caps("unifi"), caps("serve"))
    ids = [int(v) for v in vm.run("cut -c1-99 /proc/$(podman inspect -f '{{.State.Pid}}' unifi)/uid_map").split()]; print(ids)
    assert sum(ids[2::3]) == 65536 and min(ids[1::3]) >= 2**31 - 1, ids
    # It cannot see the control groups of others, and its files are for nobody else on the router.
    group = vm.run("cat /proc/$(podman inspect -f '{{.State.Pid}}' unifi)/cgroup"); print(group); assert "containers.slice" in group
    assert vm.run("ls -ld /var/lib/containers/thermo/unifi").startswith("drwx------")
    assert vm.run("setpriv --reuid 65534 --regid 65534 --clear-groups ls /var/lib/containers/thermo/unifi/data", check=False)[0]

    step("it gets the time it needs to end, and finds its data as it was")
    vm.run("systemctl restart thermo-container@unifi", timeout=120)
    lab.wait("UniFi again", lambda: vm.run(f"curl -fsS -m 3 http://{UNIFI}:8080/status", check=False)[0] == 0, 60)
    x = says(); print(x); assert x["ended"] == "true" and x["owner"] == "65534", x

    step("a controller that stops is seen, and one that goes away is not told any more")
    c = copy.deepcopy(conf); c["containers"][1]["stopped"] = True
    vm.run(f"thermo apply {lab.write('c', c)} && thermo confirm", timeout=180)
    lab.wait("Omada is off", lambda: state()["omada"][0] is False and state()["unifi"][0], 60)
    vm.run(f"thermo apply {lab.write('c', CONF)} && thermo confirm", timeout=180)
    lab.wait("the DHCP server", lambda: vm.run("ip netns exec pc python3 /root/ask-dhcp.py ap", check=False)[1].splitlines()[-1:] == ["0a000a01 None None"], 60)
    assert vm.run("/root/lab resolve pc 10.0.10.1 unifi", check=False)[1].splitlines()[-1] != UNIFI
    print("CONTROLLERS TEST PASSED")
finally:
    vm.kill()
