#!/bin/bash
# Loads the network files that web/src/lib/proxmox.ts writes with ifupdown2, as
# Proxmox VE does, on a pretend host between a provider and a router.
# Usage: tests/proxmox.sh   (needs docker and node; not a part of CI)
set -eu
cd "$(dirname "$0")/.."
dir=$(mktemp -d -p .); trap 'rm -rf "$dir"' EXIT
NODE_NO_WARNINGS=1 node --input-type=module - "$dir" <<'END'
import { writeFileSync } from 'node:fs'
import { stripTypeScriptTypes } from 'node:module'
import { readFileSync } from 'node:fs'
const dir = process.argv[2]
for (const f of ['ip', 'ip6', 'proxmox']) writeFileSync(`${dir}/${f}.mjs`, stripTypeScriptTypes(readFileSync(`web/src/lib/${f}.ts`, 'utf8')).replace(/from '\.\/(\w+)\.ts'/g, "from './$1.mjs'"))
const { pathToFileURL } = await import('node:url')
const p = await import(pathToFileURL(`${dir}/proxmox.mjs`).href)
const bridge = 'auto lo\niface lo inet loopback\n\niface eno1 inet manual\n\nauto vmbr0\niface vmbr0 inet static\n\taddress 45.0.9.10/26\n\tgateway 45.0.9.1\n\tbridge-ports eno1\n\tbridge-stp off\n\tbridge-fd 0\n'
const card = 'auto lo\niface lo inet loopback\n\nauto eno1\niface eno1 inet static\n  address 45.0.9.10\n  netmask 255.255.255.192\n  gateway 45.0.9.1\n'
const plain = p.plainFile('eno1', '45.0.9.10', '45.0.9.1')
const keep = p.parseKeep('22, 8006, 51820/udp').keep, save = (n, t) => writeFileSync(`${dir}/${n}`, t)
for (const [n, before] of Object.entries({ bridge, card, plain })) {
  save(`${n}.0`, before)
  const one = p.toRouter(p.readFile(before), [], true, keep, '', true); save(`${n}.1`, one)
  const two = p.toRouter(p.readFile(one), ['45.0.9.20/32'], true, keep, '', true); save(`${n}.2`, two)
  save(`${n}.3`, p.toRouter(p.readFile(two), ['45.0.9.20/32', '45.30.0.40/29'], true, keep))
  save(`${n}.own`, p.toRouter(p.readFile(one), ['45.0.9.20/32'], false, keep))
  save(`${n}.guests`, p.toGuests(p.readFile(before), ['45.30.0.40/29', '45.0.9.20/32']))
  // Over IPv6 as Hetzner does it: with a /64 on the bridge, with ::1 on the card, and with nothing yet.
  const S = '2001:db8:5::/64', six = before + { bridge: `\niface vmbr0 inet6 static\n\taddress 2001:db8:5::2/64\n\tgateway fe80::1\n`, card: `\niface eno1 inet6 static\n  address 2001:db8:5::1\n  netmask 64\n  gateway fe80::1\n`, plain: '' }[n]
  save(`${n}.6`, six); save(`${n}.6router`, p.toRouter(p.readFile(six), ['45.0.9.20/32'], true, keep, S)); save(`${n}.6gone`, p.toRouter(p.readFile(p.toRouter(p.readFile(six), [], true, keep, S)), [], true, keep)); save(`${n}.6guests`, p.toGuests(p.readFile(six), [], S))
  save(`${n}.cable`, p.onCable(p.readFile(before)))
}
END
cat > "$dir/test.py" <<'END'
import subprocess, sys, time
def sh(c, ok=True):
    r = subprocess.run(c, shell=True, capture_output=True, text=True)
    if ok and r.returncode: sys.exit(f"{c}\n{r.stdout}{r.stderr}")
    return r.stdout.strip()
BUSY = 'warning: cant remove bridge vmbr1, port tap100 is present'  # right: a virtual machine is on it
def load(name, busy=False):
    out = subprocess.run(f"cp /t/{name} /etc/network/interfaces && ip netns exec pve ifreload -a", shell=True, capture_output=True, text=True)
    noise = [l for l in (out.stdout + out.stderr).splitlines() if l.strip() and not (busy and l.strip() == BUSY)]
    print(f"== {name}", *noise, sep="\n   "); assert out.returncode == 0 and not noise, "ifreload complains"
