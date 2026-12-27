#!/usr/bin/env python3
"""Suricata as a package: an attack pattern from a device raises an alert; with IPS on,
malware is stopped; the router still routes while Suricata is gone.
Usage: test_suricata.py <raw dev image>   Needs the internet to build the package.
The rules come from a file made here: the VM has no internet, and the name of the
server of the rules leads nowhere inside it."""
import base64, http.server, io, json, os, platform, re, shutil, subprocess, sys, tarfile, threading, time
from router_lab import CONF, Lab
from vm import step

arch = {"x86_64": "amd64", "aarch64": "arm64"}[platform.machine()]
WORK, ROOT, KEYS, PORT = "/work/vm/suricata", "/work/vm/suricata-server", "/work/keys", 8101
REPO = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
sh = lambda *a, **k: subprocess.run(a, check=True, **k)
for d in (WORK, ROOT): shutil.rmtree(d, ignore_errors=True); os.makedirs(d)
sh("bash", "packages/build", f"{WORK}/tree", "suricata", stdout=subprocess.DEVNULL)
sh("bash", "packages/sign", f"{WORK}/tree", f"{WORK}/good", f"{KEYS}/packages.key", f"{KEYS}/packages.crt", stdout=subprocess.DEVNULL)
os.makedirs(f"{ROOT}/stable"); shutil.copytree(f"{WORK}/good", f"{ROOT}/stable/packages")

MALWARE, ROOTED, INFO, SCAN, DLINK, STEAM, TORRENT, TOR, NOTE, LISTED = 2999001, 2100498, 2999002, 2019102, 2064797, 2028651, 2011706, 2999003, 2999004, 2999005
COUNT = 9  # without the rule on information
RULES = {
    # A device that calls home: stopped in IPS mode, as its kind is malware.
    "rules/emerging-malware.rules": f'alert tcp $HOME_NET any -> $EXTERNAL_NET any (msg:"ET MALWARE Thermopylae test check-in"; flow:established,to_server; content:"thermopylae-test-malware"; classtype:trojan-activity; sid:{MALWARE}; rev:1;)\n'
        # A rule that only makes a note for others, of the same kind: it must stop nothing.
        f'alert tcp $HOME_NET any -> $EXTERNAL_NET any (msg:"ET MALWARE Thermopylae test note (set)"; flow:established,to_server; content:"thermopylae-note"; flowbits:set,ET.thermopylae; flowbits:noalert; classtype:trojan-activity; sid:{NOTE}; rev:1;)\n'
        # A server on a list: every packet to it is a hit, also one of a VPN.
        f'alert udp $HOME_NET any -> $EXTERNAL_NET 5555 (msg:"ET MALWARE Thermopylae test listed server"; classtype:trojan-activity; sid:{LISTED}; rev:1;)\n',
    # A kind of traffic that is off by default, in a file of its own.
    "rules/tor.rules": f'alert tcp $HOME_NET any -> $EXTERNAL_NET any (msg:"ET TOR Thermopylae test relay"; flow:established,to_server; content:"thermopylae-tor"; classtype:misc-attack; sid:{TOR}; rev:1;)\n',
    # The classic answer of a broken-into server: only told, also in IPS mode.
    "rules/emerging-attack_response.rules": f'alert tcp $EXTERNAL_NET any -> $HOME_NET any (msg:"GPL ATTACK_RESPONSE id check returned root"; flow:established,to_client; content:"uid=0|28|root|29|"; classtype:bad-unknown; sid:{ROOTED}; rev:8;)\n',
    # Two rules of ET Open, as they are there, on searches for devices (SSDP): what every phone and TV does at home.
    "rules/emerging-dos.rules": f'alert udp any any -> $HOME_NET 1900 (msg:"ET DOS Possible SSDP Amplification Scan in Progress"; content:"M-SEARCH * HTTP/1.1"; content:"ST|3a 20|ssdp|3a|all|0d 0a|"; nocase; distance:0; fast_pattern; threshold: type both,track by_src,count 2,seconds 60; classtype:attempted-dos; sid:{SCAN}; rev:1;)\n',
    "rules/emerging-web_specific_apps.rules": 'alert udp any any -> $HOME_NET 1900 (msg:"ET WEB_SPECIFIC_APPS D-Link SSDP ST Header Command Injection Attempt"; flow:established,to_server; content:"M-SEARCH "; depth:9; fast_pattern; content:"ST|3a|"; distance:0; '
        r'pcre:"/^[^\x26]*?(?:(?:\x3b|%3[Bb])|(?:\x0a|%0[Aa])|(?:\x60|%60)|(?:\x7c|%7[Cc])|(?:\x24|%24))+\r\n/Rm"; ' f'classtype:attempted-admin; sid:{DLINK}; rev:2;)\n',
    # Two rules of ET Open that only say which program somebody uses.
    "rules/emerging-user_agents.rules": f'alert http $HOME_NET any -> $EXTERNAL_NET any (msg:"ET USER_AGENTS Steam HTTP Client User-Agent"; flow:established,to_server; http.user_agent; content:"Valve/Steam HTTP Client"; startswith; classtype:policy-violation; sid:{STEAM}; rev:3; metadata:signature_severity Informational;)\n',
    "rules/emerging-p2p.rules": f'alert http $HOME_NET any -> $EXTERNAL_NET any (msg:"ET P2P Bittorrent P2P Client User-Agent (uTorrent)"; flow:established,to_server; http.user_agent; content:"uTorrent"; classtype:policy-violation; sid:{TORRENT}; rev:7; metadata:signature_severity Informational;)\n',
    # A kind of rules that the router leaves out.
    "rules/emerging-info.rules": f'alert tcp any any -> any any (msg:"ET INFO left out"; content:"thermopylae-info"; classtype:misc-activity; sid:{INFO}; rev:1;)\n',
    "rules/classification.config": "config classification: trojan-activity,A Network Trojan was detected, 1\nconfig classification: bad-unknown,Potentially Bad Traffic, 2\nconfig classification: attempted-dos,Attempted Denial of Service,2\nconfig classification: attempted-admin,Attempted Administrator Privilege Gain,1\nconfig classification: policy-violation,Potential Corporate Privacy Violation,1\nconfig classification: misc-activity,Misc activity,3\n",
    "rules/reference.config": "config reference: url http://\n",
}


