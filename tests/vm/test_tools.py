#!/usr/bin/env python3
"""The tools that find faults, as a browser uses them, against real networks, firewall rules and VLANs.
Usage: test_tools.py <raw dev image>"""
import copy, json, re, sys, time
from router_lab import CONF, Lab
from vm import step

lab = Lab(sys.argv[1], "tools"); vm = lab.vm
PASSWORD = "correct horse 1"
conf = copy.deepcopy(CONF)
conf["firewall"] = [
    {"from": "lan", "to": "iot", "protocol": "tcp", "ports": ["8080"], "action": "accept"},
    {"from": "lan", "to": "iot", "protocol": "tcp", "ports": ["22"], "action": "drop"},
]
FRAME = """
import socket, sys
s = socket.socket(socket.AF_PACKET, socket.SOCK_RAW); s.bind((sys.argv[1], 0))
t = lambda k, v: (k << 9 | len(v)).to_bytes(2, "big") + v
mac = bytes.fromhex("02aabbccdd01")
s.send(bytes.fromhex("0180c200000e") + mac + b"\\x88\\xcc" + t(1, b"\\x04" + mac) + t(2, b"\\x05port 7") + t(3, b"\\0\\x78") + t(5, b"switch-1\\x1b[31m") + t(6, b"A switch") + t(0, b""))
v = b"\\x02\\xb4\\0\\0" + b"\\0\\1\\0\\x0aold-sw" + b"\\0\\3\\0\\x09Gi0/1"
s.send(bytes.fromhex("01000ccccccc") + mac + (len(v) + 8).to_bytes(2, "big") + b"\\xaa\\xaa\\x03\\0\\0\\x0c\\x20\\0" + v)
"""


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


def last(): return ok("GET", "/api/tools")["last"]


def use(tool, seconds=30, **k):
    ok("POST", "/api/tools", {"tool": tool, **k})
    lab.wait(f"{tool} ends", lambda: last()["state"] != "running", seconds)
    r = last(); print(json.dumps(r)[:900]); assert r["tool"] == tool
    return r


def good(tool, **k):
    r = use(tool, **k); assert r["state"] == "done" and not r.get("problem"), r
    return r


def watch(commands, **k):
    """What the firewall does to what these commands send."""
    ok("POST", "/api/tools", {"tool": "blocked", **k}); assert last()["state"] == "running"
    for c in commands: vm.run(f"{c} >/dev/null 2>&1; true", timeout=30)
    time.sleep(3); ok("POST", "/api/tools/stop"); lab.wait("it ends", lambda: last()["state"] == "done", 10)
    f = last().get("findings", []); print(json.dumps(f)); assert "thermopylae_trace" not in vm.run("nft list tables")
    return f


def address(ns): return vm.run(f"ip -n {ns} -4 -br addr show eth0 | cat").split()[-1].split("/")[0]


def connect(ns, to, port): return f"ip netns exec {ns} timeout 2 bash -c 'exec 3<>/dev/tcp/{to}/{port}'"