def join(net="172.31.255.2/30", gw="172.31.255.1", bridge="vmbr1"):  # the network card of the router's virtual machine
    sh(f"ip -n pve link set tap100 master {bridge}; ip -n pve link set tap100 up"); sh("ip -n rt addr flush dev wan; ip -n rt route flush table main", False)
    sh(f"ip -n rt addr add {net} dev wan; ip -n rt link set wan up; ip -n rt route add default via {gw} dev wan onlink")
def ask(frm, a, port, udp=False, src=""):
    code = f"""import socket
s=socket.socket(socket.AF_INET,socket.{'SOCK_DGRAM' if udp else 'SOCK_STREAM'});s.settimeout(1.2)
try:
  s.bind(('{src}',0)); s.connect(('{a}',{port})); s.send(b'x'); print(s.recv(99).decode())
except OSError as e: print('-')"""
    return sh(f"ip netns exec {frm} python3 -c \"{code}\"")
def ping(frm, a, src=""): return subprocess.run(["ip", "netns", "exec", frm, "ping", "-6", "-c1", "-W2", *(["-I", src] if src else []), a], capture_output=True).returncode == 0
def check(what, got, want): print(f"   {what}: {got}"); assert got == want, f"{what}: {got}, not {want}"
SERVE = """import socket,sys,threading
def tcp(p):
  s=socket.socket();s.setsockopt(1,2,1);s.bind(('',p));s.listen(9)
  while 1:
    c,a=s.accept();c.send(f'{sys.argv[1]} sees {a[0]} at {c.getsockname()[0]}'.encode());c.close()
def udp(p):
  s=socket.socket(socket.AF_INET,socket.SOCK_DGRAM);s.bind(('',p))
  while 1: d,a=s.recvfrom(99);s.sendto(sys.argv[1].encode(),a)
for p in (22,8006,443,25): threading.Thread(target=tcp,args=(p,)).start()
for p in (51820,53): threading.Thread(target=udp,args=(p,)).start()
"""
open("/serve.py", "w").write(SERVE)
sh("for n in isp pve rt; do ip netns add $n; ip -n $n link set lo up; done; ip link add eno1 netns pve type veth peer name w netns isp; ip link add tap100 netns pve type veth peer name wan netns rt")
sh("ip -n isp link set w up; ip -n isp addr add 45.0.9.1/26 dev w; ip -n isp addr add 9.9.9.9/32 dev lo; ip netns exec rt sysctl -qw net.ipv4.ip_forward=1; mkdir -p /run/network")
for n in ("pve", "rt", "isp"): subprocess.Popen(["ip", "netns", "exec", n, "python3", "/serve.py", {"pve": "host", "rt": "router", "isp": "internet"}[n]])
sh("""ip netns exec isp sysctl -qw net.ipv6.conf.all.forwarding=1; ip -n isp addr add fe80::1/64 dev w nodad; ip -n isp addr add 2001:db8:99::9/128 dev lo; ip netns exec rt sysctl -qw net.ipv6.conf.all.forwarding=1
ip netns add pc; ip -n rt link add lan type veth peer name nic netns pc; ip -n rt link set lan up; ip -n pc link set nic up; ip -n pc addr add 2001:db8:5::abcd/64 dev nic nodad; ip -n pc -6 route add default via 2001:db8:5::1""")
rules = lambda: sh("ip netns exec pve sh -c 'iptables-save -t nat; iptables-save -t raw' | grep ^-A", False)
for kind in sys.argv[1:]:
    # With 1, as with Proxmox VE's own firewall switched on, the rules also see what
    # goes through a bridge, and the kernel cannot send a packet back to where it came from.
    bridged = int(kind != "bridge"); sh(f"ip netns exec pve sysctl -qw net.bridge.bridge-nf-call-iptables={bridged}")
    load(f"{kind}.0"); check("the host", ask("isp", "45.0.9.10", 443), "host sees 45.0.9.1 at 45.0.9.10")
    load(f"{kind}.1"); join()
    for p, who in ((22, "host"), (8006, "host"), (443, "router"), (25, "router")): check(f"port {p}", ask("isp", "45.0.9.10", p, src="9.9.9.9").split(" at ")[0], f"{who} sees 9.9.9.9")
    check("UDP", [ask("isp", "45.0.9.10", p, True) for p in (51820, 53)], ["host", "router"])
    check("out, with the only address", ask("rt", "9.9.9.9", 443), "internet sees 45.0.9.10 at 9.9.9.9")
    check("the host itself goes out", ask("pve", "9.9.9.9", 443), "internet sees 45.0.9.10 at 9.9.9.9")
    check("behind the router, by the public address", [ask("rt", "45.0.9.10", p).split(" sees")[0] for p in (443, 8006)], ["-" if bridged else "router", "host"])
    inner = lambda: sh("ip netns exec pve sh -c 'cat /sys/class/net/*/bridge/vlan_filtering; bridge vlan show' | grep -c -e ^1 -e 2-4094", False)
    check("a bridge for the networks behind the router, with VLANs", inner() != "0", True)
    was = rules(); load(f"{kind}.1"); check("a second reload changes nothing", rules() == was and len(was) > 5, True)
    load(f"{kind}.2"); sh("ip -n rt addr add 45.0.9.20/32 dev wan scope link")
    check("one more address, on the provider's cable (ARP)", ask("isp", "45.0.9.20", 22), "router sees 45.0.9.1 at 45.0.9.20")
    check("it goes out unchanged", ask("rt", "9.9.9.9", 443, src="45.0.9.20"), "internet sees 45.0.9.20 at 9.9.9.9")
    check("the old one works as before", [ask("isp", "45.0.9.10", p).split(" ")[0] for p in (22, 443)], ["host", "router"]); check("rules", rules(), was)
    load(f"{kind}.3"); sh("ip -n isp route replace 45.30.0.40/29 via 45.0.9.10"); sh("for i in 40 43 47; do ip -n rt addr add 45.30.0.$i/32 dev wan scope link; done")
    check("a subnet that the provider sends to the host", [ask("isp", f"45.30.0.{i}", 443) for i in (40, 43, 47)], [f"router sees 45.0.9.1 at 45.30.0.{i}" for i in (40, 43, 47)])
    load(f"{kind}.1"); check("taken away again", [ask("isp", "45.0.9.20", 22), sh("ip -n pve route show proto 84")], ["-", ""])
    load(f"{kind}.own"); check("the host's own address only for itself", [ask("isp", a, 443).split(" ")[0] for a in ("45.0.9.10", "45.0.9.20")], ["host", "router"])
    load(f"{kind}.3"); load(f"{kind}.0", True); check("the old file while the router runs: the host is still there", ask("isp", "45.0.9.10", 22), "host sees 45.0.9.1 at 45.0.9.10")
    load(f"{kind}.1"); sh("ip -n pve link set tap100 nomaster"); load(f"{kind}.0")
    check("the old file, with the router off: nothing is left", [rules() + inner().strip("0"), ask("isp", "45.0.9.10", 443)], ["", "host sees 45.0.9.1 at 45.0.9.10"])
    load(f"{kind}.guests"); join("45.30.0.42/29", "45.30.0.41")
    check("a virtual machine with an address of the subnet", [ask("isp", "45.30.0.42", 443), ask("rt", "9.9.9.9", 443)], ["router sees 45.0.9.1 at 45.30.0.42", "internet sees 45.30.0.42 at 9.9.9.9"])
    join("45.0.9.20/32", "45.0.9.10"); check("and one with a single address", [ask("isp", "45.0.9.20", 443), ask("rt", "9.9.9.9", 443)], ["router sees 45.0.9.1 at 45.0.9.20", "internet sees 45.0.9.20 at 9.9.9.9"])
    sh("ip -n pve link set tap100 nomaster"); load(f"{kind}.0"); load(f"{kind}.cable"); sh("ip -n isp neigh flush all"); join("45.0.9.20/26", "45.0.9.1", "vmbr0")
    check("on the cable", [ask("isp", "45.0.9.20", 443), ask("isp", "45.0.9.10", 443)], ["router sees 45.0.9.1 at 45.0.9.20", "host sees 45.0.9.1 at 45.0.9.10"])
    sh("ip -n pve link set tap100 nomaster"); load(f"{kind}.0"); check("and back", ask("isp", "45.0.9.10", 443), "host sees 45.0.9.1 at 45.0.9.10")
    load(f"{kind}.6"); sh("ip -n isp neigh flush all"); m = sh("cat /sys/class/net/eno1/address", False) or sh("ip netns exec pve cat /sys/class/net/eno1/address"); b = m.split(":")
    # The provider sends the subnet to the address that follows from the card's MAC address.
    sh(f"ip -n isp -6 route replace 2001:db8:5::/64 via fe80::{int(b[0], 16) ^ 2:x}{b[1]}:{b[2]}ff:fe{b[3]}:{b[4]}{b[5]} dev w")
    load(f"{kind}.6router"); join(); sh("ip -n rt addr add fe80::22/64 dev wan nodad; ip -n rt addr add fd5f:41c5:9e07::2/64 dev wan nodad; ip -n rt -6 addr add 2001:db8:5::1/64 dev lan nodad; ip -n rt -6 route replace default via fd5f:41c5:9e07::1 dev wan")
    N = "2001:db8:99::9"
    for again in (0, 1):
        if again: load(f"{kind}.6router")
        time.sleep(2); check("IPv6: internet to the router, to the host, and out from both", [ping("isp", "2001:db8:5::1"), ping("isp", "2001:db8:5::2"), ping("rt", N, "2001:db8:5::1"), ping("pve", N, "2001:db8:5::2")], [True] * 4)
        check("IPv6: a device behind the router; it cannot reach the host by IPv6, only by the private address, as the guide says", [ping("isp", "2001:db8:5::abcd"), not ping("pc", "2001:db8:5::2"), ask("rt", "172.31.255.1", 8006) .startswith("host"), " via fd5f:41c5:9e07::2 " in sh("ip -n pve -6 route get 2001:db8:5::1")], [True] * 4)
        check("IPv4 works as before", [ask("isp", "45.0.9.10", p).split(" ")[0] for p in (22, 443)], ["host", "router"])
    # Hetzner blocks servers that send packets for an unused address back to its gateway.
    back = lambda: [int(sh(f"ip netns exec isp nft list chain ip{v} back c | grep -o 'packets [0-9]*' | cut -d' ' -f2")) for v in ("", "6")]
    sh("ip netns exec isp nft 'table ip back { chain c { type filter hook prerouting priority 0; iifname w ip daddr 45.0.9.20 counter; }; }; table ip6 back { chain c { type filter hook prerouting priority 0; iifname w ip6 daddr 2001:db8:5::/64 counter; }; }'")
    unused = lambda: [ping("isp", "2001:db8:5::dead"), ask("isp", "45.0.9.20", 443)]
    sh("ip -n rt addr del 45.0.9.20/32 dev wan", False); check("unused addresses: no answer, and nothing goes back to the provider", [unused(), back()], [[False, "-"], [0, 0]])
    sh("ip -n pve link set tap100 nomaster"); check("the same with the router off", [unused(), back()], [[False, "-"], [0, 0]])
    load(f"{kind}.6gone"); check("IPv6 taken away again", [sh("ip -n pve -6 route show proto 84"), unused(), back()[1]], ["", [False, "-"], 0]); join()
    sh("ip netns exec isp nft 'delete table ip back; delete table ip6 back'")
    sh("ip -n pve link set tap100 nomaster; ip -n rt -6 addr flush dev wan; ip -n rt -6 addr flush dev lan"); load(f"{kind}.6"); load(f"{kind}.6guests"); sh("ip -n pve link set tap100 master vmbr1; ip -n rt link set wan down; ip -n rt link set wan up; ip -n rt addr add 2001:db8:5::55/64 dev wan nodad; ip -n rt -6 route replace default via fe80::1 dev wan")
    time.sleep(2); check("IPv6: a virtual machine without a router", [ping("isp", "2001:db8:5::55"), ping("rt", N), ping("pve", N)], [True] * 3)
    sh("ip -n pve link set tap100 nomaster")
