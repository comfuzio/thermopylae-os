#!/usr/bin/env python3
"""A WAN whose network card is taken down and brought back must recover by
itself. The kernel drops the card's routes when its link goes down and does not
put the path's own route back on its own, which once left the WAN stuck "down".
Usage: test_wanflap.py <raw dev image>"""
import sys, time
from router_lab import CONF, Lab
from vm import step

lab = Lab(sys.argv[1], "wanflap")
vm = lab.vm


def default(table):
    """The way out in a routing table."""
    return vm.run(f"ip -4 route show table {table} | grep ^default | cat")


def up(port):
    return next((w for w in lab.status()["wans"] if w["port"] == port), {}).get("up")


try:
    assert lab.up() == "running"
    lab.install()
    vm.run(f"thermo apply {lab.write('c', CONF)} && thermo confirm", timeout=90)
    lab.wans("wan1", "wan2", "wan3")
    assert up("wan1") and up("wan2")

    step("the card of a static WAN is taken down and brought back")
    vm.run("ip link set wan1 down"); lab.wait("it is noticed", lambda: not up("wan1"), 20)
    vm.run("ip link set wan1 up")
    lab.wait("wan1 comes back by itself", lambda: up("wan1"), 40)
    assert up("wan2"), "the other WAN went away"

    step("and again, a few times in a row")
    for _ in range(3):
        vm.run("ip link set wan1 down; sleep 1; ip link set wan1 up; sleep 1")
    lab.wait("wan1 comes back after repeated flaps", lambda: up("wan1"), 40)

    step("a short one, which no check needs to notice: the router's own way out returns, too")
    lab.wait("steady", lambda: up("wan1") and "wan1" in default("main"), 40)
    vm.run("ip link set wan1 down; ip link set wan1 up")
    assert "wan1" not in default(1001) + default("main"), "nothing was lost, so nothing is tested"
    lab.wait("both routes", lambda: "wan1" in default(1001) and ("wan1" in default("main") or not up("wan1")), 20)
    lab.wait("wan1 is the way out again", lambda: up("wan1") and "wan1" in default("main"), 40)

    step("a provider that stops answering: noticed as fast as before, with one check at a time")
    # Each check also pings the gateway, for the history. Only the pings to the check's own address are counted: one a check.
    vm.run("ip netns exec isp nft 'table ip deaf { chain c { type filter hook prerouting priority -300; iifname \"w1\" ip daddr 192.0.2.1 icmp type echo-request counter drop; iifname \"w1\" icmp type echo-request drop; }; }'")
    start = time.time(); lab.wait("wan1 is down", lambda: not up("wan1"), 20); took = time.time() - start
    checks = int(vm.run("ip netns exec isp nft -j list table ip deaf | jq -M '[.. | .counter? // empty | .packets] | add'").splitlines()[-1])
    print(f"down after {took:.1f} s and {checks} checks"); assert took < 11 and checks <= took / 2 + 2, "more than one check at a time"
    vm.run("ip netns exec isp nft delete table ip deaf"); lab.wait("wan1 is back", lambda: up("wan1"), 40)

    print("WAN RECOVER TEST PASSED")
finally:
    vm.kill()
