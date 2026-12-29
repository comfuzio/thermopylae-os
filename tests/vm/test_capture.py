#!/usr/bin/env python3
"""Packet capture as a browser uses it: filters, limits, the files, and how little the process may do.
Usage: test_capture.py <raw dev image>"""
import json, re, sys, time
from router_lab import CONF, Lab
from vm import step

lab = Lab(sys.argv[1], "capture"); vm = lab.vm
PASSWORD = "correct horse 1"
DIR = "/var/lib/thermopylae-capture"


def call(method, path, body=None):
    data = ""
    if body is not None:
        lab.put("/root/body", json.dumps(body)); data = "-H 'Content-Type: application/json' --data-binary @/root/body"
    out = vm.run(f"ip netns exec pc curl -sk -m 40 -b /root/jar -c /root/jar -X {method} {data} -w '\\n%{{http_code}}' https://10.0.10.1{path}; true", timeout=60)
    text, _, code = out.rpartition("\n")
    try: return int(code), json.loads(text)
    except ValueError: return int(code), text


def ok(method, path, body=None):
    code, v = call(method, path, body); assert code in (200, 204), f"{method} {path}: {code} {v}"
    return v


def begin(on, **k):
    # Names of recordings are the second they start in.
    time.sleep(1.1); ok("POST", "/api/captures", {"on": on, "seconds": 120, "mb": 20, **k})
    lab.wait("it records", lambda: (r := ok("GET", "/api/captures")["running"]) and r["state"] == "running" and tcpdump("-w"), 15); time.sleep(1)


def tcpdump(option):
    """The process that records (-w) or turns packets into text (-r)."""
    return vm.run(f"{{ for p in /proc/[0-9]*; do tr '\\0' ' ' < $p/cmdline | grep -q '^/usr/bin/tcpdump.* {option} -' && echo ${{p#/proc/}}; done; }} 2>/dev/null; true").split()


def ended(seconds=20):
    lab.wait("it ends", lambda: not ok("GET", "/api/captures")["running"], seconds)
    f = ok("GET", "/api/captures")["files"][0]; print({k: v for k, v in f.items() if k != "lines"})
    return f


def end(): ok("POST", "/api/captures/stop"); return ended()


def packets(f, options=""):
    """The downloaded file, as text."""
    vm.run(f"ip netns exec pc curl -sk -b /root/jar -o /root/file.pcap -D /root/head https://10.0.10.1/api/captures/{f['id']}.pcap")
    assert "attachment" in vm.run("cat /root/head")
    assert int(vm.run("stat -c %s /root/file.pcap")) == f["bytes"]
    return [x for x in vm.run(f"tcpdump -n {options} -r /root/file.pcap 2>/dev/null | cat").splitlines() if x.strip()]


def ping(ns, to, more="-c3 -i.2"): vm.run(f"ip netns exec {ns} ping {more} -W2 {to}", timeout=60)


