#!/usr/bin/env python3
"""Optional packages, with the real Tailscale and a Headscale server in the lab.
Usage: test_packages.py <raw dev image>   Needs the internet for the downloads."""
import functools, http.server, json, os, platform, shutil, subprocess, sys, threading, time, urllib.request
from router_lab import CONF, Lab
from vm import NATIVE, step

arch = {"x86_64": "amd64", "aarch64": "arm64"}[platform.machine()]
WORK, ROOT, KEYS = "/work/vm/packages", "/work/vm/package-server", "/work/keys"
HEADSCALE, HEADSCALE_SHA = "0.29.8", {"amd64": "4f55dc066924bdc234a4b300c7330df4fbd89d42ba180176b6335d4a3c19759b", "arm64": "0b02e6f23e0fc3cbe679f9fd3abf9933f6c579e1cb7fca94e2d921d15948b755"}
sh = lambda *a, **k: subprocess.run(a, check=True, **k)


def sign(out, key, crt, src=f"{WORK}/tree"):
    sh("bash", "packages/sign", src, out, key, crt, stdout=subprocess.DEVNULL)


def publish(d):
    """Like server/updates/publish-packages, but also what it would refuse."""
    shutil.rmtree(f"{ROOT}/stable/packages", ignore_errors=True); shutil.copytree(d, f"{ROOT}/stable/packages")


for d in (WORK, ROOT): shutil.rmtree(d, ignore_errors=True); os.makedirs(d)
sh("bash", "packages/build", f"{WORK}/tree", "tailscale")  # NetBird has its own test
sign(f"{WORK}/good", f"{KEYS}/packages.key", f"{KEYS}/packages.crt")
sh("openssl", "req", "-x509", "-newkey", "rsa:3072", "-nodes", "-subj", "/CN=stranger/", "-keyout", f"{WORK}/s.key", "-out", f"{WORK}/s.crt", stderr=subprocess.DEVNULL)
sign(f"{WORK}/stranger", f"{WORK}/s.key", f"{WORK}/s.crt")
VERSION = next(p["version"] for p in json.load(open(f"{WORK}/good/index.json"))["packages"] if p["name"] == "tailscale")
FILE = f"tailscale_{VERSION}_{arch}.raw"
# The same programs as an older and a newer version, to update and go back.
# The newer one is signed with the backup key, as if the first had been lost.
OLD, NEW = "1.0.1", "99.0.1"
for v in (OLD, NEW):
    shutil.copytree(f"{WORK}/tree/{FILE[:-4]}", f"{WORK}/{v}/tailscale_{v}_{arch}")
    sh("sed", "-i", f"s/PACKAGE_VERSION=.*/PACKAGE_VERSION={v}/", f"{WORK}/{v}/tailscale_{v}_{arch}/usr/lib/extension-release.d/extension-release.tailscale")
    sh("bash", "-c", "find . -mindepth 2 -type f -print0 | LC_ALL=C sort -z | xargs -0 sha256sum > CONTENT", cwd=f"{WORK}/{v}")
    time.sleep(1); k = "packages-backup" if v == NEW else "packages"; sign(f"{WORK}/s{v}", f"{KEYS}/{k}.key", f"{KEYS}/{k}.crt", f"{WORK}/{v}")
