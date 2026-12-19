#!/usr/bin/env python3
"""How fast the router forwards: plain routing, NAT, PPPoE, WireGuard and shaping,
each with 1, 2 and 4 processors. Not part of run-all.sh: it takes about 25
minutes, and its numbers depend on the host, so it measures and does not judge.

Usage: throughput.py <raw dev image> [processor counts]    (default: 1 2 4)
       SECONDS_PER_TEST=10 and SHAPE_KBIT=1000000 change the defaults;
       ONLY="nat pppoe" measures only the scenarios whose names start so.

Two VMs on this host's KVM: the router, and a traffic VM with 4 processors.
The traffic VM's network namespaces are the far ends: a PC on the LAN, a server
on a second network, and the internet provider on the WAN. Each link is a pair
of tap devices on a bridge of its own, so generating traffic takes nothing from
the router's processors. vhost-net is used when the host has it.

Every scenario is measured three ways, from the PC: TCP to the far end and back
(4 streams each), and UDP with 64-byte payloads, which counts packets rather
than bytes. Over each test, the host counts the packets it delivers to the
router's ports, and the router's kernel accounts its processor time. That is
read before and after the test, never during it: a saturated router runs its
own programs late, so it can't report while it is busy.
Results: a table on stdout, and every number in /work/throughput.json."""
import json, os, platform, subprocess, sys, time
from vm import NATIVE, VM, clone, step

if not NATIVE:
    sys.exit("throughput.py needs KVM: emulated numbers would say nothing about the router")
raw = sys.argv[1]
COUNTS = [int(c) for c in sys.argv[2:]] or [1, 2, 4]
SECONDS = int(os.environ.get("SECONDS_PER_TEST", "10"))
SHAPE_KBIT = int(os.environ.get("SHAPE_KBIT", "1000000"))
VHOST = os.access("/dev/vhost-net", os.R_OK | os.W_OK)
TRAFFIC_CPUS = 4
ONLY = os.environ.get("ONLY", "").split()

# link: (router's MAC, traffic VM's MAC)
LINKS = {"wan": ("02:00:00:00:01:01", "02:00:00:00:02:01"),
         "lan": ("02:00:00:00:01:02", "02:00:00:00:02:02"),
         "srv": ("02:00:00:00:01:03", "02:00:00:00:02:03")}
# Each far end is asked on an address of the interface the traffic arrives on:
# a UDP server answers from the address its route chooses, and NAT would not
# recognise an answer from any other.
SERVER, PROVIDER, PPP_PEER, TUNNEL_PEER = "10.0.20.10", "198.51.100.1", "198.18.5.1", "10.64.0.1"

BASE = {
    "version": 1, "hostname": "bench",
    "ports": [{"name": "wan1", "mac": LINKS["wan"][0], "role": "wan"},
              {"name": "lan1", "mac": LINKS["lan"][0], "role": "lan", "network": "lan"},
              {"name": "lan2", "mac": LINKS["srv"][0], "role": "lan", "network": "srv"}],
    "networks": [{"name": "lan", "vlan": 10, "address": "10.0.10.1/24", "management": True},
                 {"name": "srv", "vlan": 20, "address": "10.0.20.1/24"}],
    "wans": [{"port": "wan1", "path": 1, "addressing": "static", "address": "198.51.100.2/24",
              "gateway": "198.51.100.1", "check": ["198.51.100.1"]}],
    "firewall": [{"from": "lan", "to": "srv", "action": "accept"}],
}

