#!/usr/bin/env python3
"""The WireGuard server: devices out on the internet reach home with the file the router makes.
Usage: test_wireguard.py <raw dev image>"""
import copy, sys
from router_lab import CONF, W1, W2, Lab
from vm import step

lab = Lab(sys.argv[1], "wireguard"); vm = lab.vm
SERVER, SERVER6 = "10.100.0.1", "fd3c:9e4b:1a07::1"
ping = lambda ns, a: vm.run(f"ip netns exec {ns} ping -c 2 -W 2 {a} >/dev/null && echo yes || echo no", timeout=30).splitlines()[-1] == "yes"
opens = lambda ns, a, port: vm.run(f"/root/lab open {ns} {a} {port}").splitlines()[-1] == "yes"
seen = lambda: {p["name"]: p["seen"] for p in (lab.status().get("wireguard") or {}).get("peers") or []}


def device(ns, i, name):
    """A device on the internet, behind the provider, set up from the file `thermo vpn peer` gives."""
    vm.run(f"thermo vpn peer {name} > /root/{ns}.conf")
    gw, me = f"100.64.10.{4 * i + 1}", f"100.64.10.{4 * i + 2}"
    vm.run(f"""(set -e   # in a shell of its own: the console's would end at the next command that fails
ip netns add {ns}; ip -n {ns} link set lo up
ip link add d{i} type veth peer name e{i}
ip link set d{i} netns isp name o{i}; ip -n isp addr add {gw}/30 dev o{i}; ip -n isp link set o{i} up
ip link set e{i} netns {ns} name eth0; ip -n {ns} addr add {me}/30 dev eth0; ip -n {ns} link set eth0 up
ip -n {ns} route add default via {gw}
ip -n {ns} link add wg0 type wireguard
grep -v -e '^Address' -e '^DNS' /root/{ns}.conf > /root/{ns}.wg
ip netns exec {ns} wg setconf wg0 /root/{ns}.wg
for a in $(sed -n 's/^Address = //p' /root/{ns}.conf | tr , ' '); do ip -n {ns} addr add $a dev wg0 nodad 2>/dev/null || ip -n {ns} addr add $a dev wg0; done
ip -n {ns} link set wg0 up
ip -n {ns} route add {W1} via {gw}
for a in $(sed -n 's/^AllowedIPs = //p' /root/{ns}.conf | tr , ' '); do ip -n {ns} route replace $a dev wg0; done)""")


def widen(ns):
    """The device sends everything into the tunnel, whatever its file says: now the router alone decides."""
    peer = vm.run(f"ip netns exec {ns} wg show wg0 peers").splitlines()[-1]
    vm.run(f"ip netns exec {ns} wg set wg0 peer {peer} allowed-ips 0.0.0.0/0,::/0; ip -n {ns} route replace default dev wg0; ip -n {ns} -6 route replace default dev wg0")


def hold(ns, to):
    """A connection from a device that stays open; once a second it notes whether the other end still answers."""
    vm.run(f"systemd-run -q --unit hold-{ns}-{to.replace('.', '-')} ip netns exec {ns} python3 /root/hold.py {to} /root/hold-{ns}-{to}.log")
    lab.wait(f"{ns} talks to {to}", lambda: last(ns, to) == "ok")


last = lambda ns, to: (vm.run(f"tail -n 1 /root/hold-{ns}-{to}.log 2>/dev/null; true").splitlines() or [""])[-1]


