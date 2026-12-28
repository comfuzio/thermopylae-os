#!/usr/bin/env python3
"""Several ports in one network work as a switch, and a loop between them is stopped.
Usage: test_switch.py <raw dev image>"""
import copy, sys, time
from router_lab import CONF, Lab
from vm import step

lab = Lab(sys.argv[1], "switch")
vm, write, status, wait = lab.vm, lab.write, lab.status, lab.wait


def loop(port): return next(p for p in status()["ports"] if p["name"] == port).get("loop")
def pings(ns, addr): return vm.run(f"ip netns exec {ns} ping -c2 -W2 {addr}", check=False)[0] == 0
def reach(ns, addr):
    """While frames circle, switches learn devices behind the wrong port. They
    find them again when the devices look for each other anew, after some seconds."""
    start = time.time(); wait(f"{ns} reaches {addr}", lambda: pings(ns, addr), 30)
    print(f"{ns} reaches {addr} after {time.time() - start:.0f} s")
def apply(name, c): vm.run(f"thermo apply {write(name, c)} && thermo confirm", timeout=90)
def address(ns): return vm.run(f"ip -n {ns} -4 -br addr show eth0 | cat").split()[-1].split("/")[0]
def frames(): return int(vm.run("/root/lab frames").splitlines()[-1])
def cable(state): vm.run(f"ip -n sw link set q8 {state}")
def misplaced():
    """Devices that the router looks for behind lan3, where only pc3 is."""
    macs = {ns: vm.run(f"ip netns exec {ns} cat /sys/class/net/eth0/address") for ns in ("pc", "pc2")}
    behind = vm.run("bridge fdb show brport lan3 dynamic"); return [ns for ns, mac in macs.items() if mac in behind]
def quiet():
    n = frames(); print("frames in 3 seconds:", n); assert n < 300, "the broadcasts still circle"


conf = copy.deepcopy(CONF)
conf["ports"] += [{"name": f"lan{i}", "mac": f"02:00:00:00:00:0{i + 4}", "role": "lan", "network": "lan"} for i in (2, 3, 4)]

try:
    assert lab.up() == "running"; lab.install()
    step("a switch")
    vm.run("/root/lab switch"); apply("switch", conf)
    for ns in ("pc", "pc2", "pc3"): vm.run(f"/root/lab dhcp {ns}", timeout=60)
    pc, pc2, pc3 = map(address, ("pc", "pc2", "pc3")); print(pc, pc2, pc3)
    assert len({pc, pc2, pc3}) == 3 and all(a.startswith("10.0.10.") for a in (pc, pc2, pc3))
    assert pings("pc", pc2) and pings("pc2", pc3) and pings("pc3", pc), "devices of one network must reach each other"
    print("a frame to nobody:", vm.run("/root/lab frame pc:eth0 pc2:eth0 02:aa:aa:aa:aa:aa").splitlines()[-1])
    time.sleep(8); assert not any(p.get("loop") for p in status()["ports"]), "there is no loop"
    quiet()

    step("a second cable to the same switch")
    cable("up"); start = time.time()
    wait("the loop is noticed", lambda: loop("lan4"), 15); print(f"after {time.time() - start:.1f} s:", loop("lan4"))
    assert loop("lan4") == {"with": "lan3", "networks": ["lan"]} and not loop("lan3")
    quiet(); reach("pc3", "10.0.10.1"); reach("pc3", pc)  # the first cable keeps working
    print(vm.run("thermo status | grep -A10 ^Ports"))

    step("it stays blocked: a while later, after another change, and after a restart of the daemon")
    time.sleep(20); assert loop("lan4"); quiet()
    c = copy.deepcopy(conf); c["hostname"] = "gate2"; apply("name", c); assert loop("lan4"); quiet()
    # Without the protection the loop is real: this is what it saves us from.
    vm.run("systemctl stop thermo-netd; bridge vlan set vid 10 dev lan4 state forwarding; ip netns exec pc3 ping -c1 -W1 10.0.10.250", check=False)
    n = frames(); print("frames in 3 seconds without protection:", n); assert n > 3000, "this test has no loop"
    vm.run("systemctl start thermo-netd", timeout=60); wait("noticed again", lambda: loop("lan4"), 15); quiet()
    assert not misplaced(), "the router must forget what it learned while frames circled"
    reach("pc3", pc)

    step("the cable is gone")
    cable("down"); wait("it is over", lambda: not loop("lan4"), 30)
    vm.run("ip -n sw link set q7 down"); cable("up")   # now lan4 is the only way
    reach("pc3", pc); assert not loop("lan4") and not loop("lan3")
    vm.run("ip -n sw link set q7 up"); wait("a loop again", lambda: loop("lan4"), 15); quiet()

    step("only the network that loops is blocked")
    c["ports"][-2] = {"name": "lan3", "mac": "02:00:00:00:00:07", "role": "trunk", "network": "lan", "tagged": ["iot"]}
    c["ports"][-1] = {"name": "lan4", "mac": "02:00:00:00:00:08", "role": "trunk", "tagged": ["iot", "guest"]}
    c["networks"].append({"name": "guest", "vlan": 30, "address": "10.0.30.1/24"})
    apply("trunks", c); wait("a loop in iot", lambda: loop("lan4"), 15); print(loop("lan4"))
    assert loop("lan4") == {"with": "lan3", "networks": ["iot"]}
    assert pings("pc3", "10.0.30.1"), "guest is on lan4 only, it must work"
    reach("pc3", pc); quiet()

    print("SWITCH TEST PASSED")
finally:
    vm.kill()