# The far ends. Test keys and a test password, made here and thrown away.
TRAFFIC_SETUP = r"""
set -e
dev() { for d in /sys/class/net/*; do [ "$(cat $d/address)" != "$1" ] || basename $d; done; }
put() { d=$(dev $1); [ -n "$d" ] || { echo "no network card with $1"; exit 1; }; ip netns add $2; ip link set $d netns $2; ip -n $2 link set $d name eth0
        ip -n $2 link set eth0 up; ip -n $2 link set lo up; }
put %(wan)s isp; ip -n isp addr add 198.51.100.1/24 dev eth0
put %(lan)s pc;  ip -n pc addr add 10.0.10.10/24 dev eth0; ip -n pc route add default via 10.0.10.1
put %(srv)s srv; ip -n srv addr add 10.0.20.10/24 dev eth0; ip -n srv route add default via 10.0.20.1
ip netns exec isp iperf3 -s -D; ip netns exec srv iperf3 -s -D
cd /root; umask 077; wg genkey > isp.key; wg genkey > router.key
ip -n isp link add wg0 type wireguard
ip netns exec isp wg set wg0 listen-port 51820 private-key isp.key peer "$(wg pubkey < router.key)" allowed-ips 10.64.0.2/32
ip -n isp addr add 10.64.0.1/24 dev wg0; ip -n isp link set wg0 up
printf '"bench" * "bench-only" *\n' | tee /etc/ppp/pap-secrets > /etc/ppp/chap-secrets
printf 'auth\nrequire-chap\nname isp\nlcp-echo-interval 3\nlcp-echo-failure 3\nnodefaultroute\nnoipv6\n' > /root/pppoe-server
""" % {k: v[1] for k, v in LINKS.items()}


def scenarios(keys):
    """name, where the PC sends to, the router's configuration, what the traffic VM must run."""
    def conf(**change):
        c = json.loads(json.dumps(BASE)); c.update(change); return c
    shaped = conf(); shaped["wans"][0].update(down_kbit=SHAPE_KBIT, up_kbit=SHAPE_KBIT)
    tunnel = conf(vpns=[{"name": "tunnel", "path": 2, "via": "wan1", "endpoint": "198.51.100.1:51820",
                         "public_key": keys["isp"], "private_key": keys["router"],
                         "address": "10.64.0.2", "check": ["10.64.0.1"]}],
                  rules=[{"network": "lan", "via": "tunnel"}])
    pppoe = conf(); pppoe["wans"][0] = {"port": "wan1", "path": 1, "addressing": "pppoe", "username": "bench",
                                        "password": "bench-only", "check": ["198.18.5.1"]}
    serve = ("systemd-run -q --unit pppoe-server ip netns exec isp pppoe-server -F -k "
             "-g \"$(ls /usr/lib64/pppd/*/pppoe.so)\" -I eth0 -O /root/pppoe-server -L 198.18.5.1 -R 198.18.5.2 -N 2")
    return [("routing", SERVER, conf(), ""),
            ("nat", PROVIDER, conf(), ""),
            (f"shaping {SHAPE_KBIT // 1000} Mbit/s", PROVIDER, shaped, ""),
            ("wireguard", TUNNEL_PEER, tunnel, ""),
            ("pppoe", PPP_PEER, pppoe, serve)]


TESTS = [("TCP up", "-P 4"), ("TCP down", "-P 4 -R"), ("UDP 64 B", "-u -l 64 -b 0 -P 4")]
if os.environ.get("TESTS"):  # for finding out: TESTS="name=args;name=args"
    TESTS = [tuple(t.split("=", 1)) for t in os.environ["TESTS"].split(";")]


def sh(cmd):
    subprocess.run(cmd, shell=True, check=True)


def links(up):
    """One bridge per link on this host, with the traffic VM's tap on it."""
    for l in LINKS:
        sh(f"ip link del tp-{l} 2>/dev/null; ip link del tpr-{l} 2>/dev/null; ip link del tpt-{l} 2>/dev/null; true")
        if up:
            sh(f"ip link add tp-{l} type bridge && ip link set tp-{l} up")
    if up:
        taps("t", TRAFFIC_CPUS)


