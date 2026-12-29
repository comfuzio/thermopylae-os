#!/usr/bin/env python3
"""Fixed addresses with real DHCP clients that keep running: when a device moves to
its new address, clearing, a range that moved, and ports for one device only.
Usage: test_dhcp.py <raw dev image>"""
import copy, sys, time
from router_lab import CONF, Lab
from vm import step

lab = Lab(sys.argv[1], "dhcp"); vm, wait = lab.vm, lab.wait


def apply(name, c, keep=True): vm.run(f"thermo apply {lab.write(name, c)}" + (" && thermo confirm" if keep else ""), timeout=90)
def addresses(ns): return [x.split("/")[0] for x in vm.run(f"ip -n {ns} -4 -br addr show eth0 | cat").split()[2:]]
def mac(ns): return vm.run(f"ip netns exec {ns} cat /sys/class/net/eth0/address").strip().splitlines()[-1]
def pings(ns, to="10.0.10.1"): return vm.run(f"ip netns exec {ns} ping -c2 -W1 {to}", check=False)[0] == 0
def client(ns):
    """A DHCP client that stays, with files of its own, as a real device has."""
    vm.run(f"mkdir -p /root/dh-{ns}; systemd-run -q --unit dh-{ns} -p PrivateMounts=yes -p BindPaths='/root/dh-{ns}:/var/lib/dhcpcd' -p TemporaryFileSystem=/run/dhcpcd ip netns exec {ns} dhcpcd -4 -L -B -c /bin/true eth0")
def renew(ns):
    """What the client does by itself after a quarter of an hour."""
    vm.run(f"nsenter -t $(systemctl show -P MainPID dh-{ns}) -m -n dhcpcd -4 -N eth0", timeout=60)
def has(ns, a, seconds=25):
    start = time.time(); wait(f"{ns} has {a}", lambda: addresses(ns) == [a], seconds); print(f"{ns} has {a} after {time.time() - start:.0f} s")
def clear(**w):
    out = lab.api("dhcp-clear", {"network": "lan", **w}); print(out); return out
def fixed(**who): return [{"mac": MAC[ns], **({"address": x} if isinstance(x, str) else x)} for ns, x in who.items()]
def table(): return vm.run("nft list table bridge thermopylae", check=False)[1]
def leases(): return vm.run("cat /var/lib/kea/kea-leases4.csv")


conf = copy.deepcopy(CONF)
conf["ports"] += [{"name": f"lan{i}", "mac": f"02:00:00:00:00:0{i + 4}", "role": "lan", "network": "lan"} for i in (2, 3)]
dhcp = conf["networks"][0]["dhcp"]