def names():
    """A DNS server on the internet that answers every name with 192.0.2.80. Without one, the router's has nobody to ask."""
    lab.put("/root/answer.py", """import socket
s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); s.bind(("192.0.2.53", 53))
while True:
    q, who = s.recvfrom(4000); end = q.index(b"\\0", 12) + 5; a = q[end - 4:end - 2] == b"\\0\\1"
    s.sendto(q[:2] + b"\\x85\\x80\\0\\1" + (b"\\0\\1" if a else b"\\0\\0") + bytes(4) + q[12:end] + (b"\\xc0\\x0c\\0\\1\\0\\1\\0\\0\\0\\x3c\\0\\4\\xc0\\0\\2\\x50" if a else b""), who)""")
    vm.run("systemd-run -q --unit lab-names ip netns exec isp python3 /root/answer.py")
    lab.wait("the DNS server", lambda: vm.run("unbound-control -c /run/thermopylae/services/unbound.conf forward_add +i test.example 192.0.2.53", check=False)[0] == 0)


try:
    step("a router with a WireGuard server and three devices")
    conf = copy.deepcopy(CONF)
    conf["wireguard"] = {"peers": [
        {"name": "phone", "reach": "networks", "networks": ["lan"]},
        {"name": "tablet", "reach": "router"},
        {"name": "laptop", "reach": "all"},
    ]}
    lab.up(); lab.install(); good = lab.write("good", conf)
    vm.run(f"thermo apply {good} && thermo confirm"); lab.wans("wan1", "wan2", "wan3")
    vm.run("/root/lab dhcp pc", timeout=60); vm.run("/root/lab dhcp iot", timeout=60)
    names()
    pc = vm.run("ip -n pc -j -4 a show eth0 | jq -r '.[0].addr_info[0].local'").splitlines()[-1]
    iot = vm.run("ip -n iot -j -4 a show eth0 | jq -r '.[0].addr_info[0].local'").splitlines()[-1]
    print(vm.run("wg show thm-wg | sed 's/key: .*/key: .../'"))
    shown = vm.run("thermo show")
    assert '"range": "10.100.0.0/24"' in shown and '"private_key": "hidden"' in shown

    step("the file of a device")
    text = vm.run("thermo vpn peer phone | sed 's/Key = .*/Key = .../'"); print(text)
    assert f"Endpoint = {W1}:51820" in text and "Address = 10.100.0.2/32" in text and f"DNS = {SERVER}" in text
    assert "AllowedIPs = 10.100.0.1/32, fd3c:9e4b:1a07::1/128, 10.0.10.0/24" in text
    assert "there is no device" in vm.run("thermo vpn peer nobody 2>&1", check=False)[1]

    step("the phone reaches the LAN, and nothing else")
    device("roam1", 0, "phone")
    lab.wait("the phone", lambda: ping("roam1", SERVER))
    assert ping("roam1", pc), "the phone does not reach the PC"
    assert ping("roam1", SERVER6), "the phone does not reach the router over IPv6"
    said = vm.run(f"/root/lab ask roam1 {SERVER}", timeout=30).splitlines()[-1]; print("DNS through the tunnel:", said); assert said == "192.0.2.80", said
    widen("roam1")
    assert not ping("roam1", iot), "the phone reaches the IoT network"
    assert not opens("roam1", "192.0.2.1", 80), "the phone reaches the internet through home"
    assert ping("roam1", pc)

    step("the tablet reaches the router only")
    device("roam2", 1, "tablet")
    lab.wait("the tablet", lambda: ping("roam2", SERVER))
    assert ping("roam2", SERVER6)
    widen("roam2")
    assert not ping("roam2", pc) and not ping("roam2", iot), "the tablet reaches a network"
    assert not opens("roam2", "192.0.2.1", 80)

    step("the laptop goes everywhere through home, the internet included")
    device("roam3", 2, "laptop")
    lab.wait("the laptop", lambda: ping("roam3", SERVER))
    assert ping("roam3", pc) and ping("roam3", iot)
    s = lab.sources("roam3"); print("the internet sees the laptop as", s)
    assert s and set(s) <= {W1, W2}, s
    print(vm.run("thermo status | tail -5"))
    lab.wait("the status knows all three", lambda: all(seen().get(n, 0) > 0 for n in ("phone", "tablet", "laptop")))

    step("keys stay secret, and stay the same")
    key = vm.run("sed -n 's/^PrivateKey = //p' /root/roam1.conf").splitlines()[-1]
    assert key not in vm.run("thermo show")
    assert vm.run(f"grep -rlF '{key}' /run/thermopylae; journalctl -b | grep -cF '{key}'", check=False)[1].splitlines()[-1] == "0"
    public = vm.run("wg show thm-wg public-key").splitlines()[-1]
    vm.run("thermo show > /root/edit.json; thermo apply /root/edit.json && thermo confirm")
    assert vm.run("wg show thm-wg public-key").splitlines()[-1] == public, "the server got a new key"
    assert ping("roam1", pc) and ping("roam3", pc), "a shown and reapplied configuration lost a key"

    step("a device turned off keeps its keys but cannot connect, and its traffic is counted")
    laptop = next(x for x in (lab.status()["wireguard"] or {"peers": []})["peers"] if x["name"] == "laptop")
    print("laptop traffic rx/tx:", laptop.get("rx"), laptop.get("tx"))
    assert laptop.get("rx", 0) > 0 and laptop.get("tx", 0) > 0, "no traffic counted for the laptop"
    vm.run("""thermo show | jq '(.wireguard.peers[] | select(.name == "laptop")) |= (.off = true)' > /root/off.json""")
    d = lab.vpn_devices("wireguard")
    assert set(d) == {"phone", "tablet", "laptop"} and d["laptop"]["addresses"] == ["10.100.0.4", "fd3c:9e4b:1a07::4"], d
    assert d["laptop"]["state"] == "online" and d["laptop"]["way"] == "direct" and d["laptop"]["from"].startswith("100.64.10.") and d["laptop"]["rx"] > 0, d
    vm.run("thermo apply /root/off.json && thermo confirm")
    assert lab.vpn_devices("wireguard")["laptop"]["state"] == "off"
    lab.wait("the laptop can no longer reach home", lambda: not ping("roam3", pc), 15)
    assert next(x for x in (lab.status()["wireguard"] or {"peers": []})["peers"] if x["name"] == "laptop").get("off"), "the status does not show it off"
    assert '"private_key": "hidden"' in vm.run("thermo show"), "a turned-off device must keep its key"
    vm.run("""thermo show | jq '(.wireguard.peers[] | select(.name == "laptop")) |= (.off = false)' > /root/on.json""")
    vm.run("thermo apply /root/on.json && thermo confirm")
    lab.wait("the laptop is back after it is turned on", lambda: ping("roam3", pc), 20)

    step("a device taken away is out at once")
    vm.run("""thermo show | jq '.wireguard.peers |= map(select(.name != "tablet"))' > /root/less.json""")
    vm.run("thermo apply /root/less.json && thermo confirm")
    assert not ping("roam2", SERVER), "the removed tablet still gets in"
    assert ping("roam1", pc)

    step("an open connection ends when its device may reach less, and another device's stays")
    lab.put("/root/hold.py", """import socket, sys, time
s = socket.create_connection((sys.argv[1], 7000), 5); s.settimeout(2)
with open(sys.argv[2], "a", buffering=1) as f:
    while True:
        try: s.sendall(b"x"); f.write("ok\\n" if s.recv(99) else "closed\\n")
        except OSError: f.write("dead\\n")
        time.sleep(1)""")
    for ns in ("pc", "iot"):
        vm.run(f"systemd-run -q --unit echo-{ns} ip netns exec {ns} ncat -lk 7000 -e /bin/cat")
    hold("roam1", pc); hold("roam3", pc)
    vm.run("""thermo show | jq '(.wireguard.peers[] | select(.name == "phone")) |= (.reach = "router" | del(.networks))' > /root/narrow.json""")
    vm.run("thermo apply /root/narrow.json && thermo confirm")
    lab.wait("the phone's connection ends", lambda: last("roam1", pc) == "dead", 15)
    assert vm.run(f"tail -n 3 /root/hold-roam3-{pc}.log").split() == ["ok"] * 3, "the laptop lost its connection"

    step("the undo after 60 seconds ends them, too")
    vm.run("""thermo show | jq '(.wireguard.peers[] | select(.name == "phone")) |= (.reach = "all")' > /root/wide.json""")
    vm.run("thermo apply /root/wide.json")   # and no confirm
    hold("roam1", iot)
    lab.wait("the undo", lambda: vm.run("thermo show | jq -r '.wireguard.peers[] | select(.name == \"phone\").reach'").splitlines()[-1] == "router", 120)
    lab.wait("the phone's connection ends", lambda: last("roam1", iot) == "dead", 15)
    assert vm.run(f"tail -n 3 /root/hold-roam3-{pc}.log").split() == ["ok"] * 3, "the laptop lost its connection"

    step("DNS of a device under a VPN rule takes the VPN, and stays home when the VPN is down")
    print(vm.run("thermo vpn import sweden /root/provider.conf")); vm.run("thermo confirm")
    vm.run("""thermo show | jq '.rules += [{"source": "10.100.0.4/32", "via": "sweden"}]' > /root/dns.json""")
    vm.run("thermo apply /root/dns.json && thermo confirm")
    lab.wait("the tunnel", lambda: {v["name"]: v["up"] for v in lab.status()["vpns"] or []} == {"sweden": True})
    said = vm.run(f"/root/lab ask roam3 {SERVER}", timeout=30).splitlines()[-1]; print("the laptop asks, the VPN's DNS server answers:", said)
    assert said == "198.18.0.1", said
    assert vm.run("/root/lab ask pc 10.0.10.1", timeout=30).splitlines()[-1] != "198.18.0.1", "the rule took the PC's questions, too"
    vm.run("/root/lab watch-leaks; ip -n vps link set wg0 down")
    said = vm.run(f"/root/lab ask roam3 {SERVER}", timeout=30).splitlines()[-1]; print("with the VPN down:", said, "escaped:", vm.run("/root/lab leaks"))
    assert said == "none" and vm.run("/root/lab leaks").splitlines()[-1] == "0"
    vm.run("ip -n vps link set wg0 up; ip -n vps route add local 192.0.2.0/24 dev lo 2>/dev/null || true")
    vm.run("""thermo show | jq 'del(.vpns) | .rules |= map(select(.via != "sweden"))' > /root/novpn.json""")
    vm.run("thermo apply /root/novpn.json && thermo confirm")

    step("a network on the addresses of the server: refused, with both named")
    vm.run("""thermo show | jq '(.networks[] | select(.name=="iot")) |= (.address="10.100.0.1/24" | del(.dhcp))' > /root/clash.json""")
    said = vm.run("thermo check /root/clash.json 2>&1", check=False)[1]; print(said)
    assert "network iot (10.100.0.0/24) and the WireGuard server (10.100.0.0/24) overlap" in said

    step("the daemon crashes")
    vm.run("systemctl kill -s KILL thermo-netd")
    lab.wait("netd", lambda: vm.run("thermo status -json >/dev/null 2>&1 && echo up || echo down").splitlines()[-1] == "up")
    lab.wait("the laptop, after the restart", lambda: ping("roam3", pc))

    step("the server is turned off: its port closes")
    vm.run("thermo show | jq 'del(.wireguard)' > /root/off.json; thermo apply /root/off.json && thermo confirm")
    assert vm.run("ip link show thm-wg 2>/dev/null || echo gone").splitlines()[-1] == "gone"
    assert not ping("roam1", SERVER) and not ping("roam3", pc)
    assert vm.run("nft list ruleset | grep -c 51820 || true").splitlines()[-1] == "0"
    print("WIREGUARD SERVER OK")
finally:
    vm.kill()