# An image without a signature, and a good one with one changed byte.
sh("mkfs.erofs", "--quiet", f"{ROOT}/unsigned.raw", f"{WORK}/tree/{FILE[:-4]}", stdout=subprocess.DEVNULL)
shutil.copy(f"{WORK}/good/{FILE}", f"{ROOT}/changed.raw")
with open(f"{ROOT}/changed.raw", "r+b") as f: f.seek(9_000_000); b = f.read(4); f.seek(9_000_000); f.write(bytes(x ^ 255 for x in b))
shutil.copy(f"{WORK}/stranger/{FILE}", f"{ROOT}/stranger.raw"); shutil.copy(f"{WORK}/good/{FILE}", f"{ROOT}/good.raw")
shutil.copy(f"{WORK}/s{OLD}/tailscale_{OLD}_{arch}.raw", f"{ROOT}/old.raw")
shutil.copy(f"{WORK}/tree/{FILE[:-4]}/usr/lib/thermopylae-packages/tailscale/tailscaled", f"{ROOT}/tailscaled")
shutil.copy(f"{WORK}/tree/{FILE[:-4]}/usr/lib/thermopylae-packages/tailscale/tailscale", f"{ROOT}/tailscale")
hs = f"/work/cache/headscale_{HEADSCALE}_{arch}"; os.makedirs("/work/cache", exist_ok=True)
if not os.path.exists(hs): urllib.request.urlretrieve(f"https://github.com/juanfont/headscale/releases/download/v{HEADSCALE}/headscale_{HEADSCALE}_linux_{arch}", hs)
sh("sha256sum", "-c", "--quiet", input=f"{HEADSCALE_SHA[arch]}  {hs}\n".encode()); shutil.copy(hs, f"{ROOT}/headscale")


class Quiet(http.server.SimpleHTTPRequestHandler):
    def log_message(self, *a): pass


server = http.server.ThreadingHTTPServer(("127.0.0.1", 8000), functools.partial(Quiet, directory=ROOT)); threading.Thread(target=server.serve_forever, daemon=True).start()

lab = Lab(sys.argv[1], "packages"); vm = lab.vm
IMAGE = f"/var/lib/thermopylae/packages/tailscale/{VERSION}/tailscale.raw"
active = lambda unit="thermo-tailscale": vm.run(f"systemctl is-active {unit}", check=False)[1].splitlines()[-1]
ts = lambda: lab.status().get("tailscale") or {}
fetch = lambda name: vm.run(f"curl -fsS -o /root/{name} http://10.0.2.2:8000/{name}", timeout=120)
refused = lambda cmd: (lambda r: (print(r[1][-400:]), r[0])[1] != 0)(vm.run(cmd, check=False, timeout=240))
# What a client in a namespace can open on the router or behind it.
opens = lambda ns, host, port: vm.run(f"ip netns exec {ns} ncat -z -w 3 {host} {port}", check=False)[0] == 0
pid = lambda unit: vm.run(f"systemctl show -P MainPID {unit}")