def taps(side, queues):
    """The VM's taps, made anew: QEMU opens a multi-queue tap only with more than one queue."""
    for l in LINKS:
        sh(f"ip link del tp{side}-{l} 2>/dev/null; ip tuntap add tp{side}-{l} mode tap {'multi_queue' if queues > 1 else ''} "
           f"&& ip link set tp{side}-{l} master tp-{l} up")


def nics(side, queues):
    args = []
    for i, (l, macs) in enumerate(LINKS.items()):
        mac = macs[0] if side == "r" else macs[1]
        args += ["-netdev", f"tap,id=t{i},ifname=tp{side}-{l},script=no,downscript=no,queues={queues}" + (",vhost=on" if VHOST else ""),
                 "-device", f"virtio-net-pci,netdev=t{i},mac={mac}" + (f",mq=on,vectors={2 * queues + 2}" if queues > 1 else "")]
    return args


def put(vm, path, text):
    vm.run(f"cat > {path} <<'END_OF_FILE'\n{text}\nEND_OF_FILE")


def guest_cpu(router):
    """The router's processor time, in ticks of 1/100 s, from its kernel's own
    accounts. Read before and after a test: during one, a saturated router
    runs its programs late, but its kernel keeps counting."""
    return [int(x) for x in router.run("head -1 /proc/stat").split()[1:]]


def host_rx():
    """Packets the host has delivered to the router's ports, from the router's taps."""
    rx = 0
    for l in LINKS:
        with open(f"/sys/class/net/tpr-{l}/statistics/tx_packets") as f:
            rx += int(f.read())
    return rx


def measure(router, traffic, target, args, cpus):
    c0, r0 = guest_cpu(router), host_rx()
    traffic.run(f"rm -f /tmp/r.json; (ip netns exec pc iperf3 -c {target} -t {SECONDS} -J {args} > /tmp/r.json 2>&1 &)")
    out = traffic.run(f"for i in $(seq {SECONDS + 30}); do jq -eM '.error // .end.sum_received // .end.sum' >/dev/null 2>&1 < /tmp/r.json && break; sleep 1; done; "
                      "jq -cM '{error, received: .end.sum_received, sum: .end.sum}' < /tmp/r.json || tail -c 600 /tmp/r.json",
                      timeout=SECONDS + 60)
    try:
        r = json.loads(out.splitlines()[-1])
    except (ValueError, IndexError):
        raise AssertionError(f"iperf3 gave no result:\n{out}")
    if r.get("error"):
        raise AssertionError(f"iperf3: {r['error']}")
    r1, c1 = host_rx(), guest_cpu(router)
    received = r["received"] or r["sum"]            # newer iperf3 reports UDP under sum_received too
    ticks = cpus * received["seconds"] * 100        # what all processors had, during the test
    idle = (c1[3] + c1[4]) - (c0[3] + c0[4])        # idle and iowait
    m = {"cpu_percent": round(min(100, 100 * (sum(c1) - sum(c0) - idle) / ticks), 1),
         "softirq_percent": round(min(100, 100 * (c1[6] - c0[6]) / ticks), 1),
         "router_pps": round((r1 - r0) / received["seconds"])}
    m["gbit"] = round(received["bits_per_second"] / 1e9, 3)
    if "-u" in args.split():
        # The receiver's record ("sender": false): the highest sequence number it
        # saw, less the gaps. The sender's record counts what was sent.
        u = next(x for x in (r["received"], r["sum"]) if x and "lost_packets" in x and not x.get("sender"))
        got = u["packets"] - u["lost_packets"]
        m.update(received_pps=round(got / u["seconds"]), loss_percent=round(100 * u["lost_packets"] / max(1, u["packets"]), 1))
    return m


def reachable(traffic, target):
    traffic.run(f"(for i in $(seq 90); do ip netns exec pc ping -c1 -W1 {target} >/dev/null && exit 0; sleep 1; done; exit 1)", timeout=120)


