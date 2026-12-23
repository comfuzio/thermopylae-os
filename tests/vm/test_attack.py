#!/usr/bin/env python3
"""Attacks on the router from the three places an attacker can stand: the
internet, a guest network without management, and a device inside a managed
network. Every attack here is one the router is meant to withstand; each uses
only the lab's own namespaces, never a real network. See tests/vm/lab/attack.
Usage: test_attack.py <raw dev image>"""
import copy, json, re, sys, time
from router_lab import CONF, Lab, W1
from vm import step

lab = Lab(sys.argv[1], "attack")
vm = lab.vm
A = "/root/attack"
PASSWORD = "correct horse 1"


def at(ns, cmd, **k):
    return vm.run(f"ip netns exec {ns} {A} {cmd}", **k).splitlines()[-1]


def answers(line):
    """The set of answers an attack reported, e.g. {'tcp 53 open'}."""
    return set(x.strip() for x in line.removeprefix("answers:").split(",") if x.strip() and x.strip() != "none")


def curl(args, ns="pc", host="10.0.10.1", t=10):
    out = vm.run(f"ip netns exec {ns} curl -sk -m {t} -o /dev/null -w '%{{http_code}}' {args} https://{host}; true", t + 20)
    return out.splitlines()[-1]


try:
    step("set the router up, with IPv6 in both networks")
    assert lab.up() == "running"
    lab.install()
    lab.put(A, open(f"{__file__[:__file__.rfind('/') + 1]}lab/attack").read())
    vm.run(f"chmod +x {A}")
    conf = copy.deepcopy(CONF)
    for w in conf["wans"]:
        if w["port"] == "wan1":
            w["ipv6"] = "auto"
    for i, n in enumerate(conf["networks"]):
        n["ipv6"] = {"subnet": i + 1}
    vm.run("/root/lab v6", timeout=60)
    vm.run(f"thermo apply {lab.write('c', conf)} && thermo confirm", timeout=90)
    lab.wans("wan1", "wan2", "wan3")
    vm.run("/root/lab dhcp pc; /root/lab dhcp iot", timeout=90)
    vm.run(f"useradd -m -G wheel admin; echo 'admin:{PASSWORD}' | chpasswd")
    br = vm.run("cat /sys/class/net/br0/address")
    time.sleep(12)  # let the networks get their IPv6 prefixes
    pc4 = vm.run("ip -n pc -4 -br addr show eth0 | awk '{print $3}' | cut -d/ -f1").split()[0]
    pc6 = vm.run("ip -n pc -6 -br addr show eth0 scope global | awk '{print $3}' | cut -d/ -f1").split()[0]
    iot4 = vm.run("ip -n iot -4 -br addr show eth0 | awk '{print $3}' | cut -d/ -f1").split()[0]
    wan6 = vm.run("ip -6 -br addr show wan1 scope global | awk '{print $3}' | cut -d/ -f1").split()[0]

    step("from the internet: nothing answers a port scan, over IPv4 or IPv6")
    assert answers(at("isp", f"scan w1 02:00:00:00:00:01 198.51.100.77 {W1}", timeout=200)) == set()
    assert answers(at("isp", f"scan w1 02:00:00:00:00:01 2001:db8:f1::77 {wan6}", timeout=200)) == set()

    step("from the internet: fragmented packets do not get in either")
    assert answers(at("isp", f"fragments w1 02:00:00:00:00:01 198.51.100.77 {W1}")) == set()

    step("from the internet: a packet with a LAN or loopback sender is dropped")
    for src, dst in (("10.0.10.50", pc4), ("198.51.100.77", pc4), ("10.0.10.1", W1), ("127.0.0.1", W1)):
        vm.run(f"ip netns exec pc {A} listen eth0 4 spoofed-packet > /root/h & sleep 1; "
               f"ip netns exec isp {A} spoof w1 02:00:00:00:00:01 {src} {dst} 443; wait")
        assert vm.run("cat /root/h").endswith("arrived: 0"), f"a spoofed packet from {src} to {dst} arrived"

    step("a guest (IoT) network reaches DNS, but never management or the LAN")
    iot_self = answers(at("iot", f"scan eth0 {br} {iot4} 10.0.20.1", timeout=200))
    assert iot_self <= {"tcp 53 open", "tcp 53 refused", "udp 53"}, iot_self
    assert "tcp 443 open" not in iot_self and "tcp 22 open" not in iot_self, "the guest can manage the router"
    assert answers(at("iot", f"scan eth0 {br} {iot4} 10.0.10.1", timeout=200)) <= {"tcp 53 open", "tcp 53 refused", "udp 53"}
    assert "icmp 0/0" not in answers(at("iot", f"scan eth0 {br} {iot4} {pc4}", timeout=200)), "the guest reaches a LAN device"
    assert curl("", ns="iot", host="10.0.20.1", t=4) == "000", "the guest can open the web interface"

    step("a guest cannot pretend to be the router with a router advertisement")
    before = vm.run("ip -n pc -6 route")
    at("iot", "advertise eth0")
    at("pc", "advertise eth0")
    time.sleep(2)
    assert "db8:bad" not in vm.run("ip -n pc -6 route"), "a device took a rogue prefix"
    assert "db8:bad" not in vm.run("ip -6 route"), "the router took a rogue prefix"

    step("hostile device names do not escape into a file or a shell")
    vm.run("rm -f /root/hacked")
    for name in ("$(touch /root/hacked)", "`touch /root/hacked`", "a\nlocal-data: x",
                 "<script>alert(1)</script>", "x,1,2\n10.0.20.199,aa", "a;reboot", "' or 1=1"):
        mac = "02:00:00:00:02:%02x" % (abs(hash(name)) % 256)
        at("iot", f"dhcp eth0 {name.encode('latin1', 'replace').hex()} {mac}")
    assert vm.run("ls /root/hacked", check=False)[0] != 0, "a device name ran a command"
    # Every stored lease is one clean row: a name never broke out to forge a row,
    # and the hardware address of each row is still a real one.
    mac = re.compile(r"^([0-9a-f]{2}:){5}[0-9a-f]{2}$")
    for row in vm.run("cat /var/lib/kea/kea-leases4.csv").splitlines():
        f = row.split(",")
        if not row or f[0] == "address":
            continue
        assert mac.match(f[1]), f"a device name forged a lease row: {row}"
        assert "/root/hacked" not in row
    # Device names reach only the client list, encoded as JSON; never a config file.
    assert "local-data:" not in vm.run("cat /run/thermopylae/services/unbound.conf", check=False)[1]
    assert vm.run("systemctl is-system-running", check=False)[1] != "stopping"

    step("the owner can still log in and manage the router after all of that")
    assert curl(f"-X POST -H 'Content-Type: application/json' -b /root/j -c /root/j "
                f"-d '{{\"user\":\"admin\",\"password\":\"{PASSWORD}\"}}' -e x", host="10.0.10.1/api/login") == "204"
    assert curl("-b /root/j", host="10.0.10.1/api/status") == "200"
    assert vm.run("systemctl --failed --no-legend | grep -v package-fetch | wc -l").endswith("0")

    print("ATTACK TEST PASSED")
finally:
    vm.kill()
