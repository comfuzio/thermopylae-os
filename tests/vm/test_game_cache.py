#!/usr/bin/env python3
"""A second disk and the game cache: a blank disk is taken into use, any other is erased only when it is safe and meant, names lead to the cache
only while it works, games are loaded ahead, and a disk that is pulled out or missing stops nothing but its containers.
Usage: test_game_cache.py <raw dev image>   Needs no internet: a small program stands in for LanCache."""
import copy, functools, http.server, json, os, shutil, subprocess, sys, threading
from router_lab import CONF, Lab
from ctrimage import build
from vm import step, tidy

ROOT = "/work/vm/cache-server"
shutil.rmtree(ROOT, ignore_errors=True); os.makedirs(ROOT)
REF = "localhost/thermo-test:1"
build(f"{ROOT}/v1.tar", REF, "1")


class Quiet(http.server.SimpleHTTPRequestHandler):
    def log_message(self, *a): pass


server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), functools.partial(Quiet, directory=ROOT)); threading.Thread(target=server.serve_forever, daemon=True).start()
lab = Lab(sys.argv[1], "game-cache"); vm = lab.vm
DISK = "/work/vm/game-cache-2.qcow2"
if os.path.exists(DISK): os.remove(DISK)
subprocess.run(["qemu-img", "create", "-q", "-f", "qcow2", DISK, "20G"], check=True)
SECOND = ["-drive", f"if=none,id=d1,format=qcow2,file={DISK},discard=unmap", "-device", "scsi-hd,drive=d1,serial=SECOND"]
vm.extra += SECOND
CACHE, REAL = "10.89.0.20", "192.0.2.80"
GAME, UPDATE = "content.lab.example", "windows.lab.example"
CTL = "unbound-control -c /run/thermopylae/services/unbound.conf"
LISTS = "/var/lib/thermopylae-blocklists"
URL = "https://raw.githubusercontent.com/uklans/cache-domains/master/"

ask = lambda ns, name, server: vm.run(f"/root/lab resolve {ns} {server} {name}").splitlines()[-1]
pc = lambda name=GAME: ask("pc", name, "10.0.10.1")
iot = lambda name=GAME: ask("iot", name, "10.0.20.1")
fetch = lambda path: vm.run(f"ip netns exec pc curl -sS -m 5 -o /dev/null -w '%header{{x-cache}} %{{size_download}}' --resolve {GAME}:80:{CACHE} http://{GAME}{path}")
routes = lambda: vm.run("ip netns exec pc ping -c1 -W1 192.0.2.1", check=False)[0] == 0
second = lambda: next(x for x in lab.api("disks") if x["serial"] == "SECOND")
disk = lambda: lab.status()["disks"][0]
cache = lambda: lab.status()["game_cache"]
MNT = "/run/thermo-disks/games"
RESOLVE = r"""import socket, sys
s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); s.settimeout(4)
name = b"".join(bytes([len(x)]) + x.encode() for x in sys.argv[2].split("."))
s.sendto(bytes.fromhex("123401000001000000000000") + name + b"\0\0\1\0\1", (sys.argv[1], 53)); print(socket.inet_ntoa(s.recv(999)[-4:]))"""


# "The internet" has every name, at 192.0.2.80.
ANSWER = r"""import socket
s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); s.bind(("192.0.2.53", 53))
while True:
    q, who = s.recvfrom(4000); end = q.index(b"\0", 12) + 5; a = q[end - 4:end - 2] == b"\0\1"
    s.sendto(q[:2] + b"\x85\x80\0\1" + (b"\0\1" if a else b"\0\0") + bytes(4) + q[12:end] + (b"\xc0\x0c\0\1\0\1\0\0\0\x3c\0\4\xc0\0\2\x50" if a else b""), who)"""


def devices():
    """After a start, the lab's devices and its DNS server are new, too."""
    lab.wans("wan1", "wan2", "wan3")
    vm.run("systemd-run -q --unit lab-names ip netns exec isp python3 /root/answer.py")
    vm.run("/root/lab dhcp pc", timeout=60); vm.run("/root/lab dhcp iot", timeout=60)


def names():
    lab.wait("the DNS server", lambda: vm.run(f"{CTL} status", check=False)[0] == 0, 60)
    vm.run(f"{CTL} forward_add +i lab.example 192.0.2.53")


def apply(c):
    vm.run(f"thermo apply {lab.write('c', c)} && thermo confirm", timeout=180); names()


def refused(cmd, why):
    rc, out = vm.run(cmd, check=False, timeout=90)
    assert rc and why in out, (rc, out)


