#!/usr/bin/env python3
"""Countries: open ports reached from some countries only, networks that cannot reach others, over IPv4 and IPv6;
open connections end when their country goes; bad data keeps the old; your own networks are never refused.
Usage: test_countries.py <raw dev image>. Which address is where is invented for the test."""
import copy, json, sys
from router_lab import CONF, W1, Lab
from vm import step

lab = Lab(sys.argv[1], "countries")
vm, write, wait = lab.vm, lab.write, lab.wait
# 192.0.2.1 to .15 are in Greece, .16 to .31 in France, the rest in no country.
# The data also says that your own network and the provider's gateway are in France.
DATA = """0.0.0.0,0.255.255.255,ZZ
10.0.0.0,10.255.255.255,FR
45.10.0.0,45.10.0.255,GR
45.20.0.0,45.20.0.255,FR
192.0.2.0,192.0.2.15,GR
192.0.2.16,192.0.2.31,FR
198.51.100.0,198.51.100.255,FR
2001:db8:ffff::,2001:db8:ffff::f,GR
2001:db8:ffff::10,2001:db8:ffff::1f,FR"""
HOLD = """import socket, sys, time
s = socket.create_connection((sys.argv[2], int(sys.argv[3])), 3, (sys.argv[1], 0)); s.settimeout(1)
while True:
    try: s.sendall(b"x"); ok = s.recv(1) == b"x"
    except OSError: ok = False
    print("ok" if ok else "no", flush=True); time.sleep(0.3)
"""
last = lambda name: vm.run(f"tail -n 1 /root/{name}.log 2>/dev/null; true").splitlines()[-1:]
reach = lambda src, port=443: vm.run(f"ip netns exec isp timeout 2 ncat -z -s {src} {W1} {port}", check=False)[0] == 0
ping = lambda ns, a: vm.run(f"ip netns exec {ns} ping -c 2 -W 2 {a} >/dev/null && echo yes || echo no", timeout=30).splitlines()[-1] == "yes"
from6 = lambda ns: {k: int(v) for k, v in (x.split("=") for x in vm.run(f"/root/lab from6 {ns}", timeout=90).splitlines()[-1].split())}


def apply(name, c):
    vm.run(f"thermo apply {write(name, c)} && thermo confirm", timeout=90)


def data(text):
    lab.put("/root/data.csv", text)
    return vm.run("thermo countries update /root/data.csv 2>&1", check=False, timeout=90)


def roam(ns, i, net):
    """A WireGuard device in this network of the internet."""
    vm.run("thermo vpn peer home " + ns + f" > /root/{ns}.conf")
    vm.run(f"""(set -e
ip netns add {ns}; ip link add d{i} type veth peer name e{i}
ip link set d{i} netns isp name o{i}; ip -n isp addr add {net}.1/24 dev o{i}; ip -n isp link set o{i} up
ip link set e{i} netns {ns} name eth0; ip -n {ns} addr add {net}.2/24 dev eth0; ip -n {ns} link set eth0 up
ip -n {ns} route add default via {net}.1; ip -n {ns} link add wg0 type wireguard
grep -v -e '^Address' -e '^DNS' /root/{ns}.conf > /root/{ns}.wg; ip netns exec {ns} wg setconf wg0 /root/{ns}.wg
ip -n {ns} addr add $(sed -n 's/^Address = //p' /root/{ns}.conf | cut -d, -f1) dev wg0; ip -n {ns} link set wg0 up
ip -n {ns} route add 10.100.0.1 dev wg0)""")


