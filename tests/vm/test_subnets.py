#!/usr/bin/env python3
"""Addresses from a provider: the setup that Settings > Tools proposes for a Proxmox host. The router's own address is a
/32 whose gateway is elsewhere, the others are routed to it, and what arrives is counted for each. Port forwards
answer on them, and devices go out with them.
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

    step("each address has its own port 443")
    vm.run("/root/lab dhcp iot", timeout=60)
    ip = {n: vm.run(f"ip -n {n} -j -4 a show eth0 | jq -r '.[0].addr_info[0].local'") for n in ("pc", "iot")}
    for n in ip: vm.run(f"systemd-run -q --unit web-{n} ip netns exec {n} ncat -lk 443 -c 'echo {n}'")
    who = lambda a, port=443: vm.run(f"ip netns exec isp timeout 2 ncat --recv-only -w 1 -s 192.0.2.77 {a} {port} 2>/dev/null", check=False)[1].strip()
    to = lambda n, port, **more: {"wan": "wan1", "protocol": "tcp", "port": port, "to": ip[n], "to_port": 443, **more}
    conf["forwards"] = [to("pc", 443, address="45.30.0.41"), to("iot", 443, address="45.30.0.47"), to("iot", 443, address="45.31.0.9"), to("pc", 8443)]
    conf["rules"] = [{"network": "iot", "via": "private"}]
    vm.run(f"thermo apply {write('ports', conf)} && thermo confirm", timeout=90); lab.wans("wan1", "wan2", "wan3")
    got = {a: who(a) for a in ("45.30.0.41", "45.30.0.47", "45.31.0.9", ME, "45.30.0.42")}; print(got)
    assert got == {"45.30.0.41": "pc", "45.30.0.47": "iot", "45.31.0.9": "iot", ME: "", "45.30.0.42": ""}, got
    assert who(ME, 8443) == "pc" and who("45.30.0.41", 8443) == "", "a forward without an address is for the router's own only"
    for n in ip: assert vm.run(f"/root/lab open {n} 45.30.0.41 443") == "yes", f"{n} by the public address"
    assert vm.run("/root/lab open iot 45.30.0.42 443") == "no"
    assert vm.run("/root/lab open iot 45.30.0.41 22") == "no", "no way to the router's own services"
    ping = lambda a: vm.run(f"ip netns exec isp ping -c 1 -W 1 {a}", check=False)[0] == 0
    assert ping("45.30.0.41") and ping(ME) and not ping("45.30.0.42"), "only addresses in use answer"

    step("devices and networks go out with an address of their own, the router and everybody else with the WAN's")
    s = lab.sources("iot"); print("iot", s); assert s == {ME: 40}, s
    conf["wans"][0]["outgoing"] = [{"address": "45.30.0.41", "from": [ip["pc"]]}, {"address": "45.30.0.42", "from": ["iot", "lan"]}]
    vm.run(f"thermo apply {write('out', conf)} && thermo confirm", timeout=90); lab.wans("wan1", "wan2", "wan3")
    s = lab.sources("iot"); print("iot", s); assert s == {"45.30.0.42": 40}, s
    s = lab.sources("pc"); print("pc", s); assert set(s) == {"45.30.0.41", two}, "the device before its network, and only on this WAN"
    assert json.loads(vm.run("ip -j route get 192.0.2.50 oif wan1"))[0]["prefsrc"] == ME, "the router's own connections"
    assert who("45.30.0.41") == "pc"

    step("addresses on the provider's cable: the router answers for those in use")
    second = {"wan": "wan2", "protocol": "tcp", "port": 443, "to": ip["pc"], "to_port": 443, "address": "203.0.113.9"}
    conf["wans"][1]["subnets"] = ["203.0.113.8/29"]; conf["forwards"].append(second)
    vm.run(f"thermo apply {write('cable', conf)} && thermo confirm", timeout=90)
    assert arp("w2", "203.0.113.9") and not arp("w2", "203.0.113.10") and not arp("w1", "203.0.113.9")
    assert who("203.0.113.9") == "pc"
    s = lab.sources("pc"); print("pc", s); assert set(s) == {"45.30.0.41", two}, s

    step("a restart of the service keeps them")
    vm.run("systemctl restart thermo-netd"); lab.wans("wan1", "wan2", "wan3"); assert who("45.30.0.41") == "pc" and who("203.0.113.9") == "pc"
    conf["forwards"] = [f for f in conf["forwards"] if f.get("address") != "45.30.0.47"]
    vm.run(f"thermo apply {write('fewer', conf)} && thermo confirm", timeout=90)
    a = vm.run("ip -c=never -4 addr show dev wan1"); assert "45.30.0.47" not in a and "45.30.0.41/32 scope link" in a and f"{ME}/32 " in a, a
    assert who("45.30.0.47") == "" and who("45.30.0.41") == "pc"

    step("without subnets nothing is left")
    for w in conf["wans"]: w.pop("subnets", None); w.pop("outgoing", None)
    conf["forwards"] = []
    vm.run(f"thermo apply {write('less', conf)} && thermo confirm", timeout=90)
    a = vm.run("ip -c=never -4 addr"); assert "scope link" not in a and f"{ME}/32" in a, a
    assert seen() == {} and vm.run("nft list table inet thermopylae_subnets", check=False)[0] != 0
    print("SUBNETS TEST PASSED")
finally:
    vm.kill()
