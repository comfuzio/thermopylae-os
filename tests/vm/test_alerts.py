#!/usr/bin/env python3
"""Alert channels against pretend services: Discord, Telegram, a mail server and a
push service, all on 192.0.2.50 in "the internet", with a certificate the router
is told to trust. Nothing here reaches a real service.
Usage: test_alerts.py <raw dev image>"""
import copy, json, os, subprocess, sys, tempfile, time
from router_lab import CONF, Lab
from vm import step

lab = Lab(sys.argv[1], "alerts"); vm = lab.vm
PASSWORD = "correct horse 1"
FAKE = "192.0.2.50"
TOKEN = "123456:AAbbCCddEEffGGhhIIjjKKll"
# The browser's keys from the example in RFC 8291: only the push service sees them.
P256DH, AUTH = "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4", "BTBZMqHH6r4Tts7J_aSIgg"

# The pretend services. Each request is one JSON line in /root/fakes.log.
FAKES = r'''
import base64, json, socket, ssl, sys, threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
ADDR, LOG = sys.argv[1], "/root/fakes.log"
ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER); ctx.load_cert_chain("/root/fake.pem", "/root/fake.key")
lock = threading.Lock()
def log(**k):
    with lock, open(LOG, "a") as f: f.write(json.dumps(k) + "\n")

class Web(BaseHTTPRequestHandler):
    def answer(self, code, body=None):
        data = json.dumps(body).encode() if body is not None else b""
        self.send_response(code); self.send_header("Content-Type", "application/json"); self.send_header("Content-Length", str(len(data))); self.end_headers(); self.wfile.write(data)
    def do_POST(self):
        raw = self.rfile.read(int(self.headers.get("Content-Length", 0))); p = self.path
        if p.startswith("/api/webhooks/"):
            log(service="discord", path=p, body=json.loads(raw))
            return self.answer(404, {"message": "Unknown Webhook", "code": 10015}) if "bad" in p else self.answer(204)
        if p.startswith("/bot"):
            log(service="telegram", path=p, body=json.loads(raw))
            return self.answer(401, {"ok": False, "error_code": 401, "description": "Unauthorized"}) if "bad" in p else self.answer(200, {"ok": True})
        if p.startswith("/push/"):
            log(service="push", path=p, encoding=self.headers.get("Content-Encoding"), ttl=self.headers.get("TTL"), auth=self.headers.get("Authorization", ""), size=len(raw))
            return self.answer(410) if p.endswith("/gone") else self.answer(201)
        self.answer(404)
    def log_message(self, *a): pass

def smtp(conn, port, tls):
    f = conn.makefile("rb"); out = lambda s: conn.sendall((s + "\r\n").encode())
    mail = {"service": "email", "port": port, "to": [], "login": None, "encrypted": tls}
    out("220 fake ESMTP")
    while True:
        line = f.readline()
        if not line: return
        cmd = line.decode().strip(); up = cmd.upper()
        if up.startswith("EHLO"): out("250-fake\r\n250-STARTTLS\r\n250 AUTH PLAIN" if not mail["encrypted"] else "250-fake\r\n250 AUTH PLAIN")
        elif up == "STARTTLS":
            out("220 go ahead"); conn = ctx.wrap_socket(conn, server_side=True); f = conn.makefile("rb"); mail["encrypted"] = True
            out = lambda s, c=conn: c.sendall((s + "\r\n").encode())
        elif up.startswith("AUTH PLAIN"):
            parts = base64.b64decode(cmd.split()[-1]).split(b"\0"); mail["login"] = parts[1].decode()
            out("235 ok" if parts[1:] == [b"router", b"right"] else "535 5.7.8 Authentication credentials invalid")
        elif up.startswith("MAIL FROM"): mail["from"] = cmd[10:]; out("250 ok")
        elif up.startswith("RCPT TO"): mail["to"].append(cmd[8:]); out("250 ok")
        elif up == "DATA":
            out("354 go on"); data = b""
            while (l := f.readline()) and l != b".\r\n": data += l
            mail["data"] = data.decode(errors="replace"); log(**mail); out("250 queued")
        elif up == "QUIT": out("221 bye"); return
        else: out("502 what")

def listen(port, tls):
    s = socket.create_server((ADDR, port))
    while True:
        c, _ = s.accept()
        def run(c=c):
            try: smtp(ctx.wrap_socket(c, server_side=True) if tls else c, port, tls)
            except Exception as e: log(service="email", port=port, error=str(e))
            finally: c.close()
        threading.Thread(target=run, daemon=True).start()

for port, tls in ((587, False), (465, True)): threading.Thread(target=listen, args=(port, tls), daemon=True).start()
web = ThreadingHTTPServer((ADDR, 443), Web); web.socket = ctx.wrap_socket(web.socket, server_side=True); web.serve_forever()
'''


