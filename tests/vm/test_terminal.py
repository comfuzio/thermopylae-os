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
    code, a = call("POST", "/api/terminal", {"cols": 100, "rows": 30}, jar); assert code == 200, (code, a)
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


# A browser's side of the stream, whose connection breaks. It keeps an event only
# if it is complete, and asks for what follows with Last-Event-ID, as browsers do.
READER = r'''
import base64, http.client, json, re, socket, ssl, struct, subprocess, sys, time
ROUTER, PASSWORD = "10.0.10.1", sys.argv[1]
tls = ssl._create_unverified_context()
cookies = "; ".join("=".join(x.split("\t")[5:7]) for x in open("/root/jar").read().splitlines() if x.count("\t") == 6)

def call(method, path, body=None):
    c = http.client.HTTPSConnection(ROUTER, context=tls, timeout=40)
    c.request(method, path, json.dumps(body) if body is not None else None, {"Cookie": cookies, "Content-Type": "application/json"})
    r = c.getresponse(); d = r.read(); c.close()
    return r.status, d

class Browser:
    def __init__(self):
        code, a = call("POST", "/api/terminal", {"cols": 100, "rows": 30}); assert code == 200, (code, a)
        self.path = "/api/terminal/" + json.loads(a)["id"]
        self.last, self.out, self.ends, self.times, self.c, self.told = None, b"", [], 0, None, 0
    def type(self, text): return call("POST", self.path, {"data": base64.b64encode(text.encode()).decode()})[0]
    def connect(self):
        self.c = http.client.HTTPSConnection(ROUTER, context=tls, timeout=20)
        self.c.request("GET", self.path, headers={"Cookie": cookies, **({"Last-Event-ID": self.last} if self.last else {})})
        self.sock = self.c.sock  # http.client forgets it
        self.r = self.c.getresponse(); self.times += 1; self.event = {}
        return self.r.status
    def read(self, until, events=10**9):
        """Read whole events until the output matches or that many came, or the stream ends (False)."""
        while events > 0 and not until(self):
            line = self.r.readline()
            if not line: return False
            line = line.decode().rstrip("\n")
            if line:
                k, _, v = line.partition(": ")
                if k: self.event[k] = v
                continue
            e, self.event = self.event, {}
            if "id" in e: self.last = e["id"]
            if e.get("event") == "data": self.out += base64.b64decode(e["data"]); events -= 1; self.confirm()
            if e.get("event") == "end": self.ends.append(json.loads(e["data"]))
        return True
    def confirm(self):
        if int(self.last) - self.told >= 65536: self.told = int(self.last); assert call("POST", self.path, {"seen": self.told})[0] == 204
    def cut(self):
        """The connection breaks at once, and both sides know it."""
        self.sock.setsockopt(socket.SOL_SOCKET, socket.SO_LINGER, struct.pack("ii", 1, 0)); self.close()
    def vanish(self):
        """As if Wi-Fi was gone: nothing gets through any more, and nobody tells the router."""
        port = self.sock.getsockname()[1]
        subprocess.run(["nft", f"add table inet gone; add chain inet gone i {{ type filter hook input priority 0; }}; add chain inet gone o {{ type filter hook output priority 0; }}; add rule inet gone i tcp dport {port} drop; add rule inet gone o tcp sport {port} drop"], check=True)
    def close(self): self.r.close(); self.c.close(); self.sock.close()

def numbers(b, n):
    text = b.out.decode().replace("\r", "")
    got = text.split("BEGIN\n", 1)[1].split("FINISH\n", 1)[0].splitlines()
    want = [str(x) for x in range(1, n + 1)]
    if got != want:
        i = next((i for i, (g, w) in enumerate(zip(got, want)) if g != w), min(len(got), len(want)))
        sys.exit(f"{len(got)} lines, not {n}. From line {i + 1} on: {got[i:i+4]}, not {want[i:i+4]}")

done = lambda b: b"FINISH\r\n" in b.out
fill = lambda n: f"stty -echo; echo BE''GIN; seq {n}; echo FIN''ISH\n"

def drops():
    """Much output, and a connection that breaks over and over while it comes."""
    b = Browser(); assert b.connect() == 200; b.type(fill(1000000))
    while not b.read(done, events=b.times % 7 + 1) or not done(b):
        if b.times % 3 == 0: time.sleep(0.5)  # the router goes on sending in the meantime
        b.cut(); assert b.connect() == 200, "gone while it runs"
    numbers(b, 1000000); print("connections:", b.times, "bytes:", len(b.out)); assert b.times > 20 and not b.ends
    return b

def end(b):
    """The end comes once, and who has it finds the terminal closed."""
    b.type("exit\n"); b.read(lambda b: b.ends); assert b.ends == ["exit"], b.ends
    assert not b.read(lambda b: False), "something came after the end"
    b.close(); again = [b.connect(), b.connect(), b.type("x")]; print("after the end:", again); assert again == [404] * 3 and b.ends == ["exit"]

def lost():
    """The connection is gone without a word, the shell ends, and the browser comes back."""
    b = Browser(); assert b.connect() == 200; b.type(fill(1000)); b.read(done); b.vanish()
    assert b.type("echo LAST''WORDS; exit\n") == 204; time.sleep(3)
    old, had = b.sock, len(b.out); assert b.last and not b.ends
    assert b.connect() == 200, "the end was lost"
    b.read(lambda b: b.ends); numbers(b, 1000); print("after it came back:", b.out[had:], b.ends)
    assert b.out.count(b"LASTWORDS") == 1 and b.ends == ["exit"] and not b.read(lambda b: False)
    b.close(); old.close(); again = [b.connect(), b.connect()]; print("after the end:", again); assert again == [404] * 2

end(drops()); lost(); print("READER PASSED")
'''


