#!/usr/bin/env python3
"""The link to the cloud, with a pretend cloud that also tries what ours never would.
Usage: test_cloud.py <out dir>   Needs the dev builds 0.1.0 and 0.1.1.
CLOUD_DRIVER=FILE takes the class Cloud from there instead, to test with a real server."""
import base64, hashlib, http.server, importlib.util, json, os, shutil, subprocess, sys, tempfile, threading, time
from vm import ARCH, VM, clone, online, step, wait_wan

out, root = sys.argv[1], "/work/vm/cloud-updates"
arch = {"x86_64": "x86-64", "aarch64": "arm64"}[ARCH]
URL = "http://10.0.2.2:8480"


class Cloud:
    """One account, one router at a time."""
    def __init__(self):
        self.codes, self.key, self.gone, self.view, self.boots, self.n = set(), None, set(), None, [], 0
        self.news = threading.Condition(); self.start()

    def start(self):
        cloud = self
        class Handler(http.server.BaseHTTPRequestHandler):
            protocol_version = "HTTP/1.1"
            def log_message(self, *a): pass
            def do_POST(self):
                body = self.rfile.read(int(self.headers["Content-Length"]))
                self.close_connection = not cloud.running
                if not cloud.running: return  # an old connection does not outlive the server
                code, answer = cloud.answer(self.path, self.headers, body)
                b = json.dumps(answer).encode()
                try:
                    self.send_response(code); self.send_header("Content-Length", str(len(b))); self.end_headers(); self.wfile.write(b)
                except OSError: pass  # the router asks something newer meanwhile
        self.running = True
        self.httpd = http.server.ThreadingHTTPServer(("127.0.0.1", 8480), Handler); self.httpd.daemon_threads = True
        threading.Thread(target=self.httpd.serve_forever, daemon=True).start()

    def stop(self):
        with self.news: self.running = False; self.news.notify_all()
        self.httpd.shutdown(); self.httpd.server_close()

    def answer(self, path, h, body):
        key = h["Thermo-Key"]
        assert signature_ok(key, h["Thermo-Signature"], f"thermopylae-cloud 1\n{URL}\n{path}\n{h['Thermo-Time']}\n{hashlib.sha256(body).hexdigest()}".encode())
        assert abs(time.time() - int(h["Thermo-Time"])) < 300
        q = json.loads(body)
        with self.news:
            self.n += 1; mine = self.n; self.news.notify_all()  # ends the request before
            if path == "/v1/link":
                if q["code"] not in self.codes: return 422, {"error": "this code is not valid"}
                self.codes.clear(); self.key, self.view, self.boots = key, {"report": q["report"], "copied": False, "task": None, "name": "Anna"}, []
                return 200, {"account": "Anna"}
            if key in self.gone: return (204 if path == "/v1/unlink" else 410), {"error": "removed"}
            if key != self.key: return 404, {"error": "not known here"}
            if path == "/v1/unlink":
                self.gone.add(key); self.key = self.view = None; return 204, {}
            v = self.view; v["report"] = r = q["report"]; v["last"] = body.decode()
            if q["boot"] not in self.boots: self.boots.append(q["boot"])
            elif q["boot"] != self.boots[-1]: v["copied"] = True
            if v["copied"]: return 200, {"account": "Anna", "copied": True}
            def task():  # what is still to be done
                t = v["task"]
                if t and t["state"] in ("waiting", "working"):
                    o = q.get("order") or {}
                    if r["version"] == t["version"]: t["state"] = "done"
                    elif r.get("failed") == t["version"]: t["state"] = "failed"
                    elif o.get("id") == t["id"]: t["state"], t["error"] = {"working": "working", "refused": "failed"}[o["state"]], o.get("error", "")
                return t if t and t["state"] in ("waiting", "working") else None
            end = time.time() + 300
            while True:
                t = task()
                new = t and (q.get("order") or {}).get("id") != t["id"]
                if new or not q["wait"] or mine != self.n or not self.running or time.time() > end: break
                self.news.wait(5)
            if key in self.gone: return 410, {"error": "removed"}
            return 200, {"account": "Anna", **({"order": {"id": t["id"], "version": t["version"]}} if t else {})}

    # What the test asks for.
    def code(self):
        self.codes.add("K7QM-4XT-P9D"); return "K7QM-4XT-P9D"

    def router(self): return self.view

    def order(self, version):
        """Without any of the checks of a real cloud: this one is hostile."""
        with self.news:
            self.view["task"] = {"id": os.urandom(8).hex(), "version": version, "state": "waiting", "error": ""}; self.news.notify_all()

    def remove(self):
        with self.news: self.gone.add(self.key); self.key = self.view = None; self.n += 1; self.news.notify_all()


def signature_ok(key, sig, text):
    with tempfile.TemporaryDirectory() as d:
        for name, b in (("key", bytes.fromhex("302a300506032b6570032100") + base64.b64decode(key)), ("sig", base64.b64decode(sig)), ("text", text)):
            with open(f"{d}/{name}", "wb") as f: f.write(b)
        return subprocess.run(["openssl", "pkeyutl", "-verify", "-pubin", "-inkey", f"{d}/key", "-keyform", "DER", "-rawin", "-in", f"{d}/text", "-sigfile", f"{d}/sig"], capture_output=True).returncode == 0


