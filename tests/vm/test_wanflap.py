#!/usr/bin/env python3
"""A WAN whose network card is taken down and brought back must recover by
itself. The kernel drops the card's routes when its link goes down and does not
put the path's own route back on its own, which once left the WAN stuck "down".
Usage: test_wanflap.py <raw dev image>"""
import sys
from router_lab import CONF, Lab
from vm import step

lab = Lab(sys.argv[1], "wanflap")
vm = lab.vm


def up(port):
    return next((w for w in lab.status()["wans"] if w["port"] == port), {}).get("up")


try:
    assert lab.up() == "running"
    lab.install()
    vm.run(f"thermo apply {lab.write('c', CONF)} && thermo confirm", timeout=90)
    lab.wans("wan1", "wan2", "wan3")
    assert up("wan1") and up("wan2")

    step("the card of a static WAN is taken down and brought back")
    vm.run("ip link set wan1 down; sleep 2; ip link set wan1 up")
    lab.wait("wan1 comes back by itself", lambda: up("wan1"), 40)
    assert up("wan2"), "the other WAN went away"

    step("and again, a few times in a row")
    for _ in range(3):
        vm.run("ip link set wan1 down; sleep 1; ip link set wan1 up; sleep 1")
    lab.wait("wan1 comes back after repeated flaps", lambda: up("wan1"), 40)

    print("WAN RECOVER TEST PASSED")
finally:
    vm.kill()
