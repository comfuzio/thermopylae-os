#!/usr/bin/env python3
"""The Zabbix agent as a package: confined, encrypted, answers one server only, and only what the template needs.
Usage: test_zabbix.py <raw dev image>   Needs the internet to build the package.

With ZABBIX_SERVER=<address>, ZABBIX_HOST and ZABBIX_KEY, the router also sends
to a real Zabbix server at the end, and stays up for ZABBIX_WAIT seconds."""
import copy, functools, glob, http.server, json, os, platform, re, shutil, subprocess, sys, threading, time
from router_lab import CONF, W1, Lab
from vm import step

arch = {"x86_64": "amd64", "aarch64": "arm64"}[platform.machine()]
WORK, KEYS = "/work/vm/zabbix", "/work/keys"
sh = lambda *a, **k: subprocess.run(a, check=True, stdout=subprocess.DEVNULL, **k)
shutil.rmtree(WORK, ignore_errors=True); os.makedirs(WORK)
if os.environ.get("ZABBIX_TREE"): shutil.copytree(os.environ["ZABBIX_TREE"], f"{WORK}/tree")
else: sh("bash", "packages/build", f"{WORK}/tree", "zabbix", env={**os.environ, "ARCHS": arch})
sh("bash", "packages/sign", f"{WORK}/tree", f"{WORK}/good", f"{KEYS}/packages.key", f"{KEYS}/packages.crt")


class Quiet(http.server.SimpleHTTPRequestHandler):
    def log_message(self, *a): pass


httpd = http.server.ThreadingHTTPServer(("127.0.0.1", 0), functools.partial(Quiet, directory=f"{WORK}/good")); threading.Thread(target=httpd.serve_forever, daemon=True).start()
PORT = httpd.server_port
KEY, OTHER = "5a" * 32, "a5" * 32
# Our own Zabbix server, as far as this needs one: it asks, or waits for an agent that sends.
PEER = r'''
import json, socket, ssl, struct, sys, time
def frame(b): return b"ZBXD\x01" + struct.pack("<II", len(b), 0) + b
def read(s):
    h = b""
    while len(h) < 13:
        x = s.recv(13 - len(h))
        if not x: return None
        h += x
    n = struct.unpack("<I", h[5:9])[0]; b = b""
    while len(b) < n: b += s.recv(n - len(b))
    return b.decode()
what, host, name, key, *rest = sys.argv[1:]
if what == "ask":
    c = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT); c.check_hostname = False; c.verify_mode = ssl.CERT_NONE; c.set_ciphers("PSK:@SECLEVEL=1"); c.set_psk_client_callback(lambda hint: (name, bytes.fromhex(key)))
    for item in rest:
        try:
            s = socket.create_connection((host, 10050), 4)
            if key != "plain": s = c.wrap_socket(s)
            s.sendall(frame(item.encode())); print(json.dumps([item, read(s)])); s.close()
        except TimeoutError: print(json.dumps([item, "TIMEOUT"]))
        except OSError as e: print(json.dumps([item, "REFUSED " + type(e).__name__]))
else:
    c = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER); c.set_ciphers("PSK:@SECLEVEL=1"); c.set_psk_server_callback(lambda who: bytes.fromhex(key) if who == name else b"")
    l = socket.create_server((host, 10051)); end = time.time() + 40; l.settimeout(40)
    while time.time() < end:
        s = c.wrap_socket(l.accept()[0], server_side=True); q = json.loads(read(s)); print(json.dumps(q), flush=True)
        if q["request"] == "active checks":
            s.sendall(frame(json.dumps({"response": "success", "data": [{"key": k, "itemid": i + 1, "delay": "2s", "lastlogsize": 0, "mtime": 0, "timeout": "3s"} for i, k in enumerate(rest)]}).encode()))
        else: s.sendall(frame(b'{"response":"success","info":"processed: 1; failed: 0; total: 1; seconds spent: 0.0"}'))
        s.close()
        if q["request"] == "agent data": break
'''
REPORT = "vfs.file.contents[/run/thermopylae/zabbix/router.json]"
lab = Lab(sys.argv[1], "zabbix"); vm = lab.vm
active = lambda: vm.run("systemctl is-active thermo-zabbix", check=False)[1].strip()


def ask(*items, ns="pc", host="10.0.10.1", name="gate", key=KEY):
    out = vm.run(f"ip netns exec {ns} python3 /root/peer.py ask {host} '{name}' {key} {' '.join(repr(i) for i in items)}", timeout=20 + 5 * len(items))
    return dict(json.loads(l) for l in out.splitlines() if l.startswith("["))