def archive(files):
    b = io.BytesIO()
    with tarfile.open(fileobj=b, mode="w:gz") as t:
        for name, text in files.items():
            data = text.encode(); i = tarfile.TarInfo(name); i.size = len(data); t.addfile(i, io.BytesIO(data))
    return base64.b64encode(b.getvalue()).decode()


class Server(http.server.SimpleHTTPRequestHandler):
    def __init__(self, *a): super().__init__(*a, directory=ROOT)
    def log_message(self, *a): pass


httpd = http.server.ThreadingHTTPServer(("127.0.0.1", PORT), Server); threading.Thread(target=httpd.serve_forever, daemon=True).start()
lab = Lab(sys.argv[1], "suricata"); vm = lab.vm
UNIT = "thermo-suricata"
su = lambda: lab.status().get("suricata") or {}
on = lambda: su().get("state") == "on"
pid = lambda: vm.run(f"systemctl show -P MainPID {UNIT}")
engine = lambda: vm.run("pgrep -u thermo-suricata -f /usr/lib/thermopylae-packages/suricata/suricata || true")
# After a restart. thermo-netd reads this file every few seconds, so its status may still be that of the one before.
new = lambda e: engine() not in ("", e) and vm.run("jq -r .state /run/suricata/status.json", check=False)[1].strip() == "on" and on()
apply = lambda change: vm.run(f"thermo show | jq '{change}' > /root/c.json && thermo apply /root/c.json && thermo confirm", timeout=180)
alerts = lambda sid: [a for a in su().get("alerts", []) if a["sid"] == sid]


def ask(what, seconds=4, ns="pc"):
    """A device asks a server on the internet; what comes back."""
    return vm.run(f"printf '{what}\\n' | ip netns exec {ns} timeout {seconds + 2} ncat -w {seconds} 192.0.2.80 8000", check=False)[1].strip()


