#!/usr/bin/env python3
"""DNS blocking when things go wrong, and next to a Pi-hole: hostile lists, a list that is too large, a DNS server
that runs out of memory, and a Pi-hole in a network that must use the router's DNS.
Usage: test_dns_limits.py <raw dev image>"""
import copy, json, sys
from router_lab import CONF, Lab
from vm import step

lab = Lab(sys.argv[1], "dns-limits"); vm, wait = lab.vm, lab.wait
CTL = "unbound-control -c /run/thermopylae/services/unbound.conf"
WEB = "http://192.0.2.81:8080/"
# Answers every name with 192.0.2.80, and says who asked. With a server behind it, it is a Pi-hole:
# it blocks one name itself and asks that server for the others.
SERVER = r'''
import socket, sys
me, behind = sys.argv[1], sys.argv[2:]
s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); s.bind((me, 53))
while True:
    q, who = s.recvfrom(4000); i, labels = 12, []
    while q[i]: labels.append(q[i + 1:i + 1 + q[i]].decode("latin1")); i += 1 + q[i]
    end, name = i + 5, ".".join(labels).lower(); a = q[i + 1:i + 3] == b"\0\1"
    open(f"/root/asked-{me}", "a").write(f"{who[0]} {name!r}\n")
    if behind and name != "hole.example.org":
        u = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); u.settimeout(2); u.bind((me, 0))
        try: u.sendto(q, (behind[0], 53)); s.sendto(u.recvfrom(4000)[0], who)
        except OSError: pass
        continue
    ip = "0.0.0.0" if behind else "192.0.2.80"
    s.sendto(q[:2] + b"\x81\x80\0\1" + (b"\0\1" if a else b"\0\0") + bytes(4) + q[12:end] + (b"\xc0\x0c\0\1\0\1\0\0\0\x05\0\4" + socket.inet_aton(ip) if a else b""), who)
'''


def ask(name, ns="pc", server="10.0.10.1"): return vm.run(f"/root/lab resolve {ns} {server} {name}").splitlines()[-1]
def dns(): return vm.run("thermo dns")
def pid(): return vm.run("systemctl show -P MainPID thermo-dns").strip()
def ready(): wait("the DNS server", lambda: vm.run(f"{CTL} status", check=False)[0] == 0, 60)


def apply(name, c):
    vm.run(f"thermo apply {lab.write(name, c)} && thermo confirm", timeout=90); ready()


def lists(**names): return [{"name": k, "url": WEB + v} for k, v in names.items()]


conf = copy.deepcopy(CONF)
for k in ("groups", "rules", "forwards"): conf.pop(k, None)
block = {"lists": lists(bad="bad.txt", next="next.txt"), "networks": [{"network": "lan", "lists": ["bad", "next"], "force": True}]}
conf["dns"] = {"servers": ["192.0.2.53"], "blocking": block}

