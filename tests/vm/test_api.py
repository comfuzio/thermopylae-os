#!/usr/bin/env python3
"""The HTTPS API as a PC in the network uses it, and how little its process may do.
Usage: test_api.py <raw dev image>"""
import copy, json, re, sys, time
from router_lab import CONF, Lab
from vm import step

lab = Lab(sys.argv[1], "api"); vm = lab.vm
PASSWORD = "correct horse 1"


def call(method, path, body=None, ns="pc", host="10.0.10.1", timeout=20, jar="jar"):
    """One request over a new connection. Returns (status, answer); status 0 means no connection."""
    data = ""
    if body is not None:
        lab.put("/root/body", json.dumps(body)); data = "-H 'Content-Type: application/json' --data-binary @/root/body"
    out = vm.run(f"ip netns exec {ns} curl -sk -m {timeout} -b /root/{jar} -c /root/{jar} -X {method} {data} -w '\\n%{{http_code}}' https://{host}{path}; true", timeout=timeout + 30)
    text, _, code = out.rpartition("\n")
    try: return int(code), json.loads(text)
    except ValueError: return int(code), text


def login(user="admin", password=PASSWORD, **k): return call("POST", "/api/login", {"user": user, "password": password}, **k)[0]


def ok(method, path, body=None, **k):
    code, v = call(method, path, body, **k); assert code in (200, 204), f"{method} {path}: {code} {v}"
    return v


