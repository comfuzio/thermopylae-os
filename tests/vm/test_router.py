#!/usr/bin/env python3
"""The daemons as a router: roles, DHCP, several WANs, failover, rollback, crashes, power loss.
Usage: test_router.py <raw dev image>"""
import copy, json, sys, time
from vm import VM, clone, step

CONF = {
    "version": 1, "hostname": "gate",
    "ports": [
        {"name": "wan1", "mac": "02:00:00:00:00:01", "role": "wan"},
        {"name": "wan2", "mac": "02:00:00:00:00:02", "role": "wan"},
        {"name": "wan3", "mac": "52:54:00:00:00:01", "role": "wan"},
        {"name": "lan1", "mac": "02:00:00:00:00:03", "role": "lan", "network": "lan"},
        {"name": "trunk1", "mac": "02:00:00:00:00:04", "role": "trunk", "network": "lan", "tagged": ["iot"]},
    ],
    "networks": [
        {"name": "lan", "vlan": 10, "address": "10.0.10.1/24", "management": True, "dhcp": {"start": "10.0.10.100", "end": "10.0.10.200"}},
        {"name": "iot", "vlan": 20, "address": "10.0.20.1/24", "dhcp": {"start": "10.0.20.100", "end": "10.0.20.200"}},
    ],
    "wans": [
        {"port": "wan1", "path": 1, "addressing": "static", "address": "198.51.100.2/24", "gateway": "198.51.100.1", "check": ["192.0.2.1"], "down_kbit": 200000, "up_kbit": 200000},
        {"port": "wan2", "path": 2, "addressing": "static", "address": "203.0.113.2/24", "gateway": "203.0.113.1", "check": ["192.0.2.1"]},
        {"port": "wan3", "path": 3, "addressing": "dhcp", "tier": 2, "check": ["10.0.2.2"]},
    ],
    "groups": [{"name": "private", "members": [{"wan": "wan1"}]}],
    "rules": [{"network": "iot", "via": "private"}],
}
W1, W2 = "198.51.100.2", "203.0.113.2"

vm = VM(clone(sys.argv[1], "/work/vm/router.qcow2"), "router")


def put(path, text):
    vm.run(f"cat > {path} <<'END_OF_FILE'\n{text}\nEND_OF_FILE\nsync {path}")


def write(name, conf):
    put(f"/root/{name}.json", json.dumps(conf, indent=1))
    return f"/root/{name}.json"


def status():
    return json.loads(vm.run("thermo status -json").splitlines()[-1])


def wait(what, test, seconds=30):
    end = time.time() + seconds
    def ok():
        try: return test()
        except AssertionError: return False   # a daemon is restarting
    while not ok():
        assert time.time() < end, f"gave up waiting: {what}\n" + vm.run("thermo status; journalctl -u 'thermo-*' -n 30 --no-pager")
        time.sleep(1)


def sources(ns):
    """{source address: connections} as the internet sees a namespace."""
    out = vm.run(f"/root/lab from {ns}", timeout=90).splitlines()[-1]
    return {k: int(v) for k, v in (x.split("=") for x in out.split())}


def wans(*up):
    wait(f"WANs {up}", lambda: {w["port"] for w in status()["wans"] if w["up"]} == set(up))


def up():
    vm.start().login(); state = vm.wait_booted(); vm.run("dmesg -n 1")
    return state


