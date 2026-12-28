#!/usr/bin/env python3
"""Files for devices: uploads in the web interface, DHCP that says where they are, and who may fetch them over TFTP.
Usage: test_tftp.py <raw dev image>"""
import copy, json, re, sys, time
from router_lab import CONF, W1, Lab
from vm import step

lab = Lab(sys.argv[1], "tftp"); vm = lab.vm
PASSWORD = "correct horse 1"
DIR = "/var/lib/thermopylae-tftp"
# A client of our own, apart from the server's code: one block at a time, or with options.
CLIENT = r'''
import hashlib, socket, struct, sys
host, name, *opts = sys.argv[1:]
op, tries = 1, 0
if opts[:1] == ["write"]: op, opts = 2, []
# Like the client in a phone: without an answer, it sends its last packet again.
if opts[:1] == ["patient"]: tries, opts = 10, opts[1:]
s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); s.settimeout(1 if tries else 3)
def send(b, to):
    global last; last = b, to; s.sendto(b, to)
send(struct.pack("!H", op) + b"\0".join(x.encode() for x in [name, "octet", *opts]) + b"\0", (host, 69))
size, want, h, total, peer, left = 512, 1, hashlib.sha256(), 0, None, tries
try:
    while True:
        try: p, a = s.recvfrom(65535)
        except socket.timeout:
            if not left: raise
            left -= 1; print("sending again"); s.sendto(*last); continue
        peer = peer or a; left = tries
        if a != peer: continue
        kind, n = struct.unpack("!HH", p[:4])
        if kind == 5: print("error", n); break
        if kind == 6:
            f = p[2:-1].decode().split("\0"); o = dict(zip(f[::2], f[1::2])); print("options", o); size = int(o.get("blksize", 512))
            send(struct.pack("!HH", 4, 0), a); continue
        if kind != 3: print("what", kind); break
        send(struct.pack("!HH", 4, n), a)
        if n != want % 65536: continue
        want += 1; h.update(p[4:]); total += len(p) - 4
        if len(p) - 4 < size: print("got", total, h.hexdigest()); break
except socket.timeout: print("silence")
'''


def curl(more, path, ns="pc"):
    out = vm.run(f"ip netns exec {ns} curl -sk -m 200 -b /root/jar -c /root/jar {more} -w '\\n%{{http_code}}' https://10.0.10.1{path}; true", timeout=220)
    text, _, code = out.rpartition("\n")
    try: return int(code), json.loads(text)
    except ValueError: return int(code), text


def call(method, path, body=None):
    if body is None: return curl(f"-X {method}", path)
    lab.put("/root/body", json.dumps(body)); return curl(f"-X {method} -H 'Content-Type: application/json' --data-binary @/root/body", path)


def ok(method, path, body=None):
    code, v = call(method, path, body); assert code in (200, 204), f"{method} {path}: {code} {v}"
    return v


def upload(file, name): return curl(f"-T {file}", f"/api/tftp/files/{name}")
def fetch(ns, name, *opts, host="10.0.20.1"): return vm.run(f"ip netns exec {ns} python3 /root/client.py {host} '{name}' {' '.join(opts)}", timeout=200).strip().splitlines()[-1]
def newest(): time.sleep(1.5); return ok("GET", "/api/tftp")["requests"][0]
def active(): return vm.run("systemctl is-active thermo-tftp", check=False)[1].strip()


def lease(ns):
    """What the router's DHCP server tells a device that asks for the place of its files."""
    vm.run(f"rm -f /root/lease; ip netns exec {ns} dhcpcd -4 -x eth0 2>/dev/null; ip netns exec {ns} dhcpcd -4 -1 -L -q -f /root/dhcpcd.conf -c /root/hook -t 30 eth0", timeout=60)
    return dict(x.split("=", 1) for x in vm.run("cat /root/lease").splitlines() if "=" in x)


