#!/usr/bin/env python3
"""The terminal in the web interface: who gets a shell, which one, and when it ends.
Usage: test_terminal.py <raw dev image>"""
import base64, json, re, sys, time
from router_lab import CONF, Lab
from vm import step

lab = Lab(sys.argv[1], "terminal"); vm = lab.vm
PASSWORD = "correct horse 1"


def call(method, path, body=None, jar="jar"):
    data = ""
    if body is not None:
        lab.put("/root/body", json.dumps(body)); data = "-H 'Content-Type: application/json' --data-binary @/root/body"
    out = vm.run(f"ip netns exec pc curl -sk -m 40 -b /root/{jar} -c /root/{jar} -X {method} {data} -w '\\n%{{http_code}}' https://10.0.10.1{path}; true", timeout=60)
    text, _, code = out.rpartition("\n")
    try: return int(code), json.loads(text)
    except ValueError: return int(code), text


def set_to(value):
    g = call("GET", "/api/config")[1]; conf = g["config"]; conf["terminal"] = value
    code, a = call("POST", "/api/config", {"base": g["gen"], "config": conf}); assert code == 200, a
    assert call("POST", "/api/config/confirm", {"nonce": a["nonce"]})[0] == 200


def opened(jar="jar"):
    code, a = call("POST", "/api/terminal", {"password": PASSWORD, "cols": 100, "rows": 30}, jar); assert code == 200, (code, a)
    vm.run(f"(ip netns exec pc curl -skN -m 300 -b /root/{jar} https://10.0.10.1/api/terminal/{a['id']} > /root/{a['id']} 2>/dev/null &)")
    return a["id"]


def seen(i):
    """What the terminal wrote, and why it ended (None: it did not)."""
    text, end, kind = b"", None, ""
    for line in vm.run(f"cat /root/{i}").splitlines():
        if line.startswith("event: "): kind = line[7:]
        elif line.startswith("data: ") and kind == "data": text += base64.b64decode(line[6:])
        elif line.startswith("data: ") and kind == "end": end = json.loads(line[6:])
    # Without colours, titles and the marks that systemd adds to a shell.
    return re.sub(r"\x1b\][^\x07\x1b]*(\x07|\x1b\\)|\x1b\[[0-9;?]*[a-zA-Z]", "", text.decode(errors="replace")).replace("\r", ""), end


def keys(i, text, jar="jar"): return call("POST", f"/api/terminal/{i}", {"data": base64.b64encode(text.encode()).decode()}, jar)[0]


def until(i, text):
    for _ in range(30):
        if text in seen(i)[0]: return
        time.sleep(0.5)
    raise AssertionError(f"no {text!r} in {seen(i)!r}\n" + vm.run(f"cat /root/{i} | tail -5; ps -ef --forest | grep -A6 terminal-run"))


def shells(): return vm.run("pgrep -c -u admin; true").strip()


try:
    assert lab.up() == "running"; lab.install()
    good = lab.write("good", CONF); vm.run(f"thermo apply {good} && thermo confirm"); lab.wans("wan1", "wan2", "wan3"); vm.run("/root/lab dhcp pc", timeout=60)
    vm.run(f"useradd -m -G wheel admin; echo 'admin:{PASSWORD}' | chpasswd")
    for jar in ("jar", "other"): assert call("POST", "/api/login", {"user": "admin", "password": PASSWORD}, jar)[0] == 204

    step("off, unless someone allows it")
    code, a = call("POST", "/api/terminal", {"password": PASSWORD}); print(code, a); assert code == 409 and "turned off" in a["error"]
    set_to("on")
    code, a = call("POST", "/api/terminal", {"password": "wrong"}); print(code, a); assert code == 422
    assert call("POST", "/api/terminal", {"password": PASSWORD}, "nobody")[0] == 401 and shells() == "0"

    step("a real login of the administrator")
    i = opened()
    assert keys(i, "id -un; tty; stty size; echo $TERM $HOME; echo privateword\n") == 204
    until(i, "xterm-256color /var/home/admin")
    print(seen(i)[0]); assert "/dev/pts/" in seen(i)[0] and "30 100" in seen(i)[0] and "\nadmin\n" in seen(i)[0]
    keys(i, "sudo id -un\n"); until(i, "assword")
    keys(i, PASSWORD + "\n"); until(i, "\nroot\n")
    # The web server itself still has no rights, and runs no shell.
    print(vm.run("ps -eo user:20,ppid,pid,cgroup:60,args | grep -E 'thermo (api|terminal-run)|runuser|-bash' | grep -v grep"))
    assert vm.run("ps -o args= -u thermo-api | grep -vc 'thermo api'; true").strip() == "0"

    step("another session cannot use it")
    assert keys(i, "x", "other") == 404 and call("GET", f"/api/terminal/{i}", jar="other")[0] == 404
    assert call("DELETE", f"/api/terminal/{i}", jar="other")[0] == 204 and keys(i, "echo sti''ll here\n") == 204
    until(i, "still here")

    step("the web server alone gets nothing")
    ask = """import json, socket, sys
s = socket.socket(socket.AF_UNIX); s.connect("/run/thermopylae/api/terminal.sock")
s.sendall(json.dumps({"user": sys.argv[1], "password": sys.argv[2]}).encode() + b"\\n"); print(s.makefile().readline())"""
    lab.put("/root/ask.py", ask); vm.run("cp /root/ask.py /tmp/ask.py; chmod 644 /tmp/ask.py")
    me = "setpriv --reuid thermo-api --regid thermo-api --groups thermo-api python3 /tmp/ask.py"
    for user, password in (("admin", ""), ("admin", "wrong"), ("root", ""), ("-s", "x")):
        a = json.loads(vm.run(f"{me} -- '{user}' '{password}'" if user != "-s" else f"{me} '{user}' '{password}'").strip() or "{}"); print(user, a); assert a.get("code") == 401, a
    assert vm.run("setpriv --reuid nobody --clear-groups python3 /tmp/ask.py a b 2>&1 | tail -1; true").count("enied") == 1

    step("it is announced, and what was typed is not logged")
    lab.wait("the alert", lambda: "admin opened the terminal in the web interface" in vm.run("thermo alerts"), 20)
    log = vm.run("journalctl -b -o cat --no-pager -u thermo-api -u 'thermo-terminal@*' -u thermo-netd -u thermo-alerts"); print("\n".join(x for x in log.splitlines() if "terminal" in x))
    assert "admin opened a terminal from 10.0.10." in log and "privateword" not in log and PASSWORD not in log

    step("turning it off ends it, logging out too")
    set_to("off"); lab.wait("the end", lambda: seen(i)[1] == "off", 20); lab.wait("no shell", lambda: shells() == "0", 15)
    set_to("on"); i = opened(); keys(i, "trap '' HUP; sleep 9999\n"); lab.wait("a stubborn program", lambda: vm.run("pgrep -c sleep -u admin; true").strip() == "1", 15)
    call("POST", "/api/logout"); lab.wait("no shell", lambda: shells() == "0", 15); assert seen(i)[1] == ""

    step("the web server restarts: the shell does not stay behind")
    i = opened("other"); lab.wait("a shell", lambda: shells() != "0", 15); vm.run("systemctl restart thermo-api"); lab.wait("no shell", lambda: shells() == "0", 15)
    print(vm.run("systemctl --failed --no-legend; true")); assert not vm.run("systemctl list-units --failed --no-legend 'thermo*'; true").strip()
    print("\nTERMINAL TEST PASSED")
finally:
    vm.kill()
