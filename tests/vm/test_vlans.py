#!/usr/bin/env python3
"""Internet, voice and TV from one provider, each in a VLAN on one WAN port.
Usage: test_vlans.py <raw dev image>"""
import copy, re, sys
from router_lab import CONF, W1, Lab
from vm import step

lab = Lab(sys.argv[1], "vlans")
vm, write, status, wait, sources = lab.vm, lab.write, lab.status, lab.wait, lab.sources
NET, VOICE, TV = 835, 837, 836
SIP = "10.99.7.7"  # the provider's telephone server


def wan(name): return next(w for w in status()["wans"] if w["name"] == name)
def dialled(ns): return vm.run(f"/root/lab who {ns} {SIP}").splitlines()[-1]
def pings(ns, addr): return vm.run(f"ip netns exec {ns} ping -c1 -W2 {addr}", check=False)[0] == 0
def apply(name, c): vm.run(f"thermo apply {write(name, c)} && thermo confirm", timeout=90)
def works():
    wait("internet and voice", lambda: wan("wan2")["up"] and wan("voice")["up"], 60)
    s = sources("pc"); print("internet", s); assert set(s) == {W1, wan("wan2")["address"].removesuffix("/32")}, s
    a = dialled("pc"); print("voice", a); assert a == "10.99.0.50"
    assert pings("tv", "10.36.0.1"), "the TV box cannot reach its provider"


conf = copy.deepcopy(CONF)
conf["ports"][4]["tagged"].append("tv")
conf["ports"].append({"name": "tv1", "mac": "02:00:00:00:00:05", "role": "lan", "network": "tv"})
conf["wans"][1] = {"port": "wan2", "path": 2, "vlan": NET, "addressing": "pppoe", "username": "user@isp", "password": "pw", "check": ["192.0.2.1"]}
conf["wans"].append({"port": "wan2", "name": "voice", "path": 9, "vlan": VOICE, "addressing": "dhcp", "only": ["10.99.0.0/16"]})
conf["through"] = [{"name": "tv", "port": "wan2", "vlan": TV}]