host = {"cpu": subprocess.run("grep -m1 'model name' /proc/cpuinfo | cut -d: -f2", shell=True, capture_output=True, text=True).stdout.strip(),
        "host_cpus": os.cpu_count(), "kernel": platform.release(), "vhost_net": VHOST, "seconds_per_test": SECONDS,
        "qemu": subprocess.run(["qemu-system-x86_64" if platform.machine() == "x86_64" else "qemu-system-aarch64", "--version"],
                               capture_output=True, text=True).stdout.splitlines()[0]}
print(json.dumps(host), flush=True)
results, traffic, router = [], None, None
try:
    links(True)
    step("traffic VM")
    traffic = VM(clone(raw, "/work/vm/tp-traffic.qcow2"), "tp-traffic", cpus=TRAFFIC_CPUS, nics=0, extra=nics("t", TRAFFIC_CPUS))
    traffic.start().login(); traffic.wait_booted(); traffic.run("dmesg -n 1")
    put(traffic, "/root/setup", TRAFFIC_SETUP); traffic.run("bash /root/setup")
    keys = {"isp": traffic.run("wg pubkey < /root/isp.key"), "router": traffic.run("cat /root/router.key")}
    for n in COUNTS:
        step(f"router with {n} processor{'s' * (n > 1)}")
        taps("r", n)
        router = VM(clone(raw, "/work/vm/tp-router.qcow2"), "tp-router", cpus=n, nics=0, extra=nics("r", n))
        router.start().login(); router.wait_booted(); router.run("dmesg -n 1")
        for name, target, conf, serve in scenarios(keys):
            if ONLY and not any(name.startswith(o) for o in ONLY):
                continue
            traffic.run("systemctl stop pppoe-server 2>/dev/null; systemctl reset-failed pppoe-server 2>/dev/null; true")
            if serve:
                traffic.run(serve)
            put(router, "/root/bench.json", json.dumps(conf))
            router.run("thermo apply /root/bench.json && thermo confirm", timeout=240)
            reachable(traffic, target)
            if name.startswith("shaping"):
                print(router.run("tc qdisc show dev wan1 | head -3"))
            for test, args in TESTS:
                for attempt in range(1, 4):
                    try:
                        m = measure(router, traffic, target, args, n)
                        break
                    except AssertionError as e:
                        # A flood can starve iperf3's own control connection.
                        print(f"RETRY: {name}, {test} (attempt {attempt} of 3): {e}", flush=True)
                        if attempt == 3:
                            raise
                        traffic.run("sleep 3")
                m.update(cpus=n, scenario=name, test=test, attempts=attempt); results.append(m)
                print(json.dumps(m), flush=True)
        router.kill(); router = None
        traffic.run("systemctl stop pppoe-server 2>/dev/null; true")
finally:
    for v in (router, traffic):
        if v:
            v.kill()
    links(False)
    with open("/work/throughput.json", "w") as f:
        json.dump({"host": host, "results": results}, f, indent=1)

print(f"\nRouter: KVM, virtio-net over taps, vhost-net {'on' if VHOST else 'off'}; {SECONDS} s per test.")
print("Gbit/s: what arrived at the far end. Router pps: packets the host delivered to its ports, both directions.")
print("CPU: busy share of all the router's processors over the test; softirq: the part spent in packet processing.\n")
print("| CPUs | Scenario | Test | Gbit/s | Router pps | UDP received pps | UDP loss | CPU | softirq |")
print("|---|---|---|---|---|---|---|---|---|")
for m in results:
    udp = "received_pps" in m
    print(f"| {m['cpus']} | {m['scenario']} | {m['test']} | {m['gbit']:.2f} | {m['router_pps']:,} | "
          f"{format(m['received_pps'], ',') if udp else ''} | {str(m['loss_percent']) + '%' if udp else ''} | "
          f"{m['cpu_percent']}% | {m['softirq_percent']}% |")
print("\nTHROUGHPUT MEASURED")
