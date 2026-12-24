#!/usr/bin/env python3
"""Tailscale next to NetBird, each in its own part of 100.64.0.0/10: a tailnet in
100.64.0.0/16 with Headscale, and NetBird in 100.91.0.0/16 with its real server.
Usage: test_vpn_ranges.py <raw dev image>   Needs the internet for the downloads.
What the two do on their own is in test_packages.py and test_netbird.py. As there,
NetBird's server is built from its tag and only ever runs in this test's VM."""
import ast, functools, http.server, json, os, platform, re, shutil, subprocess, sys, threading, urllib.request
from router_lab import CONF, Lab
from vm import step

arch = {"x86_64": "amd64", "aarch64": "arm64"}[platform.machine()]
WORK, ROOT, KEYS = "/work/vm/ranges", "/work/vm/ranges-server", "/work/keys"
REPO = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
read = lambda path, line: re.search(line, open(f"{REPO}/{path}").read(), re.M)[1]
VERSION = read("packages/netbird/recipe", r"^version=(\S+)$")
SERVER_COMMIT = ast.literal_eval(read("tests/vm/test_netbird.py", r"^SERVER_COMMIT = (\{.*\})\[VERSION\]$"))[VERSION]
HEADSCALE, HEADSCALE_SHA = ast.literal_eval(read("tests/vm/test_packages.py", r"^HEADSCALE, HEADSCALE_SHA = (.*)$"))
TAILNET, NETBIRD = "100.64.0.0/16", "100.91.0.0/16"
sh = lambda *a, **k: subprocess.run(a, check=True, **k)

for d in (WORK, ROOT): shutil.rmtree(d, ignore_errors=True); os.makedirs(d)
sh("bash", "packages/build", f"{WORK}/tree", "netbird", "tailscale", stdout=subprocess.DEVNULL)
sh("bash", "packages/sign", f"{WORK}/tree", f"{WORK}/good", f"{KEYS}/packages.key", f"{KEYS}/packages.crt", stdout=subprocess.DEVNULL)
os.makedirs(f"{ROOT}/stable"); shutil.copytree(f"{WORK}/good", f"{ROOT}/stable/packages")
for p, files in (("netbird", ["netbird"]), ("tailscale", ["tailscaled", "tailscale"])):
    tree = next(d for d in os.listdir(f"{WORK}/tree") if d.startswith(p + "_") and d.endswith("_" + arch))
    for f in files: shutil.copy(f"{WORK}/tree/{tree}/usr/lib/thermopylae-packages/{p}/{f}", f"{ROOT}/{f}")
os.makedirs("/work/cache", exist_ok=True)
server, src = f"/work/cache/netbird-server_{VERSION}_{arch}", f"/work/cache/netbird-src-{VERSION}"
if not os.path.exists(server):
    shutil.rmtree(src, ignore_errors=True)
    sh("git", "clone", "-q", "--depth", "1", "--branch", f"v{VERSION}", "https://github.com/netbirdio/netbird.git", src, stderr=subprocess.DEVNULL)
    assert subprocess.run(["git", "-C", src, "rev-parse", "HEAD"], capture_output=True, text=True).stdout.strip() == SERVER_COMMIT, "the tag moved"
    sh("go", "build", "-mod=readonly", "-trimpath", "-o", server + ".new", "./combined", cwd=src, env={**os.environ, "CGO_ENABLED": "1", "GOFLAGS": "-buildvcs=false"})
    os.rename(server + ".new", server)
shutil.copy(server, f"{ROOT}/netbird-server"); hs = f"/work/cache/headscale_{HEADSCALE}_{arch}"
if not os.path.exists(hs): urllib.request.urlretrieve(f"https://github.com/juanfont/headscale/releases/download/v{HEADSCALE}/headscale_{HEADSCALE}_linux_{arch}", hs)
sh("sha256sum", "-c", "--quiet", input=f"{HEADSCALE_SHA[arch]}  {hs}\n".encode()); shutil.copy(hs, f"{ROOT}/headscale")


class Quiet(http.server.SimpleHTTPRequestHandler):
    def log_message(self, *a): pass


