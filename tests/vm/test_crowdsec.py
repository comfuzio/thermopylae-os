#!/usr/bin/env python3
"""CrowdSec as a package: who tries many ports of the router is kept out, nobody else is.
Blocks can be lifted and made by hand at once, and the router can join CrowdSec's console.
Usage: test_crowdsec.py <raw dev image>   Needs the internet to build the package.
CrowdSec's own server is never contacted: a small copy of its interface runs here,
and its real name leads nowhere inside the VM."""
import base64, http.server, json, os, platform, re, shutil, subprocess, sys, threading, time
from router_lab import CONF, W1, Lab
from vm import step

arch = {"x86_64": "amd64", "aarch64": "arm64"}[platform.machine()]
WORK, ROOT, KEYS, PORT = "/work/vm/crowdsec", "/work/vm/crowdsec-server", "/work/keys", 8100
REPO = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
VERSION = re.search(r"^version=(\S+)$", open(f"{REPO}/packages/crowdsec/recipe").read(), re.M)[1]
sh = lambda *a, **k: subprocess.run(a, check=True, **k)
for d in (WORK, ROOT): shutil.rmtree(d, ignore_errors=True); os.makedirs(d)
sh("bash", "packages/build", f"{WORK}/tree", "crowdsec", stdout=subprocess.DEVNULL)
sh("bash", "packages/sign", f"{WORK}/tree", f"{WORK}/good", f"{KEYS}/packages.key", f"{KEYS}/packages.crt", stdout=subprocess.DEVNULL)
os.makedirs(f"{ROOT}/stable"); shutil.copytree(f"{WORK}/good", f"{ROOT}/stable/packages")

MANY = 50_000
many = [f"11.{i >> 16}.{i >> 8 & 255}.{i & 255}" for i in range(MANY)]
asked = []  # (method, path, body) of what CrowdSec sent to its server
org = []  # once the router joined the console, its logins say so, as CrowdSec's do


class Server(http.server.SimpleHTTPRequestHandler):
    """The packages, and what CrowdSec's central server answers."""
    def __init__(self, *a): super().__init__(*a, directory=ROOT)
    def log_message(self, *a): pass

    def answer(self, x):
        b = json.dumps(x).encode(); self.send_response(200)
        self.send_header("Content-Type", "application/json"); self.send_header("Content-Length", str(len(b))); self.end_headers(); self.wfile.write(b)

    def do_GET(self):
        if not self.path.startswith("/v3/"): return super().do_GET()
        asked.append(("GET", self.path, ""))
        ban = lambda scope, *values: {"scenario": "ssh:bruteforce", "scope": scope, "decisions": [{"value": v, "duration": "24h"} for v in values]}
        # Also what must never be blocked, as if the list were wrong or evil.
        self.answer({"new": [ban("ip", "192.0.2.70", "198.51.100.1", "10.0.10.1", *many), ban("range", "10.0.0.0/8", "0.0.0.0/0", "0.0.0.0/1")], "deleted": [], "links": {}})

    def do_POST(self):
        body = self.rfile.read(int(self.headers.get("Content-Length") or 0)).decode(errors="replace"); asked.append(("POST", self.path, body))
        part = lambda x: base64.urlsafe_b64encode(json.dumps(x).encode()).decode().rstrip("=")
        if self.path.endswith("/watchers/enroll"):
            if "wrongwrongkey" in body:
                b = b'{"message":"the attachment key provided is not valid"}'; self.send_response(403)
                self.send_header("Content-Type", "application/json"); self.send_header("Content-Length", str(len(b))); self.end_headers(); return self.wfile.write(b)
            org.append("lab-org")
        if self.path.endswith("/login"):
            # Short, so that each start of CrowdSec logs in anew and learns of the console.
            claims = {"id": "lab", "exp": int(time.time()) + 60, **({"organization_id": org[-1]} if org else {})}
            return self.answer({"code": 200, "token": f"{part({'alg': 'HS256', 'typ': 'JWT'})}.{part(claims)}.bGFi",
                                "expire": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime(time.time() + 60))})
        self.answer({"message": "OK"})