def rules(name, files):
    vm.run(f"echo {archive(files)} | base64 -d > /root/{name}.tar.gz")
    return vm.run(f"thermo suricata-rules /root/{name}.tar.gz", check=False, timeout=600)


try:
    step("a router, and a server on the internet")
    lab.up(); lab.install()
    vm.run(f"printf '10.0.2.2 updates.lab\\n127.0.0.1 rules.emergingthreats.net\\n' >> /etc/hosts")
    good = lab.write("good", CONF); vm.run(f"thermo apply {good} && thermo confirm"); lab.wans("wan1", "wan2", "wan3")
    vm.run("/root/lab dhcp pc", timeout=60); pc = vm.run("ip -n pc -j -4 a show eth0 | jq -r '.[0].addr_info[0].local'")
    lab.put("/root/server.py", """import socketserver
class H(socketserver.BaseRequestHandler):
    def handle(self):
        q = self.request.recv(1024)
        self.request.sendall(b"checked in" if b"malware" in q else b"uid=0(root) gid=0(root)" if b"id" in q else b"hello")
class S(socketserver.ThreadingTCPServer): allow_reuse_address = True
S(("", 8000), H).serve_forever()""")
    vm.run("systemd-run -q --unit attack-server ip netns exec isp python3 /root/server.py; sleep 1")
    assert ask("hi") == "hello" and ask("thermopylae-test-malware") == "checked in"

    step("install it: without the internet, it waits for its rules")
    vm.run(f"mkdir -p /root/p && cd /root/p && for f in $(curl -fsS http://10.0.2.2:{PORT}/stable/packages/ | grep -o 'href=\"[^\"]*' | cut -c7-); do curl -fsSO http://10.0.2.2:{PORT}/stable/packages/$f; done", timeout=120)
    raw = next(f for f in vm.run("ls /root/p").split() if f.endswith(f"{arch}.raw")); print("DOWNLOAD:", vm.run(f"stat -c %s /root/p/{raw}"))
    print(vm.run(f"thermo package install suricata /root/p/{raw} && thermo confirm", timeout=240))
    lab.wait("the first try for rules", lambda: su().get("state") == "rules" and "cannot be reached" in su().get("update", ""), 120)
    print(su()); assert ask("hi") == "hello"
    assert "thermopylae_ips" not in vm.run("nft list tables"), "IDS mode needs no queue"

    step("rules from a file; Suricata reads them, and has no other rights")
    print(rules("rules", RULES)); lab.wait("Suricata", on, 180)
    s = su(); print({k: v for k, v in s.items() if k != "alerts"})
    assert s["rules"]["rules"] == COUNT and s["mode"] == "ids" and not s.get("update"), s
    p = pid(); e = engine(); status = vm.run(f"cat /proc/{e}/status")
    assert vm.run(f"stat -c %U /proc/{p}") == "thermo-suricata" and vm.run(f"stat -c %U /proc/{e}") == "thermo-suricata"
    caps = int(re.search(r"CapEff:\t(\w+)", status)[1], 16); assert caps & ~((1 << 12) | (1 << 13)) == 0, f"it has more rights: {caps:x}"
    assert vm.run(f"nsenter -t {e} -m ls -A /var/lib/thermopylae 2>/dev/null", check=False)[1] == ""
    for d in ("/etc", "/usr", "/var/lib/thermopylae", "/root"):
        assert vm.run(f"nsenter -t {e} -m -S follow -G follow touch {d}/was-here 2>&1", check=False)[0] != 0, f"it can write to {d}"
    assert vm.run(f"ss -Hlntup | grep -c 'pid={e},' || true") == "0", "it listens on the network"
    print(vm.run(f"systemd-analyze security --no-pager {UNIT} | tail -1; journalctl -u {UNIT} -p warning --no-pager -n 20 -o cat"))
    print("MEMORY:", int(vm.run(f"systemctl show -P MemoryCurrent {UNIT}")) >> 20, "MiB")

    step("IDS: an attack pattern from a device raises an alert, and nothing is stopped")
    assert ask("GET /thermopylae-test-malware") == "checked in"
    lab.wait("the alert", lambda: alerts(MALWARE), 30)
    a = alerts(MALWARE)[0]; print(a)
    assert a["from"] == pc and a["to"] == "192.0.2.80:8000" and not a["blocked"] and a["severity"] == 1 and a["rule"] == "ET MALWARE Thermopylae test check-in"
    assert ask("id") == "uid=0(root) gid=0(root)"; lab.wait("the alert", lambda: alerts(ROOTED), 30)
    assert ask("GET /thermopylae-info") == "hello"; time.sleep(5); assert not alerts(INFO), "a rule that is left out"
    assert ask("GET /thermopylae-test-malware") == "checked in"; lab.wait("the count", lambda: alerts(MALWARE)[0]["count"] == 2, 30)
    assert len(alerts(MALWARE)) == 1, "the same alert again, rather than counted"
    print(vm.run("thermo status | grep -A6 Suricata"))

    step("searches of your own devices for a TV raise no alert; the same from the internet do")
    vm.run("/root/lab dhcp iot", timeout=60); tv = vm.run("ip -n iot -j -4 a show eth0 | jq -r '.[0].addr_info[0].local'")
    apply(f'.firewall=[{{action:"accept",from:"lan",to:"iot"}}] | .forwards=[{{wan:"wan1",protocol:"udp",port:1900,to:"{tv}",to_port:1900}}]')
    lab.put("/root/tv.py", """import socket
s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); s.bind(("", 1900))
while True:
    q, a = s.recvfrom(2000); s.sendto(b"HTTP/1.1 200 OK\\r\\nST: upnp:rootdevice\\r\\nLOCATION: http://tv/\\r\\n\\r\\n", a)""")
    lab.put("/root/search.py", """import socket, sys
s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); s.settimeout(2); n = 0
for i in range(5):
    s.sendto(b'M-SEARCH * HTTP/1.1\\r\\nHOST: 239.255.255.250:1900\\r\\nMAN: "ssdp:discover"\\r\\nMX: 1\\r\\nST: ssdp:all\\r\\n\\r\\n', (sys.argv[1], 1900))
    try: s.recv(2000); n += 1
    except OSError: pass
print(n)""")
    vm.run("systemd-run -q --unit tv ip netns exec iot python3 /root/tv.py; sleep 1")
    search = lambda ns, to: int(vm.run(f"ip netns exec {ns} python3 /root/search.py {to}", timeout=30))
    assert search("pc", tv) == 5, "the TV does not answer"; search("pc", "10.0.10.1")
    time.sleep(8); assert not alerts(SCAN) and not alerts(DLINK), su()["alerts"]
    assert search("isp", "198.51.100.2") == 5, "the TV does not answer the internet"
    lab.wait("both alerts", lambda: alerts(SCAN) and alerts(DLINK), 30)
    for a in alerts(SCAN) + alerts(DLINK): print(a); assert a["from"].startswith("198.51.100.1") and a["to"] == f"{tv}:1900", a

    step("a game raises no alert, and a torrent client one that is not serious")
    web = lambda who: ask(f"GET / HTTP/1.1\\r\\nHost: example.com\\r\\nUser-Agent: {who}\\r\\n\\r")
    assert web("Valve/Steam HTTP Client 1.0") == "hello" and web("uTorrent/3.5") == "hello"
    lab.wait("the alert", lambda: alerts(TORRENT), 30); print(alerts(TORRENT))
    assert alerts(TORRENT)[0]["severity"] == 3 and not alerts(STEAM), su()["alerts"]
    assert alerts(MALWARE)[0]["severity"] == 1

    step("broken rules are not taken: Suricata goes on with the last good ones")
    nonsense = "".join(f'alert tcp nonsense (msg:"broken"; sid:{2999100 + i}; rev:1;)\n' for i in range(50))
    out = rules("broken", {**RULES, "rules/emerging-malware.rules": nonsense, **{f"rules/emerging-{f}.rules": "" for f in ("attack_response", "dos", "web_specific_apps", "user_agents", "p2p")}, "rules/tor.rules": ""}); print(out)
    assert out[0] != 0 and "read none of the new rules; Suricata goes on with the rules it has" in out[1]
    time.sleep(5); s = su(); assert s["state"] == "on" and s["rules"]["rules"] == COUNT and s.get("update"), s
    n = alerts(MALWARE)[0]["count"]; assert ask("GET /thermopylae-test-malware") == "checked in"
    lab.wait("an alert with the old rules", lambda: alerts(MALWARE)[0]["count"] > n, 30)
    out = rules("empty", {"rules/classification.config": "x"}); assert out[0] != 0, out

    step("a rule file cannot stop traffic by itself, nor hide it; one rule that Suricata cannot read is left out")
    ALL = 'any any -> any any (msg:"all"; sid:{}; rev:1;)\n'
    hostile = "drop ip " + ALL.format(2999201) + "reject tcp " + ALL.format(2999202) + "pass ip " + ALL.format(2999203)
    fine = "".join(f'alert tcp any any -> any 9{i:03} (msg:"fine {i}"; content:"never{i}"; sid:{2999300 + i}; rev:1;)\n' for i in range(30))
    unread = 'alert tcp any any -> any any (msg:"unread"; nosuchword:1; sid:2999204; rev:1;)\n'
    e = engine(); print(rules("hostile", {**RULES, "rules/emerging-worm.rules": hostile + fine + unread})); lab.wait("the new rules", lambda: new(e) and su()["rules"]["rules"] == COUNT + 32, 120)
    s = su(); print(s["rules"], s.get("update")); assert s["rules"]["failed"] == 1 and not s.get("update"), s
    e = engine(); apply('.suricata={mode:"ips"}'); lab.wait("IPS", lambda: on() and su()["mode"] == "ips" and engine() != e, 120)
    assert ask("hi") == "hello", "a rule file stopped all traffic"
    assert ask("GET /thermopylae-test-malware") == "", "a rule file hid malware"

    step("root follows no link in the folder of Suricata's user")
    vm.run("echo mine > /root/victim; chmod 600 /root/victim; setpriv --reuid thermo-suricata --regid thermo-suricata --clear-groups ln -s /root/victim /var/lib/suricata/import.tar.gz.new")
    e = engine(); print(rules("again", RULES)); assert vm.run("cat /root/victim; stat -c '%U %a' /root/victim").split() == ["mine", "root", "600"], "root wrote through a link"
    lab.wait("the restart", lambda: new(e) and su()["rules"]["rules"] == COUNT, 120); e = engine()
    apply(".suricata={}"); lab.wait("IDS", lambda: on() and su()["mode"] == "ids" and engine() != e, 120); e = engine()

    step("a rule turned off")
    apply(f".suricata={{ignore:[{ROOTED}]}}"); lab.wait("the restart", lambda: new(e), 120)
    n = alerts(ROOTED)[0]["count"]; assert ask("id") == "uid=0(root) gid=0(root)"; time.sleep(8)
    assert alerts(ROOTED)[0]["count"] == n, "a rule that is turned off"

    step("IPS: malware is stopped, everything else flows")
    apply('.suricata={mode:"ips"}'); lab.wait("IPS", lambda: on() and su()["mode"] == "ips", 120)
    print(vm.run("nft list table inet thermopylae_ips"))
    assert ask("hi") == "hello" and ask("id") == "uid=0(root) gid=0(root)"
    assert ask("GET /thermopylae-test-malware") == "", "malware got through"
    lab.wait("the alert", lambda: any(x["blocked"] for x in alerts(MALWARE)), 30)
    assert search("pc", tv) == 5, "IPS stops a normal search for a TV"
    assert search("isp", "198.51.100.2") < 5, "IPS does not stop the attack from the internet"
    assert all(a["from"].startswith("198.51.100.1") for a in alerts(SCAN) + alerts(DLINK))
    lab.wait("the counter", lambda: su()["blocked"] > 0, 60)
    assert ask("hi") == "hello" and vm.run("ip netns exec pc ping -c1 -W2 192.0.2.1", check=False)[0] == 0
    print("MEMORY IPS:", int(vm.run(f"systemctl show -P MemoryCurrent {UNIT}")) >> 20, "MiB")

    assert ask("GET /thermopylae-note") == "hello", "a rule that only makes a note stopped a connection"

    step("kinds of traffic: torrents are stopped, Tor is told, and games are still off")
    assert web("uTorrent/3.5") == "hello" and ask("GET /thermopylae-tor") == "hello" and not alerts(TOR)
    e = engine(); apply('.suricata={mode:"ips",kinds:{torrents:"stop",tor:"tell"}}'); lab.wait("the restart", lambda: new(e), 120)
    assert web("uTorrent/3.5") == "", "a torrent client got through"
    assert ask("GET /thermopylae-tor") == "hello" and web("Valve/Steam HTTP Client 1.0") == "hello"
    lab.wait("both alerts", lambda: alerts(TOR) and any(x["blocked"] for x in alerts(TORRENT)), 30); print(alerts(TOR), alerts(TORRENT))
    assert alerts(TOR)[0]["severity"] == 3 and not alerts(TOR)[0]["blocked"] and not alerts(STEAM)

    step("a VPN of a device goes on, also to a server that a rule stops; and the router can be reached")
    vm.run("systemd-run -q --unit udp-echo ip netns exec isp ncat -u -l -k 192.0.2.80 5555 -e /bin/cat")
    udp = lambda: vm.run("echo hi | ip netns exec pc timeout 5 ncat -u -w 3 192.0.2.80 5555", check=False)[1].strip()
    print("UDP:", repr(udp())); assert udp() == "", "the rule does not stop anything, so this proves nothing"
    vm.run("systemctl stop udp-echo", check=False)
    # An address of its own: WireGuard does not answer from one that is only routed there, as 192.0.2.80 is.
    vm.run("""(set -e; ip -n isp addr add 192.0.2.81/32 dev lo; cd /root; for n in pc isp; do wg genkey > $n.key; wg pubkey < $n.key > $n.pub; ip -n $n link add wgt type wireguard; done
ip netns exec isp wg set wgt listen-port 5555 private-key isp.key peer $(cat pc.pub) allowed-ips 10.99.0.2/32
ip netns exec pc wg set wgt private-key pc.key peer $(cat isp.pub) allowed-ips 10.99.0.1/32 endpoint 192.0.2.81:5555
ip -n isp addr add 10.99.0.1/24 dev wgt; ip -n isp link set wgt up; ip -n pc addr add 10.99.0.2/24 dev wgt; ip -n pc link set wgt up)""")
    vpn = lambda: vm.run("ip netns exec pc ping -c 5 -i 0.3 -W 2 10.99.0.1", check=False)[1]
    out = vpn(); print(out); assert " 0% packet loss" in out, "the VPN is cut"
    # The page wants TLS, and says so in plain text: also to a request that would be stopped anywhere else.
    code = vm.run("ip netns exec pc curl -sS -m 5 -o /dev/null -w '%{http_code}' -A thermopylae-test-malware http://10.0.10.1:443/", check=False)[1].strip()
    print("the router's page:", code); assert code == "400", "the router's page is cut"
    vm.run("ip -n pc link del wgt; ip -n isp link del wgt")

    step("left alone: a device and a network, in both modes")
    evil = lambda ns: ask("GET /thermopylae-test-malware", ns=ns)
    mac = vm.run("ip netns exec pc cat /sys/class/net/eth0/address"); e = engine()
    assert ask("hi", ns="iot") == "hello" and evil("pc") == "" and evil("iot") == ""
    apply(f'.suricata={{mode:"ips",except:{{devices:["{mac}"]}}}}'); lab.wait("IPS", lambda: on() and su()["mode"] == "ips", 120); time.sleep(3); lab.wait("IPS", on, 120)
    print(vm.run("nft list chain inet thermopylae_ips forward"))
    assert evil("pc") == "checked in", "the device is not left alone"; assert evil("iot") == "", "the others are"
    apply('.suricata={mode:"ips",except:{networks:["iot"]}}'); assert evil("iot") == "checked in", "the network is not left alone"; assert evil("pc") == "", "the other is"
    def told(ns, ip):
        """Does Suricata tell of malware on this device?"""
        n = sum(a["count"] for a in alerts(MALWARE) if a["from"] == ip); assert evil(ns) == "checked in"; time.sleep(6)
        return sum(a["count"] for a in alerts(MALWARE) if a["from"] == ip) > n
    e = engine(); apply(f'.suricata={{except:{{devices:["{mac}"]}}}}'); lab.wait("IDS", lambda: new(e) and su()["mode"] == "ids", 120)
    assert not told("pc", pc) and told("iot", tv)
    e = engine(); apply('.suricata={except:{networks:["iot"]}}'); lab.wait("the restart", lambda: new(e), 120)
    assert told("pc", pc) and not told("iot", tv)
    apply('.suricata={mode:"ips"}'); lab.wait("IPS", lambda: on() and su()["mode"] == "ips", 120)

    step("when the router says that it blocks, it does: also right after the change, and for many at once")
    for _ in range(4):
        apply(".suricata={}"); lab.wait("IDS", lambda: on() and su()["mode"] == "ids", 120)
        apply('.suricata={mode:"ips"}'); lab.wait("IPS", lambda: on() and su()["mode"] == "ips", 120)
        assert ask("GET /thermopylae-test-malware", 2) == "", "malware got through right after the change"
    many = vm.run("for i in $(seq 40); do (printf 'GET /thermopylae-test-malware\\n' | ip netns exec pc timeout 6 ncat -w 4 192.0.2.80 8000; echo) & done; wait", timeout=60)
    assert "checked in" not in many, f"{many.count('checked in')} of 40 got through"

    step("a crash of Suricata: the router still routes, and Suricata comes back")
    e = engine(); vm.run(f"kill -9 {e}")
    assert ask("hi", 2) == "hello", "no routing without Suricata"
    lab.wait("Suricata again", lambda: new(e), 120)
    assert ask("GET /thermopylae-test-malware") == "", "it does not block after the crash"
    vm.run(f"systemctl stop {UNIT}"); assert ask("hi", 2) == "hello" and ask("GET /thermopylae-test-malware") == "checked in", "routing stops with Suricata"
    vm.run(f"systemctl start {UNIT}"); lab.wait("Suricata", on, 120)
    vm.run("systemctl kill -s KILL thermo-netd"); time.sleep(3); lab.wait("netd", on, 60)
    assert ask("GET /thermopylae-test-malware") == "" and ask("hi") == "hello"

    step("Suricata hangs: traffic flows again soon, and Suricata comes back")
    e = engine(); vm.run(f"kill -STOP {e}"); t = time.time(); gap = 0
    while ask("hi", 2) != "hello": gap = time.time() - t; assert gap < 40, "a hanging Suricata stops all traffic"
    print(f"no traffic for {gap:.0f} s"); lab.wait("Suricata again", lambda: new(e), 120)
    assert ask("GET /thermopylae-test-malware") == "", "it does not block after it hung"
    assert "it is started again" in vm.run(f"journalctl -u {UNIT} --no-pager -o cat"), "something else brought it back"

    step("back to IDS, then remove it")
    apply(".suricata={}"); lab.wait("IDS", lambda: on() and su()["mode"] == "ids", 120)
    assert "thermopylae_ips" not in vm.run("nft list tables") and ask("GET /thermopylae-test-malware") == "checked in"
    print(vm.run("thermo package remove suricata && thermo confirm")); lab.wait("the removal", lambda: not su() and vm.run(f"systemctl is-active {UNIT}", check=False)[1].splitlines()[-1] != "active", 60)
    assert "suricata" not in json.loads(vm.run("thermo show")) and ask("hi") == "hello"
    print(vm.run("thermo package wipe suricata")); assert vm.run("ls -d /var/lib/suricata", check=False)[0] != 0
    assert vm.run("systemctl --failed --no-legend", check=False)[1] == ""
    print("SURICATA TEST PASSED")
finally:
    vm.kill(); httpd.shutdown()
