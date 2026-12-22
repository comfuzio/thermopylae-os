#!/usr/bin/env python3
"""DNS blocking: a list from the web blocks names on one network but not on another, allowed names pass,
devices that ask another server get the router's answer, a pause, counters, and a list that fails to
download keeps the old one. Usage: test_dns_blocking.py <raw dev image>
The lab has no real internet: "the internet" serves the list, and answers every name in lab.example with 192.0.2.80."""
import copy, json, re, sys
from router_lab import CONF, Lab
from vm import step

lab = Lab(sys.argv[1], "dns-blocking")
vm, write, wait = lab.vm, lab.write, lab.wait
CTL = "unbound-control -c /run/thermopylae/services/unbound.conf"
LIST = "http://192.0.2.81:8080/block.txt"
ZONE = "/run/thermopylae/services/block/list_lab.zone"
RESULTS = "/var/lib/thermopylae-blocklists/results.json"
GOOD = "ads.lab.example\n*.track.lab.example\nok.lab.example\n0.0.0.0 hosts.lab.example\n"


def apply(name, c):
    vm.run(f"thermo apply {write(name, c)} && thermo confirm", timeout=90)
    names()


def names():
    """The DNS server asks the lab for lab.example; it forgets this when it restarts."""
    wait("the DNS server", lambda: vm.run(f"{CTL} status", check=False)[0] == 0, 60)
    vm.run(f"{CTL} forward_add +i lab.example 192.0.2.53")


def ask(ns, name, server=None):
    server = server or {"pc": "10.0.10.1", "iot": "10.0.20.1"}[ns]
    return vm.run(f"/root/lab resolve {ns} {server} {name}").splitlines()[-1]


def serve(text):
    lab.put("/root/www/block.txt", text) if text is not None else vm.run("rm -f /root/www/block.txt")


def results():
    return json.loads(vm.run(f"cat {RESULTS}"))["lab"]


def download():
    """Starts a download and waits for it; a failing one tries three times."""
    vm.run("systemctl start thermo-blocklists.service", timeout=150)


conf = copy.deepcopy(CONF)
conf["dns"] = {"blocking": {
    "lists": [{"name": "lab", "url": LIST}, {"name": "big", "preset": "hagezi_threats"}],
    "allow": ["ok.lab.example"],
    "block": ["own.lab.example"],
    "networks": [{"network": "lan", "lists": ["lab"], "force": True}]}}

try:
    assert lab.up() == "running"; lab.install(); vm.run("export COLORTERM= TERM=dumb NO_COLOR=1; true")
    # A web server for the list, and a DNS server for lab.example, both on "the internet".
    vm.run("mkdir -p /root/www")
    serve(GOOD)
    vm.run("systemd-run -q --unit lab-www ip netns exec isp python3 -m http.server 8080 --bind 192.0.2.81 --directory /root/www")
    lab.put("/root/answer.py", """import socket
s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); s.bind(("192.0.2.53", 53))
while True:
    q, who = s.recvfrom(4000); end = q.index(b"\\0", 12) + 5; a = q[end - 4:end - 2] == b"\\0\\1"
    s.sendto(q[:2] + b"\\x85\\x80\\0\\1" + (b"\\0\\1" if a else b"\\0\\0") + bytes(4) + q[12:end] + (b"\\xc0\\x0c\\0\\1\\0\\1\\0\\0\\0\\x3c\\0\\4\\xc0\\0\\2\\x50" if a else b""), who)""")
    vm.run("systemd-run -q --unit lab-names ip netns exec isp python3 /root/answer.py")

    step("before blocking, every network gets every answer")
    apply("plain", CONF)
    vm.run("/root/lab dhcp pc", timeout=60); vm.run("/root/lab dhcp iot", timeout=60)
    assert ask("pc", "ads.lab.example") == "192.0.2.80" and ask("iot", "ads.lab.example") == "192.0.2.80"

    step("the list is downloaded, and blocks on lan but not on iot")
    apply("blocking", conf)
    wait("the list", lambda: "ads.lab.example CNAME ." in vm.run(f"cat {ZONE} 2>/dev/null || true"), 120)
    print(vm.run("thermo dns"))
    assert results()["entries"] == 4 and "error" not in results(), results()
    # A list that no network uses is never downloaded.
    assert "big" not in vm.run(f"cat {RESULTS}") and vm.run("ls /var/lib/thermopylae-blocklists/").split() == ["lab.txt", "results.json"]
    pid = vm.run("systemctl show -P MainPID thermo-dns")
    for name in ("ads.lab.example", "x.track.lab.example", "track.lab.example", "hosts.lab.example", "own.lab.example", "a.own.lab.example"):
        assert ask("pc", name) == "error 3", (name, ask("pc", name))
        assert ask("iot", name) == "192.0.2.80", (name, ask("iot", name))
    assert ask("pc", "fine.lab.example") == "192.0.2.80" and ask("pc", "sub.hosts.lab.example") == "192.0.2.80"

    step("an allowed name passes, although the list has it")
    assert ask("pc", "ok.lab.example") == "192.0.2.80" and ask("pc", "a.ok.lab.example") == "192.0.2.80"

    step("a device that asks another server gets the router's answer on lan, not on iot")
    assert ask("pc", "ads.lab.example", "192.0.2.53") == "error 3"
    assert ask("iot", "ads.lab.example", "192.0.2.53") == "192.0.2.80"

    step("counters: questions, blocked, the names and the device")
    def counted():  # they come in batches; the seventh is the one sent to another server
        out = vm.run("thermo dns"); q, b = map(int, re.search(r"Last 24 hours: (\d+) questions, (\d+) blocked", out).groups())
        return b >= 7 and q > b and "ads.lab.example" in out and "10.0.10." in out
    wait("the counters", counted, 30); print(vm.run("thermo dns"))

    step("a pause lets everything through, and ends")
    vm.run("thermo dns pause 5")
    assert ask("pc", "ads.lab.example") == "192.0.2.80" and ask("iot", "ads.lab.example") == "192.0.2.80"
    assert "paused until" in vm.run("thermo dns")
    vm.run("thermo dns pause off")
    assert ask("pc", "ads.lab.example") == "error 3"

    step("a list that fails to download keeps the old one")
    for broken in (None, "<!DOCTYPE html><html><body>Not here</body></html>\n", "ads.lab.example\n"):
        serve(broken)
        download()
        r = results(); print(r)
        assert r.get("error") and r["entries"] == 4, r
        assert ask("pc", "ads.lab.example") == "error 3" and ask("pc", "x.track.lab.example") == "error 3"
    print(vm.run("thermo dns"))

    step("a good list again: the new name is blocked, without restarting the DNS server")
    serve(GOOD + "new.lab.example\n")
    download()
    assert "error" not in results() and results()["entries"] == 5
    wait("the new list", lambda: ask("pc", "new.lab.example") == "error 3", 30)
    assert vm.run("systemctl show -P MainPID thermo-dns") == pid, "the DNS server restarted"

    step("without blocking, every name resolves again, and nothing is left")
    apply("plain-again", CONF)
    assert ask("pc", "ads.lab.example") == "192.0.2.80" and ask("pc", "ads.lab.example", "192.0.2.53") == "192.0.2.80"
    assert vm.run("ls /run/thermopylae/services/block/ | wc -l") == "0"
    assert "rpz" not in vm.run("cat /run/thermopylae/services/unbound.conf")
    assert vm.run("systemctl --failed --no-legend | grep -v package", check=False)[1] == ""  # the lab has no update server
    print("DNS BLOCKING TEST PASSED")
finally:
    vm.kill()
