#!/usr/bin/env python3
"""A Cloudflare tunnel: its container gets the token, reaches what it may and nothing else, and the router knows whether it is connected.
Usage: test_tunnel.py <raw dev image>   Needs no internet: a small program stands in for cloudflared."""
import base64, copy, functools, http.server, json, os, shutil, sys, threading
from router_lab import CONF, W1, Lab
from ctrimage import build
from vm import step

ROOT = "/work/vm/tunnel"
shutil.rmtree(ROOT, ignore_errors=True); os.makedirs(ROOT)
REF = "localhost/thermo-test:1"
TUNNEL = "localhost/thermo-tunnel:1"
build(f"{ROOT}/v1.tar", REF, "1")
build(f"{ROOT}/tunnel.tar", TUNNEL, "2", user="65532:65532")  # as cloudflared's own image


class Quiet(http.server.SimpleHTTPRequestHandler):
    def log_message(self, *a): pass


server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), functools.partial(Quiet, directory=ROOT)); threading.Thread(target=server.serve_forever, daemon=True).start()
lab = Lab(sys.argv[1], "tunnel"); vm = lab.vm
TOKEN = base64.b64encode(json.dumps({"a": "account", "t": "tunnel", "s": "secret"}).encode()).decode()
conf = copy.deepcopy(CONF)
conf["networks"] += [{"name": "apps", "kind": "containers", "address": "10.89.0.1/24"}, {"name": "tunnel", "kind": "containers", "address": "10.89.9.1/24"}]
conf["containers"] = [{"name": "cloudflared", "image": TUNNEL, "network": "tunnel", "address": "10.89.9.2", "command": ["tunnel", "run"], "memory_mb": 64},
                      {"name": "web", "image": REF, "network": "apps", "address": "10.89.0.2", "memory_mb": 64},
                      {"name": "secret", "image": REF, "network": "apps", "address": "10.89.0.5", "memory_mb": 64}]
# Open to the internet, but not to the tunnel: by the router's public address it must not get there either.
conf["forwards"] = [{"wan": "wan1", "protocol": "tcp", "port": 8080, "to": "10.89.0.5", "to_port": 80}]
# A rule that opens everything: the tunnel must not profit from it.
conf["firewall"] = [{"from": "any", "to": "any", "action": "accept"}] + conf.get("firewall", [])
conf["tunnel"] = {"container": "cloudflared", "token": TOKEN, "to": [{"address": "10.89.0.2", "port": 80}]}
apply = lambda c: (vm.run(f"thermo apply {lab.write('c', c)} && thermo confirm", timeout=180), lab.wans("wan1", "wan2", "wan3"))
dial = lambda *to: dict(x.split(" ", 1) for x in vm.run("podman exec cloudflared /thermo-test dial " + " ".join(to), timeout=60).splitlines() if ":" in x)
connections = lambda: lab.status().get("tunnel", {}).get("connections")

try:
    lab.up(); lab.install()
    vm.run(f"thermo apply {lab.write('first', CONF)} && thermo confirm", timeout=120); lab.wans("wan1", "wan2", "wan3")
    for f in ("v1", "tunnel"):
        vm.run(f"curl -fsS -o /root/{f}.tar http://10.0.2.2:{server.server_port}/{f}.tar && podman load -q -i /root/{f}.tar", timeout=120)
    apply(conf)
    vm.run("/root/lab dhcp pc", timeout=60)
    pc = vm.run("ip -c=never -n pc -4 -o addr show scope global").split("inet ")[1].split("/")[0]; print("pc", pc)

    step("the program has its token, as the user of its image, and nobody sees it")
    lab.wait("the tunnel", lambda: connections() == 4, 90)
    said = vm.run("podman logs cloudflared 2>&1 || journalctl -o cat -t cloudflared"); print(said)
    assert f"user 65532 token {len(TOKEN)}" in said, said
    assert TOKEN not in vm.run("cat /proc/[0-9]*/cmdline | tr '\\0' ' '; thermo status --json"), "the token is where others can read it"
    assert vm.run("stat -c %a /run/thermopylae/containers/cloudflared.env").split()[-1] == "600"

    step("it reaches its service, and nothing else, although a rule allows all")
    vm.run("systemd-run -q --unit pc-web ip netns exec pc python3 -m http.server 8123")
    lab.wait("a server on the PC", lambda: vm.run(f"curl -fsS -m 2 -o /dev/null http://{pc}:8123/", check=False)[0] == 0, 20)
    got = dial("10.89.0.2:80", f"{pc}:8123", "10.89.9.1:443", "10.89.9.1:22", "10.0.10.1:443"); print(got)
    assert got.pop("10.89.0.2:80") == "open" and "open" not in got.values(), got

    step("not by the public address and a port forward either, which others can use")
    public = W1 + ":8080"
    lab.wait("the forward, from the PC", lambda: vm.run(f"ip netns exec pc curl -fsS -m 2 -o /dev/null http://{public}/", check=False)[0] == 0, 60)
    got = dial(public, "10.89.0.5:80", W1 + ":22", W1 + ":443"); print(got); assert "open" not in got.values(), got
    print(vm.run("nft list chain inet thermo_filter forward 2>/dev/null | grep ct-tunnel || nft list ruleset | grep ct-tunnel"))

    step("a service more, and the way out to the internet")
    conf["tunnel"]["to"].append({"address": pc, "port": 8123}); apply(conf)
    lab.wait("the service on the PC", lambda: dial(f"{pc}:8123")[f"{pc}:8123"] == "open", 60)
    assert dial(f"{pc}:22")[f"{pc}:22"] == "no answer"
    assert vm.run("podman exec cloudflared /thermo-test dial 192.0.2.50:80").strip().splitlines()[-1].endswith(("open", "refused")), "the internet"

    step("a tunnel that has lost Cloudflare is seen")
    vm.run("systemctl restart thermo-container@cloudflared", timeout=120)
    lab.wait("not connected", lambda: connections() == 0, 30)
    lab.wait("connected again", lambda: connections() == 4, 60)
    apply(CONF)
    assert "tunnel" not in lab.status() and "ct-tunnel" not in vm.run("nft list ruleset")
    print("TUNNEL TEST PASSED")
finally:
    vm.kill()
