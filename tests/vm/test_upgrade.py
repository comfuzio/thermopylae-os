#!/usr/bin/env python3
"""A router set up on the public 0.2.0, with much of what it can do, is updated to this version:
several VLANs and internet lines, PPPoE (with its IPv6 prefix), a provider VPN, a WireGuard server,
port forwards, DNS blocking, containers, Suricata, CrowdSec, alerts, an administrator login, a left
-over database directory and changed files in /etc. Nothing of it may be lost, no secret may change,
the PPPoE session must not break when a VLAN is added beside it, and a way back to 0.2.0 must still
work: cleanly when 0.2.0 knows the settings, and gracefully (recovery) when it meets one it does not.
Usage: test_upgrade.py <raw dev image of 0.2.0> <update directory of this version>
Needs the internet to build the optional packages; nothing reaches a real router or service."""
import copy, functools, hashlib, http.server, json, os, shutil, subprocess, sys, threading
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


def dir_hash(d):
    """A short digest of everything under a directory, so a cache can be keyed on its content."""
    h = hashlib.sha256()
    for dp, dns, fns in os.walk(d):
        dns.sort()
        for fn in sorted(fns):
            p = os.path.join(dp, fn)
            h.update(os.path.relpath(p, d).encode() + b"\0")
            with open(p, "rb") as f: h.update(f.read())
    return h.hexdigest()[:16]


# Build and sign the optional packages once per content of packages/, so a change there is never
# tested against stale builds; cached across runs under a name that follows that content, and served.
pkgcache = f"/work/vm/pkgcache-{dir_hash('packages')}"
if not os.path.isdir(pkgcache):
    shutil.rmtree("/work/vm/pkgtree", ignore_errors=True)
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
PGDATA = "/var/lib/pgsql/data"  # a database an older version left behind; the update must not delete it
LANIP = CONF["networks"][0]["address"].split("/")[0]  # the LAN gateway; present only when a configuration is active

version = lambda: vm.run(". /etc/os-release; echo $IMAGE_VERSION")
wan2 = lambda: next(x for x in status()["wans"] if x["port"] == "wan2")
stored = lambda: vm.run("cd /var/lib/thermopylae/gen && find . -type f | sort | xargs sha256sum")
running = lambda name: any(c.get("name") == name and c.get("state") == "running" for c in (status().get("containers") or {}).get("list", []))
installed = lambda: {p if isinstance(p, str) else p.get("name") for p in (json.loads(vm.run("thermo show")).get("packages") or [])}
prefix6 = lambda: any("2001:db8:c00:1:" in a for n in status()["networks"] for a in (n.get("ipv6") or []))
has_net = lambda: vm.run("ip -4 -o addr show | grep -c %s || true" % LANIP).strip() != "0"  # a configuration is active (serial-safe)


def install(name):
    raw = next(f for f in vm.run("ls /root/p").split() if name in f and f.endswith(f"{pkgarch}.raw"))
    vm.run(f"thermo package install {name} /root/p/{raw} && thermo confirm", timeout=300)


def works():
    """The PPPoE line (with its IPv6 prefix), the LAN behind it and the container all answer."""
    vm.run("/root/lab pppoe %s 835 1500 198.18.5.10 v6" % PPPOE); vm.run("/root/lab dhcp pc", timeout=60)
    wait("the internet over PPPoE", lambda: wan2()["up"] and set(lab.sources("pc")) == {W1, "198.18.5.10"}, 90)
    wait("an IPv6 prefix over PPPoE", prefix6, 60)
    wait("the container answers the LAN", lambda: running("web") and vm.run("ip netns exec pc curl -sS -m3 -o /dev/null -w '%{http_code}' http://10.89.0.10/", check=False)[1].strip() == "200", 60)


def boot(efi, via="thermo restart", state_timeout=200):
    """Boot a chosen version (its EFI file) once; `via` is the restart command (plain `reboot` when there is no network)."""
    vm.run("bootctl set-oneshot thermopylae-os_%s.efi && sync" % efi)
    vm.p.sendline(via.encode()); vm.login(state_timeout); return vm.wait_booted()


def pgq(sql, check=True):
    """Ask 0.2.0's PostgreSQL (peer auth as the postgres user) something in the thermopylae database."""
    return vm.run('setpriv --reuid postgres --regid postgres --clear-groups psql -qXAt -v ON_ERROR_STOP=1 -d thermopylae -c "%s"' % sql, check=check)


