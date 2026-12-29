#!/usr/bin/env python3
"""High availability, by hand: two routers share their addresses with VRRP
(keepalived) and sync connections (conntrackd). This is a proof for the design
in issue #15, NOT a product feature, so it is not in run-all.sh; run it by hand.
It measures how long a download, a call-like UDP stream and a long-lived TCP
session (standing for SSH) stop when the master router loses power.

Three VMs share two L2 segments over QEMU multicast sockets: the home network
and the "internet". The tester holds a client (home side) and a server (internet
side) in separate namespaces, so their traffic must pass through a router.
Usage: test_ha.py <raw dev image>
"""
import base64, importlib.util, os, sys, time
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import pexpect
from vm import VM, clone, SLOW, FIRMWARE, CODE, NATIVE

LAN = "230.0.0.11:5011"   # the home network both routers serve
WAN = "230.0.0.22:5022"   # the "internet" side both routers reach
VIP_LAN, VIP_WAN = "10.0.10.1", "203.0.113.10"
HERE = os.path.dirname(os.path.abspath(__file__))


class Node(VM):
    """A VM whose cards sit on named multicast segments, so VMs share an L2 net."""
    def __init__(self, disk, name, segs, mem=2048):
        super().__init__(disk, name, mem=mem, nics=0)
        self.segs = segs

    def spawn(self):
        args = ["-name", self.name, *FIRMWARE, "-accel", "kvm" if NATIVE else "tcg", "-cpu", self.cpu,
                "-m", str(self.mem), "-smp", str(self.cpus), "-display", "none", "-monitor", "none", "-serial", "stdio",
                "-drive", f"if=pflash,format=raw,unit=0,readonly=on,file={CODE}",
                "-drive", f"if=pflash,format=raw,unit=1,file={self.vars}",
                "-drive", f"if=none,id=d0,format=qcow2,file={self.disk},discard=unmap",
                "-device", "virtio-scsi-pci", "-device", "scsi-hd,drive=d0", "-device", "virtio-rng-pci"]
        for i, (seg, mac) in enumerate(self.segs):
            args += ["-netdev", f"socket,id=s{i},mcast={seg}", "-device", f"virtio-net-pci,netdev=s{i},mac={mac}"]
        self.p = pexpect.spawn("qemu-system-x86_64", args, timeout=240 * SLOW, encoding=None)
        self.p.logfile_read = self.log


def router_conf(n):
    """n is 1 or 2: the router's own addresses end in 10+n. The fast path is off:
    offloaded flows skip conntrack, so conntrackd cannot sync them (see the report)."""
    return ('{"version":1,"fast_path":"off",'
            f'"ports":[{{"name":"wan1","mac":"52:54:00:0{n}:00:01","role":"wan"}},'
            f'{{"name":"lan1","mac":"52:54:00:0{n}:00:02","role":"lan","network":"lan"}}],'
            f'"networks":[{{"name":"lan","vlan":1,"address":"10.0.10.1{n}/24","management":true}}],'
            f'"wans":[{{"port":"wan1","path":1,"addressing":"static","address":"203.0.113.1{n}/24",'
            '"gateway":"203.0.113.1","check":["203.0.113.1"]}]}')


def keepalived_conf(state, prio):
    return f"""global_defs {{
  enable_script_security
  script_user root
}}
vrrp_sync_group HA {{
  group {{
    LAN
    WAN
  }}
  notify_master "/etc/keepalived/to_master.sh"
}}
vrrp_instance LAN {{
  state {state}
  interface br0.1
  virtual_router_id 11
  priority {prio}
  advert_int 1
  virtual_ipaddress {{ {VIP_LAN}/24 }}
}}
vrrp_instance WAN {{
  state {state}
  interface wan1
  virtual_router_id 22
  priority {prio}
  advert_int 1
  virtual_ipaddress {{ {VIP_WAN}/24 }}
}}
"""


def conntrackd_conf(self_ip, peer_ip):
    return f"""Sync {{
  Mode FTFW {{ }}
  UDP {{
    IPv4_address {self_ip}
    IPv4_Destination_Address {peer_ip}
    Port 3780
    Interface br0.1
    Checksum on
  }}
}}
General {{
  UNIX {{ Path /var/run/conntrackd.ctl }}
  HashSize 32768
  HashLimit 131072
  Systemd off
  Filter From Userspace {{ Protocol Accept {{ TCP
      UDP
      ICMP
    }}
  }}
}}
"""


