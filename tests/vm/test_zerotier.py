#!/usr/bin/env python3
"""ZeroTier as a package: confined, joins only what the configuration names, and
leaves a network whose controller hands out anything outside its range.
Usage: test_zerotier.py <raw dev image>   Needs the internet for the downloads.

The router never joins a real ZeroTier network here. The part with a network
controller runs only with ZT_CONTROLLER=<a zerotier-one with its controller
built in>, in the lab at the provider. ZeroTier's controller is under a
non-commercial licence, so this test downloads none: which one to use, if any,
is up to the owner. Without it, that part is skipped and says so."""
import functools, http.server, json, os, platform, re, shutil, subprocess, sys, threading, time
from router_lab import CONF, Lab
from vm import step

arch = {"x86_64": "amd64", "aarch64": "arm64"}[platform.machine()]
WORK, ROOT, KEYS = "/work/vm/zerotier", "/work/vm/zerotier-server", "/work/keys"
REPO = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
VERSION = re.search(r"^version=(\S+)$", open(f"{REPO}/packages/zerotier/recipe").read(), re.M)[1]
CONTROLLER = os.environ.get("ZT_CONTROLLER", "")
sh = lambda *a, **k: subprocess.run(a, check=True, **k)

for d in (WORK, ROOT): shutil.rmtree(d, ignore_errors=True); os.makedirs(d)
sh("bash", "packages/build", f"{WORK}/tree", "zerotier", stdout=subprocess.DEVNULL)
sh("bash", "packages/sign", f"{WORK}/tree", f"{WORK}/good", f"{KEYS}/packages.key", f"{KEYS}/packages.crt", stdout=subprocess.DEVNULL)
os.makedirs(f"{ROOT}/stable"); shutil.copytree(f"{WORK}/good", f"{ROOT}/stable/packages")
# The same client, for a laptop far away.
shutil.copy(f"{WORK}/tree/zerotier_{VERSION}_{arch}/usr/lib/thermopylae-packages/zerotier/zerotier-one", f"{ROOT}/zerotier-one")
if CONTROLLER: shutil.copy(CONTROLLER, f"{ROOT}/zt-controller")


class Quiet(http.server.SimpleHTTPRequestHandler):
    def log_message(self, *a): pass


httpd = http.server.ThreadingHTTPServer(("127.0.0.1", 8000), functools.partial(Quiet, directory=ROOT)); threading.Thread(target=httpd.serve_forever, daemon=True).start()

lab = Lab(sys.argv[1], "zerotier"); vm = lab.vm
UNIT = "thermo-zerotier"
zt = lambda: lab.status().get("zerotier") or {}
net = lambda name: next((n for n in zt().get("networks", []) if n["name"] == name), {})
pid = lambda: vm.run(f"systemctl show -P MainPID {UNIT}")
opens = lambda ns, host, port: vm.run(f"ip netns exec {ns} ncat -z -w 3 {host} {port}", check=False)[0] == 0
apply = lambda change: vm.run(f"thermo show | jq '{change}' > /root/c.json && thermo apply /root/c.json && thermo confirm", timeout=120)
# The router's own ZeroTier API, as only root and thermo-netd can use it.
local = lambda m, path, body=None: vm.run(f"curl -fsS -m 10 -X {m} -H \"X-ZT1-Auth: $(cat /var/lib/zerotier-one/authtoken.secret)\" "
                                          + (f"-d '{json.dumps(body)}' " if body is not None else "") + f"http://127.0.0.1:9993{path}")
ID = "8056c2e21c000001"  # nobody's: no controller answers for it in the lab

