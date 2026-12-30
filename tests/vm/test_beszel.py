#!/usr/bin/env python3
"""The Beszel agent as a package, with a real hub built from the same source: confined, no open port, and it
gives the hub its values but no logs, and no way into the networks.
Usage: test_beszel.py <raw dev image>   Needs the internet to build both."""
import functools, glob, http.server, json, os, platform, re, shutil, socketserver, subprocess, sys, threading, time, urllib.error, urllib.request
from router_lab import CONF, Lab
from vm import step

arch = {"x86_64": "amd64", "aarch64": "arm64"}[platform.machine()]
WORK, KEYS = "/work/vm/beszel", "/work/keys"
sh = lambda *a, **k: subprocess.run(a, check=True, stdout=subprocess.DEVNULL, **k)
shutil.rmtree(WORK, ignore_errors=True); os.makedirs(WORK)
sh("bash", "packages/build", f"{WORK}/tree", "beszel", env={**os.environ, "ARCHS": arch})
sh("bash", "packages/sign", f"{WORK}/tree", f"{WORK}/good", f"{KEYS}/packages.key", f"{KEYS}/packages.crt")
# The hub, without its web page, and the agent as Beszel ships it, to compare.
sh("bash", "-ec", """. packages/beszel/recipe; cd "$0"; curl -fsSL --retry 3 -o src.tgz "$url"; echo "$sha256_amd64  src.tgz" | sha256sum --quiet -c
mkdir -p src/internal/site/dist; tar xf src.tgz -C src --strip-components=1 --no-same-owner; echo hub > src/internal/site/dist/index.html
cd src; export CGO_ENABLED=0 GOFLAGS= GOTOOLCHAIN=local; go build -o ../hub ./internal/cmd/hub; go build -o ../whole ./internal/cmd/agent""", WORK)


class Quiet(http.server.SimpleHTTPRequestHandler):
    def log_message(self, *a): pass


class Trap(http.server.BaseHTTPRequestHandler):  # a device that nobody may reach through an agent
    seen = []
    def do_GET(self): Trap.seen.append(self.path); self.send_response(200); self.end_headers()
    do_HEAD = do_GET
    def log_message(self, *a): pass


def serve(handler):
    s = http.server.ThreadingHTTPServer(("0.0.0.0", 0), handler); threading.Thread(target=s.serve_forever, daemon=True).start(); return s.server_port


def free():
    with socketserver.TCPServer(("0.0.0.0", 0), None) as s: return s.server_address[1]


PORT, TRAP = serve(functools.partial(Quiet, directory=f"{WORK}/good")), serve(Trap)


class Hub:
    def __init__(self, name):
        self.port, self.jwt = free(), None
        self.p = subprocess.Popen([f"{WORK}/hub", "serve", "--http", f"0.0.0.0:{self.port}", "--dir", f"{WORK}/{name}.data"], stdout=open(f"{WORK}/{name}.log", "w"), stderr=subprocess.STDOUT,
                                  env={**os.environ, "BESZEL_HUB_USER_EMAIL": "a@example.org", "BESZEL_HUB_USER_PASSWORD": "correct horse 1"})
        for _ in range(60):
            try: r = self.api("/api/collections/users/auth-with-password", {"identity": "a@example.org", "password": "correct horse 1"}); break
            except OSError: time.sleep(0.5)
        self.jwt, self.user = r["token"], r["record"]["id"]; self.key = self.api("/api/beszel/info")["key"]

    def api(self, path, body=None):
        q = urllib.request.Request(f"http://127.0.0.1:{self.port}{path}", json.dumps(body).encode() if body else None, {"Content-Type": "application/json", **({"Authorization": self.jwt} if self.jwt else {})})
        with urllib.request.urlopen(q, timeout=15) as r: return json.load(r)

    def add(self, name, token):  # as its page does
        s = self.api("/api/collections/systems/records", {"name": name, "host": "192.0.2.99", "port": "45876", "users": [self.user]})["id"]
        self.api("/api/collections/fingerprints/records", {"system": s, "token": token}); return s

    def system(self, s): return self.api(f"/api/collections/systems/records/{s}")
    def stats(self, s): return self.api(f"/api/collections/system_stats/records?sort=-created&perPage=1&filter=(system='{s}')")["items"]

    def watch(self, s, path):  # a "network monitor": the agent is told to open a connection
        self.api("/api/collections/network_monitors/records", {"system": s, "target": f"http://{'127.0.0.1' if path == 'whole' else '10.0.2.2'}:{TRAP}/{path}", "protocol": "http", "interval": 10, "enabled": True})


