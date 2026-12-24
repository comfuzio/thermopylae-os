#!/usr/bin/env python3
"""Provider services on one WAN port, one property at a time: priority on the wire, DHCP options,
DNS of their own, changes that leave the internet alone, undoing, isolation, IPv6, flapping, small cards.
Usage: test_services.py <raw dev image>"""
import copy, json, re, sys, time
from router_lab import CONF, Lab
from vm import step

lab = Lab(sys.argv[1], "services")
vm, write, status, wait = lab.vm, lab.write, lab.status, lab.wait
# A network card that takes no packet above 1500 bytes, wired to one that the provider gets.
vm.extra += ["-netdev", "hubport,id=ha,hubid=7", "-netdev", "hubport,id=hb,hubid=7",
             "-device", "virtio-net-pci,netdev=ha,mac=52:54:00:00:0a:01,host_mtu=1500", "-device", "virtio-net-pci,netdev=hb,mac=52:54:00:00:0a:02"]
NET, VOICE, TV = 835, 837, 836
SIP, DNS1, DNS2 = "10.99.7.7", "10.99.7.53", "10.99.7.54"
CLIENT, VENDOR = "line-4711|sip-secret", "lab-phone 1.0"


def line(name): return next(x for x in status()["lines"] if x["name"] == name)
def up(name): return line(name)["state"] == "up"
def dialled(addr=SIP): return vm.run(f"/root/lab who pc {addr}").splitlines()[-1]
def asked(name, server="10.0.10.1"): return vm.run(f"/root/lab resolve pc {server} {name}").splitlines()[-1]
def apply(name, c): return vm.run(f"thermo apply {write(name, c)} && thermo confirm", timeout=90)
def online(): return vm.run("ip netns exec pc ping -c1 -W2 192.0.2.50", check=False)[0] == 0
def capture(what, do, dev="w2", ns="isp"):
    """tcpdump on the provider's side of the fibre. It records everything, and filters
    afterwards: with a filter for a VLAN while recording, it loses the first packets."""
    vm.run(f"ip netns exec {ns} timeout 60 tcpdump --immediate-mode -U -w /root/cap.pcap -i {dev} 2>/root/cap.err & for i in $(seq 50); do grep -q listening /root/cap.err && break; sleep 0.1; done; sleep 1.5"); do()
    return vm.run("sleep 1; kill -INT $(pidof tcpdump); wait; tcpdump -e -vv -n -r /root/cap.pcap '" + what + "' 2>/dev/null", timeout=90)
def session():  # everything that would change if the internet had been interrupted
    return vm.run("cat /sys/class/net/{isp,ppp}.2/ifindex /sys/class/net/isp.2/carrier_changes; systemctl show -P MainPID -P ActiveEnterTimestampMonotonic thermo-pppoe@wan2").split()


conf = copy.deepcopy(CONF); conf["rules"], conf["groups"] = [], []
for i in (0, 2): conf["ports"][i]["role"] = "disabled"
conf["ports"][4]["tagged"].append("tv"); conf["networks"][0]["ipv6"] = {"subnet": 1}
conf["ports"].append({"name": "tv1", "mac": "02:00:00:00:00:05", "role": "lan", "network": "tv"})
conf["wans"] = [
    {"port": "wan2", "path": 2, "vlan": NET, "addressing": "pppoe", "username": "user@isp", "password": "pppoe-secret", "check": ["192.0.2.1"], "ipv6": "auto"},
    {"port": "wan2", "name": "voice", "path": 9, "vlan": VOICE, "pbit": 5, "addressing": "dhcp", "domains": ["ims.vodafone.gr"],
     "dhcp": {"vendor_class": VENDOR, "client_id": CLIENT, "routes": True}}]
conf["through"] = [{"name": "tv", "port": "wan2", "vlan": TV, "pbit": 4}]
voice = lambda c: c["wans"][1]