try:
    step("a router with two networks")
    lab.up(); lab.install(); good = lab.write("good", CONF)
    vm.run(f"thermo apply {good} && thermo confirm"); lab.wans("wan1", "wan2", "wan3")
    vm.run("/root/lab dhcp pc", timeout=60); vm.run("/root/lab dhcp iot", timeout=60)
    rules = vm.run("ip -4 rule; ip -4 route show table all | grep -v '^local\\|^broadcast'")

    step("install it: its own user, two capabilities, and nothing of the router's")
    print(vm.run("thermo package install zerotier && thermo confirm", timeout=300))
    lab.wait("zerotier", lambda: zt().get("state") == "up" and re.fullmatch("[0-9a-f]{10}", zt().get("node", "")), 60); node = zt()["node"]; print(zt())
    p = pid()
    assert vm.run(f"stat -c %U /proc/{p}") == "thermo-zerotier" and "CapEff:\t0000000000003000" in vm.run(f"cat /proc/{p}/status"), "not its own user with two capabilities"
    for d in ("/boot", "/var/lib/thermopylae"):
        assert vm.run(f"nsenter -t {p} -m ls -A {d} 2>/dev/null", check=False)[1] == "", f"ZeroTier sees {d}"
    for d in ("/etc", "/usr", "/var/lib/thermopylae", "/root"):
        assert vm.run(f"nsenter -t {p} -m -S follow -G follow touch {d}/zt-was-here 2>&1", check=False)[0] != 0, f"it can write to {d}"
    assert vm.run("stat -c '%a %U %G' /var/lib/zerotier-one/authtoken.secret") == "640 root thermo-zerotier"
    assert vm.run("readlink /var/lib/zerotier-one/local.conf") == "/usr/share/thermopylae/zerotier-local.conf"
    assert "zerotier" not in vm.run("nft list tables")
    assert not opens("pc", "10.0.10.1", 9993), "its API is open to the network"
    assert vm.run("ip -4 rule; ip -4 route show table all | grep -v '^local\\|^broadcast'") == rules, "ZeroTier changed the routes"
    print(vm.run(f"systemd-analyze security --no-pager {UNIT} | tail -1"))

    step("join a network: by the configuration, and nothing global")
    apply(f'.zerotier=[{{name:"office",id:"{ID}",range:"10.147.17.0/24"}}]')
    lab.wait("the join", lambda: net("office").get("state") == "joining", 30)
    joined = json.loads(local("GET", f"/network/{ID}")); print({k: joined.get(k) for k in ("status", "allowManaged", "allowGlobal", "allowDefault", "allowDNS")})
    assert joined["allowManaged"] and not joined["allowGlobal"] and not joined["allowDefault"] and not joined["allowDNS"]
    assert vm.run("cat /run/thermopylae/zerotier/devicemap") == f"{ID}=zt-office"
    assert f"node ID {node}" in vm.run("thermo status")

    step("a network the configuration does not name is left")
    local("POST", "/network/ffffffffff000001", {})
    lab.wait("leaving it", lambda: "ffffffffff000001" not in local("GET", "/network"), 20)

    step("refused: a range that a network uses, or one that is not private")
    vm.run(f"""thermo show | jq '.zerotier[0].range="10.0.10.0/24"' > /root/bad.json""")
    said = vm.run("thermo check /root/bad.json 2>&1", check=False)[1]; print(said)
    assert "network lan (10.0.10.0/24) and ZeroTier network office (10.0.10.0/24) overlap: change the address of network lan" in said
    vm.run(f"""thermo show | jq '.zerotier[0].range="8.8.8.0/24"' > /root/bad.json""")
    assert "must be a private network" in vm.run("thermo check /root/bad.json 2>&1", check=False)[1]

    if not CONTROLLER:
        step("SKIPPED: with a controller (set ZT_CONTROLLER to run it)")
    else:
        step("a controller at the provider, and a laptop far away")
        for f in ("zt-controller", "zerotier-one"): vm.run(f"curl -fsS -o /root/{f} http://10.0.2.2:8000/{f} && chmod +x /root/{f}", timeout=120)
        # The lab has no internet, so the controller is also the lab's root server (a "moon").
        vm.run("mkdir -p /root/ctl/moons.d /root/far/moons.d")
        vm.run("systemd-run -q --unit ztctl ip netns exec isp /root/zt-controller -U -p9993 /root/ctl")
        lab.wait("the controller", lambda: vm.run("test -s /root/ctl/identity.public", check=False)[0] == 0, 30)
        vm.run("cd /root/ctl && /root/zt-controller -i initmoon identity.public | jq '.roots[0].stableEndpoints=[\"192.0.2.1/9993\"]' > moon.json && /root/zt-controller -i genmoon moon.json && mv 000000*.moon moons.d/")
        moon = vm.run("ls /root/ctl/moons.d"); vm.run("systemctl restart ztctl")
        vm.run(f"install -m 644 -o thermo-zerotier -g thermo-zerotier -D /root/ctl/moons.d/{moon} /var/lib/zerotier-one/moons.d/{moon} && cp /root/ctl/moons.d/{moon} /root/far/moons.d/ && systemctl restart {UNIT}")
        vm.run("""ip netns add far; ip link add f8 type veth peer name f9; ip link set f8 netns isp name f0; ip link set f9 netns far name eth0
ip -n isp addr add 198.18.5.1/30 dev f0; ip -n isp link set f0 up; ip -n far addr add 198.18.5.2/30 dev eth0; ip -n far link set eth0 up; ip -n far link set lo up; ip -n far route add default via 198.18.5.1""")
        vm.run("systemd-run -q --unit ztfar ip netns exec far /root/zerotier-one -U -p9994 /root/far")
        ctl = lambda m, path, body=None: vm.run(f"ip netns exec isp curl -fsS -m 10 -X {m} -H \"X-ZT1-Auth: $(cat /root/ctl/authtoken.secret)\" "
                                                + (f"-d '{json.dumps(body)}' " if body is not None else "") + f"http://127.0.0.1:9993{path}")
        farapi = lambda m, path, body=None: vm.run(f"ip netns exec far curl -fsS -m 10 -X {m} -H \"X-ZT1-Auth: $(cat /root/far/authtoken.secret)\" "
                                                   + (f"-d '{json.dumps(body)}' " if body is not None else "") + f"http://127.0.0.1:9994{path}")
        lab.wait("the controller's API", lambda: vm.run("ip netns exec isp curl -fsS -m 3 http://127.0.0.1:9993/status -H \"X-ZT1-Auth: $(cat /root/ctl/authtoken.secret)\"", check=False)[0] == 0, 30)
        me_ctl = json.loads(ctl("GET", "/status"))["address"]
        NW = json.loads(ctl("POST", f"/controller/network/{me_ctl}______", {}))["id"]
        pool = {"ipAssignmentPools": [{"ipRangeStart": "10.147.17.10", "ipRangeEnd": "10.147.17.200"}], "routes": [{"target": "10.147.17.0/24", "via": None}],
                "v4AssignMode": {"zt": True}, "private": True}
        ctl("POST", f"/controller/network/{NW}", pool)

        step("join it: waits for approval, then gets an address in its range")
        apply(f'.zerotier=[{{name:"office",id:"{NW}",range:"10.147.17.0/24"}}]')
        lab.wait("leaving the old one, and asking", lambda: net("office").get("state") == "approval" and ID not in local("GET", "/network"), 90)
        ctl("POST", f"/controller/network/{NW}/member/{node}", {"authorized": True})
        lab.wait("the approval", lambda: net("office").get("state") == "up", 90); me = net("office")["address"]; print(zt())
        assert me.startswith("10.147.17.") and vm.run("ip -br link show zt-office")
        farapi("POST", f"/network/{NW}", {})
        lab.wait("the laptop asking", lambda: vm.run(f"ip netns exec isp curl -fsS -H \"X-ZT1-Auth: $(cat /root/ctl/authtoken.secret)\" http://127.0.0.1:9993/controller/network/{NW}/member", check=False)[1].count('"') > 2, 60)
        farnode = json.loads(farapi("GET", "/status"))["address"]
        ctl("POST", f"/controller/network/{NW}/member/{farnode}", {"authorized": True})
        lab.wait("the laptop's address", lambda: any(a.startswith("10.147.17.") for a in json.loads(farapi("GET", f"/network/{NW}")).get("assignedAddresses", [])), 60)
        lab.wait("a connection", lambda: vm.run(f"ip netns exec far ping -c1 -W2 {me}", check=False)[0] == 0, 60)

        d = next(iter(lab.vpn_devices("zerotier", "office").values()))
        assert d["id"] == farnode and d["state"] == "online" and d["mac"], d

        step("nothing is open to it, until the configuration says so")
        for port in (22, 443, 53, 9993): assert not opens("far", me, port), port
        vm.run("ip netns exec pc ncat -lk 80 </dev/null >/dev/null 2>&1 & ip netns exec iot ncat -lk 80 </dev/null >/dev/null 2>&1 &")
        addr = lambda ns: vm.run(f"ip -n {ns} -j -4 a show eth0 | jq -r '.[0].addr_info[0].local'"); pc, iot = addr("pc"), addr("iot")
        apply(f'.zerotier[0]+={{manage:true,networks:["lan"]}}')
        ctl("POST", f"/controller/network/{NW}", {**pool, "routes": pool["routes"] + [{"target": "10.0.10.0/24", "via": me}]})
        lab.wait("the route on the laptop", lambda: opens("far", pc, 80), 60)
        assert opens("far", me, 22) and opens("far", me, 443) and not opens("far", me, 53)
        vm.run("ip netns exec far ip route add 10.0.20.0/24 dev $(ip -n far -br link | awk '/^zt/{print $1; exit}') || true"); assert not opens("far", iot, 80)
        assert "10.0.10.0/24" not in vm.run("ip -4 route show dev zt-office"), "the router took a route to its own network"
        assert net("office")["state"] == "up"

        step("the controller gives it a route elsewhere: the router leaves")
        ctl("POST", f"/controller/network/{NW}", {**pool, "routes": pool["routes"] + [{"target": "10.0.20.0/25", "via": "10.147.17.250"}]})
        lab.wait("leaving", lambda: net("office").get("state") == "left", 60); s = net("office"); print(s)
        assert "a route to 10.0.20.0/25" in s["problem"] and vm.run("ip link show zt-office", check=False)[0] != 0
        assert not opens("far", me, 22)

        step("a new configuration joins again")
        ctl("POST", f"/controller/network/{NW}", pool)
        apply(f'.zerotier[0].manage=false')
        lab.wait("joined again", lambda: net("office").get("state") == "up", 90)

    step("removing the package leaves its networks, and its data stays until wiped")
    print(vm.run("thermo package remove zerotier && thermo confirm", timeout=120))
    lab.wait("the stop", lambda: vm.run(f"systemctl is-active {UNIT}", check=False)[1].splitlines()[-1] != "active" and not zt(), 60)
    assert vm.run("ip -br link | grep -c '^zt'", check=False)[1] == "0" and vm.run("ls /var/lib/zerotier-one/identity.secret")
    print("ZEROTIER TEST PASSED")
finally:
    vm.kill()
