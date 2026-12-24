#!/usr/bin/env python3
"""NetBird as a package, with the real client and a self-hosted NetBird server in the lab.
Usage: test_netbird.py <raw dev image>   Needs the internet for the downloads.
The lab server is built from NetBird's tag and only ever runs in this test's VM:
it is AGPL and never part of the image or a package."""
import ast, functools, http.server, json, os, platform, re, shutil, subprocess, sys, threading, time, urllib.request
from router_lab import CONF, Lab
from vm import step

arch = {"x86_64": "amd64", "aarch64": "arm64"}[platform.machine()]
WORK, ROOT, KEYS = "/work/vm/netbird", "/work/vm/netbird-server", "/work/keys"
REPO = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
VERSION = re.search(r"^version=(\S+)$", open(f"{REPO}/packages/netbird/recipe").read(), re.M)[1]
# The server, from the same tag as the client. go.sum checks its modules.
SERVER_COMMIT = {"0.86.0": "238c80ebf915cd3492dd06eac0d2db18592d8590"}[VERSION]
sh = lambda *a, **k: subprocess.run(a, check=True, **k)

for d in (WORK, ROOT): shutil.rmtree(d, ignore_errors=True); os.makedirs(d)
sh("bash", "packages/build", f"{WORK}/tree", "netbird", "tailscale", stdout=subprocess.DEVNULL)
sh("bash", "packages/sign", f"{WORK}/tree", f"{WORK}/good", f"{KEYS}/packages.key", f"{KEYS}/packages.crt", stdout=subprocess.DEVNULL)
os.makedirs(f"{ROOT}/stable"); shutil.copytree(f"{WORK}/good", f"{ROOT}/stable/packages")
shutil.copy(f"{WORK}/tree/netbird_{VERSION}_{arch}/usr/lib/thermopylae-packages/netbird/netbird", f"{ROOT}/netbird")
server = f"/work/cache/netbird-server_{VERSION}_{arch}"; src = f"/work/cache/netbird-src-{VERSION}"
if not os.path.exists(server):
    shutil.rmtree(src, ignore_errors=True)
    sh("git", "clone", "-q", "--depth", "1", "--branch", f"v{VERSION}", "https://github.com/netbirdio/netbird.git", src, stderr=subprocess.DEVNULL)
    assert subprocess.run(["git", "-C", src, "rev-parse", "HEAD"], capture_output=True, text=True).stdout.strip() == SERVER_COMMIT, "the tag moved"
    sh("go", "build", "-mod=readonly", "-trimpath", "-o", server + ".new", "./combined", cwd=src, env={**os.environ, "CGO_ENABLED": "1", "GOFLAGS": "-buildvcs=false"})
    os.rename(server + ".new", server)
shutil.copy(server, f"{ROOT}/netbird-server")
# Tailscale and Headscale, to run next to NetBird. The same Headscale as in test_packages.py.
pin = re.search(r"^HEADSCALE, HEADSCALE_SHA = (.*)$", open(f"{REPO}/tests/vm/test_packages.py").read(), re.M)[1]
HEADSCALE, HEADSCALE_SHA = ast.literal_eval(pin); hs = f"/work/cache/headscale_{HEADSCALE}_{arch}"
if not os.path.exists(hs): urllib.request.urlretrieve(f"https://github.com/juanfont/headscale/releases/download/v{HEADSCALE}/headscale_{HEADSCALE}_linux_{arch}", hs)
sh("sha256sum", "-c", "--quiet", input=f"{HEADSCALE_SHA[arch]}  {hs}\n".encode()); shutil.copy(hs, f"{ROOT}/headscale")
TS = next(d for d in os.listdir(f"{WORK}/tree") if d.startswith("tailscale_") and d.endswith("_" + arch))
for f in ("tailscaled", "tailscale"): shutil.copy(f"{WORK}/tree/{TS}/usr/lib/thermopylae-packages/tailscale/{f}", f"{ROOT}/{f}")


class Quiet(http.server.SimpleHTTPRequestHandler):
    def log_message(self, *a): pass


httpd = http.server.ThreadingHTTPServer(("127.0.0.1", 8000), functools.partial(Quiet, directory=ROOT)); threading.Thread(target=httpd.serve_forever, daemon=True).start()