httpd = http.server.ThreadingHTTPServer(("127.0.0.1", PORT), Server); threading.Thread(target=httpd.serve_forever, daemon=True).start()
lab = Lab(sys.argv[1], "crowdsec"); vm = lab.vm
UNIT = "thermo-crowdsec"
cs = lambda: lab.status().get("crowdsec") or {}
on = lambda: cs().get("state") == "on"
active = lambda: vm.run(f"systemctl is-active {UNIT}", check=False)[1].splitlines()[-1]
pid = lambda unit: vm.run(f"systemctl show -P MainPID {unit}")
noticed = lambda: {x["address"] for x in cs()["noticed"]}
reasons = lambda: {x["address"]: x["reason"] for x in cs()["noticed"]}
thermo = lambda args, **k: vm.run(f"thermo crowdsec {args}", timeout=240, **k)
apply = lambda change: vm.run(f"thermo show | jq '{change}' > /root/c.json && thermo apply /root/c.json && thermo confirm", timeout=120)



def change(what):
    """Change a setting of CrowdSec's, which restarts it, and wait until it reads the log again."""
    old = pid(UNIT); apply(what)
    lab.wait("the restart", lambda: pid(UNIT) not in ("0", old) and active() == "active", 60); time.sleep(6); lab.wait("CrowdSec", on, 60)


def scan(source, ports=40, to=W1):
    """Someone on the internet tries many ports."""
    lab.put("/root/scan.py", f"""import socket, sys
for p in range(2000, 2000 + {ports}):
    s = socket.socket(socket.AF_INET6 if ":" in "{to}" else socket.AF_INET); s.setblocking(False); s.bind(("{source}", 0))
    try: s.connect(("{to}", p))
    except BlockingIOError: pass""")
    vm.run("ip netns exec isp python3 /root/scan.py")


def reach(source):
    """Does a connection from there to the port forward get through?"""
    return vm.run(f"ip netns exec isp ncat -z -w 2 -s {source} {W1} 8080", check=False)[0] == 0


browse = lambda to: vm.run(f"ip netns exec pc timeout 4 ncat --recv-only {to} 80", check=False)[1]