if os.environ.get("CLOUD_DRIVER"):
    spec = importlib.util.spec_from_file_location("driver", os.environ["CLOUD_DRIVER"]); driver = importlib.util.module_from_spec(spec); spec.loader.exec_module(driver)
    Cloud = driver.Cloud


def wait(what, test, seconds=60):
    end = time.time() + seconds
    while not test():
        assert time.time() < end, f"not in time: {what}: {cloud.router()}\n{vm.run('thermo cloud; journalctl -u thermo-cloud -u thermo-netd -n 40 --no-pager -o cat', check=False)[1]}"
        time.sleep(0.5)


def refusal(version):
    """What the router says to an order that it does not follow."""
    cloud.order(version)
    said = lambda: [l for l in vm.run("journalctl -u thermo-netd -b --no-pager -o cat").splitlines() if l.startswith(f"update to {version} for the cloud: ")]
    wait(f"an answer about {version}", lambda: cloud.router()["task"]["state"] not in ("waiting", "working"))
    print(said()[-1]); return said()[-1]


shutil.rmtree(root, ignore_errors=True); os.makedirs(root)
cloud = Cloud()
log = open("/work/vm/cloud-caddy.log", "w")
caddy = subprocess.Popen(["caddy", "run", "--config", "server/updates/Caddyfile", "--adapter", "caddyfile"], stdout=log, stderr=log,
                         env={**os.environ, "UPDATES_SITE": "http://:8000", "UPDATES_ROOT": root, "XDG_DATA_HOME": "/work/vm/caddy", "XDG_CONFIG_HOME": "/work/vm/caddy"})
publish = lambda version: subprocess.run(["bash", "server/updates/publish", f"{out}/{version}-dev/update", root, "stable", arch], check=True, stdout=subprocess.DEVNULL)
publish("0.1.0")
vm = VM(clone(f"{out}/0.1.0-dev/thermopylae-os_0.1.0.raw", "/work/vm/cloud.qcow2"), "cloud").start(); twin = None
report = lambda: cloud.router()["report"]
ncat = lambda user, sock, op: vm.run(f"echo '{{\"op\":\"{op}\"}}' | timeout 5 runuser -u {user} -- ncat -U {sock}", check=False)

