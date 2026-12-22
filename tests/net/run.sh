#!/bin/bash
# Multi-WAN, policy routing and kill-switch test for tests/net/example.nft
# (Phase 2, sections 4 and 5). Runs as root on our kernel; test_net.py does that in a VM.
#
#   c10 c20 c50 c30 --- br0 [router r] --- wan0 ------ isp1
#                                      \-- wan1 ------ isp2
#                                      \-- wg-mullvad  vpn   (a plain link with that name)
# Each far side owns all of 192.0.2.0/24 and answers with its own name and the source it saw.
set -uo pipefail
cd "$(dirname "$0")" || exit 1; fails=0
ok()   { echo "ok    $1"; }
bad()  { echo "FAIL  $1"; fails=$((fails+1)); }
is()   { if [ "$2" = "$3" ]; then ok "$1"; else bad "$1: expected [$3], got [$2]"; fi; }
r()    { ip netns exec r "$@"; }
get()  { timeout 3 ip netns exec "$1" python3 client.py "$2" "$3" 2>/dev/null || echo none; }
sent() { ip netns exec "$1" nft list chain inet cap in | grep -oP "$2 counter packets \K[0-9]+"; }

cleanup() { pkill -f 'server.py' ; for n in r isp1 isp2 vpn c10 c20 c50 c30; do ip netns del $n; done; } 2>/dev/null
cleanup; trap cleanup EXIT
for n in r isp1 isp2 vpn c10 c20 c50 c30; do ip netns add $n; ip -n $n link set lo up; done

# --- the ruleset must load before any interface exists (boot, or a missing VPN)
if r nft -f example.nft; then ok "ruleset loads with no interfaces present"; else bad "ruleset loads with no interfaces present"; fi

# --- topology
r sysctl -qw net.ipv4.ip_forward=1 net.ipv6.conf.all.forwarding=1 net.ipv4.conf.all.rp_filter=2 net.ipv4.conf.default.rp_filter=2 \
  net.ipv4.conf.all.src_valid_mark="${SRC_VALID_MARK:-1}"
far() { # ns interface router-ip far-ip
  ip link add "$2" netns r type veth peer name u0 netns "$1"
  ip -n r addr add "$3" dev "$2"; ip -n r link set "$2" up
  ip -n "$1" addr add "$4" dev u0; ip -n "$1" link set u0 up
  ip -n "$1" route add local 192.0.2.0/24 dev lo
  ip -n "$1" -6 addr add 2001:db8:ffff::80/128 dev lo nodad
  ip netns exec "$1" nft -f - <<N
table inet cap { chain in { type filter hook prerouting priority -300; policy accept;
  iifname "u0" ip daddr 192.0.2.0/24 counter
  iifname "u0" ip6 daddr 2001:db8:ffff::/48 counter
}
}
N
  ip netns exec "$1" python3 server.py "$1" 443 587 & }
far isp1 wan0 198.51.100.10/24 198.51.100.1/24
far isp2 wan1 100.65.0.10/24 100.65.0.1/24
far vpn  wg-mullvad 10.99.0.2/24 10.99.0.1/24
ip -n r link add br0 type bridge vlan_filtering 1; ip -n r link set br0 up
lan() { # ns vlan ip gateway
  ip link add "p$1" netns r type veth peer name eth0 netns "$1"
  ip -n r link set "p$1" master br0 up
  r bridge vlan del dev "p$1" vid 1; r bridge vlan add dev "p$1" vid "$2" pvid untagged
  r bridge vlan add dev br0 vid "$2" self
  ip -n r link show "br0.$2" >/dev/null 2>&1 || {
    ip -n r link add link br0 name "br0.$2" type vlan id "$2"
    ip -n r addr add "$4/24" dev "br0.$2"; ip -n r -6 addr add "2001:db8:$2::1/64" dev "br0.$2" nodad; ip -n r link set "br0.$2" up; }
  ip -n "$1" addr add "$3/24" dev eth0; ip -n "$1" -6 addr add "2001:db8:$2::${3##*.}/64" dev eth0 nodad
  ip -n "$1" link set eth0 up
  ip -n "$1" route add default via "$4"; ip -n "$1" -6 route add default via "2001:db8:$2::1"; }