httpd = http.server.ThreadingHTTPServer(("127.0.0.1", 8000), functools.partial(Quiet, directory=ROOT)); threading.Thread(target=httpd.serve_forever, daemon=True).start()

lab = Lab(sys.argv[1], "ranges"); vm = lab.vm
nb = lambda: lab.status().get("netbird") or {}
ts = lambda: lab.status().get("tailscale") or {}
opens = lambda ns, host, port, v="": vm.run(f"ip netns exec {ns} ncat {v} -z -w 3 {host} {port}", check=False)[0] == 0
api = lambda m, path, body=None: vm.run(f"ip netns exec isp curl -fsS -m 30 -X {m} -H \"Authorization: Token $(cat /root/nb/pat)\" -H 'Content-Type: application/json' "
                                        + (f"-d '{json.dumps(body)}' " if body is not None else "") + f"http://192.0.2.1:8080{path}", timeout=60)
apply = lambda change: vm.run(f"thermo show | jq '{change}' > /root/c.json && thermo apply /root/c.json && thermo confirm", timeout=120)
F, H = "/root/netbird --daemon-addr unix:///run/far/s", "/root/headscale -c /root/hs/config.yaml"
T = lambda name: f"/root/tailscale --socket=/run/{name}/s"
part = lambda address, r: address.startswith(r.removesuffix("0.0/16"))


def away(ns, n):
    """A place far away, as a namespace behind the provider."""
    vm.run(f"""ip netns add {ns}; ip link add {ns}0 type veth peer name {ns}1; ip link set {ns}0 netns isp; ip link set {ns}1 netns {ns} name eth0
ip -n isp addr add 198.18.{n}.1/30 dev {ns}0; ip -n isp link set {ns}0 up; ip -n {ns} addr add 198.18.{n}.2/30 dev eth0; ip -n {ns} link set eth0 up; ip -n {ns} link set lo up; ip -n {ns} route add default via 198.18.{n}.1""")


def tailscaled(name, n):
    away(name, n)
    vm.run(f"""systemd-run -q --unit {name} -p RuntimeDirectory={name} unshare -m sh -c 'mount -t tmpfs none /sys/fs/cgroup; exec ip netns exec {name} /root/tailscaled --no-logs-no-support --tun=ts0 --statedir=/root/{name} --socket=/run/{name}/s --port=41642'""")


def join(name):
    """Bring a device into the tailnet, and return its IPv4 address."""
    lab.wait(name, lambda: vm.run(f"{T(name)} up --login-server http://192.0.2.1:8081 --auth-key {tskey()} --hostname {name} --accept-dns=false --netfilter-mode=off --timeout 20s", check=False, timeout=60)[0] == 0, 60)
    return vm.run(f"{T(name)} ip -4")


def world():
    """The two servers and the laptops. Their data stays over a restart."""
    vm.run("systemd-run -q --unit nbserver -E NB_DISABLE_GEOLOCATION=true -E NB_SETUP_PAT_ENABLED=true ip netns exec isp /root/netbird-server -c /root/nb/config.yaml")
    vm.run(f"systemd-run -q --unit hs ip netns exec isp {H} serve")
    away("far", 5); tailscaled("laptop", 6); tailscaled("stray", 7)
    vm.run("systemd-run -q --unit far -p RuntimeDirectory=far -E NB_STATE_DIR=/root/far -E NB_DISABLE_SSH_CONFIG=true ip netns exec far /root/netbird service run --daemon-addr unix:///run/far/s --log-file console")


def meets(name, address):
    """A device of the tailnet and the router have a connection. There is no relay to tell both to start, so both send."""
    return all([vm.run(f"ping -c1 -W2 {address}", check=False)[0] == 0, "pong" in vm.run(f"{T(name)} ping --c 2 --timeout 2s {tme}", check=False, timeout=30)[1]])


def both():
    """Each laptop reaches the router through its own network."""
    lab.wait("the tailnet", lambda: meets("laptop", laptop) and opens("laptop", tme, 22), 90)
    lab.wait("NetBird", lambda: opens("far", me, 22), 90)
    assert opens("laptop", tme, 443) and opens("far", me, 443) and not opens("laptop", tme, 53) and not opens("far", me, 53)
    dev = lambda to: vm.run(f"ip -j route get {to} | jq -r '.[0].dev'"); assert (dev(laptop), dev(far)) == ("tailscale0", "wt0")