try:
    assert lab.up() == "running"; lab.install()
    lab.put("/root/hold.py", HOLD)
    vm.run("/root/lab v6")
    conf = copy.deepcopy(CONF)
    conf["wans"][0]["ipv6"] = "auto"
    conf["networks"][0]["ipv6"], conf["networks"][1]["ipv6"] = {"subnet": 1}, {"subnet": 2}
    apply("plain", conf); lab.wans("wan1", "wan2", "wan3")
    vm.run("/root/lab dhcp pc", timeout=60); vm.run("/root/lab dhcp iot", timeout=60)
    pc = vm.run("ip -n pc -j -4 a show eth0 | jq -r '.[0].addr_info[0].local'").splitlines()[-1]
    vm.run("systemd-run -q --unit echo ip netns exec pc ncat -lk 443 -e /bin/cat; systemd-run -q --unit echo2 ip netns exec pc ncat -lk 444 -e /bin/cat")
    assert "no data" in vm.run("thermo countries")

    step("before there is data: 'only' refuses everyone from the internet, 'except' nobody")
    conf["forwards"] = [{"wan": "wan1", "protocol": "tcp", "port": 443, "to": pc, "to_port": 443, "countries": {"only": ["GR"]}},
                        {"wan": "wan1", "protocol": "tcp", "port": 444, "to": pc, "to_port": 444, "countries": {"except": ["FR"]}}]
    conf["wireguard"] = [{"name": "home", "countries": {"only": ["GR"]}, "peers": [{"name": "athens", "reach": "router"}, {"name": "paris", "reach": "router"}]}]
    conf["countries"] = {"networks": [{"network": "iot", "block": ["FR"]}]}
    apply("countries", conf)
    assert not reach("192.0.2.3") and reach("192.0.2.3", 444) and reach("192.0.2.20", 444)
    assert vm.run(f"/root/lab open pc {W1} 443") == "yes", "your own network was refused at its own port"

    step("data from a file")
    rc, out = data(DATA); print(out); assert rc == 0 and "your file" in out
    wait("the rules with the data", lambda: reach("192.0.2.3"), 15)
    print(vm.run("thermo countries"))
    for a, country in (("192.0.2.3", "GR"), ("192.0.2.20", "FR"), ("2001:db8:ffff::11", "FR")):
        assert f"{a} is in {country}." in vm.run(f"thermo countries find {a}")
    assert "in no country" in vm.run("thermo countries find 192.0.2.40") and "never refuse" in vm.run("thermo countries find 198.51.100.1")
    assert "refused by: network iot" in vm.run("thermo countries find 192.0.2.20")

    step("coming in: only Greece, or everyone but France; no country counts as another one")
    got = {(a, p): reach(a, p) for a in ("192.0.2.3", "192.0.2.20", "192.0.2.40") for p in (443, 444)}; print(got)
    assert got == {("192.0.2.3", 443): True, ("192.0.2.20", 443): False, ("192.0.2.40", 443): False,
                   ("192.0.2.3", 444): True, ("192.0.2.20", 444): False, ("192.0.2.40", 444): True}
    assert vm.run(f"/root/lab open pc {W1} 443") == "yes" and ping("pc", "10.0.10.1"), "the data moved your own network to France"
    lab.wans("wan1", "wan2", "wan3")

    step("going out: the IoT network does not reach France, over IPv4 and IPv6; the other network does")
    s = lab.sources("iot"); print("iot", s); assert s.get("none") == 16 and sum(s.values()) == 40
    s = lab.sources("pc"); print("pc", s); assert "none" not in s
    wait("IPv6", lambda: from6("iot").get("none", 0) < 40 and "none" not in from6("pc"), 60)
    s = from6("iot"); print("iot over IPv6", s); assert s.get("none") == 10   # ::10 to ::19
    took = vm.run("ip netns exec iot python3 -c 'import socket,time; t=time.time(); s=socket.socket(); s.settimeout(9); r=s.connect_ex((\"192.0.2.20\",80)); print(r, time.time()-t<1)'").splitlines()[-1]
    assert took == "111 True", f"a refused device must be told at once: {took}"

    step("WireGuard: a device in Greece connects, one in France does not")
    roam("athens", 1, "45.10.0"); roam("paris", 2, "45.20.0")
    wait("the device in Greece", lambda: ping("athens", "10.100.0.1"))
    assert not ping("paris", "10.100.0.1")

    step("who was refused is shown")
    out = vm.run("thermo countries"); print(out)
    c = lab.api("countries"); r = {(x["address"], x.get("device", ""), x["port"], x["country"]) for x in c["refused"] if x.get("country")}
    iot = vm.run("ip -n iot -j -4 a show eth0 | jq -r '.[0].addr_info[0].local'").splitlines()[-1]
    assert ("192.0.2.20", "", 443, "FR") in r and ("192.0.2.20", iot, 80, "FR") in r and any(x[0] == "45.20.0.2" for x in r), r
    assert all(x["refused"] > 0 for x in c["rules"]) and len(c["rules"]) == 4, c["rules"]

    step("another country: open connections that no longer fit end, also those of WireGuard, and the others go on")
    for name, src, port in (("greek", "192.0.2.3", 443), ("other", "192.0.2.3", 444)):
        vm.run(f"systemd-run -q --unit hold-{name} -p StandardOutput=file:/root/{name}.log ip netns exec isp python3 /root/hold.py {src} {W1} {port}")
    vm.run("systemd-run -q --unit echo3 ip netns exec isp ncat -lk 443 -e /bin/cat")
    vm.run(f"systemd-run -q --unit hold-out -p StandardOutput=file:/root/out.log ip netns exec iot python3 /root/hold.py {iot} 192.0.2.5 443")
    wait("three open connections", lambda: last("greek") == ["ok"] and last("other") == ["ok"] and last("out") == ["ok"])
    new = json.loads(vm.run("thermo show"))   # with "hidden" for the keys, which stay
    new["forwards"][0]["countries"] = {"only": ["FR"]}; new["wireguard"][0]["countries"] = {"only": ["FR"]}; new["countries"]["networks"][0]["block"] = ["GR"]
    vm.run(f"thermo apply {write('other', new)}", timeout=90)
    wait("the end of what no longer fits", lambda: last("greek") == ["no"] and last("out") == ["no"], 15)
    assert last("other") == ["ok"], "a connection that still fits was cut"
    assert not ping("athens", "10.100.0.1"), "the device in Greece still has its connection"
    wait("the device in France", lambda: ping("paris", "10.100.0.1"))
    assert reach("192.0.2.20") and not reach("192.0.2.3")

    step("undone: everything is as before")
    vm.run("thermo rollback", timeout=90)
    wait("Greece again", lambda: reach("192.0.2.3") and ping("athens", "10.100.0.1"), 40); assert not reach("192.0.2.20")

    step("bad data keeps the old")
    for name, bad in (("a web page", "<html>no</html>"), ("empty", ""), ("without Greece", "1.0.0.0,1.0.0.255,FR"), ("out of order", "2.0.0.0,2.0.0.1,GR\n1.0.0.0,1.0.0.255,FR")):
        rc, out = data(bad); print(name, "->", out); assert rc != 0, name
    assert "is in GR" in vm.run("thermo countries find 192.0.2.3") and "update failed" in vm.run("thermo countries")
    assert reach("192.0.2.3") and not reach("192.0.2.20")

    step("a start without the rules in the kernel, as after a restart of the router, brings them back")
    vm.run("systemctl stop thermo-netd; nft delete table inet thermopylae_countries; systemctl start thermo-netd", timeout=90)
    wait("the router", lambda: lab.status()["mode"] == "normal", 90)
    out = vm.run("nft list table inet thermopylae_countries"); assert "192.0.2.16/28" in out and "192.0.2.0/28" in out, out
    wait("Greece", lambda: reach("192.0.2.3")); assert not reach("192.0.2.20")

    step("without countries, nothing is left")
    apply("plain-again", CONF)
    assert vm.run("nft list table inet thermopylae_countries", check=False)[0] != 0
    assert vm.run("cat /run/thermopylae/countries") == ""
    failed = vm.run("systemctl list-units --failed --plain --no-legend 'thermo-*'"); assert failed == "", failed + vm.run("journalctl -n 30 --no-pager -u thermo-countries.service")
    print("COUNTRIES TEST PASSED")
finally:
    vm.kill()