try:
    step("a new router is closed and healthy")
    assert up() == "running", vm.run("systemctl --failed")
    assert status()["mode"] == "factory"
    put("/root/lab", open(f"{sys.path[0]}/lab/lab").read()); vm.run("chmod +x /root/lab")
    put("/etc/systemd/system/lab.service", "[Unit]\nBefore=thermo-netd.service\nAfter=systemd-udevd.service\n[Service]\nType=oneshot\nRemainAfterExit=yes\nExecStart=/root/lab up\n[Install]\nWantedBy=thermo-netd.service")
    put("/etc/systemd/system/internet.service", "[Unit]\nRequires=lab.service\nAfter=lab.service\n[Service]\nExecStart=/root/lab serve\n[Install]\nWantedBy=multi-user.target")
    vm.run("systemctl daemon-reload; systemctl enable lab internet; systemctl start lab internet")

    step("bad configurations are refused before anything changes")
    bad = copy.deepcopy(CONF); bad["networks"][0]["management"] = False
    rc, out = vm.run(f"thermo apply {write('bad', bad)}", check=False); print(out); assert rc
    bad = copy.deepcopy(CONF); bad["ports"][3]["mac"] = "02:00:00:00:00:99"
    rc, out = vm.run(f"thermo apply {write('bad', bad)}", check=False); print(out); assert rc
    assert status()["mode"] == "factory"

    step("first configuration")
    good = write("good", CONF); vm.run(f"thermo check {good}")
    t = time.time(); print(vm.run(f"thermo apply {good}")); print(f"applied in {time.time()-t:.1f} s")
    print(vm.run("thermo confirm")); wans("wan1", "wan2", "wan3"); print(vm.run("thermo status"))
    wait("DNS and DHCP servers", lambda: vm.run("systemctl is-active thermo-dns thermo-dhcp || true").split() == ["active"] * 2)

    step("devices get addresses; traffic is shared between the first two WANs")
    vm.run("/root/lab dhcp pc", timeout=60); vm.run("/root/lab dhcp iot", timeout=60)
    print(vm.run("ip -c=never -n pc -br -4 a; ip -c=never -n iot -br -4 a"))
    s = sources("pc"); print("pc", s); assert set(s) == {W1, W2} and min(s.values()) >= 8
    s = sources("iot"); print("iot", s); assert s == {W1: 40}
    assert vm.run("/root/lab open pc 10.0.10.1 53") == "yes" and vm.run("/root/lab open pc 10.0.10.1 22") == "yes"
    assert vm.run("/root/lab open iot 10.0.20.1 22") == "no", "IoT must not reach SSH"
    assert vm.run("/root/lab open isp 198.51.100.2 22") == "no", "the internet must not reach SSH"
    ip = vm.run("ip -n iot -j -4 a show eth0 | jq -r '.[0].addr_info[0].local'")
    vm.run("ip netns exec iot ncat -lk 80 </dev/null >/dev/null 2>&1 &")
    assert vm.run(f"/root/lab open pc {ip} 80") == "no", "networks must be separate"

    step("a port forward that only accepts an address list")
    pc = vm.run("ip -n pc -j -4 a show eth0 | jq -r '.[0].addr_info[0].local'")
    vm.run("ip netns exec pc ncat -lk 443 </dev/null >/dev/null 2>&1 &")
    conf = copy.deepcopy(CONF); conf["lists"] = [{"name": "cdn", "presets": ["cloudflare"], "entries": ["192.0.2.7"]}]
    conf["forwards"] = [{"wan": "wan1", "protocol": "tcp", "port": 443, "to": pc, "to_port": 443, "from": ["cdn"]}]
    vm.run(f"thermo apply {write('lists', conf)}")
    reach = lambda src: vm.run(f"ip netns exec isp timeout 2 ncat -z -s {src} 198.51.100.2 443", check=False)[0] == 0
    vm.run("ip -n isp route add local 104.16.0.0/16 dev lo; ip -n isp route add local 151.101.0.0/16 dev lo")
    got = {s: reach(s) for s in ("104.16.1.1", "192.0.2.7", "192.0.2.8", "151.101.1.1")}; print(got)
    assert got == {"104.16.1.1": True, "192.0.2.7": True, "192.0.2.8": False, "151.101.1.1": False}
    # A refreshed list is picked up without a new configuration, and keeps the own entry.
    vm.run("mkdir -p /var/lib/private/thermopylae-lists; ln -sfn private/thermopylae-lists /var/lib/thermopylae-lists; echo 151.101.0.0/16 > /var/lib/thermopylae-lists/cloudflare.txt")
    wait("the new list", lambda: reach("151.101.1.1"), 12); assert reach("192.0.2.7") and not reach("104.16.1.1")
    vm.run("rm /var/lib/thermopylae-lists/*; thermo rollback"); assert not reach("192.0.2.7")
    wans("wan1", "wan2", "wan3")

    step("a silent provider fault moves the PC, but never the IoT network")
    vm.run("ip -n isp addr del 198.51.100.1/24 dev w1"); t = time.time()
    wans("wan2", "wan3"); print(f"noticed after {time.time()-t:.0f} s")
    s = sources("pc"); print("pc", s); assert s == {W2: 40}
    s = sources("iot"); print("iot", s); assert s == {"none": 40}
    assert vm.run("/root/lab open iot 10.0.20.1 53") == "yes", "DNS must survive a blocked path"
    vm.run("ip -n isp addr add 198.51.100.1/24 dev w1"); wans("wan1", "wan2", "wan3")
    s = sources("iot"); print("back:", s); assert s == {W1: 40}

    step("a change that locks you out is undone")
    lockout = copy.deepcopy(CONF); lockout["ports"][3] = {"name": "lan1", "mac": "02:00:00:00:00:03", "role": "disabled"}
    lockout["networks"][0]["address"] = "10.0.11.1/24"; lockout["networks"][0]["dhcp"] = {"start": "10.0.11.9", "end": "10.0.11.99"}
    lockout = write("lockout", lockout); vm.run(f"thermo apply -t 30 {lockout}"); t = time.time()
    s = sources("pc"); print("pc", s); assert s == {"none": 40}
    assert vm.run(f"thermo apply {good}", check=False)[0], "two changes at once"
    wait("rollback", lambda: status()["gen"] == 1 and not status()["pending"], 45); print(f"back after {time.time()-t:.0f} s")
    wans("wan1", "wan2", "wan3"); s = sources("pc"); print("pc", s); assert set(s) == {W1, W2}

    step("a port moves from WAN to LAN and back")
    moved = copy.deepcopy(CONF); moved["wans"].pop(1); moved["ports"][1] = {"name": "wan2", "mac": "02:00:00:00:00:02", "role": "lan", "network": "iot"}
    vm.run(f"thermo apply {write('moved', moved)}")
    assert "198.51.100.2" in vm.run("ip -br a") and "203.0.113.2" not in vm.run("ip -br a")
    s = sources("pc"); print("pc", s); assert s == {W1: 40}
    print(vm.run("thermo rollback")); wans("wan1", "wan2", "wan3"); s = sources("pc"); print("pc", s); assert set(s) == {W1, W2}

    step("crashes: routing continues, and an unconfirmed change is not kept")
    vm.run("systemctl kill -s KILL thermo-netd thermo-guard"); s = sources("pc"); assert set(s) == {W1, W2}
    wait("daemons", lambda: vm.run("thermo status >/dev/null", check=False)[0] == 0)
    vm.run(f"thermo apply {lockout}"); vm.run("systemctl kill -s KILL thermo-netd")
    wait("netd", lambda: status()["gen"] == 1)
    rc, out = vm.run("thermo confirm", check=False); print(out); assert rc
    wans("wan1", "wan2", "wan3"); assert set(sources("pc")) == {W1, W2}

    step("a network card vanishes and returns")
    vm.run("/root/lab replug 8", timeout=60)
    wait("the port", lambda: "lan1" in vm.run("bridge link"), 20); vm.run("rm -f /var/lib/dhcpcd/eth0*; /root/lab dhcp pc", timeout=60)
    assert set(sources("pc")) == {W1, W2}
    used = vm.run("awk '/MemTotal/{t=$2}/MemAvailable/{a=$2}END{print int((t-a)/1024)}' /proc/meminfo"); print(f"memory in use: {used} MB")
    print(vm.run("ps -C thermo,unbound,kea-dhcp4,dhcpcd -o rss,args"))

    step("power loss while a change is applied, and while it waits")
    for delay in (0, 0.1, 0.2, 0.3, 0.5, 8):   # seconds after the change was recorded on disk
        before = int(vm.run("thermo history | wc -l"))
        vm.p.sendline(f"thermo apply {lockout} & until [ -e /var/lib/thermopylae/pending.json ]; do sleep 0.01; done; echo CUT''NOW".encode())
        vm.p.expect(rb"CUTNOW", timeout=60); time.sleep(delay); vm.kill()
        state = up(); st = status(); seen = int(vm.run("thermo history | wc -l")) - before
        print(f"cut after {delay} s: {state}, configuration {st['gen']} ({st['mode']}), {seen} new:", vm.run("thermo history | tail -1"))
        assert (state, st["gen"], st["mode"], st["pending"]) == ("running", 1, "normal", None), vm.run("systemctl --failed; journalctl -b -u 'thermo-*' --no-pager")
        assert seen == 1 or delay == 0
    step("power loss right after confirming: the change is kept")
    kept = copy.deepcopy(CONF); kept["networks"][1]["dhcp"]["end"] = "10.0.20.150"; kept = write("kept", kept)
    vm.p.sendline(f"thermo apply {kept} && thermo confirm && echo CUT''NOW".encode()); vm.p.expect(rb"CUTNOW", timeout=60); vm.kill()
    state = up(); last = status()["gen"]; print(state, "configuration", last); assert state == "running" and last > 1
    assert "10.0.20.150" in vm.run("thermo show")
    vm.run("/root/lab dhcp pc", timeout=60); wans("wan1", "wan2", "wan3")
    s = sources("pc"); print("pc", s); assert set(s) == {W1, W2}

    step("a damaged configuration falls back to an older one")
    vm.run(f"thermo apply {write('moved', moved)} && thermo confirm"); gen = status()["gen"]
    vm.run(f"echo x >> /var/lib/thermopylae/gen/{gen}/ruleset.nft; systemctl restart thermo-netd")
    st = status(); print(st["gen"], st["mode"]); assert (st["gen"], st["mode"]) == (last, "recovery")
    assert vm.run("thermo health", check=False)[0]
    print(vm.run("thermo history")); print("ROUTER TEST PASSED")
finally:
    vm.kill()
