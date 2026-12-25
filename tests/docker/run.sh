#!/bin/bash
# Tests the container edition (docker/) with its lab: first configuration,
# DHCP, routing, the closed WAN side, the web interface, the commit timer
# and a restart.
# Runs on any host with Docker and Compose, not in the build container:
#   bash tests/docker/run.sh
# Uses the subnets in docker/compose.yaml, so stop your own lab first.
set -euo pipefail
export MSYS_NO_PATHCONV=1
cd "$(dirname "$0")/../.."
p=thermopylae-test
dc() { docker compose -p "$p" -f docker/compose.yaml --profile lab "$@"; }
r() { dc exec -T router "$@"; }
client() { dc exec -T client "$@"; }
outside() { dc exec -T outside "$@"; }
step() { printf '\n== %s\n' "$*"; }
fail() { echo "FAILED: $*" >&2; r journalctl -b --no-pager -o cat -n 40 >&2 || true; exit 1; }
wait_for() {  # wait_for SECONDS DESCRIPTION COMMAND...
  local s=$1 what=$2; shift 2
  for _ in $(seq "$s"); do "$@" >/dev/null 2>&1 && return 0; sleep 1; done
  fail "$what"
}
healthy() { [ "$(docker inspect -f '{{.State.Health.Status}}' "$(dc ps -q router)")" = healthy ]; }
# jq runs inside the router, so the host needs nothing but Docker.
mode() { r sh -c 'thermo status -json | jq -r .mode'; }
gen() { r sh -c 'thermo status -json | jq -r .gen'; }
gen_is() { [ "$(gen)" = "$1" ]; }
trap 'dc down -v --remove-orphans >/dev/null 2>&1 || true' EXIT

step "build and start"
dc down -v --remove-orphans >/dev/null 2>&1 || true
dc up -d --build --quiet-pull 2>&1 | tail -3
wait_for 180 "router healthy" healthy
r systemctl is-system-running --wait | grep -x running >/dev/null || { r systemctl --failed; fail "systemd is not running cleanly"; }
r thermo alerts >/dev/null || fail "the alerts service does not answer"

step "the first configuration came from router.json and is confirmed"
[ "$(mode)" = normal ] && [ "$(gen)" = 1 ] || fail "mode $(mode), generation $(gen)"
r thermo history | grep '0 -> 1  confirmed' >/dev/null || fail "history: $(r thermo history)"

step "kernel settings start read-only"
if r sh -c 'grep 1 /proc/sys/net/bridge/bridge-nf-call-*' 2>/dev/null; then fail "br_netfilter would cut off the LAN"; fi
if r sh -c 'cat /proc/sys/kernel/dmesg_restrict > /proc/sys/kernel/dmesg_restrict' 2>/dev/null; then fail "/proc/sys is writable"; fi

step "the traffic of each device is counted"
[ "$(r cat /proc/sys/net/netfilter/nf_conntrack_acct)" = 1 ] || fail "nf_conntrack_acct is not 1, so the dashboard cannot say who uses the most"

step "attach-nic refuses a card the host needs, also inside a bridge"
attach() {  # attach INTERFACE, on a pretend host whose default route goes through vmbr0
  docker run --rm -i --cap-add NET_ADMIN --entrypoint bash thermopylae-os:dev -c '
    ip link add vmbr0 type bridge; ip link add card1 type veth peer name p1; ip link add card2 type veth peer name p2
    ip link set card1 master vmbr0; ip link set vmbr0 up; ip addr add 192.0.2.2/24 dev vmbr0
    ip route replace default via 192.0.2.1 dev vmbr0
    docker() { echo "asked for the container" >&2; echo 0; }; export -f docker
    cat > /tmp/attach-nic; bash /tmp/attach-nic router "$1" 2>&1' - "$1" < docker/attach-nic || true
}
attach card1 | grep 'default route (on vmbr0)' >/dev/null || fail "card1: $(attach card1)"
attach vmbr0 | grep 'default route (on vmbr0)' >/dev/null || fail "vmbr0: $(attach vmbr0)"
attach card2 | grep 'router is not running' >/dev/null || fail "card2: $(attach card2)"

