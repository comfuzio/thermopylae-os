#!/usr/bin/env python3
"""Dynamic DNS against a pretend service on 192.0.2.50 in "the internet": the first
address, another connection, a refusal, and no message that nobody needs. Nothing
here reaches a real service. Usage: test_dyndns.py <raw dev image>"""
import copy, json, subprocess, sys, tempfile, time
from router_lab import CONF, Lab
from vm import step

lab = Lab(sys.argv[1], "dyndns"); vm = lab.vm
PASSWORD = "correct horse 1"
FAKE = "192.0.2.50"
SERVICE = r'''
import base64, json, os, ssl, sys
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import parse_qs, urlparse
class Web(BaseHTTPRequestHandler):
    def do_GET(self):
        q = {k: v[0] for k, v in parse_qs(urlparse(self.path).query).items()}
        ok = self.headers.get("Authorization") == "Basic " + base64.b64encode(b"anna:right").decode()
        with open("/root/names.log", "a") as f: f.write(json.dumps({**q, "ok": ok, "agent": self.headers.get("User-Agent"), "from": self.client_address[0]}) + "\n")
        data = (b"good " + q["ip"].encode()) if ok else b"badauth"
        self.send_response(200 if ok else 401); self.send_header("Content-Length", str(len(data))); self.end_headers(); self.wfile.write(data)
    def log_message(self, *a): pass
web = ThreadingHTTPServer((sys.argv[1], 443), Web); ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER); ctx.load_cert_chain("/root/fake.pem", "/root/fake.key")
web.socket = ctx.wrap_socket(web.socket, server_side=True); web.serve_forever()
'''


def call(method, path, body=None):
    data = ""
    if body is not None:
        lab.put("/root/body", json.dumps(body)); data = "-H 'Content-Type: application/json' --data-binary @/root/body"
    out = vm.run(f"ip netns exec pc curl -sk -m 30 -b /root/jar -c /root/jar -X {method} {data} -w '\\n%{{http_code}}' https://10.0.10.1{path}; true", timeout=60)
    text, _, code = out.rpartition("\n")
    return int(code), json.loads(text) if text.strip() else None


def got():
    return [json.loads(x) for x in vm.run("cat /root/names.log 2>/dev/null; true").splitlines()]


def names(): return {n["host"]: n for n in call("GET", "/api/dyndns")[1]}


def address(port): return next(w["address"].split("/")[0] for w in lab.status()["wans"] if w["name"] == port)


def use(password):
    conf = copy.deepcopy(CONF)
    conf["dyndns"] = [{"host": "home.example.eu", "provider": "custom", "url": f"https://{FAKE}/update?key=SECRETKEY&host={{host}}&ip={{ip}}", "user": "anna", "password": password}]
    vm.run(f"thermo apply {lab.write('names', conf)} && thermo confirm")


try:
    step("a router, with a pretend service in the internet")
    assert lab.up() == "running"; lab.install()
    with tempfile.TemporaryDirectory() as d:
        subprocess.run(["openssl", "req", "-x509", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:P-256", "-nodes", "-days", "2", "-subj", "/CN=pretend",
                        "-addext", f"subjectAltName=IP:{FAKE}", "-addext", "basicConstraints=critical,CA:TRUE", "-keyout", f"{d}/key", "-out", f"{d}/cert"], check=True, capture_output=True)
        lab.put("/root/fake.pem", open(f"{d}/cert").read().strip()); lab.put("/root/fake.key", open(f"{d}/key").read().strip())
    lab.put("/root/names.py", SERVICE)
    vm.run("mkdir -p /run/lab-ca /run/systemd/system/thermo-alerts.service.d && cp /root/fake.pem /run/lab-ca/")
    lab.put("/run/systemd/system/thermo-alerts.service.d/lab.conf", "[Service]\nEnvironment=SSL_CERT_DIR=/run/lab-ca")
    vm.run("systemctl daemon-reload && systemctl restart thermo-alerts")
    vm.run(f"systemd-run -q --unit names ip netns exec isp python3 /root/names.py {FAKE}")

    step("a wrong password: asked once, told once, and then quiet")
    use("wrong"); lab.wans("wan1", "wan2", "wan3"); vm.run("/root/lab dhcp pc", timeout=60)
    vm.run(f"useradd -m -G wheel admin; echo 'admin:{PASSWORD}' | chpasswd")
    assert call("POST", "/api/login", {"user": "admin", "password": PASSWORD})[0] == 204
    lab.wait("the refusal", lambda: names()["home.example.eu"]["state"] == "refused", 60); print(names())
    time.sleep(25); g = got(); print(g); assert len(g) == 1 and not g[0]["ok"] and g[0]["agent"].startswith("thermopylae-os Router/")
    told = [a for a in call("GET", "/api/alerts")[1]["alerts"] if a["kind"] == "dyndns.stuck"]; print(told); assert len(told) == 1
    shown = call("GET", "/api/config")[1]["config"]["dyndns"][0]; print(shown); assert shown["password"] == shown["url"] == "hidden"

    step("the right one: the address of the first connection, once, also over a restart")
    use("right"); lab.wait("the update", lambda: names()["home.example.eu"]["state"] == "ok", 90)
    one = address("wan1"); g = got(); print(g); assert len(g) == 2 and g[1]["ok"] and g[1]["ip"] == one and g[1]["host"] == "home.example.eu"
    vm.run("systemctl restart thermo-alerts"); lab.wait("the service", lambda: names()["home.example.eu"]["state"] == "ok"); time.sleep(12)
    assert len(got()) == 2, "it told the service the same address again"

    step("the connection fails: the name moves to the next one, and back")
    vm.run("ip -n isp addr del 198.51.100.1/24 dev w1"); lab.wans("wan2", "wan3")
    two = address("wan2"); lab.wait("the other address", lambda: got()[-1]["ip"] == two, 100); print(got()[-1]); assert two != one and len(got()) == 3
    vm.run("ip -n isp addr add 198.51.100.1/24 dev w1"); lab.wans("wan1", "wan2", "wan3")
    lab.wait("the first address again", lambda: got()[-1]["ip"] == one, 130); assert len(got()) == 4

    step("on request, for a WireGuard device, and without a trace of the key")
    assert call("POST", "/api/dyndns/update", {"host": "other.example.eu"})[0] == 422
    assert call("POST", "/api/dyndns/update", {"host": "home.example.eu"})[0] == 204
    lab.wait("one more", lambda: len(got()) == 5, 90)
    log = vm.run("journalctl -b -o cat --no-pager -u thermo-alerts -u thermo-netd -u thermo-api"); assert "SECRETKEY" not in log and "panic" not in log, log[-2000:]
    f = vm.run("stat -c '%a' /var/lib/thermopylae-alerts/dyndns.json; cat /var/lib/thermopylae-alerts/dyndns.json"); print(f); assert f.startswith("600") and "SECRETKEY" not in f and "right" not in f
    print("DYNDNS TEST PASSED")
finally:
    vm.kill()