def call(method, path, body=None, timeout=45):
    data = ""
    if body is not None:
        lab.put("/root/body", json.dumps(body)); data = "-H 'Content-Type: application/json' --data-binary @/root/body"
    out = vm.run(f"ip netns exec pc curl -sk -m {timeout} -b /root/jar -c /root/jar -X {method} {data} -w '\\n%{{http_code}}' https://10.0.10.1{path}; true", timeout=timeout + 30)
    text, _, code = out.rpartition("\n")
    try: return int(code), json.loads(text)
    except ValueError: return int(code), text


def got(service, text=""):
    """What a pretend service got, as logged, optionally only entries containing text."""
    out = vm.run("cat /root/fakes.log 2>/dev/null; true")
    return [e for e in map(json.loads, filter(None, out.splitlines())) if e["service"] == service and text in json.dumps(e)]


def test(channel):
    return call("POST", "/api/alerts/test", {"channel": channel})


def channels():
    return {c["name"]: c for c in call("GET", "/api/alerts")[1]["channels"]}


try:
    step("a router, with pretend services in the internet")
    assert lab.up() == "running"; lab.install()
    with tempfile.TemporaryDirectory() as d:
        subprocess.run(["openssl", "req", "-x509", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:P-256", "-nodes", "-days", "2", "-subj", "/CN=pretend services",
                        "-addext", f"subjectAltName=IP:{FAKE}", "-addext", "basicConstraints=critical,CA:TRUE",
                        "-keyout", f"{d}/key", "-out", f"{d}/cert"], check=True, capture_output=True)
        cert, key = open(f"{d}/cert").read().strip(), open(f"{d}/key").read().strip()
    lab.put("/root/fake.pem", cert); lab.put("/root/fake.key", key); lab.put("/root/fakes.py", FAKES)
    # Only the alerts service trusts it, and only in this test. Telegram is the pretend one.
    vm.run("mkdir -p /run/lab-ca /run/systemd/system/thermo-alerts.service.d && cp /root/fake.pem /run/lab-ca/")
    lab.put("/run/systemd/system/thermo-alerts.service.d/lab.conf", f"[Service]\nEnvironment=SSL_CERT_DIR=/run/lab-ca\nEnvironment=THERMO_TELEGRAM_API=https://{FAKE}")
    vm.run("systemctl daemon-reload && systemctl restart thermo-alerts")
    vm.run(f"systemd-run -q --unit fakes ip netns exec isp python3 /root/fakes.py {FAKE}")

    every = ["wan.down", "wan.up", "vpn.down", "config.failed", "change.undone"]
    conf = copy.deepcopy(CONF)
    conf["alerts"] = {"channels": [
        {"name": "team", "type": "discord", "url": f"https://{FAKE}/api/webhooks/1/good", "events": every},
        {"name": "phone", "type": "telegram", "token": TOKEN, "chat": "-1001234", "events": ["wan.down"]},
        {"name": "mail", "type": "email", "server": FAKE, "user": "router", "password": "right", "from": "Gate <gate@example.com>", "to": ["admin@example.com"], "events": ["wan.down"]},
        {"name": "mail_tls", "type": "email", "server": FAKE, "security": "tls", "user": "router", "password": "right", "from": "gate@example.com", "to": ["a@example.com", "b@example.com"], "events": ["vpn.down"]},
        {"name": "browser", "type": "push", "events": ["wan.down"]},
    ]}
    vm.run(f"thermo apply {lab.write('alerts', conf)} && thermo confirm"); lab.wans("wan1", "wan2", "wan3")
    vm.run("/root/lab dhcp pc", timeout=60)
    vm.run(f"useradd -m -G wheel admin; echo 'admin:{PASSWORD}' | chpasswd")
    assert call("POST", "/api/login", {"user": "admin", "password": PASSWORD})[0] == 204
    shown = {c["name"]: c for c in call("GET", "/api/config")[1]["config"]["alerts"]["channels"]}; print(shown)
    assert shown["team"]["url"] == shown["phone"]["token"] == shown["mail"]["password"] == "hidden" and shown["mail"]["user"] == "router"

    step("a test to each channel")
    for name in ("team", "phone", "mail", "mail_tls"):
        code, v = test(name); print(name, code, v); assert code == 204, f"{name}: {code} {v}"
    d = got("discord", "a test message"); print(d); assert len(d) == 1 and d[0]["body"]["allowed_mentions"] == {"parse": []}
    tg = got("telegram", "a test message"); print(tg)
    assert len(tg) == 1 and tg[0]["path"] == f"/bot{TOKEN}/sendMessage" and tg[0]["body"]["chat_id"] == "-1001234"
    m = got("email", "a test message"); print(m)
    assert {(x["port"], x["encrypted"], x["login"]) for x in m} == {(587, True, "router"), (465, True, "router")}
    assert any("Subject: gate: a test message" in x["data"] and x["to"] == ["<admin@example.com>"] for x in m)

    step("browser notifications: none signed up, then one, and one that is gone")
    code, v = test("browser"); print(code, v); assert code == 422 and "no browser" in v["error"]
    code, push = call("POST", "/api/alerts/push", {"endpoint": ""}); print(push); assert code == 200 and len(push["key"]) == 87
    for path in ("one", "gone"):
        sub = {"endpoint": f"https://{FAKE}/push/{path}", "expirationTime": None, "keys": {"p256dh": P256DH, "auth": AUTH}}
        assert call("POST", "/api/alerts/subscribe", {"channel": "browser", "subscription": sub})[0] == 204
    assert call("POST", "/api/alerts/subscribe", {"channel": "team", "subscription": sub})[0] == 422, "only push channels take browsers"
    assert call("POST", "/api/alerts/push", {"endpoint": f"https://{FAKE}/push/one"})[1]["channels"] == ["browser"]
    assert channels()["browser"]["browsers"] == 2
    code, v = test("browser"); print(code, v); assert code == 204
    p = got("push"); print(p)
    assert {x["path"] for x in p} == {"/push/one", "/push/gone"}
    assert all(x["encoding"] == "aes128gcm" and x["ttl"] == "86400" and x["auth"].startswith("vapid t=") and x["auth"].endswith(", k=" + push["key"]) for x in p)
    assert channels()["browser"]["browsers"] == 1, "a browser that is gone is forgotten"
    vm.run("systemctl restart thermo-alerts"); lab.wait("the alerts service", lambda: call("GET", "/api/alerts")[0] == 200)
    assert call("POST", "/api/alerts/push", {"endpoint": ""})[1]["key"] == push["key"], "the router keeps its key"
    assert channels()["browser"]["browsers"] == 1

    step("a connection goes down: each channel gets what it chose")
    vm.run("ip -n isp addr del 198.51.100.1/24 dev w1"); lab.wans("wan2", "wan3")
    for service in ("discord", "telegram", "email"):
        lab.wait(f"wan1 down at {service}", lambda: got(service, "wan1 is down"), 60)
    lab.wait("wan1 down in the browser", lambda: len(got("push")) == 3, 60)
    assert not [x for x in got("email", "wan1") if x["port"] == 465], "mail_tls chose only VPNs"
    vm.run("ip -n isp addr add 198.51.100.1/24 dev w1"); lab.wans("wan1", "wan2", "wan3")
    time.sleep(10)
    assert len(got("telegram", "wan1")) == 1, "phone chose only wan.down"
    assert all(c["state"] == "ok" for c in channels().values()), channels()

    step("refusals say why, and secrets stay out of the log")
    bad = copy.deepcopy(conf); ch = {c["name"]: c for c in bad["alerts"]["channels"]}
    ch["team"]["url"] = f"https://{FAKE}/api/webhooks/1/bad"; ch["phone"]["token"] = "123456:badbadbadbadbadbadbadbad"; ch["mail"]["password"] = "wrong"
    vm.run(f"thermo apply {lab.write('bad', bad)} && thermo confirm")
    lab.wait("the new channels", lambda: test("team")[0] == 422)
    for name, why in (("team", "Unknown Webhook"), ("phone", "Unauthorized"), ("mail", "535")):
        code, v = test(name); print(name, code, v); assert code == 422 and why in v["error"]
    log = vm.run("journalctl -u thermo-alerts -o cat --no-pager")
    assert "AAbbCCdd" not in log and "badbadbad" not in log and "right" not in log.split(), "a secret in the log"
    print(vm.run("thermo alerts"))
    print("ALERTS TEST PASSED")
finally:
    vm.kill()