try:
    vm.login(); assert vm.wait_booted() == "running", vm.run("systemctl --failed"); online(vm)
    step("without a link, nobody is told anything")
    txt = vm.run("thermo cloud"); print(txt); assert "not linked" in txt and "updates come either way" in txt
    assert all(x in txt for x in ("(wan1)", "port, VLAN", "priority", "since when", "No addresses or logins")), "the owner must know what the cloud gets"
    assert vm.run("cat /usr/share/thermopylae/cloud-url") == URL
    rc, txt = vm.run("thermo cloud link AAAA-AAA-AAA", check=False); print(txt); assert rc != 0 and "this code is not valid" in txt and cloud.router() is None

    step("link it, and see exactly what is sent")
    txt = vm.run(f"thermo cloud link {cloud.code().lower() if os.environ.get('CLOUD_DRIVER') else cloud.code()}"); print(txt)
    wait("the first report", lambda: cloud.router() and report()["wans"] == [{"name": "wan1", "up": True}])
    r = report(); print(r)
    # Whatever is added here is also told in thermo cloud and docs/cloud.md.
    assert sorted(r) == ["allowed", "arch", "lines", "name", "uptime", "version", "wans"] and r["version"] == "0.1.0" and r["allowed"] is True
    assert [sorted(x) for x in r["lines"]] == [["mode", "name", "pbit", "port", "role", "state", "up_since", "vlan_id"]], r["lines"]
    sent = vm.run("thermo cloud | tail -1"); print(sent); assert json.loads(sent)["report"]["name"] == r["name"]
    if cloud.router().get("last"):
        wait("the message as shown", lambda: vm.run("thermo cloud | tail -1") == cloud.router()["last"])

    step("the service that talks to the cloud can do nothing else")
    p = vm.run("systemctl show -P MainPID thermo-cloud"); s = vm.run(f"cat /proc/{p}/status")
    assert vm.run(f"stat -c %U /proc/{p}") == "thermo-cloud" and "CapEff:\t0000000000000000" in s and "CapBnd:\t0000000000000000" in s, s
    txt = vm.run(f"ss -Htulnp | grep -c 'pid={p},' || true"); assert txt == "0", "it listens on a port"
    for sock in ("netd.sock", "guard.sock", "api/netd.sock", "api/guard.sock", "api/auth.sock", "view/netd.sock"):
        rc, txt = ncat("thermo-cloud", f"/run/thermopylae/{sock}", "status"); assert "ermission denied" in txt and "data" not in txt, (sock, txt)
    for op in ("status", "config", "update-install", "restart", "cloud-updates", "prepare"):
        rc, txt = ncat("thermo-cloud", "/run/thermopylae/cloud/netd.sock", op); assert "unknown operation" in txt, txt
    assert '"linked":true' in ncat("thermo-api", "/run/thermopylae/api/cloud.sock", "status")[1], "the web interface cannot ask"
    assert vm.run("stat -c '%U %a' /var/lib/thermopylae-cloud/link.json /var/lib/thermopylae-cloud").splitlines() == ["thermo-cloud 600", "thermo-cloud 700"]

    step("the cloud hears at once what changes, and undoing a change does not unlink")
    vm.run("sed 's/\"version\":1,/\"version\":1,\"hostname\":\"other\",/' /root/c.json > /root/o.json; thermo apply -t 120 /root/o.json")
    wait("the new name", lambda: report()["name"] == "other", 30)
    vm.run("thermo rollback"); wait("the old name", lambda: report()["name"] == r["name"], 40)
    assert "is linked to the account Anna" in vm.run("thermo cloud")

    step("the owner's switch, and orders that make no sense")
    vm.run("thermo cloud updates off"); wait("the cloud to see it", lambda: report()["allowed"] is False, 30)
    assert "does not allow" in refusal("0.1.1")
    vm.run("thermo cloud updates on"); wait("the cloud to see it", lambda: report()["allowed"] is True, 30)
    assert "already runs" in refusal("0.0.9")
    assert "does not offer version 9.9.9" in refusal("9.9.9")
    assert vm.run("ls /boot/EFI/Linux") == "thermopylae-os_0.1.0.efi" and "nothing" == vm.run("test -e /run/nologin && echo restarting || echo nothing")

    step("an update, started by the cloud")
    publish("0.1.1"); cloud.order("0.1.1")
    wait("the router to work on it", lambda: cloud.router()["task"]["state"] == "working")
    vm.login(400); assert vm.wait_booted() == "running", vm.run("systemctl --failed")
    assert vm.run(". /etc/os-release; echo $IMAGE_VERSION") == "0.1.1"
    wait("the good news", lambda: cloud.router()["task"]["state"] == "done", 90)
    assert report()["version"] == "0.1.1" and not cloud.router()["copied"]
    assert "once a day" in refusal("9.9.9"), "the cloud could restart us all day"

    step("the cloud is down: routing does not notice, and the link comes back")
    wait_wan(vm); cloud.stop()
    wait("a note of it", lambda: "cannot be reached" in vm.run("thermo cloud"))
    wait_wan(vm); assert "wan1" in vm.run("thermo status"); vm.run("systemctl is-active thermo-netd thermo-api")
    cloud.start(); wait("it to be back", lambda: "cannot be reached" not in vm.run("thermo cloud"), 120)

    step("a copied virtual machine is noticed")
    vm.p.sendline(b"poweroff"); vm.p.expect(__import__("pexpect").EOF, timeout=120)
    for f in ("", ".vars"): shutil.copy(f"/work/vm/cloud.qcow2{f}", f"/work/vm/cloud-twin.qcow2{f}")
    twin = VM("/work/vm/cloud-twin.qcow2", "cloud-twin")
    for m in (vm, twin): m.spawn(); m.firmware(); m.login(); m.wait_booted()
    vm.run("systemctl restart thermo-cloud")  # ours speaks again, after the twin
    wait("the cloud to notice", lambda: cloud.router()["copied"], 90)
    both = lambda text: all(text in m.run("thermo cloud") for m in (vm, twin))
    twin.run("systemctl restart thermo-cloud"); wait("both to say so", lambda: both("Two routers use this link"), 90)

    step("removed in the cloud: the routers forget the link, and say why")
    cloud.remove()
    for m in (vm, twin): m.run("systemctl restart thermo-cloud")
    wait("both to forget it", lambda: both("was removed from its account"), 60)
    for m in (vm, twin): m.run("test ! -e /var/lib/thermopylae-cloud/link.json && thermo status | grep -q wan1")

    step("link one again, and unlink it on the router")
    vm.run(f"thermo cloud link -no-updates {cloud.code()}"); wait("the cloud to know", lambda: cloud.router() and report()["allowed"] is False)
    assert not cloud.router()["copied"]
    txt = vm.run("thermo cloud unlink"); print(txt); assert "not linked any more" in txt and "could not be told" not in txt and cloud.router() is None
    vm.run(f"thermo cloud link {cloud.code()}"); cloud.stop()
    txt = vm.run("thermo cloud unlink"); print(txt); assert "could not be told" in txt and "not linked" in vm.run("thermo cloud")
    print("without a link, the service ends by itself")
    end = time.time() + 120
    while vm.run("systemctl is-active thermo-cloud", check=False)[1] != "inactive": assert time.time() < end; time.sleep(5)
    assert vm.run("systemctl is-system-running") == "running" and "not linked" in vm.run("thermo cloud")
    print("CLOUD TEST PASSED")
finally:
    vm.kill(); caddy.terminate()
    if twin: twin.kill()