try:
    assert lab.up() == "running"; lab.install(); vm.run("export COLORTERM= TERM=dumb NO_COLOR=1; unalias ip 2>/dev/null; true")
    vm.run(f"/root/lab pppoe pppoe-secret {NET} 1500 198.18.5.10 v6; /root/lab triple {VOICE} {TV}; /root/lab names {DNS1} {DNS2}")
    vm.run("ip -n isp addr add 10.99.0.2/24 dev voice; ip -n isp addr add 10.98.7.7/32 dev lo; ip -n isp -6 route replace local 2001:db8:ffff::/48 dev lo")
    # Service in 10.98/16 behind a second gateway, and a provider that wants far too much.
    vm.run(f"/root/lab voice {DNS1} 0.0.0.0/1=10.99.0.1,10.0.10.0/24=10.99.0.1,10.99.7.0/24=10.99.0.1,10.98.0.0/16=10.99.0.2 121 20")

    step("DHCP options 60 and 61 on the wire, and priority 5 on every packet of VLAN 837")
    cap = capture(f"vlan {VOICE} and udp port 67", lambda: (apply("all", conf), wait("voice", lambda: up("voice"), 60)))
    print("\n".join(x for x in cap.splitlines() if re.search(r"ethertype 802.1Q|\(60\)|\(61\)|\(121\)|\(55\)|Vendor-Class|Client-ID|Classless", x))[:3000])
    ours = [x for x in cap.splitlines() if x.split(" ")[1:2] == ["02:00:00:00:00:02"]]
    assert ours and all(f"vlan {VOICE}, p 5," in x for x in ours), ours
    assert VENDOR in cap and "sip-secret" in cap
    vm.run("/root/lab dhcp pc", timeout=60); vm.run("/root/lab dhcp tv", timeout=60)
    wait("internet and voice", lambda: up("wan2") and up("voice"), 60); print(vm.run("thermo status"))

    step("options 121 and 249: only the service's own addresses, and never the internet")
    routes = vm.run("ip route show table 1009"); main = vm.run("ip route show table main"); print(routes, main, vm.run("nft list set inet thermopylae service_9"), sep="\n--\n")
    assert "10.98.0.0/16 via 10.99.0.2 dev isp.9" in routes and "0.0.0.0/1" not in routes + main and "10.0.10.0/24" not in routes
    assert [x.split()[0] for x in main.splitlines() if "isp.9" in x] == ["10.99.0.0/24"], main
    assert "default" in main and "ppp.2" in next(x for x in main.splitlines() if x.startswith("default"))
    assert dialled() == dialled("10.98.7.7") == "10.99.0.50"; s = lab.sources("pc"); print("internet", s); assert s == {"198.18.5.10": 40}

    step("priority on the wire, whatever the packet asks for")
    vm.run("""ip netns exec isp nft 'table inet n { chain c { type filter hook prerouting priority -300; iifname "voice" icmp type echo-request counter; iifname != { "voice", "lo" } ip daddr 10.96.0.0/11 counter; }; }'""")
    cap = capture(f"ether src 02:00:00:00:00:02 and vlan {VOICE}", lambda: vm.run(f"ip netns exec pc ping -c2 -Q 0xb8 {SIP}; ip netns exec pc ping -c2 {SIP}")); print(cap[:700])
    tags = set(re.findall(r"vlan \d+, p \d", cap)); print(tags); assert tags == {f"vlan {VOICE}, p 5"} and cap.count("echo request") == 4
    n = re.findall(r"packets (\d+)", vm.run("ip netns exec isp nft list table inet n")); print("the provider counted, in the voice VLAN and elsewhere:", n); assert n == ["4", "0"]
    cap = capture(f"vlan {NET}", lambda: vm.run("ip netns exec pc ping -c3 192.0.2.50")); out = [x for x in cap.splitlines() if " 02:00:00:00:00:02 > " in x]
    tags = set(re.findall(r"vlan \d+, p \d", "\n".join(out))); print(tags); assert tags == {f"vlan {NET}, p 0"}
    cap = capture(f"vlan {TV} and icmp", lambda: vm.run("ip netns exec tv ping -c3 10.36.0.1"))
    tags = set(re.findall(r"vlan \d+, p \d", "\n".join(x for x in cap.splitlines() if "echo request" in x or "ethertype" in x and "10.36.0.1:" not in x))); print(tags); assert f"vlan {TV}, p 4" in tags

    step("the service's names: asked in its VLAN only, of the server DHCP named")
    vm.run("""ip netns exec isp nft 'table inet w { chain c { type filter hook prerouting priority -300; iifname != { "voice", "lo" } ip daddr 10.96.0.0/11 counter; }; }'
nft 'table inet w { chain o { type filter hook output priority 300; oifname != { "lo", "isp.9", "br0*" } meta l4proto { tcp, udp } th dport { 53, 853 } counter; }; }'""")
    escaped = lambda: int(re.search(r"packets (\d+)", vm.run("nft list table inet w"))[1])
    wrong_way = lambda: int(re.search(r"packets (\d+)", vm.run("ip netns exec isp nft list table inet w"))[1])
    assert asked("ims.vodafone.gr") == asked("CPE.ims.vodafone.gr") == SIP
    print(vm.run("cat /root/names.log; cat /run/thermopylae/services/unbound-wan.conf; ip rule | grep -w 509")); log = vm.run("cat /root/names.log")
    assert "ims.vodafone.gr" in log and {x.split()[0] + " " + x.split()[1] for x in log.splitlines()} == {f"{DNS1} 10.99.0.50"}
    asked("other.example"); assert "other.example" not in vm.run("cat /root/names.log"), "other names are none of the provider's business"

    def silent(what):  # The resolver also talks to others by itself, so one of five times must be quiet.
        seen = []
        for i in range(5):
            before = escaped(); a = asked(f"{what}{i}.ims.vodafone.gr"); seen.append(escaped() - before); assert a == "refused", a
        print("packets to other DNS servers per question:", seen, "to the service by another way:", wrong_way()); assert min(seen) == 0 and wrong_way() == 0

    step("lease renewals: nothing changes, then the provider names another server")
    unbound = vm.run("systemctl show -P MainPID thermo-dns"); before = vm.run("stat -c %Y /run/thermopylae/services/unbound-wan.conf")
    cap = capture(f"vlan {VOICE} and udp port 67", lambda: time.sleep(35)); n = cap.count("length 1: Request"); print("renewals seen:", n); assert n >= 2
    assert asked("renewed.ims.vodafone.gr") == SIP and vm.run("stat -c %Y /run/thermopylae/services/unbound-wan.conf") == before
    vm.run(f"/root/lab voice {DNS2} 10.99.7.0/24=10.99.0.1,10.98.0.0/17=10.99.0.2 249 20")
    wait("the new server", lambda: DNS2 in vm.run("cat /run/thermopylae/services/unbound-wan.conf"), 40)
    assert asked("moved.ims.vodafone.gr") == SIP; log = vm.run("tail -n1 /root/names.log; ip rule | grep -w 509; ip route show table 1009"); print(log)
    assert log.startswith(f"{DNS2} 10.99.0.50 moved") and f"to {DNS1}" not in log and "10.98.0.0/17" in log and "10.98.0.0/16" not in log
    assert vm.run("systemctl show -P MainPID thermo-dns") == unbound, "the resolver restarted"
    assert "Permission denied" not in vm.run("journalctl -b -u thermo-netd --no-pager")

    step("nothing secret in the status, the log, or files that others can read")
    vm.run("""(thermo status -json; thermo show; cat /run/thermopylae/applied.json; journalctl -b --no-pager; ps ax -o args
find /run/thermopylae /etc /var/lib/thermopylae -type f -perm /044 ! -path '/etc/ppp/*' -exec cat {} +) > /root/seen 2>/dev/null; true""", timeout=90)
    for x in ("pppoe-secret", "sip-secret", CLIENT): assert vm.run(f"grep -aF '{x}' /root/seen | grep -v 'root/lab' | wc -l") == "0", vm.run(f"grep -aF '{x}' /root/seen | cut -c1-200")
    assert vm.run("grep -acF ims.vodafone.gr /root/seen") != "0", "the search itself does not work"
    print(vm.run("stat -c '%A %U %n' /run/thermopylae/dhcp/* /run/thermopylae/ppp/* /var/lib/thermopylae/gen; thermo status -json | jq -c .lines"))
    assert {(x["name"], x["role"], x["vlan_id"], x["mode"], x["pbit"], x["state"], "up_since" in x) for x in status()["lines"]} == {
        ("wan2", "internet", NET, "pppoe", 0, "up", True), ("voice", "service", VOICE, "dhcp", 5, "up", True), ("tv", "bridge", TV, "bridge", 4, "up", False)}

    step("voice and TV change, restart, go and come back, while a download and pings run over PPPoE")
    six = lambda: vm.run("/root/lab from6 pc", timeout=90).splitlines()[-1]
    wait("IPv6", lambda: six().startswith("2001:db8:c00:1:"), 60); v6 = six(); print("IPv6", v6, vm.run("ip -6 -br addr show br0.10"))
    was, since = session(), line("wan2")["up_since"]; vm.run("/root/lab talk"); time.sleep(2)
    c = copy.deepcopy(conf); voice(c)["pbit"] = 6; apply("pbit", c); wait("voice", lambda: up("voice") and dialled() == "10.99.0.50")
    cap = capture(f"ether src 02:00:00:00:00:02 and vlan {VOICE} and icmp", lambda: vm.run(f"ip netns exec pc ping -c3 -i 0.2 {SIP}")); assert f"vlan {VOICE}, p 6" in cap, cap
    vm.run("systemctl restart thermo-wan-dhcp@isp.9"); wait("voice", lambda: up("voice") and dialled() == "10.99.0.50")
    c["through"][0]["pbit"] = 0; apply("tv", c)
    c = copy.deepcopy(conf); del c["wans"][1], c["through"][0], c["ports"][5]; c["ports"][4]["tagged"] = ["iot"]; apply("gone", c); assert "thru" not in vm.run("ip -br link") and "isp.9" not in vm.run("ip -br link")
    apply("back", conf); wait("voice", lambda: up("voice") and dialled() == "10.99.0.50")
    talked = vm.run("/root/lab talked"); print(talked); print("before", was); print("after ", session())
    assert session() == was and line("wan2")["up_since"] == since
    sent, received = map(int, re.search(r"(\d+) packets transmitted, (\d+) received", talked).groups()); assert sent == received and sent > 300
    assert "order=ok" in talked and "connection=open" in talked and int(re.search(r"gap_ms=(\d+)", talked)[1]) < 1000
    assert six() == v6, "IPv6 changed with the voice VLAN"

    step("voice is gone: its names are refused, and nobody else is asked")
    vm.run("systemctl stop isp-triple"); wait("the lease ends", lambda: not up("voice"), 60); silent("lost"); assert dialled() == "none"
    assert up("wan2") and online() and session() == was
    vm.run(f"/root/lab voice {DNS1} 10.99.7.0/24=10.99.0.1,10.98.0.0/16=10.99.0.2 121 20"); t = time.time(); wait("voice", lambda: up("voice") and dialled() == "10.99.0.50", 90); print(f"voice again after {time.time()-t:.0f} s")
    assert asked("again.ims.vodafone.gr") == SIP

    step("from the voice and TV VLANs, nobody gets in")
    vm.run("systemctl start internet@pc; ip -n isp route add 10.0.0.0/16 via 10.99.0.50 dev voice"); pc = vm.run("ip -n pc -j -4 a show eth0 | jq -r '.[0].addr_info[0].local'"); assert vm.run(f"/root/lab who pc {pc}").splitlines()[-1] == pc
    vm.run("nft 'table inet w2 { chain i { type filter hook prerouting priority -310; iifname \"isp.9\" ip saddr 10.99.0.0/16 tcp flags syn / syn,ack counter; }; }'")
    for a, p in ((pc, 80), ("10.0.10.1", 443), ("10.0.10.1", 22), ("10.99.0.50", 443), ("10.99.0.50", 22), ("10.99.0.50", 53), ("10.99.0.50", 80)):
        assert vm.run(f"/root/lab open isp {a} {p}").splitlines()[-1] == "no", (a, p)
    n = int(re.search(r"packets (\d+)", vm.run("nft list table inet w2"))[1]); print("attempts that reached the router:", n); assert n >= 7
    vm.run(f"ip -n isp route replace 10.0.0.0/16 dev tele; ip -n tv route replace 10.0.0.0/16 dev eth0")
    for ns in ("isp", "tv"): assert vm.run(f"/root/lab open {ns} {pc} 80").splitlines()[-1] == "no"
    vm.run("ip -n isp route del 10.0.0.0/16; ip -n tv route del 10.0.0.0/16")
    vm.run("ip netns exec isp nft 'table inet s { chain c { type filter hook prerouting priority -300; iifname \"voice\" ip daddr != { 10.98.0.0/15, 255.255.255.255 } counter; }; }'")
    lab.sources("pc"); n = re.search(r"packets (\d+)", vm.run("ip netns exec isp nft list table inet s"))[1]; print("other traffic in the voice VLAN:", n); assert n == "0"

    step("a wrong number for the internet: the cable is fine, and the router goes back by itself")
    gen = status()["confirmed"]; bad = copy.deepcopy(conf); bad["wans"][0]["vlan"] = 999
    t = time.time(); vm.run(f"thermo apply {write('bad', bad)}"); time.sleep(8)
    print(vm.run("cat /sys/class/net/wan2/carrier; thermo status")); assert vm.run("cat /sys/class/net/wan2/carrier") == "1" and not online()
    assert up("voice") and dialled() == "10.99.0.50", "voice has nothing to do with it"
    wait("the way back", lambda: status()["gen"] == gen and up("wan2") and online(), 120); print(f"online again {time.time()-t:.0f} s after the change, without anyone's help"); assert status()["mode"] == "normal"
    vm.run("thermo apply /root/bad.json"); time.sleep(3); said = vm.run("thermo confirm"); print(said); assert "no internet connection works" in said
    vm.run(f"thermo apply {write('good', conf)} && thermo confirm", timeout=90); wait("internet", lambda: up("wan2") and online(), 60)

    step("ten interruptions of the cable, and ten of the voice VLAN alone")
    count = lambda: vm.run("ip rule | wc -l; ip route show table all | grep -c 'isp.9\\|ppp.2'; ip -br link | wc -l").split()
    wait("voice", lambda: up("voice")); time.sleep(8); before = count()
    vm.run("for i in 1 2 3 4 5 6 7 8 9 10; do ip -n isp link set w2 down; sleep 0.$((i % 7 + 1)); ip -n isp link set w2 up; sleep 0.$((i * 3 % 8 + 1)); done", timeout=90); t = time.time()
    wait("everything", lambda: up("wan2") and up("voice") and online() and dialled() == "10.99.0.50", 90); print(f"all back {time.time()-t:.0f} s after the last one")
    was = session(); times = []
    for i in range(10):
        vm.run("ip -n isp link set voice down; systemctl restart thermo-wan-dhcp@isp.9; sleep 0.3; ip -n isp link set voice up"); t = time.time()
        wait("voice", lambda: up("voice") and dialled() == "10.99.0.50", 60); times.append(round(time.time() - t, 1))
    print("voice again after, in seconds:", times); assert session() == was, "the internet noticed"
    print(vm.run("journalctl -u thermo-wan-dhcp@isp.9 -n 9 --no-pager -o short-precise")); wait("no leftovers", lambda: count() == before, 20); print("rules, routes, interfaces:", before, count())
    a, failed = asked("flap.ims.vodafone.gr"), vm.run("systemctl --failed --no-legend --plain"); print(a, failed); assert a == SIP and not re.search("^thermo(?!-package-fetch@system)", failed, re.M)  # no real internet here, so no news about updates

    step("a restart of the router")
    vm.run("sync"); vm.kill(); assert lab.up() == "running"
    vm.run(f"/root/lab pppoe pppoe-secret {NET} 1500 198.18.5.10 v6; ip -n isp addr add {SIP}/32 dev lo"); vm.run("/root/lab dhcp pc", timeout=60)
    wait("internet", lambda: up("wan2") and online(), 90); assert not up("voice") and dialled() == "none", "a call before voice works must not take the internet"
    # DHCP starts once, with everything it says: a router that asks earlier gets a lease for two hours, without DNS and routes.
    vm.run(f"ip -n isp addr del {SIP}/32 dev lo; /root/lab triple {VOICE} {TV} later; /root/lab names {DNS1}; /root/lab voice {DNS1} 10.99.7.0/24=10.99.0.1 121 20")
    wait("everything", lambda: up("wan2") and up("voice") and online() and dialled() == "10.99.0.50" and asked("boot.ims.vodafone.gr") == SIP, 90)

    step("a network card that refuses 1508 bytes")
    vm.run("""old=$(grep -l 52:54:00:00:0a:02 /sys/class/net/*/address | cut -d/ -f5); ip link set $old netns isp name w4; /root/lab pppoe-stop
ip -n isp link del voice; ip -n isp link del tele; ip -n isp link set w2 name w2old; ip -n isp link set w4 name w2; ip -n isp link set w2 up; /root/lab pppoe pppoe-secret %d 1500 198.18.5.10""" % NET)
    small = copy.deepcopy(conf); small["ports"][1]["role"] = "disabled"; small["ports"].pop(); small["ports"][4]["tagged"] = ["iot"]; small["through"] = []
    small["ports"].append({"name": "wan4", "mac": "52:54:00:00:0a:01", "role": "wan"}); small["wans"].pop(); small["wans"][0]["port"] = "wan4"
    print(apply("small", small)); wait("internet", lambda: up("wan4") and online(), 60)
    print(vm.run("ip link set wan4 mtu 1508 2>&1", check=False)[1]); mtu = vm.run("cat /sys/class/net/{wan4,isp.2,ppp.2}/mtu").split(); print("port, VLAN, PPPoE:", mtu); assert mtu == ["1500", "1500", "1492"]
    for size, want in ((1492, 0), (1493, 1)): assert (vm.run(f"ip netns exec pc ping -c1 -W2 -M do -s {size - 28} 192.0.2.50", check=False)[0] != 0) == want, size
    assert vm.run("/root/lab from pc", timeout=90).splitlines()[-1] == "198.18.5.10=40"
    print("SERVICES TEST PASSED")
finally:
    vm.kill()