try:
    step("a router with a port forward")
    lab.up(); lab.install()
    vm.run(f"printf '10.0.2.2 updates.lab\\n127.0.0.1 api.crowdsec.net papi.api.crowdsec.net cti.api.crowdsec.net\\n' >> /etc/hosts")
    assert vm.run("getent hosts api.crowdsec.net").startswith("127.0.0.1")
    vm.run("""nft 'table inet lab { chain o { type filter hook output priority 0; meta skuid 903 oifname != "lo" counter; }; }'""")
    out = lambda: int(vm.run("nft -j list table inet lab | jq -M '[.. | .counter? // empty | .packets] | add'"))
    good = lab.write("good", CONF); vm.run(f"thermo apply {good} && thermo confirm"); lab.wans("wan1", "wan2", "wan3")
    vm.run("/root/lab dhcp pc", timeout=60); pc = vm.run("ip -n pc -j -4 a show eth0 | jq -r '.[0].addr_info[0].local'")
    vm.run("ip netns exec pc sh -c 'ncat -lk 80 </dev/null >/dev/null 2>&1 &'")
    apply(f'.forwards=[{{wan:"wan1",protocol:"tcp",port:8080,to:"{pc}",to_port:80}}]')
    assert reach("192.0.2.66"); scan("192.0.2.66"); before = vm.run("nft list tables")

    step("install it; unless confirmed, it goes away again")
    # The packages come from the host, by the port of this test.
    vm.run(f"mkdir -p /root/p && cd /root/p && for f in $(curl -fsS http://10.0.2.2:{PORT}/stable/packages/ | grep -o 'href=\"[^\"]*' | cut -c7-); do curl -fsSO http://10.0.2.2:{PORT}/stable/packages/$f; done; ls -la", timeout=120)
    files = vm.run("ls /root/p").split(); print(files); raw = next(f for f in files if f.endswith(f"{arch}.raw"))
    print(vm.run(f"thermo package install crowdsec /root/p/{raw}", timeout=240)); lab.wait("CrowdSec", on, 60)
    vm.run("thermo rollback"); lab.wait("the undo", lambda: active() != "active" and not cs())
    assert vm.run("nft list tables") == before
    print(vm.run(f"thermo package install crowdsec /root/p/{raw} && thermo confirm", timeout=240)); lab.wait("CrowdSec", on, 60)
    # As on a new router: nothing was ever refused before CrowdSec starts to read.
    vm.run("journalctl --rotate; journalctl --vacuum-time=1s"); assert vm.run("journalctl _TRANSPORT=kernel -o cat | grep -c thermo-refused || true") == "0"
    vm.run(f"systemctl restart {UNIT}"); lab.wait("CrowdSec", on, 60); time.sleep(5)
    print("DOWNLOAD:", vm.run(f"stat -c %s /root/p/{raw}"))
    p = pid(UNIT); s = vm.run(f"cat /proc/{p}/status")
    assert vm.run(f"stat -c %U /proc/{p}") == "thermo-crowdsec" and "CapEff:\t0000000000000000" in s and "CapBnd:\t0000000000000000" in s, "it has rights"
    assert vm.run(f"nsenter -t {p} -m ls -A /var/lib/thermopylae 2>/dev/null", check=False)[1] == ""
    for d in ("/etc", "/usr", "/var", "/root"):
        assert vm.run(f"nsenter -t {p} -m -S follow -G follow touch {d}/was-here 2>&1", check=False)[0] != 0, f"it can write to {d}"
    print(vm.run(f"systemd-analyze security --no-pager {UNIT} | tail -1; ss -Hlntup | grep -c crowdsec || true; journalctl -u {UNIT} -p warning --no-pager -n 20 -o cat"))
    assert vm.run(f"ss -Hlntup | grep -c 'pid={p},' || true") == "0", "it listens on the network"
    assert noticed() == set() and reach("192.0.2.66"), "a scan from before it was installed"

    step("who tries many ports is kept out, and nobody else")
    scan("192.0.2.66"); lab.wait("the block", lambda: noticed() == {"192.0.2.66"}, 40)
    first = time.time()
    assert not reach("192.0.2.66") and reach("192.0.2.67"); print(cs()); print(vm.run("thermo status | grep -A3 CrowdSec"))
    assert browse("192.0.2.66") == W1 or browse("192.0.2.66") == "203.0.113.2", "devices no longer reach a blocked address"
    lab.wait("the counter", lambda: cs()["refused"] > 0, 15)
    scan("192.0.2.68", ports=6); scan("198.51.100.1"); time.sleep(15)
    assert noticed() == {"192.0.2.66"}, "a few ports, or the provider's gateway"
    lab.wans("wan1", "wan2", "wan3")
    assert out() == 0, "CrowdSec talked to the internet, though nobody turned that on"

    step("lift a block at once, and block by hand")
    print(thermo("unblock 192.0.2.66")); lab.wait("the end of the block", lambda: "192.0.2.66" not in noticed(), 15)
    assert reach("192.0.2.66"), "still blocked"
    print(thermo("block -h 1 192.0.2.80")); lab.wait("the block by hand", lambda: reasons().get("192.0.2.80") == "thermopylae/manual", 15)
    assert not reach("192.0.2.80") and reach("192.0.2.81")
    print(thermo("block 192.0.2.96/28")); lab.wait("a network by hand", lambda: "192.0.2.96/28" in noticed(), 15)
    assert not reach("192.0.2.100") and reach("192.0.2.81")
    for bad, why in (("10.0.10.5", "never blocked"), (W1, "never blocked"), ("198.51.100.1", "never blocked"), ("192.0.0.0/8", "too large"), ("nonsense", "not an address")):
        code, out = thermo(f"block {bad}", check=False)[:2]
        assert code != 0 and why in out, (bad, out)
    assert vm.run("thermo crowdsec block -h 9000 192.0.2.82", check=False)[0] != 0
    until = next(x["until"] for x in cs()["noticed"] if x["address"] == "192.0.2.80"); print("UNTIL:", until)
    print(thermo("unblock 192.0.2.96/28")); thermo("unblock 192.0.2.80"); lab.wait("the end of both", lambda: not {"192.0.2.80", "192.0.2.96/28"} & noticed(), 15)
    assert reach("192.0.2.80") and reach("192.0.2.100")
    code, out = thermo("enroll abcdefghijkl", check=False)[:2]; assert code != 0 and "shared list first" in out, out
    # The scenario keeps quiet about an address for a minute after it blocked it.
    time.sleep(max(0, first + 65 - time.time()))
    scan("192.0.2.66"); lab.wait("the block again", lambda: "192.0.2.66" in noticed(), 40)

    step("the same over IPv6")
    vm.run("sysctl -qw net.ipv6.conf.wan1.disable_ipv6=0; ip -6 addr add 2001:db8:f1::2/64 dev wan1 nodad; ip -n isp -6 addr add 2001:db8:f1::1/64 dev w1 nodad; ip -n isp -6 addr add 2001:db8:f1::66/64 dev w1 nodad")
    scan("2001:db8:f1::66", to="2001:db8:f1::2"); lab.wait("the block", lambda: "2001:db8:f1::66" in noticed(), 40)

    step("what is on the list of exceptions is never blocked")
    change('.crowdsec={allow:["192.0.2.66","192.0.2.128/25"]}')
    assert reach("192.0.2.66") and "192.0.2.66" not in noticed()
    scan("192.0.2.200"); scan("192.0.2.67"); lab.wait("the block", lambda: "192.0.2.67" in noticed(), 40)
    assert "192.0.2.200" not in noticed() and reach("192.0.2.200") and not reach("192.0.2.67")

    step("a crash of CrowdSec, of netd, and a restart of the router")
    p = pid(UNIT); vm.run(f"systemctl kill -s KILL {UNIT}"); assert not reach("192.0.2.67"), "the block ended with the program"
    lab.wait("CrowdSec", lambda: pid(UNIT) not in ("0", p) and on(), 60); assert not reach("192.0.2.67")
    p = pid(UNIT); vm.run("systemctl kill -s KILL thermo-netd"); lab.wait("netd", lambda: on() and "192.0.2.67" in noticed(), 40); assert p == pid(UNIT) and not reach("192.0.2.67")
    vm.kill(); lab.up(); lab.wans("wan1", "wan2", "wan3"); lab.wait("CrowdSec after the restart", lambda: on() and "192.0.2.67" in noticed(), 90)
    vm.run("/root/lab dhcp pc", timeout=60); vm.run("ip netns exec pc sh -c 'ncat -lk 80 </dev/null >/dev/null 2>&1 &'")
    pc = vm.run("ip -n pc -j -4 a show eth0 | jq -r '.[0].addr_info[0].local'")  # a new card, so a new address
    apply(f'.forwards[0].to="{pc}"')
    lab.wait("the port forward", lambda: reach("192.0.2.66"), 15); assert not reach("192.0.2.67")
    print("MEMORY ALONE:", int(vm.run(f"systemctl show -P MemoryCurrent {UNIT}")) >> 20, "MiB")

    step("the shared list, while its server cannot be reached")
    assert vm.run("getent hosts api.crowdsec.net").startswith("127.0.0.1")
    apply('.crowdsec.community="receive"'); lab.wait("the reason", lambda: "cannot be reached" in cs().get("problem", ""), 90)
    assert cs()["state"] == "starting" and not reach("192.0.2.67") and reach("192.0.2.69"); print(vm.run("thermo status | grep -A3 CrowdSec"))

    step(f"a shared list of {MANY} addresses, some of which may never be blocked")
    lab.put("/root/online.yaml", f"url: http://10.0.2.2:{PORT}/\nlogin: lab\npassword: lab\npapi_url: http://10.0.2.2:{PORT}/papi/")
    vm.run("install -o thermo-crowdsec -g thermo-crowdsec -m 600 /root/online.yaml /var/lib/crowdsec/data/online.yaml")
    began = time.time(); lab.wait("the list", lambda: on() and cs()["community"] >= MANY, 240); print(f"LIST: {time.time() - began:.0f} s")
    s = cs(); print({**s, "noticed": len(s["noticed"])}); assert s["community"] == MANY + 1 and not s.get("problem"), s["community"]
    assert not reach("192.0.2.70") and reach("192.0.2.69"); lab.wans("wan1", "wan2", "wan3")
    assert vm.run("ip netns exec pc ping -c1 -W2 10.0.10.1", check=False)[0] == 0 and browse("192.0.2.70") in (W1, "203.0.113.2")
    scan("192.0.2.71"); lab.wait("the block", lambda: "192.0.2.71" in noticed(), 40); time.sleep(25)
    print("ASKED:", [(m, q) for m, q, _ in asked]); assert not [q for _, q, _ in asked if "signals" in q], "it reported someone, though nobody turned that on"
    print("MEMORY WITH THE LIST:", int(vm.run(f"systemctl show -P MemoryCurrent {UNIT}")) >> 20, "MiB, peak", int(vm.run(f"systemctl show -P MemoryPeak {UNIT}")) >> 20, "MiB; netd", int(vm.run("systemctl show -P MemoryCurrent thermo-netd")) >> 20, "MiB")
    began = time.time(); apply('.forwards[0].from=null | del(.forwards[0].from)'); print(f"APPLY WITH THE LIST: {time.time() - began:.1f} s")

    step("sharing reports who tried many ports, and not your own addresses")
    change('.crowdsec.community="share"')
    thermo("block -h 2 192.0.2.73"); lab.wait("the block by hand", lambda: "192.0.2.73" in noticed(), 15)
    scan("192.0.2.72"); lab.wait("the block", lambda: "192.0.2.72" in noticed(), 40); scan("192.0.2.200")
    # Without an account at CrowdSec, it reports every five minutes.
    lab.wait("the report", lambda: any("signals" in q for _, q, _ in asked), 400)
    for _, q, b in asked:
        if "signals" in q: print(b[:1500])
    sent = "".join(b for m, _, b in asked if m == "POST")
    assert "192.0.2.72" in sent and "192.0.2.200" not in sent and W1 not in sent and "10.0.10." not in sent and "gate" not in sent, "it sent more than it says"
    assert "192.0.2.73" not in sent, "it reported a block made by hand"

    step("join the CrowdSec console, with a wrong key, then a right one")
    conf = "/var/lib/crowdsec/config"
    assert "blocklists: false" in vm.run(f"cat {conf}/config.yaml") and not cs().get("console")
    code, out = thermo("enroll wrongwrongkey", check=False)[:2]; print(out)
    assert code != 0 and "did not accept" in out, out
    lab.wait("CrowdSec", on, 60); assert not cs().get("console")
    print(thermo("enroll rightkey0123456789")); lab.wait("CrowdSec", on, 60)
    enrolled = [b for m, q, b in asked if q.endswith("/watchers/enroll")]; print("ENROLL:", enrolled)
    assert '"rightkey0123456789"' in enrolled[-1] and json.loads(enrolled[-1])["name"], enrolled
    assert cs().get("console"), cs()
    assert "blocklists: true" in vm.run(f"cat {conf}/config.yaml"), "the console's lists do not come"
    c = vm.run(f"cat {conf}/console.yaml"); assert "share_manual_decisions: false" in c and "share_context: false" in c and "console_management: false" in c, c
    assert vm.run("ls /run/thermopylae/crowdsec-enroll", check=False)[0] != 0, "the key stayed"
    assert vm.run("journalctl -b --no-pager -o cat | grep -c rightkey || true") == "0", "the key is in the log"
    print(vm.run("thermo status | grep -A6 CrowdSec"))
    time.sleep(65)  # its login from before it joined has ended
    change('.crowdsec.allow=["192.0.2.128/25"]')  # restarts CrowdSec
    assert cs().get("console") and "blocklists: true" in vm.run(f"cat {conf}/config.yaml"), "it forgot the console after a restart"

    step("in the console, blocks by hand and unblocking still work, and nothing of them is told")
    # CrowdSec itself knows by its login that it is in the console, and then also takes the console's orders.
    lab.wait("CrowdSec in the console", lambda: "Loading PAPI" in vm.run(f"journalctl -u {UNIT} -b --no-pager -o cat | grep -m1 'Loading PAPI' || true"), 60)
    n = len(asked)
    thermo("block 192.0.2.74"); lab.wait("the block by hand", lambda: "192.0.2.74" in noticed(), 15); assert not reach("192.0.2.74")
    began = time.time(); thermo("unblock 192.0.2.74"); print(f"UNBLOCK IN THE CONSOLE: {time.time() - began:.1f} s")
    lab.wait("the end of the block", lambda: "192.0.2.74" not in noticed(), 15); assert reach("192.0.2.74")
    thermo("unblock 192.0.2.72"); lab.wait("the end of a noticed block", lambda: "192.0.2.72" not in noticed(), 15)
    time.sleep(25)  # the console gets what was deleted every 10 s
    told = [(m, q) for m, q, b in asked[n:] if "delete" in q or "192.0.2.74" in b]
    assert not told, f"the console was told: {told}"

    step("turned off again, nothing of the shared list stays")
    change('.crowdsec={}'); lab.wait("CrowdSec", lambda: on() and cs()["community"] == 0, 90)
    assert reach("192.0.2.70"); n = len(asked); time.sleep(20); assert len(asked) == n, asked[n:]
    assert "11.0.0.1" not in vm.run("nft list table inet thermopylae_blocks | head -c 3000")

    step("remove it, then its data")
    print(vm.run("thermo package remove crowdsec && thermo confirm")); lab.wait("the removal", lambda: active() != "active" and not cs())
    assert "thermopylae_blocks" not in vm.run("nft list tables") and "crowdsec" not in json.loads(vm.run("thermo show"))
    assert vm.run("ls /var/lib/crowdsec"); print(vm.run("thermo package wipe crowdsec")); assert vm.run("ls -d /var/lib/crowdsec", check=False)[0] != 0
    assert vm.run("systemctl --failed --no-legend | grep -v package", check=False)[1] == ""
    print("CROWDSEC TEST PASSED")
finally:
    vm.kill(); httpd.shutdown()
