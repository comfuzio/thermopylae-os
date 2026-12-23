#!/usr/bin/env python3
"""A DNS server of your own, such as a Pi-hole, where the network allows no other: beyond the WAN, then in a network of the router.
Usage: test_dns.py <raw dev image>"""
import copy, sys
from router_lab import CONF, Lab
from vm import step

lab = Lab(sys.argv[1], "dns"); vm, wait = lab.vm, lab.wait
HOLE = "192.168.50.2"
# Like a Pi-hole: no signatures, blocked names are 0.0.0.0 and ::, and names of the home point home.
SERVER = r'''
import socket, sys
s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); s.bind((sys.argv[1], 53))
KNOWN = {"ads.example.org": "0.0.0.0", "nas.lan": "192.168.50.9", "nas.home.arpa": "192.168.50.9", "evil.example.org": "192.168.50.9", "listed.example.org": "127.0.0.2"}
KNOWN6 = {"ads.example.org": "::", "good.example.org": "2001:db8:ffff::80", "evil.example.org": "::ffff:192.168.50.9"}
while True:
    q, who = s.recvfrom(4000); i, labels = 12, []
    while q[i]: labels.append(q[i + 1:i + 1 + q[i]].decode()); i += 1 + q[i]
    end, name = i + 5, ".".join(labels).lower(); a = q[i + 1:i + 3] == b"\0\1"; six = KNOWN6.get(name) if q[i + 1:i + 3] == b"\0\x1c" else None
    open("/root/hole.log", "a").write(f"{who[0]} {name}\n")
    s.sendto(q[:2] + b"\x81\x80\0\1" + (b"\0\1" if a or six else b"\0\0") + bytes(4) + q[12:end] + (b"\xc0\x0c\0\1\0\1\0\0\0\x05\0\4" + socket.inet_aton(KNOWN.get(name, "192.0.2.80")) if a else b"\xc0\x0c\0\x1c\0\1\0\0\0\x05\0\x10" + socket.inet_pton(socket.AF_INET6, six) if six else b""), who)
'''


def asked(name, ns="pc"): return vm.run(f"/root/lab resolve {ns} 10.0.10.1 {name}").splitlines()[-1]
def asked6(name):
    """The IPv6 address of a name, "none" if the answer has none, or "error"."""
    lab.put("/root/ask6.py", r'''
import socket, sys
s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); s.settimeout(5)
s.sendto(b"\x12\x34\1\0\0\1" + bytes(6) + b"".join(bytes([len(x)]) + x.encode() for x in sys.argv[1].split(".")) + b"\0\0\x1c\0\1", ("10.0.10.1", 53)); d = s.recv(999)
print("error" if d[3] & 15 else socket.inet_ntop(socket.AF_INET6, d[-16:]) if d[7] else "none")
''')
    return vm.run(f"ip netns exec pc python3 /root/ask6.py {name}").splitlines()[-1]
def log(): return vm.run("cat /root/hole.log 2>/dev/null; true")
def apply(name, c): vm.run(f"thermo apply {lab.write(name, c)} && thermo confirm", timeout=90)
def others(): return int(vm.run("nft -j list chain inet watch o | jq '[.nftables[].rule.expr[]?.counter.packets // empty] | add' | cat").splitlines()[-1])


conf = copy.deepcopy(CONF)
conf["ports"] = [p for p in conf["ports"] if p["role"] != "wan" or p["name"] == "wan1"]; conf["wans"] = conf["wans"][:1]
for k in ("groups", "rules", "forwards"): conf.pop(k, None)
conf["dns"] = {"servers": [HOLE]}

try:
    assert lab.up() == "running"; lab.install(); vm.run("/root/lab dhcp pc >/dev/null 2>&1; true", timeout=60)
    lab.put("/root/hole.py", SERVER); vm.run(f"ip -n isp addr add {HOLE}/32 dev lo; systemd-run -q --unit isp-hole ip netns exec isp python3 /root/hole.py {HOLE}")
    vm.run(f"nft 'table inet watch {{ chain o {{ type filter hook output priority 300; oifname != \"lo\" ip daddr != {{ {HOLE}, 10.0.10.7 }} meta l4proto {{ tcp, udp }} th dport {{ 53, 853 }} counter; }}; }}'")

    step("only the server of the home is asked, beyond the WAN")
    apply("hole", conf); lab.wans("wan1"); vm.run("/root/lab dhcp pc", timeout=60)
    before = others(); wait("an answer", lambda: asked("www.example.org") == "192.0.2.80", 20)
    assert asked("ads.example.org") == "0.0.0.0", "a blocked name must stay blocked, and not be an error"
    assert asked6("ads.example.org") == "::", "the same over IPv6"
    assert asked("listed.example.org") == "127.0.0.2", "blocklists for mail answer like this"
    assert asked6("good.example.org") == "2001:db8:ffff::80"
    print("evil, IPv6:", asked6("evil.example.org")); assert "192.168.50.9" not in asked6("evil.example.org"), "a public name points into the home"
    assert asked("signed.nl") == "192.0.2.80", "a name whose signature is missing"
    assert asked("nas.lan") == "192.168.50.9" and asked("nas.home.arpa") == "192.168.50.9", "names of the home"
    print("evil:", asked("evil.example.org")); assert asked("evil.example.org") != "192.168.50.9", "a public name points into the home"
    print(log()); assert "www.example.org" in log() and others() == before, "somebody else was asked"

    step("the router itself uses it, too")
    out = vm.run("getent ahostsv4 updates.example.org | cat"); print(out); assert "192.0.2.80" in out and "updates.example.org" in log()

    step("it does not answer: no name, and still nobody else is asked")
    vm.run("systemctl stop isp-hole"); print(asked("later.example.org")); assert asked("later.example.org") != "192.0.2.80" and others() == before
    vm.run(f"systemd-run -q --unit isp-hole ip netns exec isp python3 /root/hole.py {HOLE}"); wait("it is back", lambda: asked("again.example.org") == "192.0.2.80", 60)

    step("a server in a network of this router")
    vm.run("ip -n pc addr add 10.0.10.7/24 dev eth0; rm /root/hole.log; systemd-run -q --unit pc-hole ip netns exec pc python3 /root/hole.py 10.0.10.7")
    conf["dns"] = {"servers": ["10.0.10.7"]}; apply("inside", conf); wait("an answer", lambda: asked("inside.example.org") == "192.0.2.80", 20)
    assert "10.0.10.1 inside.example.org" in log() and others() == before

    step("what cannot work is refused, and encrypted servers still work as before")
    for bad in ({"servers": ["10.0.10.1"]}, {"servers": [HOLE], "tls_upstreams": ["9.9.9.9@dns.quad9.net"]}):
        conf["dns"] = bad; rc, out = vm.run(f"thermo check {lab.write('bad', conf)}", check=False); print(out); assert rc != 0
    conf["dns"] = {"tls_upstreams": ["9.9.9.9@dns.quad9.net"]}; apply("tls", conf)
    text = vm.run("cat /run/thermopylae/services/unbound.conf"); assert "forward-tls-upstream: yes" in text and "iterator" not in text
    assert vm.run("systemctl is-active thermo-dns").strip() == "active"
    print("DNS TEST PASSED")
finally:
    vm.kill()
