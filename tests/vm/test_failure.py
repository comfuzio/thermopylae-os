#!/usr/bin/env python3
"""The router under duress: a clock that is years wrong, a WAN that flaps, a
full disk, no memory left, a full connection table, and settings of a newer
version after going back to an older one. After each, routing must continue and the 60-second undo must still work. Power loss during a
configuration change is covered by test_router.py. Only the lab's own VM.
Usage: test_failure.py <raw dev image>"""
import copy, hashlib, json, sys, time
from router_lab import CONF, Lab, W1, W2
from vm import step

lab = Lab(sys.argv[1], "failure")
vm = lab.vm
A = "/root/attack"


def st():
    return json.loads(vm.run("thermo status -json").splitlines()[-1])


def wait_undo(seconds=100):
    end = time.time() + seconds
    while st().get("pending") and time.time() < end:
        time.sleep(2)
    assert not st().get("pending"), "the change was not undone in time"
    assert st()["gen"] == 1, f"it went back to {st()['gen']}, not 1"


def change(name):
    c = copy.deepcopy(CONF)
    c["hostname"] = name
    return lab.write(name, c)


def sources():
    return set(lab.sources("pc"))


try:
    step("set the router up")
    assert lab.up() == "running"
    lab.install()
    lab.put(A, open(f"{__file__[:__file__.rfind('/') + 1]}lab/attack").read())
    vm.run(f"chmod +x {A}")
    vm.run(f"thermo apply {lab.write('c', CONF)} && thermo confirm", timeout=90)
    lab.wans("wan1", "wan2", "wan3")
    vm.run("/root/lab dhcp pc; /root/lab dhcp iot", timeout=120)
    vm.run("timedatectl set-ntp false 2>/dev/null; true")

    step("a clock that is years wrong does not break the undo")
    for when in ("2035-06-01 12:00:00", "2019-01-01 00:00:00"):
        vm.run(f"date -s '{when}'")
        rc, out = vm.run(f"thermo apply {change('clock')}", check=False, timeout=60)
        assert rc == 0 and st().get("pending"), f"no change was armed with the clock at {when}: {out}"
        wait_undo()
    vm.run("date -s '2026-12-23 12:00:00'; hwclock -w 2>/dev/null; true")

    step("a WAN whose cable flaps: the other WAN carries on, and it recovers by itself")
    assert sources() == {W1, W2}
    # The far end going up and down is how a flaky cable or upstream looks to the router.
    for _ in range(6):
        vm.run("ip -n isp link set w1 down; sleep 1; ip -n isp link set w1 up; sleep 2")
    assert vm.run("systemctl is-system-running", check=False)[1] != "stopping"
    while not any(w["port"] == "wan1" and not w["up"] for w in st()["wans"]) and lab.sources("pc") == {W1, W2}:
        break  # it may already be back; either way the router must stay up
    end = time.time() + 120  # the health check clears it a few seconds after the cable is steady
    while sources() != {W1, W2} and time.time() < end:
        time.sleep(3)
    assert sources() == {W1, W2}, "a WAN did not recover after its cable flapped: " + vm.run("thermo status | grep -A4 Internet")

    step("a full disk: routing continues, the config is intact, the undo still works")
    # To the last byte: nobody has opened the web interface yet, so it makes its certificate without room for it.
    out = vm.run("dd if=/dev/urandom of=/var/BALLOON bs=1M 2>&1; dd if=/dev/urandom of=/var/BALLOON2 bs=4k 2>/dev/null; dd if=/dev/urandom of=/var/BALLOON3 bs=1 2>/dev/null; true", timeout=240)
    assert "No space left" in out, "could not fill the disk: " + out[-200:]
    assert int(vm.run("df -k --output=avail /var | tail -1")) < 51200, "the disk did not really fill"
    rc, out = vm.run(f"thermo apply {change('diskfull')}", check=False, timeout=60)
    print("apply on a full disk:", rc, out.splitlines()[-1])
    assert st()["mode"] == "normal" and "version" in vm.run("thermo show | head -2")
    assert sources() == {W1, W2}, "routing stopped when the disk filled"
    assert vm.run("ip netns exec pc curl -sk -m8 -o /dev/null -w '%{http_code}' https://10.0.10.1/").endswith("200")
    vm.run("systemctl restart thermo-netd; sleep 4")
    assert vm.run("systemctl is-active thermo-netd", check=False)[1] == "active"
    assert sources() == {W1, W2}, "routing did not come back after netd restarted on a full disk"
    vm.run("rm -f /var/BALLOON*; sync")
    time.sleep(2)
    assert int(vm.run("df -k --output=avail /var | tail -1")) > 102400, "space was not freed"
    wait_undo()  # the change armed while the disk was full is undone once it is free again

    step("no memory left: routing survives, no critical service stays dead")
    before = sources()
    vm.run("systemd-run -q --unit hog --scope -p MemoryMax=3G "
           "bash -c 'a=; while true; do a=$a$(head -c 20000000 /dev/zero | tr \"\\0\" x); done' >/dev/null 2>&1 &", check=False)
    time.sleep(12)
    vm.run("systemctl stop hog.scope 2>/dev/null; pkill -f 'tr' 2>/dev/null; true")
    assert vm.run("systemctl is-system-running", check=False)[1] != "stopping"
    assert sources() == before, "routing stopped under memory pressure"
    assert vm.run("systemctl --failed --no-legend | wc -l").endswith("0"), \
        vm.run("systemctl --failed --no-legend")

    step("a full connection table: a guest floods it, the owner's traffic still flows")
    vm.run("/root/lab talk")  # a steady TCP stream and pings from the PC to the internet
    time.sleep(2)
    for _ in range(2):
        vm.run(f"ip netns exec iot {A} fill 192.0.2.1 140000 2", timeout=200)
    count = int(vm.run("cat /proc/sys/net/netfilter/nf_conntrack_count"))
    mx = int(vm.run("cat /proc/sys/net/netfilter/nf_conntrack_max"))
    print(f"connection table: {count} of {mx}")
    assert count >= mx * 0.9, "the table did not fill"
    assert sources() == {W1, W2}, "the owner could not reach the internet with a full table"
    talked = vm.run("/root/lab talked")
    got = int(talked.split("numbers=")[1].split()[0])
    transmitted, received = (int(x) for x in talked.split("\n")[-1].split()[:4:3])
    print(talked.replace("\n", " | "))
    assert got > 100 and received > transmitted * 0.5, "the ongoing stream was cut off"

    step("back from a newer version: five changes with a setting that this one does not know, and the network still works")
    good = st()["gen"]
    for i in range(5):
        vm.run(f"thermo apply {change(f'newer{i}')} && thermo confirm", timeout=90)
    newest = st()["gen"]; gens = [g for g in range(good + 1, newest + 1) if vm.run(f"test -d /var/lib/thermopylae/gen/{g}", check=False)[0] == 0]
    assert len(gens) >= 5, gens
    for g in gens:
        d = f"/var/lib/thermopylae/gen/{g}"
        c, sums = (json.loads(vm.run(f"cat {d}/{f}.json")) for f in ("config", "manifest"))
        c["from_a_newer_version"] = True; text = json.dumps(c, indent=1); sums["config.json"] = hashlib.sha256((text + "\n").encode()).hexdigest()
        vm.run(f"cp -a {d} /root/kept-{g}"); lab.put(f"{d}/config.json", text); lab.put(f"{d}/manifest.json", json.dumps(sums, indent=1))

    def restarted(mode, gen):
        vm.run("systemctl restart thermo-netd"); end = time.time() + 60
        while time.time() < end and not (st()["mode"] == mode and sources() == {W1, W2}): time.sleep(2)
        assert (st()["mode"], st()["gen"], sources()) == (mode, gen, {W1, W2}), vm.run("thermo status; journalctl -u thermo-netd -n 20 --no-pager -o cat")
    restarted("recovery", good)
    assert st()["confirmed"] == newest, "the newer settings are no longer the ones to come back to"
    for g in gens: vm.run(f"cp -a /root/kept-{g}/. /var/lib/thermopylae/gen/{g}/")
    restarted("normal", newest)

    print("FAILURE TEST PASSED")
finally:
    vm.kill()