lan c10 10 10.0.10.10 10.0.10.1
lan c20 20 10.0.20.10 10.0.20.1
lan c50 20 10.0.20.50 10.0.20.1
lan c30 30 10.0.30.10 10.0.30.1
ip netns exec c20 python3 server.py c20 443 &

# --- routing: section 4.2
routes() { for x in "1001 198.51.100.1 wan0" "1002 100.65.0.1 wan1" "1016 10.99.0.1 wg-mullvad"; do set -- $x
  ip -n r route replace default via "$2" dev "$3" table "$1" 2>/dev/null
  ip -n r route replace unreachable default metric 4294967295 table "$1"
  ip -n r -6 route replace unreachable default metric 4294967295 table "$1"; done; }
routes
# A working IPv6 way out through WAN1, so that a leak would really be seen.
ip -n isp1 -6 addr add 2001:db8:bad::1/64 dev u0 nodad; ip -n r -6 addr add 2001:db8:bad::2/64 dev wan0 nodad
ip -n r -6 route add default via 2001:db8:bad::1 dev wan0 onlink
for f in -4 -6; do
  ip -n r $f rule add pref 200 lookup main suppress_prefixlength 0
  for p in 1 2 16; do ip -n r $f rule add pref $((1000+p)) fwmark $p/0xff lookup $((1000+p)); done
done
ip -n r route add default via 198.51.100.1 dev wan0
if r nft -f - <<< "flush ruleset
$(cat example.nft)"; then ok "ruleset reloads"; else bad "ruleset reloads"; fi
sleep 2

# --- policy routing
is "host rule: 10.0.20.50 uses WAN2"     "$(get c50 192.0.2.80 443)" "isp2 100.65.0.10"
is "port rule: TCP 587 uses WAN1"        "$(get c50 192.0.2.81 443; get c20 192.0.2.80 587)" $'isp2 100.65.0.10\nisp1 198.51.100.10'
is "VLAN 30 uses the VPN"                "$(get c30 192.0.2.80 443)" "vpn 10.99.0.2"
r nft add element inet thermopylae dns_streaming '{ 192.0.2.7 timeout 60s }'
is "DNS set sends the address to WAN2"   "$(get c10 192.0.2.7 443)" "isp2 100.65.0.10"
# 60 to 80 %. The hash of both addresses decides, with a new seed for each ruleset: two devices to 200
# addresses make 400 connections, where chance alone fails about once in 100,000 runs, not once in 500.
n1=0; n2=0
for c in c10 c20; do for i in $(seq 10 209); do case $(get $c 192.0.2.$i 443) in isp1*) n1=$((n1+1));; isp2*) n2=$((n2+1));; esac; done; done
echo "      400 connections: WAN1=$n1 WAN2=$n2"
if [ $((n1+n2)) = 400 ] && [ $n1 -ge 240 ] && [ $n1 -le 320 ]; then ok "both WANs used at once, near 70/30"; else bad "both WANs used at once, near 70/30"; fi

# --- inbound
is "port forward on WAN1 reaches the server" "$(get isp1 198.51.100.10 8443)" "c20 198.51.100.1"
ip -n isp2 route add 10.0.20.0/24 via 100.65.0.10
is "unsolicited WAN2 to LAN is dropped"  "$(get isp2 10.0.20.10 443)" none
is "guest to office is dropped"          "$(get c30 10.0.10.10 443)" none

