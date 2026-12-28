#!/usr/bin/env python3
"""A router with the setup of an older version gets this one: one VLAN with PPPoE, as every router had it
before there could be several. Nothing may be lost.
Usage: test_upgrade.py <raw dev image of the old version> <update directory of the new one>"""
import copy, json, os, shutil, subprocess, sys
from router_lab import CONF, W1, Lab
from vm import ARCH, install_log, step

old, new = sys.argv[1:]; root = "/work/vm/upgrade"
arch = {"x86_64": "x86-64", "aarch64": "arm64"}[ARCH]
shutil.rmtree(root, ignore_errors=True); os.makedirs(root)
print(subprocess.run(["bash", "server/updates/publish", new, root, "stable", arch], check=True, capture_output=True, text=True).stdout.strip())
caddy = subprocess.Popen(["caddy", "run", "--config", "server/updates/Caddyfile", "--adapter", "caddyfile"], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
                         env={**os.environ, "UPDATES_SITE": "http://:8000", "UPDATES_ROOT": root, "XDG_DATA_HOME": "/work/vm/caddy2", "XDG_CONFIG_HOME": "/work/vm/caddy2"})
lab = Lab(old, "upgrade"); vm, status, wait = lab.vm, lab.status, lab.wait
SECRET = "one-vlan-secret"
conf = copy.deepcopy(CONF); w = conf["wans"][1]; del w["address"], w["gateway"]
w.update(addressing="pppoe", username="user@isp", password=SECRET, vlan=835, ipv6="auto"); conf["networks"][0]["ipv6"] = {"subnet": 1}
conf["forwards"] = [{"wan": "wan2", "protocol": "tcp", "port": 8080, "to": "10.0.10.50", "to_port": 80}]
conf["wireguard"] = {}  # as it was when there could be only one server
version = lambda: vm.run(". /etc/os-release; echo $IMAGE_VERSION")
wan2 = lambda: next(x for x in status()["wans"] if x["port"] == "wan2")
stored = lambda: vm.run("cd /var/lib/thermopylae/gen && find . -type f | sort | xargs sha256sum")


def works():
    vm.run("/root/lab pppoe %s 835 1500 198.18.5.10 v6" % SECRET); vm.run("/root/lab dhcp pc", timeout=60)
    wait("internet", lambda: wan2()["up"] and set(lab.sources("pc")) == {W1, "198.18.5.10"}, 90); print(wan2())
    wait("a prefix", lambda: any("2001:db8:c00:1:" in a for n in status()["networks"] for a in n["ipv6"]), 60)


try:
    s = lab.up(); assert s == "running", s + vm.run("systemctl --failed; systemctl list-jobs; journalctl -p warning -b --no-pager | tail -15"); lab.install()
    step(f"the old version, {version()}, with one VLAN")
    vm.run(f"thermo apply {lab.write('one', conf)} && thermo confirm"); works()
    shown, gen, files = vm.run("thermo show"), status()["gen"], stored(); print(files)

    step("the update")
    rc, txt = vm.run("thermo update install", timeout=300, check=False); print(txt[-300:]); assert rc == 0, txt + "\n" + install_log(vm)
    vm.run("sync"); was = version()
    vm.p.sendline(b"thermo restart"); vm.login(180); assert vm.wait_booted() == "running", vm.run("systemctl --failed")
    print("now", version()); assert version() != was; works()
    s = status(); print({k: s[k] for k in ("gen", "confirmed", "mode")}, s["lines"])
    assert s["gen"] == s["confirmed"] == gen and s["mode"] == "normal"
    assert stored() == files, "the stored configurations changed"
    now, before = json.loads(vm.run("thermo show")), json.loads(shown); server, one = now.pop("wireguard"), before.pop("wireguard")
    assert now == before, "the configuration means something else now"
    if isinstance(one, dict): assert server[0]["name"] == "home" and {k: server[0].get(k) for k in one} == one, server
    rules = vm.run("nft list ruleset"); assert '"wgs-home"' in rules and "thm-wg" not in rules, "the firewall still has the rules of the version before"
    assert "wgs-home" in vm.run("wg show interfaces")
    assert [(x["name"], x["role"], x["vlan_id"], x["mode"], x["state"]) for x in s["lines"]][1] == ("wan2", "internet", 835, "pppoe", "up")
    assert "8080" in vm.run("nft list ruleset"), "the port forward is gone"

    step("a second VLAN beside the old one, with the password that is stored")
    more = json.loads(vm.run("thermo show")); more["wans"].append({"port": "wan2", "name": "voice", "path": 9, "vlan": 837, "pbit": 5, "addressing": "dhcp", "only": ["10.99.0.0/16"]})
    vm.run("/root/lab triple 837 836"); session = lambda: vm.run("cat /sys/class/net/ppp.2/ifindex; systemctl show -P MainPID thermo-pppoe@wan2"); before = session()
    vm.run(f"thermo apply {lab.write('more', more)} && thermo confirm"); wait("voice", lambda: vm.run("/root/lab who pc 10.99.7.7").splitlines()[-1] == "10.99.0.50", 60)
    assert session() == before and wan2()["up"], "the internet was interrupted"

    step("the database that nothing used does not run any more, and its data stays for the way back")
    assert vm.run("systemctl list-unit-files 'postgresql*' 'thermo-db*' --no-legend --plain; true").strip() == "", "the database is still there"
    print(vm.run("systemctl --failed --no-legend --plain; ls -d /var/lib/pgsql/data 2>&1; free -m | sed -n 2p; true"))

    step("back to the old version")
    vm.run("bootctl set-oneshot thermopylae-os_%s.efi && sync" % was)
    vm.p.sendline(b"thermo restart"); vm.login(180); s = vm.wait_booted(); print(version(), s)
    assert version() == was and s == "running", vm.run("systemctl --failed")
    vm.run("systemctl is-active thermo-health thermo-netd thermo-api"); works()
    print("UPGRADE TEST PASSED")
finally:
    vm.kill(); caddy.terminate()
