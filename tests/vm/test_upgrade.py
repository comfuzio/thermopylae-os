#!/usr/bin/env python3
"""A router set up on the public 0.2.0, with much of what it can do, is updated to this version:
several VLANs and internet lines, PPPoE, a provider VPN, a WireGuard server, port forwards, DNS
blocking, containers, Suricata, CrowdSec, alerts, an administrator login and changed files in /etc.
Nothing of it may be lost, no secret may change, and a way back to 0.2.0 must still work and cope
with settings it does not know.
Usage: test_upgrade.py <raw dev image of 0.2.0> <update directory of this version>
Needs the internet to build the optional packages; nothing reaches a real router or service."""
import copy, functools, http.server, json, os, shutil, subprocess, sys, threading
from router_lab import CONF, W1, Lab
from ctrimage import build as ctrbuild
from vm import ARCH, install_log, step

old, new = sys.argv[1:3]
root = "/work/vm/upgrade"
arch = {"x86_64": "x86-64", "aarch64": "arm64"}[ARCH]
pkgarch = {"x86_64": "amd64", "aarch64": "arm64"}[ARCH]
KEYS = "/work/keys"
shutil.rmtree(root, ignore_errors=True); os.makedirs(root)
REF = "localhost/thermo-test:1"
ctrbuild(f"{root}/v1.tar", REF, "1")
sh = lambda *a, **k: subprocess.run(a, check=True, **k)

# Build and sign the optional packages once (needs the internet), cached across runs, and serve them.
pkgcache = "/work/vm/pkgcache"
if not os.path.isdir(pkgcache):
    for name in ("crowdsec", "suricata"):
        sh("bash", "packages/build", "/work/vm/pkgtree", name, stdout=subprocess.DEVNULL)
    sh("bash", "packages/sign", "/work/vm/pkgtree", pkgcache, f"{KEYS}/packages.key", f"{KEYS}/packages.crt", stdout=subprocess.DEVNULL)
shutil.copytree(pkgcache, f"{root}/pkgs")


class Quiet(http.server.SimpleHTTPRequestHandler):
    def log_message(self, *a): pass


# A plain file server for the container image and the packages, beside Caddy (which serves the update).
tarsrv = http.server.ThreadingHTTPServer(("127.0.0.1", 8001), functools.partial(Quiet, directory=root))
threading.Thread(target=tarsrv.serve_forever, daemon=True).start()

# Serve this version as the update the old router pulls (it checks 10.0.2.2:8000).
print(subprocess.run(["bash", "server/updates/publish", new, root, "stable", arch], check=True, capture_output=True, text=True).stdout.strip())
caddy = subprocess.Popen(["caddy", "run", "--config", "server/updates/Caddyfile", "--adapter", "caddyfile"], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
                         env={**os.environ, "UPDATES_SITE": "http://:8000", "UPDATES_ROOT": root, "XDG_DATA_HOME": "/work/vm/caddy2", "XDG_CONFIG_HOME": "/work/vm/caddy2"})

lab = Lab(old, "upgrade"); vm, status, wait = lab.vm, lab.status, lab.wait
vm.mem = 3072  # a richer config than the old small-setup test
PPPOE = "pppoe-secret-77"; ADMIN = "admin-Password-9"; USER = "boss"  # a fresh name, not a reserved system account
PRIV, PUB = "YNXtAzepDqRv9H52osJVDQnznT5AM11eCC3ESpwSt04=", "Z1XXLsKYkYxuiYjJIkRvtIKFepCYHTgON+GwPq7SOV4="
ETC_ADDED, ETC_SSHD = "/etc/thermo-test.conf", "/etc/ssh/sshd_config.d/90-upgrade-test.conf"

version = lambda: vm.run(". /etc/os-release; echo $IMAGE_VERSION")
wan2 = lambda: next(x for x in status()["wans"] if x["port"] == "wan2")
stored = lambda: vm.run("cd /var/lib/thermopylae/gen && find . -type f | sort | xargs sha256sum")
running = lambda name: any(c.get("name") == name and c.get("state") == "running" for c in (status().get("containers") or {}).get("list", []))
installed = lambda: {p if isinstance(p, str) else p.get("name") for p in (json.loads(vm.run("thermo show")).get("packages") or [])}


def install(name):
    raw = next(f for f in vm.run("ls /root/p").split() if name in f and f.endswith(f"{pkgarch}.raw"))
    vm.run(f"thermo package install {name} /root/p/{raw} && thermo confirm", timeout=300)


