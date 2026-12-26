#!/usr/bin/env python3
"""Addresses from a provider: the setup that Settings > Tools proposes for a Proxmox host. The router's own address is a
/32 whose gateway is elsewhere, the others are routed to it, and what arrives is counted for each.
Usage: test_subnets.py <raw dev image>. The provider's namespace takes the part of the Proxmox host."""
import copy, json, sys
from router_lab import CONF, Lab
from vm import step

lab = Lab(sys.argv[1], "subnets")
vm, write, wait = lab.vm, lab.write, lab.wait
ME = "45.30.0.40"
seen = lambda: {x["address"]: x for x in lab.api("subnets")["addresses"]}
knock = lambda a, port: vm.run(f"ip netns exec isp timeout 1 ncat -z -w 1 -s 192.0.2.77 {a} {port}", check=False)

try:
    assert lab.up() == "running"; lab.install()
    step("a WAN address alone in its /32, with a gateway outside")
    # As web/src/lib/subnet.ts writes them: see "passes a subnet on to the router" in its test.
    vm.run(f"ip -n isp route replace {ME}/32 dev w1; ip -n isp route replace {ME}/29 via {ME} dev w1; ip -n isp route replace 45.31.0.9/32 via {ME} dev w1")
    conf = copy.deepcopy(CONF)
    conf["wans"][0].update(addressing="static", address=f"{ME}/32", gateway="198.51.100.1", subnets=[f"{ME}/29", "45.31.0.9/32"])
    conf["rules"] = []
    vm.run(f"thermo apply {write('subnets', conf)} && thermo confirm", timeout=90)
    lab.wans("wan1", "wan2", "wan3")
    vm.run("/root/lab dhcp pc", timeout=60)
    s = lab.sources("pc"); print(s); assert s.get(ME) and "none" not in s, s

    step("every address of the subnet arrives, also the first and the last, and the single one")
    for i in range(8): knock(f"45.30.0.{40 + i}", 1000 + i)
    knock("45.31.0.9", 2000); knock("45.31.0.9", 2000)
    got = seen(); print(json.dumps(got.get("45.30.0.47")))
    assert set(got) == {f"45.30.0.{40 + i}" for i in range(8)} | {"45.31.0.9"}, set(got)
    for i in range(1, 8):
        x = got[f"45.30.0.{40 + i}"]; f = x["from"][0]
        assert x["packets"] >= 1 and (f["address"], f["protocol"], f["port"]) == ("192.0.2.77", "tcp", 1000 + i), x
    assert got["45.31.0.9"]["packets"] > got["45.30.0.47"]["packets"]
    vm.run("ip netns exec isp ping -c 1 -W 1 45.30.0.44", check=False)
    assert seen()["45.30.0.44"]["from"][0]["protocol"] == "icmp"

    step("they are only counted: nothing goes back to the provider, and other changes do not reset them")
    assert vm.run("nft list table inet thermopylae_subnets").count("update @") == 3
    conf["hostname"] = "other"; vm.run(f"thermo apply {write('name', conf)} && thermo confirm", timeout=90)
    assert seen()["45.31.0.9"]["packets"] >= got["45.31.0.9"]["packets"]

    step("a network card answers only for its own address")
    two = next(w["address"] for w in lab.status()["wans"] if w["port"] == "wan2").split("/")[0]
    arp = lambda dev, a: vm.run(f"ip netns exec isp arping -c 2 -w 3 -I {dev} {a}", check=False)[0] == 0
    assert arp("w1", ME) and arp("w2", two), "the router must answer for its own addresses"
    assert not arp("w1", two), "wan1 answered for the address of wan2"

    step("without subnets nothing is left")
    del conf["wans"][0]["subnets"]; vm.run(f"thermo apply {write('less', conf)} && thermo confirm", timeout=90)
    assert seen() == {} and vm.run("nft list table inet thermopylae_subnets", check=False)[0] != 0
    print("SUBNETS TEST PASSED")
finally:
    vm.kill()