step "a LAN device gets its address from the router and goes out through it"
wait_for 60 "DHCP lease" client sh -c 'ip -4 a show eth0 | grep "inet 10.0.10.1[0-9][0-9]/24" >/dev/null'
client ip r | grep '^default via 10.0.10.1 ' >/dev/null || fail "default route: $(client ip r)"
client ping -c2 -W2 192.168.250.1 >/dev/null || fail "LAN to WAN gateway"
if client ping -c1 -W3 9.9.9.9 >/dev/null 2>&1; then echo "internet: reachable"; else echo "internet: not reachable from this host, skipped"; fi

step "the WAN side is closed"
outside ip route replace 10.0.10.0/24 via 192.168.250.2
if outside nc -z -w2 192.168.250.2 53 2>/dev/null; then fail "DNS port open to the WAN"; fi
if outside ping -c1 -W2 10.0.10.100 >/dev/null 2>&1; then fail "WAN reaches into the LAN"; fi

step "the web interface answers on the LAN, not on the WAN"
wait_for 30 "port 443 on the LAN" client nc -z -w2 10.0.10.1 443
if outside nc -z -w2 192.168.250.2 443 2>/dev/null; then fail "web interface open to the WAN"; fi
page() { client wget -q --no-check-certificate -O- "https://10.0.10.1$1"; }
scripts=$(page / | grep -o '/assets/[^"]*\.js') || fail "no web page"
size=0  # the first script is small, and loads the others
for script in $scripts; do
  n=$(page "$script" | wc -c) && [ "$n" -gt 0 ] || fail "$script is not served"
  size=$((size + n))
done
[ "$size" -gt 50000 ] || fail "the scripts of the page are only $size bytes"
r sh -c 'useradd -m -G wheel admin && echo admin:test-only-pw | chpasswd 2>/dev/null'
api() { r curl -sk -o /dev/null -w '%{http_code}' -b /tmp/jar -c /tmp/jar "$@"; }
login() { api -H 'Content-Type: application/json' -d "{\"user\":\"admin\",\"password\":\"$1\"}" https://10.0.10.1/api/login; }
[ "$(login wrong)" = 401 ] || fail "wrong password accepted"
[ "$(login test-only-pw)" = 204 ] || fail "login: $(r journalctl -b -u thermo-api -u 'thermo-auth@*' -o cat -n 20)"
[ "$(api https://10.0.10.1/api/status)" = 200 ] || fail "status after login"

json() { r curl -sk -b /tmp/jar "https://10.0.10.1$1"; }
counted() { client ping -c3 -i0.2 -W2 192.168.250.1 >/dev/null && json '/api/usage?hours=1' | r jq -e '.counting and any(.devices[]; .up > 0)'; }
wait_for 40 "the traffic of the LAN device in the dashboard's list: $(json '/api/usage?hours=1')" counted

step "a change nobody confirms is undone"
r sh -c 'thermo show | jq ".hostname = \"unconfirmed\"" > /tmp/next.json && thermo apply -t 30 /tmp/next.json'
[ "$(gen)" = 2 ] || fail "generation 2 is not running"
r thermo status | grep 'NOT CONFIRMED' >/dev/null || fail "no pending change shown"
wait_for 60 "revert to generation 1" gen_is 1
r thermo history | grep '1 -> 2  reverted' >/dev/null || fail "history: $(r thermo history)"

step "a confirmed change stays"
r sh -c 'thermo show | jq ".hostname = \"kept\"" > /tmp/next.json && thermo apply -t 30 /tmp/next.json && thermo confirm'
[ "$(gen)" = 3 ] || fail "generation 3 is not running"

step "after a restart the confirmed configuration comes back"
dc restart router >/dev/null
sleep 5
wait_for 180 "router healthy after restart" healthy
[ "$(mode)" = normal ] && [ "$(gen)" = 3 ] || fail "after restart: mode $(mode), generation $(gen)"
r journalctl -b -u thermo-container-init -o cat | grep 'already configured' >/dev/null || fail "router.json was applied again"
wait_for 30 "LAN to WAN after restart" client ping -c1 -W2 192.168.250.1

echo; echo "DOCKER TESTS PASSED"