def works():
    vm.run("/root/lab pppoe %s 835 1500 198.18.5.10" % PPPOE); vm.run("/root/lab dhcp pc", timeout=60)
    wait("the internet over PPPoE", lambda: wan2()["up"] and set(lab.sources("pc")) == {W1, "198.18.5.10"}, 90)
    wait("the container answers the LAN", lambda: running("web") and vm.run("ip netns exec pc curl -sS -m3 -o /dev/null -w '%{http_code}' http://10.89.0.10/", check=False)[1].strip() == "200", 60)


try:
    s = lab.up(); assert s == "running", s + vm.run("systemctl --failed; journalctl -p warning -b --no-pager | tail -15"); lab.install()
    step(f"the old version, {version()}, set up with much of what 0.2.0 can do")
    # A base config so the network is up, then load the container image and install the packages.
    vm.run(f"thermo apply {lab.write('base', CONF)} && thermo confirm", timeout=120); lab.wans("wan1", "wan2", "wan3")
    vm.run("curl -fsS -o /root/v1.tar http://10.0.2.2:8001/v1.tar && podman load -q -i /root/v1.tar", timeout=120)
    vm.run("mkdir -p /root/p && cd /root/p && for f in $(curl -fsS http://10.0.2.2:8001/pkgs/ | grep -o 'href=\"[^\"]*' | cut -c7-); do curl -fsSO http://10.0.2.2:8001/pkgs/$f; done; ls /root/p", timeout=180)
    install("crowdsec"); install("suricata")
    assert installed() >= {"crowdsec", "suricata"}, installed()
    vm.run(f"useradd -m -G wheel,thermo-view {USER}; echo '{USER}:{ADMIN}' | chpasswd")
    vm.run(f"printf 'mine\\n' > {ETC_ADDED}; printf '# upgrade test\\nClientAliveInterval 120\\n' > {ETC_SSHD}; sync")
    # The full config, built on what is running now (so the installed packages are kept).
    conf = json.loads(vm.run("thermo show"))
    conf["networks"].append({"name": "guest", "vlan": 30, "address": "10.0.30.1/24", "dhcp": {"start": "10.0.30.100", "end": "10.0.30.200"}})
    conf["networks"].append({"name": "apps", "kind": "containers", "address": "10.89.0.1/24"})
    for p in conf["ports"]:
        if p["name"] == "trunk1":
            p["tagged"] = ["iot", "guest"]
    w2 = conf["wans"][1]; w2.pop("address", None); w2.pop("gateway", None)
    w2.update(addressing="pppoe", username="user@isp", password=PPPOE, vlan=835)
    conf["vpns"] = [{"name": "sweden", "path": 10, "via": "wan1", "endpoint": "vpn.example.com:51820", "address": "10.64.0.2", "dns": "10.64.0.1", "private_key": PRIV, "public_key": PUB}]
    conf["wireguard"] = {"peers": [{"name": "phone", "reach": "networks", "networks": ["lan"]}, {"name": "laptop", "reach": "all"}]}
    conf["groups"] = [{"name": "private", "members": [{"wan": "wan1"}]}, {"name": "hidden", "members": [{"wan": "sweden"}]}]
    conf["rules"] = [{"network": "guest", "via": "hidden"}]
    conf["forwards"] = [{"wan": "wan1", "protocol": "tcp", "port": 8443, "to": "10.0.10.5", "to_port": 443},
                        {"wan": "wan2", "protocol": "tcp", "port": 8080, "to": "10.89.0.10", "to_port": 80}]
    conf["dns"] = {"blocking": {"block": ["own.lab.example"], "allow": ["ok.lab.example"]}}
    conf["containers"] = [{"name": "web", "image": REF, "network": "apps", "address": "10.89.0.10", "ports": ["80"], "from": ["lan", "iot"], "memory_mb": 64}]
    conf["alerts"] = {"channels": [{"name": "team", "type": "discord", "url": "https://discord.com/api/webhooks/1/example", "events": ["wan.down", "wan.up", "config.failed"]}]}
    conf["suricata"] = {"mode": "ids"}
    conf["crowdsec"] = {"community": "off"}
    vm.run(f"thermo apply {lab.write('full', conf)} && thermo confirm", timeout=180); works()
    vm.run("ip netns exec pc sh -c 'for i in $(seq 3); do curl -sS -o /dev/null http://10.89.0.10/; done'")
    shown, gen, files = vm.run("thermo show"), status()["gen"], stored()
    wg_old = vm.run("wg show wgs-home public-key")
    # The login: the administrator's password hash and group membership, which must survive the update.
    admin_cred = lambda: vm.run(f"printf 'hash=%s groups=%s' \"$(getent shadow {USER} | cut -d: -f2)\" \"$(id -nG {USER} | tr ' ' ,)\"").strip()
    cred_before = admin_cred(); print("admin cred before:", cred_before)
    assert "hash=$" in cred_before and "wheel" in cred_before, "the administrator was not set up: " + cred_before

    step("the update to this version")
    rc, txt = vm.run("thermo update install", timeout=360, check=False); print(txt[-300:]); assert rc == 0, txt + "\n" + install_log(vm)
    vm.run("sync"); was = version()
    vm.p.sendline(b"thermo restart"); vm.login(200); assert vm.wait_booted() == "running", vm.run("systemctl --failed")
    print("updated", was, "->", version()); assert version() != was; works()

    step("nothing was lost: the configuration, its secrets, the VPN keys, the packages and the login")
    s = status(); print({k: s.get(k) for k in ("gen", "confirmed", "mode")})
    assert s["gen"] == s["confirmed"] == gen and s["mode"] == "normal", "the configuration generation or mode changed"
    assert stored() == files, "the stored configuration files changed"
    assert json.loads(vm.run("thermo show")) == json.loads(shown), "the configuration means something else now"
    assert vm.run("wg show wgs-home public-key") == wg_old, "the WireGuard server key changed"
    assert "wgs-home" in vm.run("wg show interfaces") and '"sweden"' in vm.run("thermo show"), "a VPN is gone"
    assert PPPOE not in vm.run("thermo show") and "hidden" in vm.run("thermo show"), "a secret is shown or lost"
    assert "8080" in vm.run("nft list ruleset") and "8443" in vm.run("nft list ruleset"), "a port forward is gone"
    assert installed() >= {"crowdsec", "suricata"}, "a package is gone after the update: " + str(installed())
    assert (status().get("crowdsec") or {}) and (status().get("suricata") or {}), "a package is installed but not running"
    assert vm.run(f"cat {ETC_ADDED}") == "mine" and "ClientAliveInterval 120" in vm.run(f"cat {ETC_SSHD}"), "a change in /etc is gone"
    assert admin_cred() == cred_before, "the administrator login (password hash or groups) changed across the update"
    assert running("web"), "the container is gone"

    step("a setting this version has but 0.2.0 does not, then back to 0.2.0")
    newer = json.loads(vm.run("thermo show")); newer["dyndns"] = [{"host": "upgrade-test.duckdns.org", "provider": "duckdns", "password": "token-Secret-3"}]
    vm.run(f"thermo apply {lab.write('newer', newer)} && thermo confirm", timeout=180)
    assert "upgrade-test.duckdns.org" in vm.run("thermo show"), "the new setting did not apply"
    vm.run("bootctl set-oneshot thermopylae-os_%s.efi && sync" % was)
    vm.p.sendline(b"thermo restart"); vm.login(200); s = vm.wait_booted(); print("rolled back to", version(), s)
    assert version() == was, "the roll-back did not land on 0.2.0"
    mode = status().get("mode"); print("0.2.0 mode after roll-back:", mode, "/ systemd:", s)
    # Not bricked by a setting it does not know: the OS is up (thermo-health reports 'degraded' in
    # recovery, by design) and it either ignores dyndns (normal) or keeps the last config it
    # understands (recovery). Both leave the router usable.
    assert s in ("running", "degraded") and mode in ("normal", "recovery"), "0.2.0 came back as %s/%s: %s" % (s, mode, vm.run("systemctl --failed; thermo status"))
    for svc in ("thermo-netd", "thermo-api"):
        assert vm.run(f"systemctl is-active {svc}").strip() == "active", f"{svc} is not active after the roll-back"
    vm.run("/root/lab dhcp pc", timeout=60)
    wait("0.2.0 still routes the LAN to the internet", lambda: vm.run("ip netns exec pc ping -c1 -W2 192.0.2.1", check=False)[0] == 0, 60)
    assert running("web"), "the container did not come back under 0.2.0"
    print(f"ODD/LOST: nothing lost across the update; on roll-back 0.2.0 met the unknown 'dyndns' by running config {status().get('gen')} in mode {mode!r} (systemd {s}) \u2014 thermo-health reports degraded in recovery, which is expected")
    print("UPGRADE TEST PASSED")
finally:
    vm.kill(); caddy.terminate(); tarsrv.shutdown()