try:
    assert lab.up() == "running"; lab.install()
    vm.run("mkdir -p /root/www; systemd-run -q --unit lab-www ip netns exec isp python3 -m http.server 8080 --bind 192.0.2.81 --directory /root/www")
    lab.put("/root/server.py", SERVER); vm.run("systemd-run -q --unit lab-names ip netns exec isp python3 /root/server.py 192.0.2.53")
    long = ".".join(["a23456789"] * 24) + ".example"   # 247 characters
    lab.put("/root/www/bad.txt", f"24.0.10.0.10.rpz-client-ip\n8.0.0.0.192.rpz-ip\n{long}\nads.example.org\none.example.org\ntwo.example.org\n@@||24.0.10.0.10.rpz-client-ip^\n@@||shop.example.org^\n")
    lab.put("/root/www/next.txt", "*.shop.example.org\nnext.example.org\n")

    step("a hostile list: what is a name works, and nothing else is refused")
    apply("bad", conf); lab.wans("wan1", "wan2", "wan3"); vm.run("/root/lab dhcp pc", timeout=60)
    wait("the lists", lambda: ask("ads.example.org") == "error 3" and ask("next.example.org") == "error 3", 120); print(dns())
    assert ask("fine.example.org") == "192.0.2.80", "the whole network was cut off"

    step("an exception in one list does not open what another blocks")
    assert ask("shop.example.org") == "error 3" and ask("a.shop.example.org") == "error 3"

    step("a device asks for a name with control characters: they do not reach the terminal")
    lab.put("/root/odd.py", 'import socket\ns = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); s.settimeout(3)\n'
            's.sendto(b"\\1\\2\\1\\0\\0\\1" + bytes(6) + b"\\5\\x1b[31m\\4shop\\7example\\3org\\0\\0\\1\\0\\1", ("10.0.10.1", 53)); print(s.recv(600)[3] & 15)')
    assert vm.run("ip netns exec pc python3 /root/odd.py").splitlines()[-1] == "3"
    wait("the counter", lambda: "\\027[31m.shop" in vm.run("thermo dns | cat -v"), 30); assert "^[[31m" not in vm.run("thermo dns | cat -v")

    step("a list that is too large for the memory is left out, and DNS never stops")
    vm.run("python3 -c 'for i in range(1900000): print(f\"n{i}.big.example\")' > /root/www/big.txt", timeout=120)
    block["lists"] = lists(big="big.txt", next="next.txt"); block["networks"][0]["lists"] = ["big", "next"]
    apply("big", conf); was = pid()
    wait("the large list", lambda: "too large" in dns(), 150); print(dns()); print(vm.run("free -m; systemctl show -P MemoryPeak thermo-dns thermo-netd thermo-blocklists"))
    assert ask("fine2.example.org") == "192.0.2.80" and ask("next.example.org") == "error 3" and pid() == was

    step("a list that just fits is used")
    total = int(vm.run("awk '/MemTotal/ {print $2}' /proc/meminfo")) * 1024; fits = total // 2800 - 1000
    vm.run(f"python3 -c 'for i in range({fits}): print(f\"n{{i}}.fits.example\")' > /root/www/fits.txt", timeout=120)
    block["lists"][0] = lists(fits="fits.txt")[0]; block["networks"][0]["lists"] = ["fits", "next"]
    apply("fits", conf); wait("it", lambda: ask("n7.fits.example") == "error 3", 150); was = pid()
    peak = lambda: int(vm.run("systemctl show -P MemoryPeak thermo-dns"))
    print(fits, "names, memory", peak() >> 20, "MB,", peak() // fits, "bytes a name")
    vm.run(f"echo more.example.org >> /root/www/fits.txt; systemctl start thermo-blocklists", timeout=150)
    wait("a new one next to it", lambda: ask("more.example.org") == "error 3", 60); print("after the next download", peak() >> 20, "MB of", total >> 20)
    assert pid() == was and peak() < total * 0.45, "the limit is too high"

    step("the memory is full all the same: DNS comes back, without lists, and says so")
    vm.run("systemctl set-property --runtime thermo-dns.service MemoryMax=60M")
    wait("a new start", lambda: pid() not in (was, "0"), 60); ready()
    wait("DNS", lambda: ask("n9.fits.example") == "192.0.2.80", 60); ready(); again = pid()
    wait("the reason", lambda: "ran out of memory" in dns(), 30); print(dns())
    assert ask("fine3.example.org") == "192.0.2.80" and pid() == again
    vm.run("systemctl set-property --runtime thermo-dns.service MemoryMax=50%")
    block["lists"] = lists(next="next.txt"); block["networks"][0]["lists"] = ["next"]; apply("smaller", conf)
    wait("other lists work again", lambda: ask("next.example.org") == "error 3", 60); assert "ran out" not in dns()

    step("a Pi-hole in a network that must use the router: both block, and it reaches its own servers")
    vm.run("ip -n pc addr add 10.0.10.7/24 dev eth0; systemd-run -q --unit pc-hole ip netns exec pc python3 /root/server.py 10.0.10.7 192.0.2.53")
    conf["dns"]["servers"] = ["10.0.10.7"]; apply("hole", conf); wait("an answer", lambda: ask("www.example.org") == "192.0.2.80", 30)
    assert ask("next.example.org") == "error 3", "the router's list"
    assert ask("hole.example.org") == "0.0.0.0", "the Pi-hole's list"
    asked = vm.run("cat /root/asked-10.0.10.7"); print(asked[-300:])
    assert "www.example.org" in asked and "'next.example.org'" not in asked, "what the router blocks never gets there"
    assert "www.example.org" in vm.run("cat /root/asked-192.0.2.53"), "the Pi-hole's question was sent back"
    assert ask("next.example.org", server="192.0.2.53") == "error 3", "every other device still has to use the router"
    print("DNS LIMITS PASSED")
finally:
    vm.kill()