try:
    assert lab.up() == "running"; lab.install()
    path = lab.write("good", conf); vm.run(f"thermo apply {path} && thermo confirm"); lab.wans("wan1", "wan2", "wan3")
    vm.run("/root/lab dhcp pc", timeout=60); vm.run("/root/lab dhcp iot", timeout=60); pc, iot = address("pc"), address("iot")
    vm.run(f"useradd -m -G wheel admin; echo 'admin:{PASSWORD}' | chpasswd")
    assert call("GET", "/api/tools")[0] == 401 and call("POST", "/api/tools", {"tool": "scan"})[0] == 401
    ok("POST", "/api/login", {"user": "admin", "password": PASSWORD})
    assert last() is None

    step("ping: every way out, and one that never answers")
    for via in ("", "wan:wan1", "wan:wan2"):
        r = good("ping", target="192.0.2.1", via=via); assert r["ping"]["sent"] == 10 and r["ping"]["received"] == 10 and r["ping"]["avg"] > 0, r
    vm.run("ip netns exec isp nft 'table ip t { chain c { type filter hook prerouting priority -300; iifname w2 icmp type echo-request ip daddr 192.0.2.77 drop; }; }'")
    r = good("ping", target="192.0.2.77", via="wan:wan2"); assert r["ping"]["received"] == 0, r
    r = good("ping", target="192.0.2.77", via="wan:wan1"); assert r["ping"]["received"] == 10, r
    r = use("ping", target="does-not.exist.invalid"); assert r["state"] == "failed" and "no address" in r["problem"], r

    step("route trace")
    # The router asks for the root servers all the time, and there are none here:
    # the provider's refusals would use up what it may answer.
    vm.run("ip netns exec isp sysctl -qw net.ipv4.icmp_ratelimit=0")
    r = good("trace", target="192.0.2.1", via="wan:wan2"); assert [h["address"] for h in r["hops"]] == ["192.0.2.1"] and r["hops"][0]["received"] >= 9, r
    for via, gw in (("wan:wan2", "203.0.113.1"), ("wan:wan1", "198.51.100.1")):
        r = good("trace", target="100.64.9.2", via=via); assert [h["address"] for h in r["hops"]] == [gw, "100.64.9.2"] and all(h["received"] >= 8 for h in r["hops"]), r
    r = good("trace", target="192.0.2.77", via="wan:wan2"); assert not r.get("hops"), r
    r = good("trace", target="::1"); assert [h["address"] for h in r["hops"]] == ["::1"], r
    r = good("trace", target=iot); assert [h["address"] for h in r["hops"]] == [iot], r

    step("DNS: a server of one's own choice, over the chosen way, and the router's")
    vm.run("/root/lab names 192.0.2.53")
    r = good("dns", target="shop.example", type="A", server="192.0.2.53", via="wan:wan2")["dns"]; assert r["status"] == "ok" and r["records"][0]["value"] == "10.99.7.7" and r["server"] == "192.0.2.53", r
    assert "192.0.2.53 203.0.113.2 shop.example" in vm.run("cat /root/names.log"), "it went another way"
    assert good("dns", target="shop.example", type="MX", server="192.0.2.53")["dns"]["status"] == "nothing"
    r = use("dns", target="shop.example", type="A", server="192.0.2.54"); assert r["state"] == "failed" and "does not answer" in r["problem"], r
    r = use("dns", target="localhost", type="A"); assert r["state"] == "done" and r["dns"]["records"][0]["value"] == "127.0.0.1" and r["dns"]["server"] == "127.0.0.1", r

    step("ports: open, closed, silent, nobody there")
    assert good("port", target="192.0.2.1", port=80, via="wan:wan2")["open"] == "open"
    assert good("port", target="192.0.2.1", port=81)["open"] == "refused"
    vm.run("ip netns exec isp nft 'add rule ip t c tcp dport 82 drop'")
    assert good("port", target="192.0.2.1", port=82)["open"] == "silent"
    assert good("port", target="10.0.20.99", port=80)["open"] == "unreachable"

    step("devices, and an address that two of them use")
    r = good("scan", via="network:lan"); assert [d["address"] for d in r["devices"]] == [pc] and len(r["devices"][0]["macs"]) == 1, r
    r = good("scan", via="network:iot"); assert [d["address"] for d in r["devices"]] == [iot], r
    mac = vm.run("cat /sys/class/net/br0.10/address").strip()
    vm.run(f"ip -n iot addr add {pc}/24 dev t0"); d = good("scan", via="network:lan")["devices"]; vm.run(f"ip -n iot addr del {pc}/24 dev t0")
    assert len(d) == 1 and d[0]["address"] == pc and len(d[0]["macs"]) == 2, d
    vm.run(f"ip -n pc neigh replace 10.0.10.1 lladdr {mac} dev eth0 nud permanent; ip -n iot addr add 10.0.10.1/24 dev t0")
    d = {x["address"]: x for x in good("scan", via="network:lan")["devices"]}; vm.run("ip -n iot addr del 10.0.10.1/24 dev t0; ip -n pc neigh del 10.0.10.1 dev eth0")
    assert d["10.0.10.1"]["own"] and len(d["10.0.10.1"]["macs"]) == 1 and pc in d, d

    step("neighbours: LLDP and CDP, on the right port")
    lab.put("/root/frame.py", FRAME); ok("POST", "/api/tools", {"tool": "neighbours"}); time.sleep(2)
    p = vm.run("systemctl show -P MainPID thermo-tools").strip(); caps = re.findall(r"^Cap(?:Eff|Prm|Amb|Bnd):\s*(\w+)", vm.run(f"cat /proc/{p}/status"), re.M); print(caps)
    assert {int(x, 16) for x in caps} == {1 << 13} and vm.run(f"stat -c %U /proc/{p}").strip() == "thermo-tools"
    assert call("POST", "/api/tools", {"tool": "ping", "target": "192.0.2.1"})[0] == 409, "one at a time"
    assert call("POST", "/api/tools", {"tool": "blocked", "via": "network:lan"})[0] == 409, "one at a time"
    for _ in range(2): vm.run("ip netns exec iot python3 /root/frame.py t0; ip netns exec pc python3 /root/frame.py eth0")
    lab.wait("they are seen", lambda: len(last().get("neighbours", [])) >= 4, 10); vm.run("systemctl restart thermo-netd", timeout=60); time.sleep(3)
    assert last()["state"] == "running", "a restart of the daemon must not end it"
    ok("POST", "/api/tools/stop"); lab.wait("it ends", lambda: last()["state"] == "done", 5); r = last(); print(r)
    n = {(x["port"], x["protocol"]): x for x in r["neighbours"]}; assert set(n) == {("lan1", "LLDP"), ("lan1", "CDP"), ("trunk1", "LLDP"), ("trunk1", "CDP")} and len(r["neighbours"]) == 4, r
    assert n["trunk1", "LLDP"]["name"] == "switch-1 [31m" and n["trunk1", "LLDP"]["remote"] == "port 7" and n["lan1", "CDP"]["name"] == "old-sw", n

    step("speed, both directions")
    r = use("speed", target=pc); assert r["state"] == "failed" and "iperf3 -s" in r["problem"], r
    vm.run("systemd-run -q --unit iperf ip netns exec pc iperf3 -s"); time.sleep(1)
    r = good("speed", target=pc); assert r["speed"]["down"] > 5e7 and r["speed"]["up"] > 5e7, r

    step("why is this blocked: rules, no rule, the router itself, and what passes")
    vm.run("systemd-run -q --unit web8080 ip netns exec iot python3 -m http.server 8080"); time.sleep(1)
    f = watch([connect("pc", iot, 22), connect("pc", iot, 8080), connect("pc", iot, 443), connect("pc", "192.0.2.1", 80), connect("pc", "10.0.10.1", 443), "ip netns exec pc ping -c1 -W1 " + iot], via="network:lan", target=pc)
    g = {(x["to"], x["protocol"], x.get("port", 0)): x for x in f}
    x = g[iot, "tcp", 22]; assert x["result"] == "dropped" and x["why"] == "rule" and x["rule"] == 2 and x["from"] == pc, x
    x = g[iot, "tcp", 8080]; assert x["result"] == "passed" and x["out"] == "iot" and x["answered"] is True, x
    x = g[iot, "tcp", 443]; assert x["result"] == "dropped" and x["why"] == "policy", x
    x = g["192.0.2.1", "tcp", 80]; assert x["result"] == "passed" and x["out"].startswith("wan") and x["answered"] is True, x
    x = g[iot, "icmp", 0]; assert x["result"] == "dropped" and x["why"] == "policy", x
    assert ("10.0.10.1", "tcp", 443) not in g, "the page that asks is in its own answer"
    f = watch([connect("iot", "10.0.20.1", 22), connect("iot", "10.0.10.1", 443)], via="network:iot"); assert f and all(x["why"] == "router" for x in f if x["protocol"] == "tcp") and any(x.get("port") == 22 for x in f), f

    step("only what was asked for, and what the other side does")
    f = watch([connect("pc", iot, 22), connect("pc", iot, 443), connect("pc", "192.0.2.1", 82)], via="network:lan", to="192.0.2.1", protocol="tcp", port=82)
    assert len(f) == 1 and f[0]["port"] == 82 and f[0]["result"] == "passed" and f[0]["answered"] is False, f
    assert watch([connect("pc", iot, 22)], via="network:iot") == []

    step("the way out is down")
    vm.run("ip -n isp link set w1 down"); lab.wans("wan2", "wan3")
    f = watch([connect("iot", "192.0.2.1", 80)], via="network:iot"); assert f and f[0]["why"] == "path" and f[0]["group"] == "private", f
    vm.run("ip -n isp link set w1 up"); lab.wans("wan1", "wan2", "wan3")

    step("a crash leaves nothing in the firewall")
    ok("POST", "/api/tools", {"tool": "blocked", "via": "network:lan"}); assert "thermopylae_trace" in vm.run("nft list tables")
    vm.run("systemctl kill -s KILL thermo-netd"); lab.wait("the trace is gone", lambda: "thermopylae_trace" not in vm.run("nft list tables"), 20)
    lab.wait("it is back", lambda: call("GET", "/api/tools")[0] == 200, 20)

    step("what cannot be is refused")
    for bad in ({"tool": "ping", "target": "-f"}, {"tool": "ping", "target": "a;reboot"}, {"tool": "ping", "target": "a", "via": "wan:none"}, {"tool": "sh"}, {"tool": "scan", "via": "wan:wan1"},
                {"tool": "speed", "target": "192.0.2.1"}, {"tool": "blocked", "via": "network:lan", "target": "1.1.1.1 accept"}, {"tool": "dns", "target": "a", "type": "AXFR"}):
        code, v = call("POST", "/api/tools", bad); print(code, v); assert code == 422
    log = vm.run("journalctl -u thermo-tools -u thermo-netd --no-pager -o cat | tail -40"); print(log); assert "panic" not in log
    print("TOOLS TEST PASSED")
finally:
    vm.kill()