# --- failover
long=$(mktemp); ip netns exec c50 python3 client.py 192.0.2.80 443 hold > "$long" 2>&1 & hold=$!
sleep 1; ip -n r link set wan0 down
r nft -f - <<'N'
flush chain inet thermopylae group_default
add rule inet thermopylae group_default ct mark set 0x02
N
r conntrack -D --mark 1/0xff >/dev/null 2>&1
bad1=0; for i in $(seq 10 60); do [ "$(get c10 192.0.2.$i 443)" = "isp2 100.65.0.10" ] || bad1=$((bad1+1)); done
is "WAN1 down: new connections all use WAN2" "$bad1" 0
wait $hold; is "WAN1 down: a live WAN2 connection survives" "$(tail -1 "$long")" "still isp2"; rm -f "$long"

# --- kill-switch: nothing from VLAN 30 may ever reach an ISP
ip -n r link set wan0 up; routes; ip -n r route replace default via 198.51.100.1 dev wan0; sleep 1
ip -n r -6 addr replace 2001:db8:bad::2/64 dev wan0 nodad; ip -n r -6 route replace default via 2001:db8:bad::1 dev wan0 onlink
is "IPv6 from the router itself gets out" "$(get r 2001:db8:ffff::80 443)" "isp1 2001:db8:bad::2"
# The last packets of the allowed connections above must not count as a leak: wait until none come any more.
seen() { echo "$(sent isp1 192.0.2.0/24)/$(sent isp2 192.0.2.0/24) $(sent isp1 2001:db8:ffff::/48)/$(sent isp2 2001:db8:ffff::/48)"; }
for _ in $(seq 20); do now=$(seen); sleep 1; [ "$now" = "$(seen)" ] && break; done; read -r b4 b6 <<< "$now"
[ "${b6%/*}" -gt 2 ] && ok "IPv6 leak counter counts ($b6)" || bad "IPv6 leak counter counts ($b6)"
case $b4$b6 in *//*|/*|*/) bad "leak counters are readable";; esac
[ "${b4%/*}" -gt 50 ] && ok "leak counter counts (WAN1/WAN2 so far: $b4)" || bad "leak counter counts"
is "IPv6 from VLAN 30 is blocked"        "$(get c30 2001:db8:ffff::80 443)" none
ip -n r link set wg-mullvad down
is "VPN down: VLAN 30 is blocked"        "$(get c30 192.0.2.80 443)" none
ip -n r link del wg-mullvad
is "VPN interface gone: VLAN 30 is blocked" "$(get c30 192.0.2.80 443)" none
# Worst case: the routes are wrong too and point at an ISP.
ip -n r route replace default via 198.51.100.1 dev wan0 table 1016
ip -n r -6 route replace default via 2001:db8:bad::1 dev wan0 onlink table 1016
is "VPN gone and routes wrong: still blocked" "$(get c30 192.0.2.80 443)" none
is "same for IPv6"                       "$(get c30 2001:db8:ffff::80 443)" none
is "no IPv4 packet leaked to an ISP"     "$(sent isp1 192.0.2.0/24)/$(sent isp2 192.0.2.0/24)" "$b4"
is "no IPv6 packet leaked to an ISP"     "$(sent isp1 2001:db8:ffff::/48)/$(sent isp2 2001:db8:ffff::/48)" "$b6"

# --- SQM: section 5.8
ip -n r link add ifb-wan0 type ifb; ip -n r link set ifb-wan0 up
if ip netns exec r tc qdisc replace dev wan0 root cake bandwidth 47500kbit diffserv4 dual-srchost nat &&
   ip netns exec r tc qdisc add dev wan0 clsact &&
   ip netns exec r tc filter add dev wan0 ingress matchall action mirred egress redirect dev ifb-wan0 &&
   ip netns exec r tc qdisc replace dev ifb-wan0 root cake bandwidth 237500kbit besteffort dual-dsthost nat ingress
then ok "CAKE commands load"; else bad "CAKE commands load"; fi
is "traffic still passes through CAKE"   "$(get c20 192.0.2.80 587)" "isp1 198.51.100.10"

[ $fails = 0 ] && echo "NET TEST PASSED" || { echo "NET TEST FAILED: $fails"; exit 1; }