try:
    step("a router with two networks")
    lab.up(); lab.install(); good = lab.write("good", CONF)
    vm.run(f"thermo apply {good} && thermo confirm"); lab.wans("wan1", "wan2", "wan3")
    vm.run("/root/lab dhcp pc", timeout=60); vm.run("/root/lab dhcp iot", timeout=60)

    step("no internet, or no version on the server: the page says so, and the system is not degraded")
    def look(why):
        """Look for an update as the web interface does, which fails. The unit really ran: systemd says so in the journal."""
        idle = lambda: not lab.api("update")["check"]["busy"]; lab.wait("the check at the start", idle, 90)
        ran = lambda: int(vm.run("journalctl -b -u thermo-package-fetch@system --no-pager -o cat | grep -c \"Failed with result 'exit-code'\"; true")); n = ran()
        lab.api("update-check"); lab.wait("the check", idle, 90); lab.wait("the unit to end", lambda: ran() == n + 1, 10)
        c = lab.api("update")["check"]; print(c); assert why in c["error"] and not c["busy"], c
        assert vm.run("systemctl is-system-running", check=False)[1] == "running", vm.run("systemctl --failed --no-legend")
    look("offers no version for this router yet")  # as on our server before the first release
    vm.run("nft add table inet cut; nft 'add chain inet cut o { type filter hook output priority 0; }'; nft add rule inet cut o tcp dport 8000 reject")
    look("refused"); vm.run("nft delete table inet cut")
    os.makedirs(f"{ROOT}/stable/{(sd := arch.replace('amd64', 'x86-64'))}")  # a list that nobody signed
    for f in ("SHA256SUMS", "SHA256SUMS.gpg"): open(f"{ROOT}/stable/{sd}/{f}", "w").write(f"{'0' * 64}  thermopylae-os_9.9.9.efi\n")
    look("is refused"); shutil.rmtree(f"{ROOT}/stable/{sd}")

    step("this development image outside our tests, on real hardware or Proxmox: it says that it gets no updates, and asks nobody")
    assert "development" not in lab.api("update") and "development" not in lab.api("packages")  # here, the test answers
    mark = "/sys/class/dmi/id/product_family"; assert vm.run(f"cat {mark}; systemd-detect-virt || true").splitlines() == ["thermopylae-os VM test", "kvm" if NATIVE else "qemu"]
    asks = lambda: int(vm.run("journalctl -b -u 'thermo-package-fetch@*' --no-pager -o cat | grep -c Starting; true"))
    vm.run(f"echo > /run/none; mount --bind /run/none $(realpath {mark}); systemctl restart thermo-netd")  # still a virtual machine, without the mark
    lab.wait("the router", lambda: vm.run("thermo status", check=False)[0] == 0, 60)
    before = asks()  # counted now: until the restart, the router may have asked by itself
    assert lab.api("update")["development"] and lab.api("packages")["development"]
    for cmd in ("thermo update", "thermo package install tailscale", "thermo package"):
        out = vm.run(f"{cmd} 2>&1", check=False)[1]; print(out[:200]); assert "development image, which gets no updates" in out, out
    # The router looks by itself once it runs for a minute and never found an answer. Here it must not.
    lab.wait("a minute", lambda: float(vm.run("cut -d' ' -f1 /proc/uptime")) > 80, 90); lab.wans("wan1", "wan2", "wan3"); time.sleep(15)
    log = vm.run("journalctl -b -u 'thermo-package-fetch@*' -u thermo-netd --no-pager -o short-monotonic | grep 'Starting\\|Started' | tail -8"); print(log); assert asks() == before, log
    vm.run("umount $(realpath /sys/class/dmi/id/product_family); systemctl restart thermo-netd"); lab.wans("wan1", "wan2", "wan3")
    lab.wait("it asks again with the mark", lambda: asks() > before, 90)

    step("images that are refused: unsigned, a stranger's, changed, not an image")
    vm.run("echo nothing > /root/empty.raw")
    for f in ("unsigned.raw", "stranger.raw", "changed.raw"): fetch(f)
    for f in ("unsigned.raw", "stranger.raw", "changed.raw", "empty.raw"):
        assert refused(f"thermo package install tailscale /root/{f}"), f
    assert vm.run("find /var/lib/thermopylae/packages -name '*.raw'") == ""

    step("a list signed by a stranger, and a file that does not match the list")
    publish(f"{WORK}/stranger"); assert refused("thermo package install tailscale")
    publish(f"{WORK}/good"); shutil.copy(f"{ROOT}/stranger.raw", f"{ROOT}/stable/packages/{FILE}"); assert refused("thermo package install tailscale")
    assert vm.run("find /var/lib/thermopylae/packages -name '*.raw'") == "" and not ts()
    vm.run(f"thermo show | jq '.packages=[{{name:\"tailscale\",version:\"{VERSION}\"}}]' > /root/early.json"); assert refused("thermo apply /root/early.json")

    step("install it; unless confirmed, it goes away again")
    publish(f"{WORK}/good"); print(vm.run("thermo package"))
    before = [pid(u) for u in ("thermo-netd", "thermo-dns", "thermo-dhcp", "thermo-api")]
    print(vm.run("thermo package install tailscale", timeout=240)); lab.wait("tailscaled", lambda: ts().get("state") == "login")
    vm.run("thermo rollback"); assert active() != "active" and not ts()
    print(vm.run("thermo package install tailscale && thermo confirm", timeout=240)); lab.wait("tailscaled", lambda: ts().get("state") == "login")
    print(vm.run("thermo status | tail -4")); assert before == [pid(u) for u in ("thermo-netd", "thermo-dns", "thermo-dhcp", "thermo-api")], "installing restarted other services"
    assert vm.run("ls /usr/lib/thermopylae-packages 2>&1", check=False)[0] != 0, "the rest of the system sees the package"
    print(vm.run("systemd-analyze security --no-pager thermo-tailscale | tail -1; journalctl -u thermo-tailscale -p warning --no-pager -n 20 -o cat"))

    step("a tailnet: Headscale at the provider, a laptop far away")
    for f in ("headscale", "tailscaled", "tailscale"): fetch(f)
    vm.run("chmod +x /root/headscale /root/tailscaled /root/tailscale; mkdir -p /root/hs")
    lab.put("/root/hs/config.yaml", """server_url: http://192.0.2.1:8080
listen_addr: 0.0.0.0:8080
noise: {private_key_path: /root/hs/noise.key}
prefixes: {v4: 100.64.0.0/10, v6: fd7a:115c:a1e0::/48}
database: {type: sqlite, sqlite: {path: /root/hs/db.sqlite}}
derp: {server: {enabled: false}, urls: [], paths: [/root/hs/derp.yaml], auto_update_enabled: false}
dns: {magic_dns: true, base_domain: tail.example, override_local_dns: false, nameservers: {global: []}}
unix_socket: /root/hs/hs.sock
policy: {mode: database}""")
    lab.put("/root/hs/derp.yaml", """regions:
  900: {regionid: 900, regioncode: lab, regionname: lab, nodes: [{name: a, regionid: 900, hostname: 192.0.2.1, ipv4: 192.0.2.1, stunport: -1, derpport: 4443}]}""")
    # Not in "vps": Tailscale ignores addresses in 100.64.0.0/10, and that is where vps is.
    vm.run("""ip netns add far; ip link add f8 type veth peer name f9; ip link set f8 netns isp name f0; ip link set f9 netns far name eth0
ip -n isp addr add 198.18.5.1/30 dev f0; ip -n isp link set f0 up; ip -n far addr add 198.18.5.2/30 dev eth0; ip -n far link set eth0 up; ip -n far link set lo up; ip -n far route add default via 198.18.5.1""")
    vm.run("systemd-run -q --unit hs ip netns exec isp /root/headscale -c /root/hs/config.yaml serve"); H = "/root/headscale -c /root/hs/config.yaml"
    lab.wait("headscale", lambda: vm.run(f"{H} users list", check=False)[0] == 0)
    vm.run(f"{H} users create me"); key = lambda: vm.run(f"{H} preauthkeys create -u 1 --reusable -o json | jq -r .key")
    vm.run("""systemd-run -q --unit laptop -p RuntimeDirectory=laptop unshare -m sh -c 'mount -t tmpfs none /sys/fs/cgroup; exec ip netns exec far /root/tailscaled --no-logs-no-support --tun=ts0 --statedir=/root/laptop --socket=/run/laptop/s --port=41642'""")
    L = "/root/tailscale --socket=/run/laptop/s"
    lab.wait("the laptop", lambda: vm.run(f"{L} up --login-server http://192.0.2.1:8080 --auth-key {key()} --hostname laptop --accept-routes --accept-dns=false --netfilter-mode=off --timeout 20s", check=False, timeout=60)[0] == 0)
    laptop = vm.run(f"{L} ip -4")

    step("join with a key, which is not kept")
    vm.run("""thermo show | jq '.tailscale={control_url:"http://192.0.2.1:8080"}' > /root/t.json; thermo apply /root/t.json && thermo confirm""")
    k = key(); lab.put("/root/authkey", k); print(vm.run("thermo tailscale login -key /root/authkey", timeout=120)); s = ts(); print(s)
    assert s["state"] == "up" and s["name"] == "gate.tail.example" and s["address"]; me = s["address"][0]
    vm.run("rm /root/authkey"); assert vm.run(f"grep -rlF '{k}' /var/lib/thermopylae /var/lib/tailscale /run/thermopylae; journalctl -b | grep -cF '{k}'", check=False)[1] == "0"
    up = lambda: vm.run(f"{L} ping --c 3 --timeout 3s {me}", check=False, timeout=40)[1].count("pong") > 0
    meet = lambda: vm.run(f"ping -c2 -W2 {laptop}", check=False)[0] == 0
    lab.wait("a direct connection", lambda: meet() or up(), 60)

    step("nothing is open towards the tailnet until it is allowed")
    assert not opens("far", me, 22) and not opens("far", me, 443) and not opens("far", me, 53)
    vm.run("ip netns exec pc ncat -lk 80 </dev/null >/dev/null 2>&1 & ip netns exec iot ncat -lk 80 </dev/null >/dev/null 2>&1 &")
    addr = lambda ns: vm.run(f"ip -n {ns} -j -4 a show eth0 | jq -r '.[0].addr_info[0].local'"); pc, iot = addr("pc"), addr("iot")
    assert opens("pc", "10.0.10.1", 22)
    vm.run(f"ip netns exec far ip route add 10.0.0.0/16 dev ts0 || true"); assert not opens("far", pc, 80)

    step("manage the router, and offer one network")
    vm.run("""thermo show | jq '.tailscale+={manage:true,networks:["lan"]}' > /root/t.json; thermo apply /root/t.json && thermo confirm""")
    lab.wait("the routes", lambda: "10.0.10.0/24" in vm.run(f"{H} nodes list-routes"))
    node = vm.run(f"{H} nodes list -o json | jq -rM '.[] | select(.given_name==\"gate\") | .id'"); vm.run(f"{H} nodes approve-routes -i {node} -r 10.0.10.0/24")
    vm.run("ip netns exec far ip route del 10.0.0.0/16 dev ts0"); lab.wait("the route", lambda: meet() and "10.0.10.0/24" in vm.run("ip -n far route show table all"), 60)
    assert opens("far", me, 22) and opens("far", me, 443) and not opens("far", me, 53)
    lab.wait("the PC", lambda: opens("far", pc, 80), 30); assert not opens("far", iot, 80)
    vm.run("ip netns exec far ip route add 10.0.20.0/24 dev ts0"); assert not opens("far", iot, 80)
    assert not opens("pc", laptop, 22) and "table inet thermopylae" in vm.run("nft list tables") and "ts-" not in vm.run("nft list ruleset")
    # Only from the tailnet's own addresses: its server decides which other sources a peer may use.
    rules = [l for l in vm.run("nft list chain inet thermopylae input; nft list chain inet thermopylae forward").splitlines() if '"tailscale0"' in l]
    assert len(rules) == 4 and all("ip saddr 100.64.0.0/10" in l or "ip6 saddr fd7a:115c:a1e0::/48" in l for l in rules), rules
    print(vm.run("thermo status | tail -4; systemctl show thermo-tailscale -p MemoryCurrent; ip rule"))

    step("a crash of tailscaled, of netd, and a restart of the router")
    p = pid("thermo-tailscale"); vm.run("systemctl kill -s KILL thermo-tailscale"); lab.wait("tailscaled", lambda: pid("thermo-tailscale") not in ("0", p) and active() == "active", 40)
    time.sleep(4); lab.wait("the tailnet", lambda: ts().get("state") == "up", 40)
    p = pid("thermo-tailscale"); vm.run("systemctl kill -s KILL thermo-netd"); lab.wait("netd", lambda: ts().get("state") == "up", 40); assert p == pid("thermo-tailscale")

    step("update, and go back to an older version from a file")
    shutil.copy(f"{WORK}/s{NEW}/tailscale_{NEW}_{arch}.raw", ROOT); publish(f"{WORK}/s{NEW}")
    assert f"update to {NEW}" in vm.run("thermo package"); print(vm.run("thermo package install tailscale && thermo confirm", timeout=240))
    lab.wait("the new one", lambda: ts().get("state") == "up", 40); assert vm.run("readlink /run/thermopylae/packages/tailscale").endswith(NEW)
    fetch("old.raw"); print(vm.run("thermo package install tailscale /root/old.raw", timeout=240)); lab.wait("the old one", lambda: vm.run("readlink /run/thermopylae/packages/tailscale").endswith(OLD))
    vm.run("thermo rollback"); assert vm.run("readlink /run/thermopylae/packages/tailscale").endswith(NEW); lab.wait("the new one", lambda: ts().get("state") == "up", 40)
    publish(f"{WORK}/good"); assert "older list" in vm.run("thermo package 2>&1")

    step("someone replaces the image on the disk: it does not start, and routing goes on")
    bad = f"/var/lib/thermopylae/packages/tailscale/{NEW}/tailscale.raw"
    vm.run(f"cp {bad} /root/new.raw; cp /root/unsigned.raw {bad}; sync"); vm.kill(); lab.up()
    assert vm.run("ls /run/thermopylae/applied.json"); lab.wans("wan1", "wan2", "wan3"); assert active() != "active" and ts()["state"] == "starting"
    vm.run(f"cp /root/new.raw {bad}; sync"); vm.kill(); lab.up(); lab.wait("tailscaled", lambda: ts().get("state") in ("up", "login", "starting") and active() == "active", 60)
    vm.run(f"rm {bad}; sync"); vm.kill(); lab.up(); lab.wans("wan1", "wan2", "wan3"); assert active() != "active" and not ts()

    step("the same over the web interface's requests")
    PW = "correct horse"; vm.run(f"useradd -m -G wheel admin; echo 'admin:{PW}' | chpasswd")
    vm.run("/root/lab dhcp pc", timeout=60)  # the restarts took its address
    api = lambda m, path, body=None: vm.run(f"ip netns exec pc curl -sk -m 60 -b /root/jar -c /root/jar -X {m} -H 'Content-Type: application/json' " + (f"-d '{json.dumps(body)}' " if body is not None else "") + f"-w '\\n%{{http_code}}' https://10.0.10.1{path}", timeout=90).splitlines()
    assert api("GET", "/api/packages")[-1] == "401" and api("POST", "/api/login", {"user": "admin", "password": PW})[-1] == "204"
    publish(f"{WORK}/s{NEW}"); assert api("POST", "/api/packages/fetch", {"name": "tailscale"})[-1] == "204"
    def info(): return json.loads(api("GET", "/api/packages")[0])["packages"][0]
    lab.wait("the download", lambda: not info()["fetch"]["busy"], 60); p = info(); print(p)
    assert p["version"] == NEW and NEW in p["versions"] and not p["fetch"].get("error") and not p["unsafe"]
    assert api("POST", "/api/packages/fetch", {"name": "../x"})[-1] == "404" and api("POST", "/api/packages/wipe", {"name": "tailscale"})[-1] == "409"

    step("remove it, then its data")
    print(vm.run("thermo package remove tailscale")); assert refused("thermo package wipe tailscale"), "undoing would bring it back"
    vm.run("thermo confirm"); assert "still here" in vm.run("thermo package") and vm.run("ls /var/lib/tailscale")
    print(vm.run("thermo package wipe tailscale")); assert vm.run("ls -d /var/lib/tailscale", check=False)[0] != 0
    assert vm.run("systemctl --failed --no-legend", check=False)[1] == ""
    print("PACKAGES TEST PASSED")
finally:
    vm.kill(); server.shutdown()