try:
    step("a new, blank disk is taken into use by itself")
    lab.up(); lab.install(); lab.put("/root/answer.py", ANSWER); apply(CONF); devices()
    lab.wait("the new disk", lambda: second().get("name") == "data" and disk()["state"] == "ready", 90)
    print(second(), lab.status()["disks"]); assert not lab.status().get("pending"), lab.status()
    apply(CONF); vm.run("sleep 12")  # taken out again: it is not new any more
    x = second(); assert x["ready"] and x["label"] == "data" and not x.get("name") and not x.get("asks"), x

    step("something is written on a disk: it is not touched, and the router asks")
    dev = second()["path"]
    forget = "rm -f /var/lib/thermopylae/disks-seen.json && systemctl restart thermo-netd"
    vm.run(f"wipefs -aq {dev} && blkdiscard -f {dev} && head -c 1M /dev/urandom > /root/odd && dd if=/root/odd of={dev} bs=1M seek=3 conv=fsync status=none; {forget}"); names()
    lab.wait("the question", lambda: second().get("asks"), 60)
    x = second(); print(x); assert x["empty"] and x["data"] and not x.get("ready"), x
    vm.run(f"dd if={dev} bs=1M skip=3 count=1 status=none iflag=direct | cmp - /root/odd")

    step("a router with a second disk that holds something")
    vm.run(f"echo 'type=linux' | sfdisk -q {dev} && udevadm settle && mkfs.ext4 -q -L photos {dev}1 && udevadm settle")
    x = second(); print(x)
    assert x["holds"] == ["ext4 photos"] and not x.get("system") and not x["empty"], x
    own = next(x for x in lab.api("disks") if x["serial"] != "SECOND"); print(own)
    assert own["system"], own
    vm.run(forget); names(); lab.wait("the question", lambda: second().get("asks"), 60)
    x = second(); assert x["holds"] == ["ext4 photos"] and [k.get("holds") for k in x["parts"]] == ["ext4 photos"], x
    lab.put("/root/ask", json.dumps({"op": "disk-leave", "args": {"path": dev, "serial": "SECOND", "size": x["size"]}}))
    vm.run("ncat -U /run/thermopylae/api/netd.sock < /root/ask"); assert not second().get("asks"), second()
    print(vm.run("thermo disk"))

    step("it is erased only when that is safe, and meant")
    refused(f"echo games | thermo disk prepare {own['path']} games", "uses this disk itself")
    refused(f"echo yes | thermo disk prepare {dev} games", "nothing was changed")
    vm.run(f"mkdir -p /run/m && mount {dev}1 /run/m")
    refused(f"echo games | thermo disk prepare {dev} games", "uses this disk itself")
    vm.run("umount /run/m")
    lab.put("/root/ask", json.dumps({"op": "disk-prepare", "args": {"path": dev, "serial": "OTHER", "size": x["size"], "name": "games"}}))
    assert "another one now" in vm.run("ncat -U /run/thermopylae/api/netd.sock < /root/ask")
    assert second()["holds"] == ["ext4 photos"], "it was touched"
    print(vm.run(f"echo games | thermo disk prepare {dev} games", timeout=200))
    x = second(); print(x); assert x["ready"] and x["label"] == "games", x
    uuid = x["ready"]

    step("a cache on it, for the LAN only")
    port = server.server_address[1]
    vm.run(f"curl -fsS -o /root/v1.tar http://10.0.2.2:{port}/v1.tar && podman load -q -i /root/v1.tar", timeout=120)
    # The lists of names come from the internet, which the lab does not have.
    for list_, file, name in (("cache-steam", "steam.txt", GAME), ("cache-wsus", "windowsupdates.txt", "*." + UPDATE)):
        vm.run(f"mkdir -p {LISTS}; printf '# {URL}{file}\\n{name}\\n' > {LISTS}/{list_}.txt; ls -la {LISTS}")
    conf = copy.deepcopy(CONF)
    conf["networks"].append({"name": "apps", "kind": "containers", "address": "10.89.0.1/24"})
    conf["disks"] = [{"name": "games", "uuid": uuid}]
    conf["containers"] = [{"name": "lancache", "image": REF, "network": "apps", "address": CACHE, "ports": ["80", "443"], "from": ["lan"],
                           "command": ["cache"], "volumes": ["cache@games:/data/cache", "logs@games:/data/logs"], "memory_mb": 64}]
    conf["game_cache"] = {"container": "lancache", "networks": ["lan"], "services": ["steam", "wsus"]}
    apply(conf)
    lab.wait("the cache", lambda: cache()["working"], 120)
    lab.wait("its name", lambda: pc() == CACHE, 15)
    assert pc("a." + UPDATE) == CACHE, pc("a." + UPDATE)
    assert pc("other.lab.example") == REAL and iot() == REAL, (pc("other.lab.example"), iot())
    # The cache itself must find the real servers.
    lab.put("/root/resolve.py", RESOLVE)
    seen = vm.run(f"nsenter -t $(podman inspect -f '{{{{.State.Pid}}}}' lancache) -n python3 /root/resolve.py 10.89.0.1 {GAME}").splitlines()[-1]
    assert seen == REAL, seen
    print(disk()); assert disk()["state"] == "ready" and disk()["size"] > 15e9, disk()

    step("downloads are kept on the second disk, and counted")
    assert fetch("/depot/1") == "MISS 1048576" and fetch("/depot/1") == "HIT 1048576" and fetch("/depot/1") == "HIT 1048576"
    assert vm.run(f"ls {MNT}/containers/lancache/cache") == "_depot_1"
    assert vm.run("ls /var/lib/containers/thermo/lancache 2>/dev/null || true") == ""
    lab.wait("the numbers", lambda: cache()["traffic"].get("steam") == {"hit": 2 << 20, "miss": 1 << 20}, 20)
    print(vm.run("thermo cache")); print(vm.run("thermo disk"))
    refused(f"echo games | thermo disk prepare {dev} games", "your disk games")

    step("games are loaded ahead: on request, one service after the other, and stopped")
    ahead = lambda name="blizzard": next(x for x in lab.api("preload") if x["service"] == name)
    ask_ = lambda op, **a: (lab.put("/root/ask", json.dumps({"op": f"preload-{op}", "args": a})), vm.run("ncat -U /run/thermopylae/api/netd.sock < /root/ask"))[1]
    assert "not turned on" in ask_("start", service="blizzard")
    for x in ("steam", "battlenet"): vm.run(f"podman tag {REF} docker.io/tpill90/{x}-lancache-prefill:latest")
    conf["game_cache"] |= {"services": ["steam", "blizzard", "wsus"], "preload": {"from": ["steam", "blizzard"]}}
    apply(conf); lab.wait("the cache", lambda: cache()["working"], 60)
    assert "no games are chosen" in ask_("start", service="blizzard")
    assert "not the ID" in ask_("games", service="blizzard", games=[{"id": "../x"}])
    assert "log in first" in ask_("start", service="steam")
    ask_("games", service="blizzard", games=[{"id": "s1"}, {"id": "d3"}])
    assert ahead()["games"][0]["name"] == "StarCraft Remastered", ahead()
    ask_("start", service="blizzard")
    lab.wait("its end", lambda: ahead()["state"] == "idle" and ahead().get("last"), 150)
    print(ahead()); r = ahead()["last"]; assert r["run"] == {"games": 2, "failed": 1, "size": "1.05 MB"}, r
    assert fetch("/depot/s1") == "HIT 1048576", "it was not loaded ahead"
    # The login: only root sees what the program keeps, and the games come back from it.
    print(vm.run("thermo preload choose steam </dev/null", timeout=150))
    assert ahead("steam")["signed_in"] and [g["id"] for g in ahead("steam")["games"]] == ["440", "730"], ahead("steam")
    assert vm.run("stat -c '%a %U' /var/lib/containers/thermo-preload") == "700 root"
    ask_("games", service="blizzard", games=[{"id": "wow"}]); ask_("start", service="blizzard"); ask_("start", service="steam")
    lab.wait("a run", lambda: ahead()["state"] == "running" and "wow" in ahead().get("progress", ""), 120)
    assert ahead("steam")["state"] == "waiting", ahead("steam")
    vm.run("systemctl restart thermo-netd"); names()
    lab.wait("the same run", lambda: ahead()["state"] == "running", 30)
    ask_("stop", service="blizzard")
    lab.wait("stopped", lambda: ahead()["state"] == "idle" and ahead()["last"].get("stopped"), 60)
    ask_("start", service="steam"); lab.wait("the next", lambda: ahead("steam")["state"] == "idle" and ahead("steam").get("last", {}).get("run"), 120)
    assert fetch("/depot/730") == "HIT 1048576" and vm.run("podman ps -aq | wc -l") == "1", vm.run("podman ps -a")
    print(vm.run("thermo preload")); vm.run("thermo preload forget steam")
    assert not ahead("steam")["signed_in"], ahead("steam")
    left = vm.run("ls --color=never /var/lib/containers/thermo-preload"); assert left == "blizzard", left
    # Every day at a set time: the next minute but one.
    before = ahead()["last"]["time"]; ask_("games", service="blizzard", games=[{"id": "s1"}])
    conf["game_cache"]["preload"]["at"] = vm.run("date -d '+90 seconds' +%H:%M").splitlines()[-1]
    apply(conf)
    lab.wait("the daily run", lambda: ahead()["state"] == "idle" and ahead()["last"]["time"] != before, 200)
    assert ahead()["last"]["run"]["games"] == 1, ahead()["last"]
    kept = cache()["traffic"]["steam"]["hit"]

    step("its log is emptied when it is large, and a link in its place is not followed")
    log = f"{MNT}/containers/lancache/logs/access.log"
    vm.run(f"head -c 40000000 /dev/zero | tr '\\0' 'x' | fold -w 199 >> {log}; echo >> {log}")
    lab.wait("an empty log", lambda: int(vm.run(f"stat -c %s {log}")) < 1000, 90)
    fetch("/depot/1"); lab.wait("it still counts", lambda: cache()["traffic"]["steam"]["hit"] == kept + (1 << 20), 20)
    vm.run(f"rm {log}; head -c 40000000 /dev/zero > /root/precious; ln -s /root/precious {log}; sleep 12")
    assert vm.run("stat -c %s /root/precious") == "40000000"
    vm.run(f"echo {MNT}/containers/lancache/logs > /run/thermopylae/cache-logs; systemctl start thermo-cache-trim", check=False)
    assert vm.run("stat -c %s /root/precious") == "40000000"
    vm.run(f"rm {log} /root/precious")

    step("a cache that stops: names have their real answers again, until it is back")
    vm.run("systemctl stop thermo-container@lancache", timeout=60)
    lab.wait("the real name", lambda: pc() == REAL, 25)
    assert cache()["problem"] == "container", cache()
    vm.run("systemctl start thermo-container@lancache", timeout=60)
    lab.wait("the cache", lambda: pc() == CACHE, 30)

    step("the disk is pulled out while in use: routing goes on, and it works again when it is back")
    vm.run(f"echo 1 > /sys/block/{second()['path'][5:]}/device/delete")
    lab.wait("the real name", lambda: pc() == REAL, 25)
    lab.wait("the disk is missing", lambda: disk()["state"] == "missing", 30)
    lab.wait("its mount is gone", lambda: vm.run(f"mountpoint -q {MNT}", check=False)[0] != 0, 90)
    assert routes(), "routing stops"
    vm.run("for h in /sys/class/scsi_host/host*/scan; do echo '- - -' > $h; done; udevadm settle")
    lab.wait("the cache", lambda: cache()["working"] and pc() == CACHE, 150)
    assert fetch("/depot/1") == "HIT 1048576", "what it kept is gone"

    step("a restart without the disk: nothing is written in its place")
    vm.run("sync"); vm.kill(); vm.extra = [x for x in vm.extra if x not in SECOND]
    lab.up(); names(); devices()
    assert routes() and pc() == REAL and lab.status()["mode"] == "normal", lab.status()
    assert disk()["state"] == "missing" and cache()["problem"] == "disk", (disk(), cache())
    vm.run("sleep 25")
    assert vm.run(f"ls -A {MNT} 2>/dev/null || true") == "", "written to memory"
    assert vm.run("systemctl is-active thermo-container@lancache", check=False)[1] != "active"

    step("and with it: everything is as before")
    vm.run("sync"); vm.kill(); vm.extra += SECOND
    lab.up(); names(); devices()
    lab.wait("the cache", lambda: cache()["working"] and pc() == CACHE, 120)
    assert fetch("/depot/1") == "HIT 1048576" and cache()["traffic"]["steam"]["hit"] >= 2 << 20, cache()

    step("both removed: nothing is mounted, and the disk can be used again as it is")
    apply(CONF)
    lab.wait("the real name", lambda: pc() == REAL, 15)
    lab.wait("its mount is gone", lambda: vm.run(f"mountpoint -q {MNT}", check=False)[0] != 0, 60)
    assert second()["ready"] == uuid and not second().get("name"), second()
    failed = vm.run("systemctl --failed --no-legend --plain || true"); assert failed == "", failed
    print("GAME CACHE TEST PASSED")
finally:
    vm.kill(); server.shutdown()
tidy(DISK)