try:
    assert lab.up() == "running"; lab.install()
    lab.put("/root/client.py", CLIENT)
    lab.put("/root/dhcpcd.conf", "define 150 array ipaddress file_servers\noption file_servers\noption tftp_server_name")
    lab.put("/root/hook", "#!/bin/sh\nenv | grep '^new_' >> /root/lease; true"); vm.run("chmod +x /root/hook")
    good = lab.write("good", CONF); vm.run(f"thermo apply {good} && thermo confirm"); lab.wans("wan1", "wan2", "wan3")
    vm.run("/root/lab dhcp pc", timeout=60); vm.run("/root/lab dhcp iot", timeout=60)
    vm.run(f"useradd -m -G wheel admin; echo 'admin:{PASSWORD}' | chpasswd")
    assert call("GET", "/api/tftp")[0] == 401
    ok("POST", "/api/login", {"user": "admin", "password": PASSWORD})

    step("off, until a network is chosen and somebody turns it on")
    v = ok("GET", "/api/tftp"); assert v["networks"] == [] and not v["on"] and not v["running"] and v["files"] == [], v
    assert call("POST", "/api/tftp", {"on": True, "minutes": 60})[0] == 409
    assert "tftp_server_name" not in str(lease("iot"))
    conf = copy.deepcopy(CONF); conf["tftp"] = {"networks": ["iot"]}; conf["networks"][1]["dhcp"]["tftp"] = "router"
    vm.run(f"thermo apply {lab.write('files', conf)} && thermo confirm", timeout=60)
    assert active() == "inactive" and fetch("iot", "x") == "silence"

    step("uploads: a large one, one in a folder, a .zip, and what is refused")
    vm.run("head -c 200000000 /dev/urandom > /root/fw.bin; head -c 70000 /dev/urandom > /root/bell; echo '<device/>' > /root/cnf", timeout=60)
    t = time.time(); assert upload("/root/fw.bin", "fw.bin")[0] == 204; print(f"200 MB in {time.time() - t:.1f} s")
    assert upload("/root/bell", "Ringtones/bell.raw")[0] == 204 and upload("/root/cnf", "SEP001122334455.cnf.xml")[0] == 204
    vm.run("python3 - <<'X'\nimport zipfile\nz = zipfile.ZipFile('/root/p.zip', 'w', zipfile.ZIP_DEFLATED); z.writestr('term41.default.loads', 'loads'); z.writestr('sub/a.sbn', 'a' * 5000000); z.close()\n"
           "z = zipfile.ZipFile('/root/evil.zip', 'w'); z.writestr('../../../etc/evil', 'x'); z.close()\nX")
    assert upload("/root/p.zip", "p.zip")[0] == 204 and ok("POST", "/api/tftp/unzip", {"name": "p.zip"}) == {"files": 2}
    assert upload("/root/evil.zip", "evil.zip")[0] == 204 and call("POST", "/api/tftp/unzip", {"name": "evil.zip"})[0] == 422
    ok("DELETE", "/api/tftp/files/evil.zip")
    assert upload("/root/cnf", "..%2f..%2fetc%2fevil")[0] == 422 and vm.run("find / -xdev -name evil -not -path '/proc/*' | cat").strip() == ""
    vm.run("truncate -s 501M /root/huge"); code, text = upload("/root/huge", "huge"); print(code, text); assert code in (413, 422)
    names = [f["name"] for f in ok("GET", "/api/tftp")["files"]]; print(names)
    assert names == ["fw.bin", "Ringtones/bell.raw", "SEP001122334455.cnf.xml", "sub/a.sbn", "term41.default.loads"], names
    print(vm.run(f"ls -laR {DIR}")); assert vm.run(f"runuser -u nobody -- ls {DIR}", check=False)[0] != 0

    step("on: DHCP says where, and devices get their files")
    ok("POST", "/api/tftp", {"on": True, "minutes": 60}); lab.wait("it runs", lambda: ok("GET", "/api/tftp")["running"], 10); time.sleep(1)
    l = lease("iot"); print(l); assert l["new_tftp_server_name"] == "10.0.20.1" and l["new_file_servers"] == "10.0.20.1", l
    assert "file_servers" not in str(lease("pc")), "the other network has no files"
    vm.run("/root/lab dhcp pc", timeout=60)
    sums = {f: vm.run(f"sha256sum {f}").split()[0] for f in ("/root/fw.bin", "/root/bell")}
    assert fetch("iot", "Ringtones/bell.raw") == f"got 70000 {sums['/root/bell']}"
    r = newest(); assert r["result"] == "sent" and r["file"] == "Ringtones/bell.raw" and r["bytes"] == r["size"] == 70000 and r["address"].startswith("10.0.20."), r
    t = time.time(); assert fetch("iot", "/fw.bin", "blksize", "1468", "tsize", "0") == f"got 200000000 {sums['/root/fw.bin']}"; print(f"200 MB over TFTP in {time.time() - t:.1f} s, one block at a time")
    if vm.run("curl -V | grep -cw tftp; true").strip() != "0":
        vm.run("ip netns exec iot curl -s -m 60 -o /root/got tftp://10.0.20.1/Ringtones/bell.raw && cmp /root/got /root/bell", timeout=70); print("curl got it, too")

    step("packets that get lost on the way")
    vm.run("ip netns exec iot tc qdisc add dev eth0 root netem loss 10%")
    for _ in range(5):  # any of them may be lost, the request, too
        got = fetch("iot", "Ringtones/bell.raw", "patient", "blksize", "1468", "timeout", "1"); print(got); assert got == f"got 70000 {sums['/root/bell']}", got
    vm.run("ip netns exec iot tc qdisc del dev eth0 root")

    step("why it does not work")
    for name, want, result, other in (("SEP00AABBCCDDEE.cnf.xml", "error 1", "missing", None), ("TERM41.default.loads", "error 1", "case", "term41.default.loads"), ("../../../etc/passwd", "error 2", "refused", None), ("/etc/passwd", "error 1", "missing", None)):
        got = fetch("iot", name); r = newest(); print(name, got, r); assert got == want and r["result"] == result and r.get("other") == other, r
    assert fetch("iot", "new", "write") == "error 2" and newest()["result"] == "write" and "new" not in str(ok("GET", "/api/tftp")["files"])
    print(vm.run("thermo tftp")); assert "but there is term41.default.loads" in vm.run("thermo tftp")

    step("nobody else gets anything")
    assert fetch("pc", "fw.bin", host="10.0.10.1") == "silence" and fetch("pc", "fw.bin") == "silence", "another network"
    assert fetch("isp", "fw.bin", host=W1) == "silence", "the internet"
    p = vm.run("systemctl show -P MainPID thermo-tftp").strip(); caps = re.findall(r"^Cap(?:Eff|Prm|Amb|Bnd):\s*(\w+)", vm.run(f"cat /proc/{p}/status"), re.M); print(caps)
    assert {int(x, 16) for x in caps} == {1 << 10} and vm.run(f"stat -c %U /proc/{p}").strip() == "thermo-tftp", "only the right to its port"
    assert vm.run(f"nsenter -t {p} -m setpriv --reuid thermo-tftp --regid thermo-tftp --clear-groups touch {DIR}/x", check=False)[0] != 0, "it cannot write the files"

    step("a change elsewhere leaves it alone; a restart of the router brings it back, until its time")
    conf["hostname"] = "gate2"; vm.run(f"thermo apply {lab.write('files2', conf)} && thermo confirm", timeout=60)
    assert vm.run("systemctl show -P MainPID thermo-tftp").strip() == p
    until = ok("GET", "/api/tftp")["until"]
    vm.reboot(); vm.login(); vm.wait_booted(); vm.run("dmesg -n 1"); lab.wans("wan1", "wan2", "wan3"); vm.run("/root/lab dhcp pc", timeout=60)
    lab.wait("it is back", lambda: active() == "active", 60)
    ok("POST", "/api/login", {"user": "admin", "password": PASSWORD}); v = ok("GET", "/api/tftp"); assert v["until"] == until and v["running"] and len(v["files"]) == 5, v

    step("it ends by itself, and by hand")
    ok("POST", "/api/tftp", {"on": True, "minutes": 1}); time.sleep(2); assert active() == "active"
    vm.run("/root/lab dhcp iot", timeout=60); assert fetch("iot", "term41.default.loads").startswith("got 5 ")
    lab.wait("its time is over", lambda: active() == "inactive", 75); v = ok("GET", "/api/tftp"); assert not v["on"] and not v["running"] and v["requests"], v
    assert fetch("iot", "term41.default.loads") == "silence"
    vm.run("thermo tftp on 0", timeout=60); v = ok("GET", "/api/tftp"); assert v["on"] and "until" not in v, v
    vm.run("thermo tftp off", timeout=60); assert active() == "inactive"
    ok("DELETE", "/api/tftp/files"); assert ok("GET", "/api/tftp")["files"] == [] and vm.run(f"ls -A {DIR}").strip() == ""

    step("files on another server: only DHCP says so")
    del conf["tftp"]; conf["networks"][1]["dhcp"]["tftp"] = "10.0.10.9"; vm.run(f"thermo apply {lab.write('other', conf)} && thermo confirm", timeout=60)
    l = lease("iot"); assert l["new_tftp_server_name"] == "10.0.10.9" and l["new_file_servers"] == "10.0.10.9", l
    assert "dport 69" not in vm.run("nft list ruleset")
    log = vm.run("journalctl -u thermo-tftp -u thermo-api -u thermo-netd --no-pager -o cat | tail -40"); print(log); assert "panic" not in log
    print("TFTP TEST PASSED")
finally:
    vm.kill()