try:
    s = lab.up(); assert s == "running", s + vm.run("systemctl --failed; journalctl -p warning -b --no-pager | tail -15"); lab.install()
    was = version(); step(f"the old version, {was}, set up with much of what 0.2.0 can do")
    # A base config so the network is up, then load the container image and install the packages.
    vm.run(f"thermo apply {lab.write('base', CONF)} && thermo confirm", timeout=120); lab.wans("wan1", "wan2", "wan3")
    vm.run("curl -fsS -o /root/v1.tar http://10.0.2.2:8001/v1.tar && podman load -q -i /root/v1.tar", timeout=120)
    vm.run("mkdir -p /root/p && cd /root/p && for f in $(curl -fsS http://10.0.2.2:8001/pkgs/ | grep -o 'href=\"[^\"]*' | cut -c7-); do curl -fsSO http://10.0.2.2:8001/pkgs/$f; done; ls /root/p", timeout=180)
    install("crowdsec"); install("suricata")
    assert installed() >= {"crowdsec", "suricata"}, installed()
    vm.run(f"useradd -m -G wheel,thermo-view {USER}; echo '{USER}:{ADMIN}' | chpasswd")
    vm.run(f"printf 'mine\\n' > {ETC_ADDED}; printf '# upgrade test\\nClientAliveInterval 120\\n' > {ETC_SSHD}; sync")
    # 0.2.0 runs a PostgreSQL it set up at boot: put a row in it and note the cluster's version, so the
    # way back must find both. (This version carries no database unit, but must keep the data for it.)
    wait("0.2.0's database is ready", lambda: pgq("SELECT 1", check=False)[1].strip() == "1", 90)
    pgq("CREATE TABLE IF NOT EXISTS upgrade_marker(x text)"); pgq("INSERT INTO upgrade_marker VALUES('old rows')")
    pgver = vm.run(f"cat {PGDATA}/PG_VERSION"); vm.run("sync")
    # The full config, built on what is running now (so the installed packages are kept).
    conf = json.loads(vm.run("thermo show"))
    conf["networks"][0]["ipv6"] = {"subnet": 1}  # the LAN gets a slice of the PPPoE prefix
    conf["networks"].append({"name": "guest", "vlan": 30, "address": "10.0.30.1/24", "dhcp": {"start": "10.0.30.100", "end": "10.0.30.200"}})
    conf["networks"].append({"name": "apps", "kind": "containers", "address": "10.89.0.1/24"})
    for p in conf["ports"]:
        if p["name"] == "trunk1":
            p["tagged"] = ["iot", "guest"]
    w2 = conf["wans"][1]; w2.pop("address", None); w2.pop("gateway", None)
    w2.update(addressing="pppoe", username="user@isp", password=PPPOE, vlan=835, ipv6="auto")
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
    vm.run("sync"); vm.p.sendline(b"thermo restart"); vm.login(200)  # the updater boots this version; no set-oneshot here
    assert vm.wait_booted() == "running", vm.run("systemctl --failed")
    newver = version(); print("updated", was, "->", newver); assert newver != was; works()

    step("nothing was lost: the configuration, its secrets, the VPN keys, the packages, the login and the database data")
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
    # The database: this version runs no such service, but it must have kept the old cluster for the way back.
    assert vm.run("systemctl list-unit-files 'postgresql*' 'thermo-db*' --no-legend --plain; true").strip() == "", "this version still carries a database unit"
    assert vm.run(f"cat {PGDATA}/PG_VERSION 2>&1") == pgver and vm.run(f"test -d {PGDATA}/base && echo y").strip() == "y", "the update changed or removed the old database cluster"

    step("back to 0.2.0 with settings it knows: it must come up running and normal, with its database data")
    # The current configuration is the full one that 0.2.0 itself applied and confirmed, so it must read cleanly.
    assert boot(was) == "running", "0.2.0 did not come up cleanly after a plain roll-back: " + vm.run("systemctl --failed; thermo status")
    assert version() == was, "the clean roll-back did not land on 0.2.0"
    assert status()["mode"] == "normal", "0.2.0 did not come up in normal mode after a clean roll-back"
    for svc in ("thermo-health", "thermo-netd", "thermo-api"):
        assert vm.run(f"systemctl is-active {svc}").strip() == "active", f"{svc} is not active after a clean roll-back"
    works()  # the PPPoE line (with its prefix), the LAN and the container all come back on 0.2.0
    wait("0.2.0's database answers again", lambda: pgq("SELECT 1", check=False)[1].strip() == "1", 90)
    assert pgq("SELECT x FROM upgrade_marker") == "old rows", "the old database row was lost on the way back to 0.2.0"
    print("clean roll-back: 0.2.0 came up running / normal with its database row intact")
    assert boot(newver) == "running", vm.run("systemctl --failed"); assert version() == newver; works()

    step("a VLAN added beside the PPPoE line, with the stored password, must not break the session")
    more = json.loads(vm.run("thermo show")); more["wans"].append({"port": "wan2", "name": "voice", "path": 9, "vlan": 837, "pbit": 5, "addressing": "dhcp", "only": ["10.99.0.0/16"]})
    vm.run("/root/lab triple 837 836")
    session = lambda: vm.run("cat /sys/class/net/ppp.2/ifindex; systemctl show -P MainPID thermo-pppoe@wan2")  # one command, no serial race
    before = session()
    vm.run(f"thermo apply {lab.write('more', more)} && thermo confirm", timeout=180)
    wait("the voice VLAN is up", lambda: vm.run("/root/lab who pc 10.99.7.7").splitlines()[-1] == "10.99.0.50", 60)
    assert session() == before and wan2()["up"], "adding the voice VLAN interrupted the PPPoE session (ifindex or MainPID changed)"

    def dyndns(host):  # a setting this version has but 0.2.0 does not
        c = json.loads(vm.run("thermo show")); c["dyndns"] = [{"host": host, "provider": "duckdns", "password": "token-Secret-3"}]; return c

    step("ONE setting 0.2.0 does not know: on the way back it keeps the last configuration it can read (recovery)")
    vm.run(f"thermo apply {lab.write('one', dyndns('upgrade-1.duckdns.org'))} && thermo confirm", timeout=180)
    s = boot(was); mode = status().get("mode"); print("0.2.0 after one unknown setting:", mode, "/ systemd:", s)
    assert version() == was, "the roll-back did not land on 0.2.0"
    # The OS is up (thermo-health reports 'degraded' in recovery, by design) on the newest configuration it can read.
    assert s in ("running", "degraded") and mode in ("normal", "recovery"), "0.2.0 came back as %s/%s: %s" % (s, mode, vm.run("systemctl --failed; thermo status"))
    for svc in ("thermo-netd", "thermo-api"):
        assert vm.run(f"systemctl is-active {svc}").strip() == "active", f"{svc} is not active after the roll-back"
    vm.run("/root/lab dhcp pc", timeout=60)
    wait("0.2.0 still routes the LAN to the internet", lambda: vm.run("ip netns exec pc ping -c1 -W2 192.0.2.1", check=False)[0] == 0, 60)
    assert running("web"), "the container did not come back under 0.2.0 in recovery"
    print(f"recovery: 0.2.0 ran config {status().get('gen')} in mode {mode!r} (systemd {s}) \u2014 one older generation was still readable")
    assert boot(newver) == "running", vm.run("systemctl --failed"); assert version() == newver

    step("FOUR settings 0.2.0 does not know in a row: it can read none of the four it keeps (current + three before)")
    for i in range(2, 5):  # a first dyndns generation already exists; three more make the newest four all unknown
        vm.run(f"thermo apply {lab.write('d%d' % i, dyndns('upgrade-%d.duckdns.org' % i))} && thermo confirm", timeout=180)
    shown4 = vm.run("thermo show"); assert "duckdns.org" in shown4
    s = boot(was); print("0.2.0 after four unknown settings, systemd:", s); assert version() == was, "the roll-back did not land on 0.2.0"
    # No network now, so the serial console only: not status(), not the lab's network.
    closed = vm.run("journalctl -b -u thermo-netd --no-pager | grep -F 'no configuration is readable, staying closed' | tail -1", check=False)[1]
    assert "staying closed" in closed, "0.2.0 did not stay closed; thermo-netd journal:\n" + vm.run("journalctl -b -u thermo-netd --no-pager | tail -25")
    assert not has_net(), "0.2.0 has a network though it should have stayed closed:\n" + vm.run("ip -4 -o addr show")
    print("closed: 0.2.0 read none of its four kept generations and stayed closed, with no network")

    step("forward to this version again: running, normal, every setting as before")
    assert boot(newver, via="reboot") == "running", vm.run("systemctl --failed")  # reboot, not thermo restart: there was no network
    assert version() == newver, "did not come forward to this version"
    assert status()["mode"] == "normal" and vm.run("thermo show") == shown4, "the settings are not as before, or not normal, after coming forward"

    step("the safe way (#193): thermo restore a generation from before dyndns, confirm, then back to 0.2.0")
    vm.run(f"thermo restore {gen} && thermo confirm", timeout=180)  # gen is the full configuration 0.2.0 itself confirmed
    assert "duckdns.org" not in vm.run("thermo show"), "restore did not drop dyndns"
    assert boot(was) == "running", "0.2.0 is not running after a safe restore: " + vm.run("systemctl --failed; thermo status")
    assert version() == was and status()["mode"] == "normal", "0.2.0 is not running/normal after a safe restore"
    works()  # the full configuration is back on 0.2.0: network, PPPoE and container
    print("safe restore: 0.2.0 came up running / normal on a pre-dyndns configuration")
    print("ODD/LOST: nothing lost across the update; the clean way back and the safe restore are running/normal; "
          "one unknown setting leaves 0.2.0 in recovery on an older configuration; four in a row leave it closed with no network")
    print("UPGRADE TEST PASSED")
finally:
    vm.kill(); caddy.terminate(); tarsrv.shutdown()