lab = Lab(sys.argv[1], "netbird"); vm = lab.vm
UNIT = "thermo-netbird"
active = lambda: vm.run(f"systemctl is-active {UNIT}", check=False)[1].splitlines()[-1]
nb = lambda: lab.status().get("netbird") or {}
pid = lambda unit: vm.run(f"systemctl show -P MainPID {unit}")
refused = lambda cmd: (lambda r: (print(r[1][-400:]), r[0])[1] != 0)(vm.run(cmd, check=False, timeout=240))
opens = lambda ns, host, port: vm.run(f"ip netns exec {ns} ncat -z -w 3 {host} {port}", check=False)[0] == 0
F = "/root/netbird --daemon-addr unix:///run/far/s"  # the client far away
api = lambda m, path, body=None: vm.run(f"ip netns exec isp curl -fsS -m 30 -X {m} -H \"Authorization: Token $(cat /root/nb/pat)\" -H 'Content-Type: application/json' "
                                        + (f"-d '{json.dumps(body)}' " if body is not None else "") + f"http://192.0.2.1:8080{path}", timeout=60)
apply = lambda change: vm.run(f"thermo show | jq '{change}' > /root/c.json && thermo apply /root/c.json && thermo confirm", timeout=120)


def serve():
    """The lab's NetBird server, at the provider. Its data stays over a restart."""
    vm.run("systemd-run -q --unit nbserver -E NB_DISABLE_GEOLOCATION=true -E NB_SETUP_PAT_ENABLED=true ip netns exec isp /root/netbird-server -c /root/nb/config.yaml")


def far():
    """A laptop far away: a normal client, with its firewall, but without its DNS, which would change the VM's."""
    vm.run("""ip netns add far; ip link add f8 type veth peer name f9; ip link set f8 netns isp name f0; ip link set f9 netns far name eth0
ip -n isp addr add 198.18.5.1/30 dev f0; ip -n isp link set f0 up; ip -n far addr add 198.18.5.2/30 dev eth0; ip -n far link set eth0 up; ip -n far link set lo up; ip -n far route add default via 198.18.5.1""")
    # Since 0.86.0 it names its routing table in /etc if it may. The laptop may, but
    # shares this machine with the router, whose /etc must not change.
    vm.run("systemd-run -q --unit far -p RuntimeDirectory=far -p TemporaryFileSystem=/etc/iproute2 -E NB_STATE_DIR=/root/far -E NB_DISABLE_SSH_CONFIG=true ip netns exec far /root/netbird service run --daemon-addr unix:///run/far/s --log-file console")


def tail():
    """A tailnet with its server at the provider, and another laptop far away that is only in the tailnet."""
    vm.run("""ip netns add tfar; ip link add t8 type veth peer name t9; ip link set t8 netns isp name t0; ip link set t9 netns tfar name eth0
ip -n isp addr add 198.18.6.1/30 dev t0; ip -n isp link set t0 up; ip -n tfar addr add 198.18.6.2/30 dev eth0; ip -n tfar link set eth0 up; ip -n tfar link set lo up; ip -n tfar route add default via 198.18.6.1""")
    vm.run("systemd-run -q --unit hs ip netns exec isp /root/headscale -c /root/hs/config.yaml serve")
    vm.run("""systemd-run -q --unit laptop -p RuntimeDirectory=laptop unshare -m sh -c 'mount -t tmpfs none /sys/fs/cgroup; exec ip netns exec tfar /root/tailscaled --no-logs-no-support --tun=ts0 --statedir=/root/laptop --socket=/run/laptop/s --port=41642'""")


def snapshot():
    """What NetBird must not change: the firewall, rules, routes, DNS and settings of the router."""
    return {
        "nft": vm.run("nft list ruleset"),
        "rules": vm.run("ip -4 rule; ip -6 rule"),
        "routes": vm.run("ip -4 route show table all | grep -v ' wt0' | grep -v '^local 100\\.\\|^broadcast 100\\.'; ip -6 route show table all | grep -v ' wt0' | grep -v '^local fe80::'"),  # those change at every boot
        "dns": vm.run("cat /etc/resolv.conf; resolvectl dns 2>/dev/null | grep -v '(wt0)' | sed 's/^Link [0-9]* /Link /' || true"),  # a port can get another number at a boot
        "sysctl": vm.run("cd /proc/sys/net; for f in ipv4/ip_forward ipv4/conf/*/rp_filter ipv4/conf/*/src_valid_mark ipv4/conf/*/accept_redirects ipv6/conf/*/forwarding ipv6/conf/*/accept_ra netfilter/nf_conntrack_acct; do "
                         "case $f in *wt0*) ;; *) echo $f=$(cat $f);; esac; done"),
        "etc": vm.run("ls /etc/ssh/ssh_config.d /etc/iproute2 2>&1; find /etc -newer /root/before -xdev 2>/dev/null | grep -v '^/etc/thermopylae\\|^/etc$\\|^/etc/.pwd.lock$' || true"),
    }