try:
    step("a new router: the service runs, but no network can reach it")
    assert lab.up() == "running"; lab.install()
    print(vm.run("thermo health && echo healthy; systemctl show thermo-api -p MemoryCurrent -p User"))

    step("who can reach it, and log in")
    good = lab.write("good", CONF); vm.run(f"thermo apply {good} && thermo confirm"); lab.wans("wan1", "wan2", "wan3")
    vm.run("/root/lab dhcp pc", timeout=60); vm.run("/root/lab dhcp iot", timeout=60)
    vm.run(f"useradd -m -G wheel admin; useradd -m guest; echo 'admin:{PASSWORD}' | chpasswd; echo 'guest:{PASSWORD}' | chpasswd; echo 'root:{PASSWORD}' | chpasswd")
    assert call("GET", "/api/status")[0] == 401
    assert call("GET", "/api/status", ns="iot", host="10.0.20.1", timeout=4)[0] == 0, "IoT may not manage the router"
    assert call("GET", "/api/status", ns="iot", timeout=4)[0] == 0
    assert call("GET", "/api/status", ns="isp", host="198.51.100.2", timeout=4)[0] == 0, "open to the internet"
    assert login(password="wrong") == 401 and login("guest") == 401 and login("root") == 401 and login("nobody-here") == 401
    assert login() == 204
    print(vm.run("journalctl -u thermo-api -u 'thermo-auth@*' -o cat --no-pager | tail -8")); print(vm.run("ls -l /root/jar | wc -l"))
    cert = "ip netns exec pc curl -skv https://10.0.10.1/ 2>&1 | grep -iE 'subject:|expire'"
    first = vm.run(cert); print(first)

    step("status, devices, lists")
    s = ok("GET", "/api/status"); print(s); assert s["gen"] == 1 and s["mode"] == "normal" and s["pending"] is None and len(s["wans"]) == 3
    c = ok("GET", "/api/clients"); print(c)
    pc, iot = [x for x in c if x["network"] == "lan"], [x for x in c if x["network"] == "iot"]
    assert pc[0].get("you") and not iot[0].get("you")
    assert pc[0]["port"] == "lan1" and iot[0]["port"] == "trunk1" and pc[0]["mac"]
    assert {x["name"]: x["ranges"] for x in ok("GET", "/api/lists")}["cloudflare"] > 5

    step("the web interface")
    page = call("GET", "/settings/networks")[1]; files = re.findall(r'(?:src|href)="(/[^"]+)"', page); print(files)
    kinds = {"svg": "image/svg+xml", "js": "text/javascript", "css": "text/css"}; assert {f.rpartition(".")[2] for f in files} == set(kinds)
    for f in files:
        kind = kinds[f.rpartition(".")[2]]
        head = vm.run(f"ip netns exec pc curl -sk -D- -o /root/file https://10.0.10.1{f}; wc -c < /root/file"); assert " 200" in head and kind in head, head
        print(f, head.splitlines()[-1], "bytes"); assert f == "/icon.svg" or "immutable" in head
    assert "HTTP/1.1" in vm.run("ip netns exec pc curl -skI https://10.0.10.1/")

    step("change something, keep it")
    g = ok("GET", "/api/config"); conf = g["config"]; conf["hostname"] = "renamed"
    code, v = call("POST", "/api/config/check", {"config": {**conf, "wans": []}}); print(code, v); assert code == 422
    bad = copy.deepcopy(conf); bad["networks"][0]["vlan"] = 9999; bad["rules"][0]["via"] = "nowhere"
    code, v = call("POST", "/api/config", {"base": 1, "config": bad}); print(code, v); assert code == 422 and "\n" in v["error"]
    a = ok("POST", "/api/config", {"base": g["gen"], "config": conf, "seconds": 40}); print(a)
    s = ok("GET", "/api/status"); assert s["pending"] == {"from": 1, "to": a["gen"]} and 20 < s["left"] <= 40 and "nonce" not in json.dumps(s)
    assert "Connection: close" in vm.run("ip netns exec pc curl -sk -D- -o /dev/null -b /root/jar https://10.0.10.1/api/status"), "an old connection would hide that new ones fail"
    assert call("POST", "/api/config", {"base": a["gen"], "config": conf})[0] == 409
    assert ok("POST", "/api/config", {"base": g["gen"], "config": conf, "nonce": a["nonce"]})["gen"] == a["gen"], "a repeated request"
    assert call("POST", "/api/config/confirm", {"nonce": ""})[0] == 422 and call("POST", "/api/config/confirm", {"nonce": "x" * 20})[0] == 422
    assert ok("POST", "/api/config/confirm", {"nonce": a["nonce"]}) == {"gen": a["gen"]}
    code, v = call("POST", "/api/config", {"base": 1, "config": conf}); print(code, v); assert code == 409, "someone else's change was overwritten"

    step("undo on request")
    b = ok("POST", "/api/config", {"base": a["gen"], "config": CONF})
    code, v = call("POST", "/api/restart"); print(code, v); assert code == 409, "a restart would undo the change"
    ok("POST", "/api/config/rollback")
    image = vm.run("sed -n 's/^IMAGE_VERSION=//p' /etc/os-release").splitlines()[-1].strip('"'); assert image, "the image does not say its version"
    u = ok("GET", "/api/update"); print(u); assert u["supported"] and u["version"] == image and not u["install"]["busy"]
    assert call("POST", "/api/update/install")[0] == 409, "there is nothing to install"
    assert ok("GET", "/api/status")["gen"] == a["gen"]

    step("a change that cuts off its author is undone")
    away = copy.deepcopy(CONF); away["networks"][0]["address"] = "10.0.99.1/24"
    if "dhcp" in away["networks"][0]: del away["networks"][0]["dhcp"]
    code, v = call("POST", "/api/config", {"base": a["gen"], "config": away, "seconds": 30, "nonce": "chosen-by-the-browser"}, timeout=12); print("answer:", code, v)
    assert lab.status()["pending"]["nonce"] == "chosen-by-the-browser", "the author would not know the nonce"
    assert call("GET", "/api/status", timeout=3)[0] == 0; t = time.time()
    lab.wait("the way back", lambda: call("GET", "/api/status", timeout=3)[0] == 200, 60); print(f"back after {time.time()-t:.0f} s, still logged in")
    # The network is back a moment before the undo is complete and in the history.
    lab.wait("the history", lambda: ok("GET", "/api/history")[0].get("reason") == "not confirmed in time", 15)
    h = ok("GET", "/api/history"); print(h[:2]); assert h[0]["result"] == "reverted" and h[0]["from"] == a["gen"]

    step("keys: never shown, and found again when going back")
    parsed = ok("POST", "/api/vpn/parse", {"name": "sweden", "text": vm.run("cat /root/provider.conf")}); print(parsed["notes"])
    assert "path" not in parsed["vpn"]
    g = ok("GET", "/api/config"); conf = g["config"]; conf["vpns"] = [{**parsed["vpn"], "path": 9}]
    a = ok("POST", "/api/config", {"base": g["gen"], "config": conf}); ok("POST", "/api/config/confirm", {"nonce": a["nonce"]})
    key = vm.run("sed -n 's/^PrivateKey = //p' /root/provider.conf"); psk = vm.run("sed -n 's/^PresharedKey = //p' /root/provider.conf")
    shown = ok("GET", "/api/config"); assert key not in json.dumps(shown) and psk not in json.dumps(shown)
    n = ok("POST", "/api/config", {"base": a["gen"], "config": {**conf, "vpns": []}}); ok("POST", "/api/config/confirm", {"nonce": n["nonce"]})
    old = ok("GET", f"/api/config/{a['gen']}"); assert old["config"]["vpns"][0]["private_key"] == "hidden"
    n = ok("POST", "/api/config", {"base": n["gen"], "config": old["config"]}); ok("POST", "/api/config/confirm", {"nonce": n["nonce"]})
    assert key in vm.run("thermo show -secrets"); assert call("GET", "/api/config/9999")[0] == 404

    step("a settings file, with the secrets, encrypted")
    assert call("POST", "/api/settings/export", {"password": "short"})[0] == 400
    vm.run("ip netns exec pc curl -sk -b /root/jar -H 'Content-Type: application/json' -d '{\"password\":\"correct-horse-42\"}' -o /root/web.json https://10.0.10.1/api/settings/export")
    f = vm.run("cat /root/web.json"); h = json.loads(f); print({k: h[k] for k in ("kind", "router", "gen", "system", "iterations")})
    assert key not in f and psk not in f and h["kind"] == "thermopylae-os settings" and h["cipher"] == "aes-256-gcm"
    assert call("POST", "/api/settings/open", {"file": f, "password": "wrong-horse-42"})[0] == 403
    o = ok("POST", "/api/settings/open", {"file": f, "password": "correct-horse-42"}); assert o["config"]["vpns"][0]["private_key"] == key
    assert vm.run("printf 'cli-password-1\\ncli-password-1\\n' | thermo export /root/cli.json >/dev/null; stat -c %a /root/cli.json") == "600"
    before = vm.run("thermo show -secrets")
    n = ok("POST", "/api/config", {"base": n["gen"], "config": {**conf, "vpns": [], "hostname": "elsewhere"}}); ok("POST", "/api/config/confirm", {"nonce": n["nonce"]})
    assert "wrong" in vm.run("printf 'cli-password-2\\n' | thermo import /root/cli.json 2>&1", check=False)[1]
    print(vm.run("printf 'cli-password-1\\n' | thermo import /root/cli.json && thermo confirm"))
    assert vm.run("thermo show -secrets") == before, "the same settings, secrets too"

    step("the live stream")
    vm.run("(ip netns exec pc curl -skN -m 45 -b /root/jar https://10.0.10.1/api/events > /root/stream 2>/dev/null &); sleep 4; ip -n isp link set w2 down")
    lab.wans("wan1", "wan3"); vm.run("/root/lab from pc >/dev/null; sleep 4; ip -n isp link set w2 up"); lab.wans("wan1", "wan2", "wan3"); time.sleep(3)
    kinds, last = {}, None
    for line in vm.run("cat /root/stream").splitlines():
        if line.startswith("event: "): last = line[7:]
        elif line.startswith("data: "): kinds.setdefault(last, []).append(json.loads(line[6:]))
    print({k: len(v) for k, v in kinds.items()}); print([e["text"] for e in kinds["event"]][-4:])
    print("busiest second:", {p: max(t[p]["rx_bps"] for t in kinds["traffic"]) for p in kinds["traffic"][0]})
    assert any(not w["up"] for s in kinds["status"] for w in s["wans"]) and len(kinds["traffic"]) > 10
    assert any(t["lan1"]["rx_bps"] > 1000 for t in kinds["traffic"]) and "sweden" in kinds["traffic"][0]
    assert "Internet connection wan2 is down" in [e["text"] for e in kinds["event"]]

    step("what the process may do")
    me = "setpriv --reuid thermo-api --regid thermo-api --groups thermo-api,kea"
    for f in ("/run/thermopylae/netd.sock", "/run/thermopylae/guard.sock"):
        assert "denied" in vm.run(f"{me} python3 -c 'import socket; socket.socket(socket.AF_UNIX).connect(\"{f}\")' 2>&1 | tail -1; true"), f
    assert vm.run(f"{me} python3 -c 'import socket; socket.socket(socket.AF_UNIX).connect(\"/run/thermopylae/api/netd.sock\"); print(\"open\")'") == "open"
    for f in ("/etc/shadow", "/var/lib/thermopylae/gen"): assert vm.run(f"{me} ls {f}/ {f} >/dev/null 2>&1 && {me} cat {f}", check=False)[0] != 0, f
    print(vm.run("grep -E '^(Uid|CapEff|NoNewPrivs)' /proc/$(systemctl show -P MainPID thermo-api)/status; systemd-analyze security thermo-api --no-pager | tail -1"))
    print("memory:", int(vm.run("systemctl show -P MemoryCurrent thermo-api")) // 2**20, "MiB")

    step("too many wrong passwords")
    codes = [login(password=f"wrong{i}", jar="other") for i in range(6)]; print(codes); assert codes == [401] * 5 + [429]
    assert ok("GET", "/api/status")["mode"] == "normal", "open sessions must not suffer"

    step("every daemon crashes")
    vm.run("systemctl kill -s KILL thermo-netd thermo-guard"); lab.wait("the daemons", lambda: call("GET", "/api/status")[0] == 200)
    vm.run("systemctl kill -s KILL thermo-api"); lab.wait("the API", lambda: call("GET", "/api/status")[0] == 401)

    step("an update from a version without this user")
    vm.run("sed -i /^thermo-api:/d /etc/passwd /etc/group /etc/shadow /etc/gshadow; ! id thermo-api 2>/dev/null; sync"); vm.kill()
    assert lab.up() == "running", vm.run("systemctl --failed --no-pager; journalctl -b -p warning --no-pager | tail -30")
    vm.run("id thermo-api; /root/lab dhcp pc", timeout=60); time.sleep(11)
    assert login() == 204 and vm.run(cert) == first, "a new certificate means a new browser warning"
    print("API TEST PASSED")
finally:
    vm.kill()