try:
    assert lab.up() == "running"; lab.install(); vm.run("/root/lab switch"); apply("start", conf)
    step("three devices get addresses of the range, one of them behind a switch")
    ALL = ("pc", "pc2", "pc3"); MAC = {ns: mac(ns) for ns in ALL}
    for ns in ALL: client(ns)
    for ns in ALL: wait(f"{ns} has an address", lambda: any(a.startswith("10.0.10.1") for a in addresses(ns)))
    old = {ns: addresses(ns)[0] for ns in ALL}; print(old); assert len(set(old.values())) == 3
    assert "renew-timer\": 900" in vm.run("cat /run/kea/kea.json") and table() != "" and "chain" not in table()

    step("a fixed address outside the range: the device keeps the old one, until its port was off for a moment")
    dhcp["fixed"] = fixed(pc="10.0.10.20"); apply("fixed", conf)
    time.sleep(5); assert addresses("pc") == [old["pc"]], "a device does not notice by itself"
    assert clear(clear=True, reconnect=True) == {"forgotten": 0, "ports": ["lan1", "trunk1", "lan2", "lan3"]}
    has("pc", "10.0.10.20"); wait("the others are back", lambda: all(addresses(ns) == [old[ns]] and pings(ns) for ns in ALL[1:]))
    assert pings("pc") and not any(p.get("unstable") for p in lab.status()["ports"])

    step("only the port of one device")
    dhcp["fixed"] = fixed(pc="10.0.10.20", pc2="10.0.10.150"); apply("one", conf)
    assert clear(mac=MAC["pc2"], reconnect=True) == {"forgotten": 0, "ports": ["lan2"]}; has("pc2", "10.0.10.150")

    step("behind a switch: the next time it asks, it moves")
    dhcp["fixed"] += fixed(pc3="10.0.10.30"); apply("switched", conf)
    clear(mac=MAC["pc3"], reconnect=True); time.sleep(8); assert addresses("pc3") == [old["pc3"]]
    renew("pc3"); has("pc3", "10.0.10.30")

    step("two devices change places")
    dhcp["fixed"] = fixed(pc="10.0.10.150", pc2="10.0.10.20", pc3="10.0.10.30"); apply("places", conf)
    clear(clear=True, reconnect=True)
    has("pc", "10.0.10.150", 60); has("pc2", "10.0.10.20", 60)
    assert addresses("pc3") == ["10.0.10.30"]

    step("no longer fixed: back to the range; and the range moves away from everybody")
    dhcp["fixed"] = fixed(pc3="10.0.10.30"); apply("free", conf); clear(clear=True, reconnect=True)
    wait("pc2 is in the range", lambda: len(a := addresses("pc2")) == 1 and 100 <= int(a[0].split(".")[-1]) <= 200)
    dhcp.update(start="10.0.10.210", end="10.0.10.220"); apply("moved", conf)
    renew("pc2"); wait("pc2 is in the new range", lambda: len(a := addresses("pc2")) == 1 and 210 <= int(a[0].split(".")[-1]) <= 220)
    # This turns off the port of pc2 for a moment as well, so wait for both.
    clear(reconnect=True); wait("pc is, too, and pc2 is back", lambda: all(len(a := addresses(ns)) == 1 and 210 <= int(a[0].split(".")[-1]) <= 220 for ns in ("pc", "pc2")))
    assert addresses("pc3") == ["10.0.10.30"]

    step("a device that is gone is forgotten, and its address is free")
    gone = addresses("pc2")[0]; vm.run("systemctl stop dh-pc2; ip -n pc2 link set eth0 down; sleep 1")
    lab.wait("its port is seen as empty", lambda: MAC["pc2"] not in vm.run("bridge fdb show br br0"), 10)
    assert clear(clear=True)["forgotten"] >= 1 and clear(clear=True)["forgotten"] == 0
    assert MAC["pc2"] not in vm.run("ip -4 neigh show dev br0.10")
    now = int(vm.run("date +%s").split()[-1]); last = [l.split(",") for l in leases().splitlines() if l.startswith(gone + ",")][-1]
    assert int(last[4]) <= now, "the list of devices must not show it any more"
    dhcp["fixed"] = fixed(pc=gone, pc3="10.0.10.30"); apply("reuse", conf); clear(mac=MAC["pc"], reconnect=True); has("pc", gone)
    vm.run("ip -n pc2 link set eth0 up; ip -n pc2 addr flush dev eth0"); client("pc2")
    wait("pc2 has another one", lambda: len(a := addresses("pc2")) == 1 and a[0] != gone and a[0].startswith("10.0.10.2"))

    step("a port for one device only: nothing goes through at another, not even to its neighbours")
    here = addresses("pc")[0]; assert pings("pc3", here)
    dhcp["fixed"] = fixed(pc=gone, pc3={"address": "10.0.10.30", "port": "lan1"}); apply("wrong", conf); print(table())
    assert not pings("pc3") and not pings("pc3", here) and pings("pc") and pings("pc2")
    dhcp["fixed"] = fixed(pc={"address": gone, "port": "lan1"}, pc3={"address": "10.0.10.30", "port": "lan3"}); apply("right", conf)
    assert pings("pc3") and pings("pc") and pings("pc3", here)
    dhcp["fixed"] = fixed(pc={"address": gone, "port": "lan2"}); apply("unsure", conf, keep=False); assert not pings("pc")
    vm.run("thermo rollback", timeout=60); wait("the way back takes the lock along", lambda: pings("pc"))
    dhcp["fixed"] = fixed(pc=gone); apply("none", conf); assert "chain" not in table() and pings("pc3")

    step("it survives a broken lease file and a restart")
    vm.run("systemctl stop thermo-dhcp; printf '10.0.10.2' >> /var/lib/kea/kea-leases4.csv; systemctl start thermo-dhcp")
    assert vm.run("systemctl is-active thermo-dhcp").strip().endswith("active")
    L = "/var/lib/kea/kea-leases4.csv"
    vm.run(f"systemctl stop thermo-dhcp; (head -c 4096 /dev/zero; echo; tail -n +2 {L}) > /root/l; cat /root/l > {L}; head -c 4096 /dev/zero > {L}.2; chown kea: {L}.2; systemctl start thermo-dhcp", timeout=60)
    print(vm.run("journalctl -u thermo-dhcp --no-pager -o cat | grep damaged; ls -l /var/lib/kea")); assert vm.run(f"head -c 15 {L}") == "address,hwaddr," and vm.run(f"grep -c ^10.0.10 {L}").strip() != "0"
    clear(mac=MAC["pc"], reconnect=True); time.sleep(6); has("pc", gone)
    log = vm.run("journalctl -u thermo-dhcp -u thermo-netd --no-pager -o cat | grep -v '^{' | tail -60"); print(log); assert "panic" not in log
    print("DHCP TEST PASSED")
finally:
    vm.kill()