try:
    assert lab.up() == "running"; lab.install()
    step("three VLANs on one port")
    vm.run(f"/root/lab pppoe pw {NET} 1500 198.18.5.10; /root/lab triple {VOICE} {TV}")
    apply("triple", conf)
    vm.run("/root/lab dhcp pc", timeout=60); vm.run("/root/lab dhcp tv", timeout=60)
    print(vm.run("thermo status; bridge vlan; ip -br link")); box = vm.run("ip -n tv -4 -br addr show eth0"); print(box)
    assert "10.36.0.2" in box, "the box must get its address from the provider"
    works()
    assert {w["name"] for w in status()["wans"] if w.get("service")} == {"voice"}
    assert vm.run("cat /sys/class/net/ppp.2/mtu /sys/class/net/isp.9/mtu /sys/class/net/thru.836/mtu").split() == ["1500", "1500", "1500"]

    step("the router's own traffic never uses the voice service")
    assert "isp.9" not in vm.run("ip route show default")

    step("TV on a trunk port, with its tag")
    vm.run(f"ip -n iot link add link t0 name t0tv type vlan id {TV}; ip -n iot addr add 10.36.0.30/24 dev t0tv; ip -n iot link set t0tv up")
    assert pings("iot", "10.36.0.1")

    step("a TV stream reaches the box and the trunk, and nobody else")
    seen = vm.run("/root/lab stream isp tele tv:eth0 iot:t0tv pc:eth0").splitlines()[-1]; print(seen)
    assert seen == "tv=20 iot=20 pc=0"
    seen = vm.run("ip -n iot addr add 10.0.10.77/24 dev t0; /root/lab stream pc eth0 iot:t0 tv:eth0; ip -n iot addr del 10.0.10.77/24 dev t0").splitlines()[-1]; print(seen)
    assert seen == "iot=20 tv=0", "multicast in your own network must go on working, and stay there"

    step("the box and your networks cannot reach each other")
    assert "10.36." not in vm.run("ip -4 addr") and "thru.836" not in vm.run("ip -6 addr")
    vm.run("ip -n tv route add 10.0.0.0/8 dev eth0")
    for a in ("10.0.10.1", "10.0.20.1"): assert not pings("tv", a), a
    assert not pings("pc", "10.36.0.1")
    vm.run("ip -n pc addr add 10.36.0.40/24 dev eth0"); assert not pings("pc", "10.36.0.20"), "another VLAN of the bridge"
    vm.run("ip -n pc addr del 10.36.0.40/24 dev eth0")

    step("switches at both ends do not hear each other")
    for a, b in (("tv:eth0", "isp:tele"), ("isp:tele", "tv:eth0")):
        assert vm.run(f"/root/lab frame {a} {b} 01:00:5e:01:02:03").splitlines()[-1] == "yes"
        assert vm.run(f"/root/lab frame {a} {b} 01:80:c2:00:00:00").splitlines()[-1] == "no", a

    step("voice is down: calls stop, and do not take the internet instead")
    vm.run("ip netns exec isp nft 'table ip w { chain c { type filter hook prerouting priority -300; iifname \"w2v\" ip daddr 10.99.0.0/16 counter; iifname \"ppp*\" ip daddr 10.99.0.0/16 counter; iifname \"w1\" ip daddr 10.99.0.0/16 counter; }; }'")
    vm.run("systemctl stop thermo-wan-dhcp@isp.9; ip addr flush dev isp.9; thermo dhcp-event 2>/dev/null || true")
    vm.run("ip -n isp link set voice down"); assert dialled("pc") == "none"
    seen = re.findall(r"packets (\d+)", vm.run("ip netns exec isp nft list table ip w")); print(seen); assert seen == ["0"] * 3
    vm.run("ip -n isp link set voice up; ip -n isp addr replace 10.99.0.1/24 dev voice; systemctl start thermo-wan-dhcp@isp.9")
    wait("calls again", lambda: dialled("pc") == "10.99.0.50", 30); works()

    step("the daemon restarts, and nothing is interrupted")
    vm.run("systemctl kill -s KILL thermo-netd"); works()

    step("without voice and TV, nothing of them remains")
    less = copy.deepcopy(conf); less["wans"].pop(); less["through"] = []; less["ports"].pop(); less["ports"][4]["tagged"] = ["iot"]
    apply("less", less); wait("internet", lambda: wan("wan2")["up"], 60)
    left = vm.run("ip -br link; systemctl list-units 'thermo-wan-dhcp@*' --no-legend; ls /run/thermopylae/wan"); print(left)
    assert not any(x in left for x in ("isp.9", "thru.", "voice")); assert dialled("pc") != "10.99.0.50"
    assert vm.run("cat /sys/class/net/br0/bridge/multicast_snooping") == "1"

    step("another number on your side, for a network that already has the provider's")
    other = copy.deepcopy(conf); other["networks"][1]["vlan"] = TV; other["through"][0]["as"] = 90
    apply("other", other); vm.run("ip -n iot link del t0tv; ip -n iot link add link t0 name t0tv type vlan id 90; ip -n iot addr add 10.36.0.30/24 dev t0tv; ip -n iot link set t0tv up")
    works(); assert pings("iot", "10.36.0.1")

    step("TV on your own devices, without the provider's box")
    tv = copy.deepcopy(conf); tv["through"] = []; tv["ports"].pop(); tv["ports"][4]["tagged"] = ["iot"]
    tv["wans"].append({"port": "wan2", "name": "iptv", "path": 10, "vlan": TV, "addressing": "dhcp", "only": ["10.36.0.0/24"], "tv": ["lan"]})
    vm.run("ip -n iot link del t0tv"); apply("tv", tv); wait("TV line", lambda: wan("iptv")["up"], 60)
    joined = lambda: "239.1.2.3" in vm.run("ip maddr show dev isp.10")
    def watch(*who):
        out = vm.run(f"/root/lab stream isp tele {' '.join(who)} > /run/watch & sleep 4; thermo tv; ip maddr show dev isp.10; wait; cat /run/watch", timeout=60)
        print(out); return out
    out = watch("pc:eth0", "iot:eth0")
    assert out.splitlines()[-1] == "pc=20 iot=0", "the stream goes to the network that has TV, and only there"
    assert "239.1.2.3        watched in br0.10" in out and "stream 239.1.2.3 from 10.36.0.1" in out and "239.1.2.3" in out.split("TV comes in")[1]
    wait("the provider hears that nobody watches", lambda: not joined(), 15)
    assert watch("iot:eth0").splitlines()[-1] == "iot=0" and not joined(), "a network without TV must not ask the provider"
    assert pings("pc", "10.36.0.1"), "the program guide and other TV servers"

    step("TV for a device that speaks only IGMPv2")
    vm.run("ip netns exec pc sysctl -qw net.ipv4.conf.eth0.force_igmp_version=2")
    assert watch("pc:eth0").splitlines()[-1] == "pc=20"; wait("left", lambda: not joined(), 15)
    vm.run("ip netns exec pc sysctl -qw net.ipv4.conf.eth0.force_igmp_version=0")

    step("TV after the TV service and the daemon restart")
    vm.run("systemctl restart thermo-tv; systemctl kill -s KILL thermo-netd"); wait("TV line", lambda: wan("iptv")["up"], 60)
    assert watch("pc:eth0").splitlines()[-1] == "pc=20"

    step("without TV, nothing of it remains")
    tv["wans"][-1].pop("tv"); apply("no-tv", tv)
    wait("stopped", lambda: vm.run("systemctl is-active thermo-tv", check=False)[1].strip() == "inactive", 20)
    rules = vm.run("nft list ruleset"); assert "igmp" not in rules and "224.0.0.0/4" not in rules
    assert "No TV" in vm.run("thermo tv"), "it must not show what was watched before"
    assert watch("pc:eth0").splitlines()[-1] == "pc=0"
    print("VLAN TEST PASSED")
finally:
    vm.kill()