def apply(name, conf): vm.run(f"thermo apply {lab.write(name, conf)} && thermo confirm", timeout=120)


try:
    assert lab.up() == "running"; lab.install(); lab.put("/root/peer.py", PEER)
    good = lab.write("good", CONF); vm.run(f"thermo apply {good} && thermo confirm"); lab.wans("wan1", "wan2", "wan3")
    # The Zabbix server at home, and in the other network somebody with the same address.
    vm.run("/root/lab dhcp pc", timeout=60); vm.run("/root/lab dhcp iot", timeout=60)
    vm.run("ip -n pc addr add 10.0.10.5/24 dev eth0; ip -n pc route replace 10.0.10.1 dev eth0 src 10.0.10.5")

    step("the package alone does nothing")
    raw = next(os.path.basename(f) for f in glob.glob(f"{WORK}/good/*{arch}.raw"))
    vm.run(f"mkdir -p /root/p && cd /root/p && for f in $(curl -fsS http://10.0.2.2:{PORT}/ | grep -o 'href=\"[^\"]*' | cut -c7-); do curl -fsSO http://10.0.2.2:{PORT}/$f; done", timeout=120)
    print("DOWNLOAD:", vm.run(f"stat -c %s /root/p/{raw}")); print(vm.run(f"thermo package install zabbix /root/p/{raw} && thermo confirm", timeout=240))
    assert active() == "inactive" and "10050" not in vm.run("nft list ruleset; ss -Hltn"), "it runs without a server"
    assert "failed" not in vm.run("thermo status"), "a waiting agent is no fault"

    step("a server that asks: its own user, no rights, encrypted")
    conf = json.loads(vm.run("thermo show")); conf["zabbix"] = {"server": "10.0.10.5", "from": ["lan"], "key": KEY}
    apply("zabbix", conf); lab.wait("the agent", lambda: ask("agent.ping") == {"agent.ping": "1"}, 40)
    p = vm.run("systemctl show -P MainPID thermo-zabbix"); st = vm.run(f"cat /proc/{p}/status")
    assert vm.run(f"stat -c %U /proc/{p}") == "thermo-zabbix" and "CapEff:\t0000000000000000" in st and "CapBnd:\t0000000000000000" in st, st
    print("MEMORY:", int(vm.run("systemctl show -P MemoryCurrent thermo-zabbix")) // 2**20, "MB")
    assert vm.run("stat -c '%a %U %G' /run/thermopylae/zabbix/key /run/thermopylae/zabbix/agent.conf").split("\n") == ["640 root thermo-zabbix"] * 2
    assert KEY not in vm.run("thermo show") and KEY in vm.run("thermo zabbix"); print(vm.run("systemd-analyze security thermo-zabbix --no-pager | tail -1"))

    step("everything that the template asks for has an answer")
    vm.run("rm -f /root/jar; useradd -m -G wheel admin; echo 'admin:correct horse 1' | chpasswd"); lab.put("/root/body", json.dumps({"user": "admin", "password": "correct horse 1"}))
    vm.run("ip netns exec pc curl -fsk -c /root/jar -H 'Content-Type: application/json' --data-binary @/root/body https://10.0.10.1/api/login")
    items = {}
    for active_ in ("", "?active=1"):
        t = json.loads(vm.run(f"ip netns exec pc curl -fsk -b /root/jar 'https://10.0.10.1/api/zabbix/template{active_}'", timeout=60))["zabbix_export"]["templates"][0]
        items[active_] = sorted({i["key"].replace("{#NAME}", "lan1") for i in t["items"] + [q for r in t["discovery_rules"] for q in r["item_prototypes"]] if i.get("type") != "DEPENDENT"})
    assert items[""] == items["?active=1"]; time.sleep(3); got = ask(*items[""]); print(json.dumps(got, indent=1))
    assert all(v and "ZBX_NOTSUPPORTED" not in v and "REFUSED" not in v for v in got.values()), got
    def fresh(): x = json.loads(ask(REPORT)[REPORT]); return x["unconfirmed"] == 0 and x["wans"][0].get("delay_ms") is not None
    lab.wait("delay and loss, and the confirmed change", fresh, 90)
    r = json.loads(ask(REPORT)[REPORT]); print(json.dumps(r))
    assert [(w["name"], w["up"], w["loss_percent"]) for w in r["wans"]] == [("wan1", 1, 0), ("wan2", 1, 0), ("wan3", 1, 0)] and r["unconfirmed"] == 0 and r["version"], r
    assert {"dns", "dhcp", "zabbix"} <= {s["name"] for s in r["services"] if s["state"] == 1} and r["space"]["free"] > 2**20, r
    text = json.dumps(r); assert not re.search(r"\d+\.\d+\.\d+\.\d+|([0-9a-f]{2}:){5}", text.replace(r["version"], "")), "an address got out"

    step("it answers nothing else, and nobody else")
    no = ask("system.run[id]", "vfs.file.contents[/etc/passwd]", "vfs.file.contents[/run/thermopylae/zabbix/key]", "vfs.dir.count[/]", "web.page.get[127.0.0.1]", "net.tcp.port[,22]", "proc.num[]", "vfs.file.contents[/run/thermopylae/zabbix/../zabbix/key]"); print(no)
    assert all(v.startswith("ZBX_NOTSUPPORTED") for v in no.values()), no
    assert "REFUSED" in str(ask("agent.ping", key=OTHER)) and "REFUSED" in str(ask("agent.ping", name="other"))
    assert "1" not in ask("agent.ping", key="plain").values(), "it talks without encryption"
    vm.run("ip -n pc route replace 10.0.10.1 dev eth0 src $(ip -n pc -4 -j addr show eth0 | jq -r '[.[0].addr_info[].local | select(. != \"10.0.10.5\")][0]')")
    assert ask("agent.ping") == {"agent.ping": "TIMEOUT"}, "another device of the network"
    vm.run("ip -n pc route replace 10.0.10.1 dev eth0 src 10.0.10.5"); assert ask("agent.ping") == {"agent.ping": "1"}
    assert ask("agent.ping", ns="iot", host="10.0.20.1") == {"agent.ping": "TIMEOUT"} and ask("agent.ping", ns="vps", host=W1) == {"agent.ping": "TIMEOUT"}

    step("it notices: a line that is down, a service that failed, a change that waits")
    vm.run("ip -n isp link set wan2 down 2>/dev/null || ip link set wan2 down"); lab.wait("wan2 down", lambda: [w["up"] for w in json.loads(ask(REPORT)[REPORT])["wans"]] == [1, 0, 1], 80)
    vm.run("ip -n isp link set wan2 up 2>/dev/null || ip link set wan2 up")
    conf["hostname"] = "gate2"; vm.run(f"thermo apply {lab.write('two', conf)}", timeout=60)
    lab.wait("a change that waits, under the new name", lambda: json.loads(ask(REPORT, name="gate2")[REPORT])["unconfirmed"] == 1, 50); vm.run("thermo confirm")
    lab.wait("confirmed", lambda: json.loads(ask(REPORT, name="gate2")[REPORT])["unconfirmed"] == 0, 50)

    step("it sends by itself, and then nothing is open")
    conf["zabbix"] = {"server": "10.0.10.5", "send": True, "host": "Office 1", "key": "hidden"}; apply("send", conf)
    out = vm.run(f"ip netns exec pc python3 /root/peer.py wait 10.0.10.5 'Office 1' {KEY} agent.ping '{REPORT}'", timeout=60); q = [json.loads(l) for l in out.splitlines() if l.startswith("{")]; print(q)
    assert q[0]["request"] == "active checks" and q[0]["host"] == "Office 1" and q[-1]["request"] == "agent data", q
    assert "10050" not in vm.run("nft list ruleset; ss -Hltn")

    if os.environ.get("ZABBIX_SERVER"):
        step("a real Zabbix server")
        real = copy.deepcopy(conf); real["wans"] = [w for w in real["wans"] if w["port"] == "wan3"]; real["wans"][0]["tier"] = 1; real["ports"] = [{**p, "role": "disabled"} if p["name"] in ("wan1", "wan2") else p for p in real["ports"]]
        real.pop("groups"); real.pop("rules"); real["zabbix"] = {"server": os.environ["ZABBIX_SERVER"], "send": True, "host": os.environ["ZABBIX_HOST"], "key": os.environ["ZABBIX_KEY"]}
        apply("real", real); end = time.time() + int(os.environ.get("ZABBIX_WAIT", 180))
        while time.time() < end: time.sleep(10); vm.run("true")
        print(vm.run("journalctl -u thermo-zabbix -n 15 --no-pager -o cat"))
        apply("send", conf)

    step("without its section it stops, and removed it is gone")
    del conf["zabbix"]; apply("none", conf); assert active() == "inactive" and vm.run("ls /run/thermopylae/zabbix", check=False)[0] != 0
    log = vm.run("journalctl -u thermo-zabbix -u thermo-netd --no-pager -o cat | tail -40"); print(log); assert "panic" not in log
    vm.run("thermo package remove zabbix && thermo confirm", timeout=60); assert "zabbix" not in vm.run("thermo show")
    print("ZABBIX TEST PASSED")
finally:
    vm.kill()