try:
    assert lab.up() == "running"; lab.install()
    good = lab.write("good", CONF); vm.run(f"thermo apply {good} && thermo confirm"); lab.wans("wan1", "wan2", "wan3")
    vm.run("/root/lab dhcp pc", timeout=60); vm.run("/root/lab dhcp iot", timeout=60)
    vm.run(f"useradd -m -G wheel admin; echo 'admin:{PASSWORD}' | chpasswd")
    assert call("GET", "/api/captures")[0] == 401
    ok("POST", "/api/login", {"user": "admin", "password": PASSWORD})
    assert ok("GET", "/api/captures") == {"running": None, "files": []}

    step("record pings, watch them, download the file")
    pc = vm.run("ip -n pc -4 -br addr show eth0 | cat").split()[-1].split("/")[0]
    begin("network:lan", protocol="icmp", address=pc)
    assert call("POST", "/api/captures", {"on": "network:lan", "seconds": 60, "mb": 1})[0] == 409, "one at a time"
    ping("pc", "10.0.10.1", "-c5 -i.2 -s1000")
    lab.wait("the packets are shown", lambda: any("ICMP echo request" in x for x in ok("GET", "/api/captures")["running"].get("lines", [])), 10)

    step("what the processes may do")
    w, r = tcpdump("-w"), tcpdump("-r"); assert len(w) == 1 and len(r) == 1, (w, r)
    caps = lambda p: re.findall(r"^Cap(?:Eff|Prm|Amb):\s*(\w+)", vm.run(f"cat /proc/{p}/status"), re.M)
    print(caps(w[0]), caps(r[0]))
    assert {int(x, 16) for x in caps(w[0])} == {1 << 13}, "only the right to listen"
    assert {int(x, 16) for x in caps(r[0])} == {0}, "whoever reads what strangers sent has no rights"
    assert vm.run(f"stat -c %U /proc/{w[0]}").strip() == "thermo-capture"

    vm.run("systemctl restart thermo-netd", timeout=60); time.sleep(3); assert ok("GET", "/api/captures")["running"], "a restart of the daemon must not end it"
    f = end(); assert f["state"] == "done" and f["end"] == "stopped" and f["packets"] == 10, f
    p = packets(f, "-e"); assert len(p) == 10 and all("ICMP echo" in x for x in p), p
    assert f["bytes"] == 24 + 10 * (16 + 128), "only the start of each packet"
    left = tcpdump("-w") + tcpdump("-r"); assert not left, left

    step("whole packets, and only one device")
    begin("wan:wan1", protocol="icmp", address="192.0.2.1", full=True); ping("iot", "192.0.2.1", "-c3 -i.2 -s1000"); f = end()
    assert len([x for x in packets(f) if "length 1008" in x]) == 6 and f["bytes"] > 6000, f

    step("a tagged network on a port, by what is behind the tag")
    iot = vm.run("ip -n iot -4 -br addr show eth0 | cat").split()[-1].split("/")[0]
    begin("port:trunk1", protocol="icmp", address=iot); ping("iot", "10.0.20.1"); ping("pc", "10.0.10.1"); f = end()
    p = packets(f, "-e"); print(p[:2]); assert len(p) == 6 and all("vlan 20" in x for x in p), p

    step("the connection of the page itself is left out, unless it is wanted")
    begin("network:lan", protocol="tcp", port=443); [ok("GET", "/api/status") for _ in range(3)]; f = end(); assert f["packets"] == 0, f
    assert packets(f) == []
    begin("network:lan", protocol="tcp", port=443, own=True); [ok("GET", "/api/status") for _ in range(3)]; f = end(); assert f["packets"] > 20, f

    step("it ends by itself: the time, the size")
    begin("network:lan", seconds=5); f = ended(); assert f["end"] == "time"
    begin("network:lan", protocol="icmp", full=True, mb=1); vm.run("ip netns exec pc ping -q -f -c 2000 -s 1400 10.0.10.1 | cat", timeout=60); f = ended()
    assert f["end"] == "size" and (1 << 20) - 2000 < f["bytes"] <= 1 << 20, f
    assert len(packets(f)) == f["packets"], "the file ends with a whole packet"

    step("what cannot be is refused")
    for bad in ({"on": "lo"}, {"on": "port:lo"}, {"address": "1.1.1.1 or 2.2.2.2"}, {"port": 70000}, {"seconds": 99999}, {"mb": 9999}, {"filter": "tcp) or (udp"}):
        code, v = call("POST", "/api/captures", {"on": "network:lan", "seconds": 60, "mb": 1, **bad}); print(code, v); assert code == 422
    time.sleep(1.1); ok("POST", "/api/captures", {"on": "network:lan", "seconds": 60, "mb": 1, "filter": "this is nonsense"})
    time.sleep(2); f = ended(); assert f["state"] == "failed" and "syntax" in f["problem"], f
    time.sleep(1.1); ok("POST", "/api/captures", {"on": "network:lan", "seconds": 60, "mb": 1, "filter": "-w /tmp/x"})
    time.sleep(2); assert ended()["state"] == "failed" and vm.run("ls /tmp/x", check=False)[0] != 0
    assert call("GET", "/api/captures/..%2f..%2f..%2fetc%2fpasswd.pcap")[0] == 404

    step("the files: at most five, deleted by hand, and after a day")
    files = ok("GET", "/api/captures")["files"]; assert len(files) == 5, files
    ok("DELETE", f"/api/captures/{files[0]['id']}"); assert files[0]["id"] not in vm.run(f"ls {DIR}")
    vm.run(f"cd {DIR}; for e in pcap json; do mv {files[1]['id']}.$e 20200101-000000.$e; done; sed -i s/{files[1]['id']}/20200101-000000/ 20200101-000000.json")
    assert len(ok("GET", "/api/captures")["files"]) == 3 and "20200101" not in vm.run(f"ls {DIR}")
    print(vm.run(f"ls -la {DIR}")); assert vm.run(f"runuser -u nobody -- ls {DIR}", check=False)[0] != 0

    step("everyone can see that it was done")
    events = vm.run("ip netns exec pc curl -skN -m 4 -b /root/jar https://10.0.10.1/api/events | cat", timeout=30)
    assert "recording of the traffic on internet connection wan1 was started: whole packets" in events, events[-2000:]

    step("the connection goes away")
    begin("network:iot"); vm.run("ip link del br0.20"); f = ended(); assert f["end"] == "gone" or f["state"] == "failed", f
    log = vm.run("journalctl -u thermo-capture --no-pager -o cat | tail -15"); print(log); assert "panic" not in log
    print("CAPTURE TEST PASSED")
finally:
    vm.kill()