TOKEN, OTHER = "0b6e3c1a-aaaa-4bbb-8ccc-1234567890ab", "0b6e3c1a-dddd-4bbb-8ccc-1234567890ab"
hub = Hub("hub"); lab = Lab(sys.argv[1], "beszel"); vm = lab.vm; whole = None
active = lambda: vm.run("systemctl is-active thermo-beszel", check=False)[1].strip()
def apply(name, conf): vm.run(f"thermo apply {lab.write(name, conf)} && thermo confirm", timeout=120)


try:
    assert lab.up() == "running"; lab.install()
    vm.run(f"thermo apply {lab.write('good', CONF)} && thermo confirm", timeout=120); lab.wans("wan1", "wan2", "wan3")
    ports = vm.run("ss -Hltnu | awk '{print $1, $5}' | sort"), vm.run("nft -s list ruleset | grep -c accept")

    step("the package alone does nothing")
    raw = next(os.path.basename(f) for f in glob.glob(f"{WORK}/good/*{arch}.raw"))
    vm.run(f"mkdir -p /root/p && cd /root/p && for f in $(curl -fsS http://10.0.2.2:{PORT}/ | grep -o 'href=\"[^\"]*' | cut -c7-); do curl -fsSO http://10.0.2.2:{PORT}/$f; done", timeout=120)
    print("DOWNLOAD:", vm.run(f"stat -c %s /root/p/{raw}")); print(vm.run(f"thermo package install beszel /root/p/{raw} && thermo confirm", timeout=240))
    assert active() == "inactive" and "failed" not in vm.run("thermo status")

    step("the router comes up in the hub, and opens nothing")
    me = hub.add("router", TOKEN); conf = json.loads(vm.run("thermo show"))
    conf["beszel"] = {"hub": f"http://10.0.2.2:{hub.port}", "key": hub.key, "token": TOKEN}; apply("beszel", conf)
    lab.wait("the router in the hub", lambda: hub.system(me)["status"] == "up" and hub.stats(me), 120)
    s = hub.system(me); x = hub.stats(me)[0]["stats"]; print(json.dumps(s["info"])); print(json.dumps(x))
    assert s["info"]["v"] == "0.22.0" and not s["info"].get("jl") and not s["info"].get("sv"), s
    used = {p["name"] for p in conf["ports"] if p["role"] != "disabled"}; lab.wait("the traffic of the ports", lambda: set(hub.stats(me)[0]["stats"].get("ni", {})) == used, 130)
    total = int(vm.run("df -B1 --output=size /var | tail -1")) / 2**30
    assert abs(x["d"] - total) < 0.2 and 0 < x["dp"] < 100 and x["mp"] > 0, (x, total)
    d = hub.api(f"/api/collections/system_details/records?filter=(system='{me}')")["items"]; print(d); assert d and d[0]["hostname"] == conf["hostname"]
    assert (vm.run("ss -Hltnu | awk '{print $1, $5}' | sort"), vm.run("nft -s list ruleset | grep -c accept")) == ports, "something was opened"

    step("its own user, no rights, and the token is kept to itself")
    p = vm.run("systemctl show -P MainPID thermo-beszel"); st = vm.run(f"cat /proc/{p}/status")
    assert vm.run(f"stat -c %U /proc/{p}") == "thermo-beszel" and "CapEff:\t0000000000000000" in st and "CapBnd:\t0000000000000000" in st, st
    print("MEMORY:", int(vm.run("systemctl show -P MemoryCurrent thermo-beszel")) // 2**20, "MB", vm.run("systemd-analyze security thermo-beszel --no-pager | tail -1"))
    assert vm.run("stat -c '%a %U %G' /run/thermopylae/beszel/token /run/thermopylae/beszel/agent.env").split("\n") == ["640 root thermo-beszel"] * 2
    assert TOKEN not in vm.run("thermo show; systemctl show thermo-beszel; journalctl --no-pager -o cat -u thermo-beszel -u thermo-netd") and TOKEN not in vm.run(f"tr '\\0' ' ' < /proc/{p}/environ")

    step("a hub that asks for more gets nothing, though Beszel's own agent would obey")
    own = hub.add("whole", OTHER); os.makedirs(f"{WORK}/data")
    whole = subprocess.Popen([f"{WORK}/whole"], stdout=open(f"{WORK}/whole.log", "w"), stderr=subprocess.STDOUT, env={"PATH": "/usr/bin", "HOME": WORK, "DATA_DIR": f"{WORK}/data", "HUB_URL": f"http://127.0.0.1:{hub.port}", "KEY": hub.key, "TOKEN": OTHER, "DISABLE_SSH": "true"})
    lab.wait("the whole agent", lambda: hub.system(own)["status"] == "up", 60)
    for who, path in ((own, "whole"), (me, "router")): hub.watch(who, path)
    lab.wait("the whole agent opens the connection", lambda: "/whole" in Trap.seen, 60); time.sleep(35); print(set(Trap.seen)); assert "/router" not in Trap.seen, "the hub used the router to get into a network"
    whole.kill()
    for path in (f"systemd/info?system={me}&service=sshd.service", f"systemd/logs?system={me}&service=sshd.service", f"package-updates?system={me}", f"containers/logs?system={me}&container=0123456789ab"):
        try: got = json.dumps(hub.api("/api/beszel/" + path))
        except urllib.error.HTTPError as e: got = f"{e.code}"
        print(path.split("?")[0], got); assert got in ("400", "403", "404", "500") or not re.search(r"\w{12}", got), got
    assert hub.system(me)["status"] == "up" and active() == "active", "the questions broke it"
    n = hub.stats(me)[0]["id"]; lab.wait("it goes on", lambda: hub.stats(me)[0]["id"] != n, 90)

    step("a false hub gets no answer, and no token of another one")
    false = Hub("false"); there = false.add("router", TOKEN)
    conf["beszel"] = {"hub": f"http://10.0.2.2:{false.port}", "key": hub.key, "token": "hidden"}
    code, out = vm.run(f"thermo apply {lab.write('moved', conf)}", check=False)[:2]; assert code != 0 and "enter it again" in out, out
    conf["beszel"]["token"] = TOKEN; apply("false", conf); lab.wait("it tries", lambda: "invalid signature" in vm.run("journalctl --no-pager -o cat -u thermo-beszel"), 60)
    assert false.system(there)["status"] != "up" and not false.stats(there); false.p.kill()

    step("back again, also after a restart of the router")
    conf["beszel"] = {"hub": f"http://10.0.2.2:{hub.port}", "key": hub.key, "token": TOKEN}; apply("back", conf)
    n = hub.stats(me)[0]["id"]; lab.wait("new values", lambda: hub.stats(me)[0]["id"] != n, 150)
    vm.reboot(); vm.login(); vm.wait_booted(); lab.wans("wan1", "wan2", "wan3"); n = hub.stats(me)[0]["id"]; lab.wait("new values again", lambda: hub.stats(me)[0]["id"] != n, 180)

    step("without its section it stops, and removed it is gone")
    conf = json.loads(vm.run("thermo show")); del conf["beszel"]; apply("none", conf); assert active() == "inactive" and vm.run("ls /run/thermopylae/beszel", check=False)[0] != 0
    log = vm.run("journalctl -u thermo-beszel -u thermo-netd --no-pager -o cat | tail -40"); print(log); assert "panic" not in log
    vm.run("thermo package remove beszel && thermo confirm", timeout=60); assert "beszel" not in vm.run("thermo show")
    print("BESZEL TEST PASSED")
finally:
    for x in (hub.p, whole):
        if x: x.kill()
    vm.kill()