print("PASSED")
END
# Proxmox VE has a version of its own: it leaves virtual machines on their bridge.
docker build -q -t thermo-ifupdown2 - >/dev/null <<'END'
FROM debian:trixie
RUN apt-get -q update && apt-get -qy install --no-install-recommends bridge-utils ca-certificates curl iptables nftables iproute2 iputils-ping kmod procps python3
RUN curl -fsS -o /usr/share/keyrings/proxmox.gpg https://enterprise.proxmox.com/debian/proxmox-archive-keyring-trixie.gpg
RUN echo 'deb [signed-by=/usr/share/keyrings/proxmox.gpg] http://download.proxmox.com/debian/pve trixie pve-no-subscription' > /etc/apt/sources.list.d/pve.list
RUN apt-get -q update && apt-get -qy install --no-install-recommends ifupdown2 && mkdir -p /etc/iproute2/rt_tables.d && dpkg -s ifupdown2 | grep '^Version: .*pmx'
END
for kind in bridge card plain; do
	tar -C "$dir" -c . | docker run -i --rm --privileged thermo-ifupdown2 sh -c "mkdir /t && tar -x -C /t && timeout 200 python3 -u /t/test.py $kind" > "$dir/$kind.log" 2>&1 &
done
wait
cat "$dir"/*.log
[ "$(cat "$dir"/*.log | grep -c '^PASSED$')" = 3 ] && echo "PROXMOX TEST PASSED"