# nftables added by hand: let VRRP and conntrackd through thermo's own input
# chain (a drop in any base chain at a hook is final, so this must live inside
# thermo's chain), and make outgoing connections share one WAN address, so the
# other router can carry them on.
def apply_ha_nft(v):
    v.run('nft insert rule inet thermopylae input ip protocol vrrp accept')
    v.run('nft insert rule inet thermopylae input iifname "br0.1" udp dport 3780 accept')
    v.run(f'nft -f - <<\'EOF\'\ntable inet ha {{\n'
          f'  chain ha_snat {{ type nat hook postrouting priority 90; policy accept;\n'
          f'    oifname "wan1" ip saddr 10.0.10.0/24 snat ip to {VIP_WAN}\n  }}\n}}\nEOF')


def main(raw):
    A = Node(clone(raw, "/work/vm/ha-a.qcow2"), "A", [(WAN, "52:54:00:01:00:01"), (LAN, "52:54:00:01:00:02")])
    B = Node(clone(raw, "/work/vm/ha-b.qcow2"), "B", [(WAN, "52:54:00:02:00:01"), (LAN, "52:54:00:02:00:02")])
    T = Node(clone(raw, "/work/vm/ha-t.qcow2"), "T", [(LAN, "52:54:00:11:00:01"), (WAN, "52:54:00:11:00:02")])
    try:
        for v in (A, B, T):
            v.start()
        for v in (A, B, T):
            v.login(timeout=180)
        print("== both routers get their base configuration")
        for v, n in ((A, 1), (B, 2)):
            v.run(f"cat > /root/c.json <<'EOF'\n{router_conf(n)}\nEOF")
            v.run("thermo apply /root/c.json && thermo confirm", timeout=90)

        print("== the tester: a client on the home side, a server on the internet side")
        T.run("ip netns add client; ip netns add server")
        T.run("for d in $(ls /sys/class/net | grep -v lo); do m=$(cat /sys/class/net/$d/address); "
              "[ $m = 52:54:00:11:00:01 ] && ip link set $d netns client name eth0; "
              "[ $m = 52:54:00:11:00:02 ] && ip link set $d netns server name eth0; done")
        T.run(f"ip -n client addr add 10.0.10.5/24 dev eth0; ip -n client link set eth0 up; ip -n client route add default via {VIP_LAN}")
        T.run("ip -n server addr add 203.0.113.1/24 dev eth0; ip -n server link set eth0 up")
        T.run("echo %s | base64 -d > /root/flows.py" % base64.b64encode(open(f"{HERE}/lab/ha_flows.py", "rb").read()).decode())

        print("== VRRP and conntrackd, configured by hand on each router")
        for v, n, state, prio in ((A, 1, "MASTER", 150), (B, 2, "BACKUP", 100)):
            self_ip, peer_ip = f"10.0.10.1{n}", f"10.0.10.1{3 - n}"
            v.run("sysctl -qw net.netfilter.nf_conntrack_events=1 net.netfilter.nf_conntrack_tcp_be_liberal=1 2>/dev/null; true")
            v.run(f"mkdir -p /etc/keepalived /etc/conntrackd; cat > /etc/keepalived/keepalived.conf <<'EOF'\n{keepalived_conf(state, prio)}\nEOF")
            v.run("cat > /etc/keepalived/to_master.sh <<'EOF'\n#!/bin/sh\nC=\"conntrackd -C /etc/conntrackd/conntrackd.conf\"\n$C -c\n$C -f\n$C -R\nEOF\nchmod 755 /etc/keepalived/to_master.sh")
            v.run(f"cat > /etc/conntrackd/conntrackd.conf <<'EOF'\n{conntrackd_conf(self_ip, peer_ip)}\nEOF")
            apply_ha_nft(v)
            v.run("systemd-run -q --unit ha-conntrackd conntrackd -C /etc/conntrackd/conntrackd.conf")
            v.run("systemd-run -q --unit ha-keepalived keepalived -f /etc/keepalived/keepalived.conf -n")
        assert "active" in A.run("sleep 2; systemctl is-active ha-keepalived", check=False)[1]
        time.sleep(6)

        def wan_holder():
            for v in (A, B):
                if VIP_WAN in v.run("ip -br addr show wan1", check=False)[1]:
                    return v
            return None
        m = wan_holder()
        assert m is A, f"the master should hold the WAN address, holder is {m and m.name}"
        assert VIP_LAN in A.run("ip -br addr show br0.1"), "the master holds the home address too"
        print("== the client reaches the server through the shared address")
        T.run("systemd-run -q --unit flows-server ip netns exec server python3 /root/flows.py server; sleep 1")
        # A TCP connection through the router, retried while VRRP and ARP settle.
        end = time.time() + 25
        while "newconn-ok" not in T.run("ip netns exec client timeout 4 bash -c 'echo x > /dev/tcp/203.0.113.1/90' && echo newconn-ok", check=False)[1]:
            assert time.time() < end, "the client never reached the server through the shared address: " + \
                A.run("ip -4 -br addr; conntrack -L 2>/dev/null | grep 10.0.10.5 | head -2", check=False)[1]
            time.sleep(2)
        # The server must see the one shared WAN address, whichever router is forwarding.
        src = T.run("ip netns exec server timeout 4 python3 -c \"import socket;s=socket.create_server(('203.0.113.1',7777));print(s.accept()[0].getpeername()[0])\" & "
                    "sleep 1; ip netns exec client timeout 2 bash -c 'echo hi > /dev/tcp/203.0.113.1/7777'; wait", timeout=20)
        assert VIP_WAN in src, f"the server should see the shared WAN address, saw: {src.splitlines()[-1]}"
        synced = int(B.run("conntrackd -C /etc/conntrackd/conntrackd.conf -e ct 2>/dev/null | grep -c .", check=False)[1] or 0)
        assert synced > 0, "conntrackd did not sync any connection to the backup"
        print(f"   backup has {synced} synced connections")

        print("== the client starts a download, a call and a long-lived session")
        T.run("systemd-run -q --unit flows-client bash -c 'ip netns exec client python3 /root/flows.py client 40 > /root/measure.out 2>&1'")
        time.sleep(10)

        print(">>> the master loses power")
        t0 = time.time()
        A.kill()
        took = None
        while time.time() - t0 < 15:
            if VIP_WAN in B.run("ip -br addr show wan1", check=False)[1]:
                took = time.time() - t0
                break
            time.sleep(0.3)
        assert took is not None, "the backup never took over the address"
        print(f"== the backup took over the addresses after {took:.1f} s")
        # A brand-new connection through the backup must work soon after the takeover.
        end = time.time() + 15
        while "newconn-ok" not in T.run("ip netns exec client timeout 4 bash -c 'echo x > /dev/tcp/203.0.113.1/90' && echo newconn-ok", check=False)[1]:
            assert time.time() < end, "the backup does not route new connections after failover"
            time.sleep(1)
        print("== a new connection through the backup works")

        T.run("while systemctl is-active -q flows-client; do sleep 1; done", timeout=60)
        out = T.run("cat /root/measure.out")
        print("== measured stalls (seconds a flow stopped; -1 means the flow was reset) ==")
        print(out)
        stalls = {line.split()[0]: line.split("max_stall_s=")[1].split()[0]
                  for line in out.splitlines() if "max_stall_s" in line}
        # What reliably holds: the takeover is quick, and the stateless call flows again soon after.
        assert took < 8, f"takeover took too long: {took:.1f} s"
        assert 0 <= float(stalls.get("call", -1)) < 8, f"the UDP call did not recover: {stalls.get('call')}"
        print(f"\nSUMMARY: VRRP takeover {took:.1f} s; UDP call stall {stalls.get('call')} s; "
              f"download {stalls.get('download')}; session {stalls.get('session')} "
              "(-1 = the established TCP flow was reset and had to reconnect).")
        print("HA TEST PASSED")
    finally:
        for v in (A, B, T):
            v.kill()


if __name__ == "__main__":
    main(sys.argv[1])