def same(a, b, allowed=()):
    """Every difference must be one of the lines in allowed."""
    for k in a:
        if a[k] == b[k]: continue
        x, y = set(a[k].splitlines()), set(b[k].splitlines())
        extra = {l for l in y - x if not any(s in l for s in allowed)} | {l for l in x - y if not any(s in l for s in allowed)}
        assert not extra, f"{k} changed:\n" + "\n".join(sorted(extra))


try:
    step("a router with two networks")
    lab.up(); lab.install(); good = lab.write("good", CONF)
    vm.run(f"thermo apply {good} && thermo confirm"); lab.wans("wan1", "wan2", "wan3")
    vm.run("/root/lab dhcp pc", timeout=60); vm.run("/root/lab dhcp iot", timeout=60)
    vm.run("touch /root/before"); time.sleep(1); before = snapshot()

    step("install it; unless confirmed, it goes away again")
    started = lambda: nb().get("state") in ("login", "connecting")  # NetBird's own server is out of the lab's reach
    print(vm.run("thermo package install netbird", timeout=240)); lab.wait("netbird", started, 60)
    vm.run("thermo rollback"); lab.wait("the undo", lambda: active() != "active" and not nb())
    print(vm.run("thermo package install netbird && thermo confirm", timeout=240)); lab.wait("netbird", started, 60)
    assert vm.run("ls /usr/lib/thermopylae-packages 2>&1", check=False)[0] != 0, "the rest of the system sees the package"
    p = pid(UNIT)
    disks = vm.run(f"nsenter -t {p} -m ls /dev | grep -E '^(vd[a-z]|sd[a-z]|nvme|mmcblk|sr[0-9]|dm-|loop[0-9])' || true")
    assert disks == "", f"NetBird sees disks:\n{disks}"
    for d in ("/boot", "/var/lib/thermopylae"):
        assert vm.run(f"nsenter -t {p} -m ls -A {d} 2>/dev/null", check=False)[1] == "", f"NetBird sees {d}:\n" + vm.run(f"nsenter -t {p} -m sh -c 'ls -la {d}; findmnt -R {d}'; systemctl show -p InaccessiblePaths -p PrivateMounts {UNIT}", check=False)[1]
    for d in ("/etc", "/usr", "/var", "/root"):
        r = vm.run(f"nsenter -t {p} -m -S follow -G follow touch {d}/netbird-was-here 2>&1", check=False)
        assert r[0] != 0, f"it can write to {d}: " + vm.run(f"nsenter -t {p} -m findmnt -T {d}", check=False)[1]
    assert vm.run(f"stat -c %U /proc/{p}") == "thermo-netbird" and "CapEff:\t0000000000003000" in vm.run(f"cat /proc/{p}/status"), "not its own user with two capabilities"
    assert "netbird" not in vm.run("nft list tables") and vm.run("ls /var/lib/netbird") != ""
    same(before, snapshot())
    print(vm.run(f"systemd-analyze security --no-pager {UNIT} | tail -1; journalctl -u {UNIT} -p warning --no-pager -n 20 -o cat"))

    step("a NetBird server at the provider, and a laptop far away")
    for f in ("netbird-server", "netbird"): vm.run(f"curl -fsS -o /root/{f} http://10.0.2.2:8000/{f} && chmod +x /root/{f}", timeout=120)
    vm.run("mkdir -p /root/nb/data && umask 077 && head -c 32 /dev/urandom | base64 > /root/nb/enc")
    lab.put("/root/nb/config.yaml", """server:
  listenAddress: ":8080"
  exposedAddress: "http://192.0.2.1:8080"
  metricsPort: 9090
  healthcheckAddress: ":9000"
  logFile: console
  authSecret: "lab-relay-secret-not-real-0000000"
  dataDir: "/root/nb/data/"
  disableAnonymousMetrics: true
  disableGeoliteUpdate: true
  auth:
    issuer: "http://192.0.2.1:8080/oauth2"
    dashboardRedirectURIs: ["http://192.0.2.1:8080/nb-auth"]
    cliRedirectURIs: ["http://localhost:53000/"]
  store: {engine: sqlite, encryptionKey: "ENC"}""")
    vm.run("sed -i \"s|ENC|$(cat /root/nb/enc)|\" /root/nb/config.yaml")
    serve()
    try: lab.wait("the NetBird server", lambda: vm.run("ip netns exec isp curl -fsS http://192.0.2.1:8080/api/instance", check=False)[0] == 0, 60)
    except AssertionError: print(vm.run("journalctl -u nbserver --no-pager -o cat | tail -30", check=False)[1]); raise
    vm.run("""ip netns exec isp curl -fsS -X POST http://192.0.2.1:8080/api/setup -H 'Content-Type: application/json' """
           """-d "{\\"email\\":\\"admin@lab.test\\",\\"password\\":\\"Lab-$(head -c 9 /dev/urandom | base64 | tr -dc A-Za-z0-9)-1\\",\\"name\\":\\"admin\\",\\"create_pat\\":true}" """
           """| jq -r .personal_access_token > /root/nb/pat; chmod 600 /root/nb/pat; [ -s /root/nb/pat ]""")
    account = json.loads(api("GET", "/api/accounts"))[0]
    # Away from the lab's own 100.64.9.0/30, and always the same.
    api("PUT", f"/api/accounts/{account['id']}", {"settings": {**account["settings"], "network_range": "100.70.0.0/16"}})
    ALL = json.loads(api("GET", "/api/groups"))[0]["id"]
    key = lambda: json.loads(api("POST", "/api/setup-keys", {"name": "lab", "type": "one-off", "expires_in": 86400, "auto_groups": [], "usage_limit": 1}))["key"]
    far()
    lab.wait("the laptop's daemon", lambda: vm.run(f"{F} status", check=False)[0] in (0, 1) and vm.run("ls /run/far/s", check=False)[0] == 0)
    vm.run(f"{F} up -m http://192.0.2.1:8080 --setup-key {key()} -n far --disable-dns", timeout=90)
    lab.wait("the laptop", lambda: "Connected" in vm.run(f"{F} status", check=False)[1], 60)
    laptop = vm.run(f"{F} status --json | jq -r .netbirdIp").split("/")[0]

    step("log in with a setup key, which is not kept")
    apply('.netbird={management_url:"http://192.0.2.1:8080"}')
    lab.wait("netbird", lambda: nb().get("state") == "login", 60)
    k = key(); lab.put("/root/setupkey", k); print(vm.run("thermo netbird login -key /root/setupkey", timeout=180)); s = nb(); print(s)
    assert s["state"] == "up" and s["name"].startswith("gate") and s["address"].startswith("100.70."); me = s["address"]
    vm.run("rm /root/setupkey")
    assert vm.run(f"grep -rlF '{k}' /var/lib/thermopylae /var/lib/netbird /run/thermopylae /run/netbird 2>/dev/null; journalctl -b | grep -cF '{k}'", check=False)[1] == "0"
    print(vm.run("/root/netbird --daemon-addr unix:///run/netbird/netbird.sock status -d | head -30"))
    lab.wait("a connection", lambda: vm.run(f"ip netns exec far ping -c1 -W2 {me}", check=False)[0] == 0, 60)
    ROUTER = json.loads(api("GET", "/api/peers")); FAR = next(p for p in ROUTER if p["name"] == "far"); ROUTER = next(p for p in ROUTER if p["name"].startswith("gate"))

    d = lab.vpn_devices("netbird")["far"]
    assert d["addresses"][0] == laptop and d["state"] == "online" and d["way"] in ("direct", "relay") and d["rx"] > 0 and d["seen"], d

    step("nothing changed but wt0, and nothing is open to NetBird")
    same(before, snapshot())
    assert vm.run("ip -br link show wt0") and "netbird" not in vm.run("nft list tables")
    for port in (22, 443, 53, 5053, 22022, 25900): assert not opens("far", me, port), port
    vm.run("ip netns exec pc ncat -lk 80 </dev/null >/dev/null 2>&1 & ip netns exec iot ncat -lk 80 </dev/null >/dev/null 2>&1 &")
    addr = lambda ns: vm.run(f"ip -n {ns} -j -4 a show eth0 | jq -r '.[0].addr_info[0].local'"); pc, iot = addr("pc"), addr("iot")
    vm.run("ip netns exec far ip route add 10.0.0.0/16 dev wt0"); assert not opens("far", pc, 80) and not opens("far", iot, 80)

    step("the server changes its settings: still nothing opens or changes")
    api("PUT", f"/api/peers/{ROUTER['id']}", {"name": ROUTER["name"], "ssh_enabled": True, "login_expiration_enabled": False, "inactivity_expiration_enabled": False})
    calm = json.loads(api("GET", "/api/accounts"))[0]["settings"]
    hostile = [("/api/routes", json.loads(api("POST", "/api/routes", {"description": "exit", "network_id": "exit", "network": "0.0.0.0/0", "peer": ROUTER["id"], "metric": 9999, "masquerade": True, "enabled": True, "groups": [ALL], "keep_route": False}))["id"]),
               ("/api/routes", json.loads(api("POST", "/api/routes", {"description": "elsewhere", "network_id": "elsewhere", "network": "198.18.5.0/30", "peer": FAR["id"], "metric": 9999, "masquerade": False, "enabled": True, "groups": [ALL], "keep_route": False}))["id"]),
               ("/api/dns/nameservers", json.loads(api("POST", "/api/dns/nameservers", {"name": "takeover", "description": "", "nameservers": [{"ip": "192.0.2.53", "ns_type": "udp", "port": 53}], "enabled": True, "groups": [ALL], "primary": True, "domains": [], "search_domains_enabled": False}))["id"])]
    account = json.loads(api("GET", "/api/accounts"))[0]
    api("PUT", f"/api/accounts/{account['id']}", {"settings": {**account["settings"], "routing_peer_dns_resolution_enabled": True, "lazy_connection_enabled": True,
                                                                 "auto_update_version": "latest", "auto_update_always": True, "metrics_push_enabled": True}})
    time.sleep(15)
    assert nb()["state"] == "up", nb()
    same(before, snapshot())
    for port in (22, 443, 53, 5053, 22022, 22054): assert not opens("far", me, port), port
    assert vm.run("ss -Hlnt | grep -c ':22022 '", check=False)[1] == "0", "NetBird SSH runs"
    assert "100.70." not in vm.run("ip -4 route show table all | grep -v ' wt0' | grep -v '^local\\|^broadcast'"), "a route of NetBird's"
    print(vm.run("/root/netbird --daemon-addr unix:///run/netbird/netbird.sock status -d | grep -i 'ssh\\|networks\\|nameservers'"))
    # Back to calm, so that the laptop keeps its own way out and connects at once.
    for path, i in hostile: api("DELETE", f"{path}/{i}")
    api("PUT", f"/api/accounts/{account['id']}", {"settings": calm})
    api("PUT", f"/api/peers/{ROUTER['id']}", {"name": ROUTER["name"], "ssh_enabled": False, "login_expiration_enabled": False, "inactivity_expiration_enabled": False})

    step("undo: manage the router and one network, unless confirmed")
    lan, iotdev = "br0.10", "br0.20"
    vm.run("""thermo show | jq '.netbird+={manage:true,networks:["lan"]}' > /root/c.json && thermo apply /root/c.json""", timeout=120)
    assert opens("far", me, 22); vm.run("thermo rollback"); time.sleep(2); assert not opens("far", me, 22) and not opens("far", me, 443)

    step("manage the router, and offer one network")
    apply('.netbird+={manage:true,networks:["lan"]}')
    api("POST", "/api/routes", {"description": "lan", "network_id": "lan", "network": "10.0.10.0/24", "peer": ROUTER["id"], "metric": 9999, "masquerade": False, "enabled": True, "groups": [ALL], "keep_route": False})
    vm.run("ip netns exec far ip route del 10.0.0.0/16 dev wt0")
    lab.wait("the route on the laptop", lambda: opens("far", pc, 80), 60)
    assert opens("far", me, 22) and opens("far", me, 443) and not opens("far", me, 53)
    vm.run("ip netns exec far ip route add 10.0.20.0/24 dev wt0 || true"); assert not opens("far", iot, 80)
    assert not opens("pc", laptop, 22), "devices may not start connections towards NetBird"
    same(before, snapshot(), allowed=('iifname "wt0" ip saddr 100.64.0.0/10',))
    assert nb()["state"] == "up"

    step("a peer that sends from other addresses gets nowhere")
    farkey = vm.run(f"{F} status --json | jq -r .publicKey")
    # The client takes whatever sources the server lists for a peer. Make sure the router's
    # WireGuard lets 10.0.20.77 in from the laptop, so that only the firewall decides.
    print(vm.run("wg show wt0 allowed-ips"))
    vm.run(f"wg set wt0 peer {farkey} allowed-ips {laptop}/32,10.0.20.0/24")
    vm.run("ip -n far addr add 10.0.20.77/32 dev wt0; ip -n iot addr add 10.0.20.77/24 dev eth0")
    vm.run("ip netns exec iot nft add table ip obs; ip netns exec iot nft 'add chain ip obs i { type filter hook input priority -300; }'; "
           "ip netns exec iot nft add rule ip obs i ip daddr 10.0.20.77 tcp sport 22 counter")
    vm.run("ip netns exec pc nft add table ip obs; ip netns exec pc nft 'add chain ip obs i { type filter hook input priority -300; }'; "
           "ip netns exec pc nft add rule ip obs i ip saddr 10.0.20.77 udp dport 9999 counter")
    count = lambda ns: int(vm.run(f"ip netns exec {ns} nft -j list table ip obs | jq -M '[.. | .counter? // empty | .packets] | add'"))
    spoof = lambda: vm.run(f"wg set wt0 peer {farkey} allowed-ips {laptop}/32,10.0.20.0/24; "
                           f"ip netns exec far ncat -s 10.0.20.77 -z -w 2 {me} 22; echo x | ip netns exec far ncat -u -s 10.0.20.77 -w 1 {pc} 9999; true", timeout=30)
    spoof(); spoof()
    assert count("iot") == 0, "the router answered SSH from a source outside NetBird's range"
    assert count("pc") == 0, "the router forwarded a source outside NetBird's range"
    # The same with rules that look only at the interface, to show the test can tell.
    vm.run(f"nft insert rule inet thermopylae input iifname wt0 tcp dport 22 accept comment control; nft insert rule inet thermopylae forward iifname wt0 oifname {lan} accept comment control")
    spoof()
    assert count("iot") > 0 and count("pc") > 0, "the test cannot see a spoofed source getting through"
    for chain in ("input", "forward"):
        for h in re.findall(r'comment "control" # handle (\d+)', vm.run(f"nft -a list chain inet thermopylae {chain}")):
            vm.run(f"nft delete rule inet thermopylae {chain} handle {h}")
    vm.run("ip -n far addr del 10.0.20.77/32 dev wt0; ip -n iot addr del 10.0.20.77/24 dev eth0")

    step("if a setting is not as set, NetBird is stopped, and says why")
    vm.run(f"nft add table inet netbird; systemctl restart {UNIT}")
    lab.wait("the stop", lambda: nb().get("state") == "stopped", 60); s = nb(); print(s)
    assert "firewall table netbird" in s["problem"] and active() != "active" and not opens("far", me, 22)
    assert "stopped" in vm.run("thermo status") and "netbird: stopped: " in vm.run("journalctl -b -u thermo-netd --no-pager -o cat")
    vm.run("nft delete table inet netbird; systemctl restart thermo-netd"); lab.wait("netbird", lambda: nb().get("state") == "up", 90)

    step("a crash of NetBird, of netd, and a restart of the router")
    p = pid(UNIT); vm.run(f"systemctl kill -s KILL {UNIT}"); lab.wait("netbird", lambda: pid(UNIT) not in ("0", p) and active() == "active", 40)
    lab.wait("NetBird again", lambda: nb().get("state") == "up", 60); assert opens("far", me, 22)
    p = pid(UNIT); vm.run("systemctl kill -s KILL thermo-netd"); lab.wait("netd", lambda: nb().get("state") == "up", 40); assert p == pid(UNIT)
    vm.run("sync"); vm.kill(); lab.up(); lab.wans("wan1", "wan2", "wan3"); serve(); far()
    lab.wait("NetBird after the restart", lambda: nb().get("state") == "up", 120)
    lab.wait("the laptop again", lambda: opens("far", me, 22), 60)
    assert "netbird" not in vm.run("nft list tables")

    step("memory, idle and while it carries traffic")
    vm.run("/root/lab dhcp pc", timeout=60); pc = addr("pc")
    vm.run("ip netns exec pc sh -c 'ncat -lk 5001 >/dev/null 2>&1 &'")
    idle = int(vm.run(f"systemctl show -P MemoryCurrent {UNIT}"))
    vm.run(f"head -c 300M /dev/zero | ip netns exec far ncat -w 10 --send-only {pc} 5001", timeout=180)
    peak = int(vm.run(f"systemctl show -P MemoryPeak {UNIT}"))
    print(f"NETBIRD MEMORY: idle {idle >> 20} MiB, peak {peak >> 20} MiB")
    assert peak < 200 << 20

    step("Tailscale next to it: refused while both use the same addresses")
    vm.run("""thermo show | jq '.packages=[{name:"netbird",version:"%s"},{name:"tailscale",version:"1.106.6"}]' > /root/both.json""" % VERSION)
    said = vm.run("thermo check /root/both.json 2>&1", check=False)[1]; print(said); assert "Tailscale (100.64.0.0/10) and NetBird (100.64.0.0/10) overlap" in said

    step("NetBird moves to another range: stopped until the router knows it")
    account = json.loads(api("GET", "/api/accounts"))[0]
    api("PUT", f"/api/accounts/{account['id']}", {"settings": {**account["settings"], "network_range": "10.100.0.0/16"}})
    lab.wait("the stop", lambda: nb().get("state") == "stopped", 90); s = nb(); print(s)
    assert "10.100.0.0/16" in s["problem"] and "100.64.0.0/10" in s["problem"] and not opens("far", me, 22)
    lab.wait("its interface to go", lambda: vm.run("ip link show wt0", check=False)[0] != 0, 30)
    apply('.netbird+={range:"10.100.0.0/16"}')
    lab.wait("NetBird in its new range", lambda: nb().get("state") == "up" and nb()["address"].startswith("10.100."), 90); me = nb()["address"]; print(nb())
    # The laptop keeps its old address until its client starts again, as with real ones.
    vm.run("systemctl restart far", check=False); there = lambda: vm.run(f"{F} status --json | jq -r .netbirdIp", check=False)[1].split("/")[0]
    lab.wait("the laptop's new address", lambda: there().startswith("10.100."), 90); laptop = there()
    lab.wait("the laptop in the new range", lambda: opens("far", me, 22), 60); assert opens("far", me, 443)

    step("both at once, each with its own network")
    for f in ("headscale", "tailscaled", "tailscale"): vm.run(f"curl -fsS -o /root/{f} http://10.0.2.2:8000/{f} && chmod +x /root/{f}", timeout=120)
    vm.run("mkdir -p /root/hs"); lab.put("/root/hs/config.yaml", """server_url: http://192.0.2.1:8081
listen_addr: 0.0.0.0:8081
metrics_listen_addr: 127.0.0.1:9091
noise: {private_key_path: /root/hs/noise.key}
prefixes: {v4: 100.64.0.0/10, v6: fd7a:115c:a1e0::/48}
database: {type: sqlite, sqlite: {path: /root/hs/db.sqlite}}
derp: {server: {enabled: true, region_id: 900, region_code: lab, region_name: lab, stun_listen_addr: "0.0.0.0:3479", private_key_path: /root/hs/derp.key, automatically_add_embedded_derp_region: true, verify_clients: false, ipv4: 192.0.2.1}, urls: [], paths: [], auto_update_enabled: false}
dns: {magic_dns: true, base_domain: tail.example, override_local_dns: false, nameservers: {global: []}}
unix_socket: /root/hs/hs.sock
policy: {mode: database}""")
    # Its relay needs TLS and so does not work here, but it tells everybody their address (STUN).
    # Without that, Tailscale starts its connections again every few seconds.
    tail(); H = "/root/headscale -c /root/hs/config.yaml"; L = "/root/tailscale --socket=/run/laptop/s"
    lab.wait("headscale", lambda: vm.run(f"{H} users list", check=False)[0] == 0)
    vm.run(f"{H} users create me"); tskey = lambda: vm.run(f"{H} preauthkeys create -u 1 --reusable -o json | jq -r .key")
    lab.wait("the tailnet laptop", lambda: vm.run(f"{L} up --login-server http://192.0.2.1:8081 --auth-key {tskey()} --hostname laptop --accept-routes --accept-dns=false --netfilter-mode=off --timeout 20s", check=False, timeout=60)[0] == 0, 60)
    tlaptop = vm.run(f"{L} ip -4")
    print(vm.run("thermo package install tailscale && thermo confirm", timeout=240))
    apply('.tailscale={control_url:"http://192.0.2.1:8081",manage:true,networks:["lan"]}')
    ts = lambda: lab.status().get("tailscale") or {}
    lab.wait("tailscaled", lambda: ts().get("state") == "login", 60)
    lab.put("/root/authkey", tskey()); print(vm.run("thermo tailscale login -key /root/authkey; rm /root/authkey", timeout=120)); print(ts(), nb())
    lab.wait("both", lambda: ts().get("state") == "up" and nb().get("state") == "up", 60); tme = ts()["address"][0]

    def both():
        """Each laptop reaches the router and the PC through its own network, and nothing else."""
        # A relay would tell both sides to send at once, which opens their firewalls. Without one here, each always sends.
        lab.wait("the tailnet", lambda: all([vm.run(f"ping -c1 -W2 {tlaptop}", check=False)[0] == 0, "pong" in vm.run(f"{L} ping --c 2 --timeout 2s {tme}", check=False, timeout=30)[1], opens("tfar", tme, 22)]), 90)
        lab.wait("NetBird", lambda: opens("far", me, 22), 90)
        assert opens("far", me, 443) and opens("tfar", tme, 443) and not opens("far", me, 53) and not opens("tfar", tme, 53)
        dev = lambda to: vm.run(f"ip -j route get {to} | jq -r '.[0].dev'"); assert (dev(laptop), dev(tlaptop)) == ("wt0", "tailscale0")
        assert not opens("pc", laptop, 22) and not opens("pc", tlaptop, 22), "devices may not start connections towards either"
    both(); d = lab.vpn_devices("tailscale")["laptop"]
    assert d["addresses"][0] == tlaptop and d["state"] == "online" and d["os"] == "linux" and d["owner"] and d["added"] and d["rx"] > 0, d
    assert laptop in lab.vpn_devices("netbird")["far"]["addresses"]
    rules = vm.run("nft list chain inet thermopylae input; nft list chain inet thermopylae forward").splitlines()
    assert all("ip saddr 10.100.0.0/16" in l for l in rules if '"wt0"' in l) and sum('"wt0"' in l for l in rules) == 2, rules
    assert all("ip saddr 100.64.0.0/10" in l or "ip6 saddr" in l for l in rules if '"tailscale0"' in l) and sum('"tailscale0"' in l for l in rules) == 4, rules

    step("a NetBird peer cannot pretend to be in the tailnet")
    vm.run("ip netns exec pc nft delete table ip obs 2>/dev/null; ip netns exec pc nft add table ip obs; ip netns exec pc nft 'add chain ip obs i { type filter hook input priority -300; }'; "
           f"ip netns exec pc nft add rule ip obs i ip saddr {tlaptop} udp dport 9999 counter")
    farkey = vm.run(f"{F} status --json | jq -r .publicKey"); vm.run(f"ip -n far addr add {tlaptop}/32 dev wt0; ip netns exec far ip route replace {pc}/32 dev wt0")
    def pretend():
        vm.run(f"wg set wt0 peer {farkey} allowed-ips {laptop}/32,{tlaptop}/32; echo x | ip netns exec far ncat -u -s {tlaptop} -w 1 {pc} 9999; true", timeout=30)
    pretend(); pretend(); assert count("pc") == 0, "NetBird let an address of the tailnet in"
    vm.run(f"nft insert rule inet thermopylae forward iifname wt0 oifname {lan} accept comment control"); pretend(); pretend()
    assert count("pc") > 0, "the test cannot see such a packet getting through"
    for h in re.findall(r'comment "control" # handle (\d+)', vm.run("nft -a list chain inet thermopylae forward")): vm.run(f"nft delete rule inet thermopylae forward handle {h}")
    vm.run(f"ip -n far addr del {tlaptop}/32 dev wt0; ip netns exec far ip route del {pc}/32 dev wt0")

    step("both after a restart of the router")
    vm.run("sync"); vm.kill(); lab.up(); lab.wans("wan1", "wan2", "wan3"); serve(); far(); tail()
    lab.wait("both", lambda: ts().get("state") == "up" and nb().get("state") == "up", 120); both()
    print("both: " + vm.run(f"systemctl show -P MemoryCurrent {UNIT} thermo-tailscale").replace("\n", " "))
    vm.run("thermo package remove tailscale && thermo confirm", timeout=120); lab.wait("Tailscale to go", lambda: vm.run("ip link show tailscale0", check=False)[0] != 0, 30)
    vm.run("thermo package wipe tailscale"); assert opens("far", me, 22) and nb()["state"] == "up", "removing one disturbs the other"

    step("remove it, then its data")
    print(vm.run("thermo package remove netbird")); assert refused("thermo package wipe netbird"), "undoing would bring it back"
    vm.run("thermo confirm"); lab.wait("the removal", lambda: active() != "active" and not nb())
    assert "netbird" not in lab.status() and vm.run("ip link show wt0", check=False)[0] != 0
    same(before, snapshot())
    assert "still here" in vm.run("thermo package") and vm.run("ls /var/lib/netbird")
    print(vm.run("thermo package wipe netbird")); assert vm.run("ls -d /var/lib/netbird", check=False)[0] != 0

    assert vm.run("systemctl --failed --no-legend", check=False)[1] == ""
    print("NETBIRD TEST PASSED")
finally:
    vm.kill(); httpd.shutdown()