def control(dev):
    """Lets everything in from one interface, to show that only the firewall kept it out."""
    vm.run(f"nft insert rule inet thermopylae input iifname {dev} tcp dport 22 accept comment control")


def uncontrol():
    for h in re.findall(r'comment "control" # handle (\d+)', vm.run("nft -a list chain inet thermopylae input")): vm.run(f"nft delete rule inet thermopylae input handle {h}")


try:
    step("a router with both packages, once their ranges are apart")
    lab.up(); lab.install(); good = lab.write("good", CONF)
    vm.run(f"thermo apply {good} && thermo confirm"); lab.wans("wan1", "wan2", "wan3")
    print(vm.run("thermo package install netbird && thermo confirm", timeout=240)); print(vm.run("thermo show | jq -cM .packages"))
    code, said = vm.run("thermo package install tailscale 2>&1", check=False, timeout=240); print(said)
    assert code != 0 and "Tailscale (100.64.0.0/10) and NetBird (100.64.0.0/10) overlap" in said, "both in the same range"
    apply(f'.netbird={{management_url:"http://192.0.2.1:8080",manage:true,range:"{NETBIRD}"}}')

    step("ranges that overlap are refused, and the message names both")
    packages = json.loads(vm.run("thermo show | jq -cM .packages")) + [{"name": "tailscale", "version": read("packages/tailscale/recipe", r"^version=(\S+)$")}]
    def check(tail, bird, lan=None):
        """What the router says to a configuration with these two ranges."""
        c = json.loads(vm.run("thermo show | jq -cM .")); c["packages"] = packages; c["netbird"]["range"] = bird
        c["tailscale"] = {"control_url": "http://192.0.2.1:8081", **({"range": tail} if tail else {})}
        if lan: c["networks"][1].update(address=lan, dhcp={"start": lan.replace(".1/24", ".100"), "end": lan.replace(".1/24", ".200")})
        lab.put("/root/r.json", json.dumps(c)); code, said = vm.run("thermo check /root/r.json 2>&1", check=False); print(f"{tail} {bird} {lan}: {said}")
        return code, said
    for tail, bird in ((None, NETBIRD), ("100.91.0.0/16", NETBIRD), ("100.80.0.0/12", NETBIRD), ("100.91.7.0/24", NETBIRD), (TAILNET, "100.64.0.0/10")):
        code, said = check(tail, bird); assert code != 0 and "overlap" in said and "Tailscale" in said and "NetBird" in said, said
    code, said = check(TAILNET, NETBIRD, "100.64.20.1/24"); assert code != 0 and "overlap" in said and "Tailscale" in said and "iot" in said, said
    for tail in ("10.5.0.0/16", "100.64.0.0/25", "100.64.1.0/16"):
        code, said = check(tail, NETBIRD); assert code != 0 and "tailscale: the range" in said, said
    code, said = check(TAILNET, NETBIRD); assert code == 0, said
    # A network of one's own may use what Tailscale leaves free.
    code, said = check(TAILNET, NETBIRD, "100.80.20.1/24"); assert code == 0, said

    step("Headscale with a pool, NetBird's server with its range, and two laptops far away")
    for f in ("netbird-server", "netbird", "headscale", "tailscaled", "tailscale"): vm.run(f"curl -fsS -o /root/{f} http://10.0.2.2:8000/{f} && chmod +x /root/{f}", timeout=120)
    vm.run("mkdir -p /root/hs /root/nb/data && umask 077 && head -c 32 /dev/urandom | base64 > /root/nb/enc")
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
    lab.put("/root/hs/config.yaml", f"""server_url: http://192.0.2.1:8081
listen_addr: 0.0.0.0:8081
metrics_listen_addr: 127.0.0.1:9091
noise: {{private_key_path: /root/hs/noise.key}}
prefixes: {{v4: {TAILNET}, v6: fd7a:115c:a1e0::/48}}
database: {{type: sqlite, sqlite: {{path: /root/hs/db.sqlite}}}}
derp: {{server: {{enabled: true, region_id: 900, region_code: lab, region_name: lab, stun_listen_addr: "0.0.0.0:3479", private_key_path: /root/hs/derp.key, automatically_add_embedded_derp_region: true, verify_clients: false, ipv4: 192.0.2.1}}, urls: [], paths: [], auto_update_enabled: false}}
dns: {{magic_dns: true, base_domain: tail.example, override_local_dns: false, nameservers: {{global: []}}}}
unix_socket: /root/hs/hs.sock
policy: {{mode: database}}""")
    world()
    lab.wait("the NetBird server", lambda: vm.run("ip netns exec isp curl -fsS http://192.0.2.1:8080/api/instance", check=False)[0] == 0, 60)
    vm.run("""ip netns exec isp curl -fsS -X POST http://192.0.2.1:8080/api/setup -H 'Content-Type: application/json' """
           """-d "{\\"email\\":\\"admin@lab.test\\",\\"password\\":\\"Lab-$(head -c 9 /dev/urandom | base64 | tr -dc A-Za-z0-9)-1\\",\\"name\\":\\"admin\\",\\"create_pat\\":true}" """
           """| jq -r .personal_access_token > /root/nb/pat; chmod 600 /root/nb/pat; [ -s /root/nb/pat ]""")
    account = json.loads(api("GET", "/api/accounts"))[0]
    api("PUT", f"/api/accounts/{account['id']}", {"settings": {**account["settings"], "network_range": NETBIRD}})
    key = lambda: json.loads(api("POST", "/api/setup-keys", {"name": "lab", "type": "one-off", "expires_in": 86400, "auto_groups": [], "usage_limit": 1}))["key"]
    lab.wait("the laptop's NetBird", lambda: vm.run("ls /run/far/s", check=False)[0] == 0)
    vm.run(f"{F} up -m http://192.0.2.1:8080 --setup-key {key()} -n far --disable-dns", timeout=90)
    lab.wait("the laptop in NetBird", lambda: "Connected" in vm.run(f"{F} status", check=False)[1], 60)
    far = vm.run(f"{F} status --json | jq -r .netbirdIp").split("/")[0]
    lab.wait("headscale", lambda: vm.run(f"{H} users list", check=False)[0] == 0)
    vm.run(f"{H} users create me"); tskey = lambda: vm.run(f"{H} preauthkeys create -u 1 --reusable -o json | jq -r .key")
    laptop = join("laptop"); print("laptops:", laptop, far); assert part(laptop, TAILNET) and part(far, NETBIRD)

    step("both reach the router, each through its own network")
    lab.wait("netbird", lambda: nb().get("state") == "login", 60)
    lab.put("/root/key", key()); print(vm.run("thermo netbird login -key /root/key; rm /root/key", timeout=180))
    # First the range, then the package: the other way round, the two would overlap.
    apply(f'.tailscale={{control_url:"http://192.0.2.1:8081",manage:true,range:"{TAILNET}"}} | .packages={json.dumps(packages)}')
    lab.wait("tailscaled", lambda: ts().get("state") == "login", 60)
    lab.put("/root/key", tskey()); print(vm.run("thermo tailscale login -key /root/key; rm /root/key", timeout=120))
    lab.wait("both", lambda: ts().get("state") == "up" and nb().get("state") == "up", 60); print(ts(), nb())
    tme, me = ts()["address"][0], nb()["address"]; assert part(tme, TAILNET) and part(me, NETBIRD) and not ts().get("problem"), ts()
    both()
    rules = vm.run("nft list chain inet thermopylae input; nft list chain inet thermopylae forward").splitlines()
    for name, r in (("tailscale0", TAILNET), ("wt0", NETBIRD)):
        mine = [l for l in rules if f'"{name}"' in l]; print("\n".join(mine)); assert mine and all(f"ip saddr {r}" in l or name == "tailscale0" and "ip6 saddr fd7a:115c:a1e0::/48" in l for l in mine), mine

    step("a NetBird device with an address of the tailnet is refused")
    free = "100.64.200.7"; farkey = vm.run(f"{F} status --json | jq -r .publicKey")
    vm.run(f"ip -n far addr add {free}/32 dev wt0; ip route add {free}/32 dev wt0")  # so that an answer would come back
    def pretend():
        # Its own WireGuard would drop it, unless NetBird's server allowed the address: so allow it here.
        vm.run(f"wg set wt0 peer {farkey} allowed-ips {far}/32,{free}/32"); return vm.run(f"ip netns exec far ncat -s {free} -z -w 3 {me} 22", check=False)[0] == 0
    assert not pretend() and not pretend(); assert opens("far", me, 22), "its own address has to work meanwhile"
    control("wt0"); assert pretend() or pretend(), "the test cannot see such a device getting in"; uncontrol(); assert not pretend()
    vm.run(f"ip -n far addr del {free}/32 dev wt0; ip route del {free}/32 dev wt0; wg set wt0 peer {farkey} allowed-ips {far}/32")

    step("a Tailscale device outside the range, with an address of NetBird's, is refused and named")
    # A device that joined under another pool keeps its address, like one from before the pool was set.
    vm.run(f"sed -i 's|v4: {TAILNET}|v4: {NETBIRD}|' /root/hs/config.yaml; systemctl stop hs; systemd-run -q --unit hs ip netns exec isp {H} serve")
    lab.wait("headscale", lambda: vm.run(f"{H} users list", check=False)[0] == 0)
    # Tailscale tries only port 443 for as long as its last try was recent, and this server has none: so start it anew.
    vm.run("systemctl restart thermo-tailscale laptop", timeout=60)
    stray = join("stray"); print("stray:", stray); assert part(stray, NETBIRD) and stray not in (far, me)
    lab.wait("the notice", lambda: "stray" in (ts().get("problem") or "") and ts()["state"] == "up", 60); s = ts(); print(s)
    assert TAILNET in s["problem"] and "laptop" not in s["problem"] and "this router" not in s["problem"] and s["state"] == "up"
    assert s["problem"] in vm.run("thermo status"), "the command line does not say it"
    # The router's way to that address leads to NetBird, so an answer would never come back. Give it one, so that only the firewall is left to refuse.
    print(vm.run(f"ip rule; ip route get {stray}; ip route show table 52", check=False)[1])
    way = lambda: vm.run(f"ip rule add pref 1 to {stray} lookup 52; ip route get {stray} | grep tailscale0"); way()
    lab.wait("a connection with it", lambda: meets("stray", stray), 60)
    assert not opens("stray", tme, 22) and not opens("stray", tme, 443)
    control("tailscale0"); assert opens("stray", tme, 22), "the test cannot see such a device getting in"; uncontrol(); assert not opens("stray", tme, 22)
    # Over IPv6 it has a normal address of the tailnet, and the message says so.
    tme6 = next(a for a in ts()["address"] if ":" in a); print("over IPv6:", opens("stray", tme6, 22, "-6")); assert "over IPv4" in s["problem"]
    both()

    step("all of it after a restart of the router")
    vm.run("sync"); vm.kill(); lab.up(); lab.wans("wan1", "wan2", "wan3"); world()
    lab.wait("both", lambda: ts().get("state") == "up" and nb().get("state") == "up", 120); both()
    lab.wait("the notice", lambda: "stray" in (ts().get("problem") or ""), 60); way(); lab.wait("a connection with the stray", lambda: meets("stray", stray), 60); assert not opens("stray", tme, 22)

    step("once the device is gone from the tailnet, so is the notice")
    node = vm.run(f"{H} nodes list -o json | jq -rM '.[] | select(.given_name==\"stray\") | .id'"); vm.run(f"{H} nodes delete -i {node} --force")
    lab.wait("the notice to go", lambda: ts().get("state") == "up" and not ts().get("problem"), 60); both()
    # Without a version on the update server, the daily look for one fails: not a matter of the VPNs.
    assert vm.run("systemctl --failed --no-legend | grep -v thermo-package-fetch@system", check=False)[1] == ""
    print("VPN RANGES TEST PASSED")
finally:
    vm.kill(); httpd.shutdown()