def shells(): return vm.run("pgrep -c -u admin; true").strip()


try:
    assert lab.up() == "running"; lab.install()
    good = lab.write("good", CONF); vm.run(f"thermo apply {good} && thermo confirm"); lab.wans("wan1", "wan2", "wan3"); vm.run("/root/lab dhcp pc", timeout=60)
    vm.run(f"useradd -m -G wheel admin; echo 'admin:{PASSWORD}' | chpasswd")
    for jar in ("jar", "other"): assert call("POST", "/api/login", {"user": "admin", "password": PASSWORD}, jar)[0] == 204

    step("off, unless someone allows it")
    code, a = call("POST", "/api/terminal", {}); print(code, a); assert code == 409 and "turned off" in a["error"]
    set_to("on")
    assert call("POST", "/api/terminal", {}, "nobody")[0] == 401 and shells() == "0"

    step("a real login of the administrator, without the password again")
    i = opened()
    assert keys(i, "id -un; tty; stty size; echo $TERM $HOME; echo privateword\n") == 204
    until(i, "xterm-256color /var/home/admin")
    print(seen(i)[0]); assert "/dev/pts/" in seen(i)[0] and "30 100" in seen(i)[0] and "\nadmin\n" in seen(i)[0]
    keys(i, "sudo id -un\n"); until(i, "assword")
    keys(i, PASSWORD + "\n"); until(i, "\nroot\n")
    # The web server itself still has no rights, and runs no shell.
    print(vm.run("ps -eo user:20,ppid,pid,cgroup:60,args | grep -E 'thermo (api|terminal-run)|runuser|-bash' | grep -v grep"))
    assert vm.run("ps -o args= -u thermo-api | grep -vc 'thermo api'; true").strip() == "0"

    step("over a connection that breaks: nothing is lost, nothing comes twice, and the end comes once")
    lab.put("/root/reader.py", READER)
    print(out := vm.run(f"ip netns exec pc python3 /root/reader.py '{PASSWORD}' 2>&1; ip netns exec pc nft delete table inet gone 2>/dev/null; true", timeout=240)); assert out.strip().endswith("\nREADER PASSED"), "see above"

    step("another session cannot use it")
    assert keys(i, "x", "other") == 404 and call("GET", f"/api/terminal/{i}", jar="other")[0] == 404
    assert call("DELETE", f"/api/terminal/{i}", jar="other")[0] == 204 and keys(i, "echo sti''ll here\n") == 204
    until(i, "still here")

    step("the web server alone gets nothing")
    ask = """import json, socket, sys
s = socket.socket(socket.AF_UNIX); s.connect("/run/thermopylae/api/terminal.sock")
s.sendall(json.dumps({"user": sys.argv[1], "pass": sys.argv[2]}).encode() + b"\\n"); print(s.makefile().readline())"""
    lab.put("/root/ask.py", ask); vm.run("cp /root/ask.py /tmp/ask.py; chmod 644 /tmp/ask.py")
    me = "setpriv --reuid thermo-api --regid thermo-api --groups thermo-api python3 /tmp/ask.py"
    late = int(time.time()) + 9000
    for user, given in (("admin", ""), ("admin", PASSWORD), ("admin", f"{late}." + "A" * 43), ("root", f"{late}.AAAA"), ("-s", "x")):
        a = json.loads(vm.run(f"{me} -- '{user}' '{given}'" if user != "-s" else f"{me} '{user}' '{given}'").strip() or "{}"); print(user, a); assert a.get("code") == 401, a
    assert vm.run("setpriv --reuid nobody --clear-groups python3 /tmp/ask.py a b 2>&1 | tail -1; true").count("enied") == 1
    print(key := vm.run("stat -c '%a %U %s' /run/thermopylae/terminal.key; setpriv --reuid thermo-api --regid thermo-api --groups thermo-api cat /run/thermopylae/terminal.key 2>&1 | tail -1")); assert key.startswith("600 root 32") and "enied" in key

    step("the login gives a pass, for this administrator only, and it ends with a new password or with the rights")
    login = """import json, socket, sys
s = socket.socket(socket.AF_UNIX); s.connect("/run/thermopylae/api/auth.sock")
s.sendall(json.dumps({"op": "login", "args": {"user": "admin", "password": sys.argv[1]}}).encode() + b"\\n"); s.shutdown(1); print(s.makefile().read())"""
    lab.put("/root/login.py", login); vm.run("cp /root/login.py /tmp/login.py; chmod 644 /tmp/login.py")
    print(got := vm.run(f"{me.replace('ask', 'login')} '{PASSWORD}'")); good_pass = re.search(r'"(\d+\.[\w-]{43})"', got)[1]
    ends = lambda user, given: json.loads(vm.run(f"timeout 20 {me} '{user}' '{given}'").strip() or "{}").get("code")
    vm.run("useradd -m -G wheel second; echo 'second:other horse 2' | chpasswd")
    assert ends("admin", good_pass) != 401 and ends("second", good_pass) == 401 and ends("root", good_pass) == 401
    vm.run("gpasswd -d admin wheel"); assert ends("admin", good_pass) == 401; vm.run("gpasswd -a admin wheel"); assert ends("admin", good_pass) != 401
    vm.run("systemctl restart thermo-netd"); assert ends("admin", good_pass) != 401, "a restart of the daemon must not end it"
    vm.run("echo 'admin:battery staple 3' | chpasswd"); assert ends("admin", good_pass) == 401
    code, a = call("POST", "/api/terminal", {}, "other"); print(code, a); assert code == 422 and "log out and in again" in a["error"]
    vm.run(f"echo 'admin:{PASSWORD}' | chpasswd")
    for jar in ("jar", "other"): assert call("POST", "/api/login", {"user": "admin", "password": PASSWORD}, jar)[0] == 204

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
