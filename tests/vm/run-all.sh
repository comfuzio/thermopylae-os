#!/bin/bash
# Everything that needs a VM. Takes about 25 minutes on 16 cores, without the kernel build.
#   run-all.sh          build the images, then run all tests
#   run-all.sh build    only build the images
#   run-all.sh PART     only the tests of one part of tests/vm/parts, with images that are there
set -euo pipefail
cd "$(dirname "$0")/../.."; mkdir -p /work/vm; o=/work/out/0.1.0-dev
part=${1:-} mine="" ran=""
case $part in ""|build) ;; *) mine=" $(python3 tests/vm/parts.py "$part") ";; esac
# Runs one test, then removes the disks of its virtual machines: 1 to 6 GB each,
# and all together more than a CI machine has. After a failure they stay, to be
# looked at. What a later test needs from an earlier one is in folders.
vm() {
  local began=$SECONDS
  [ -z "$mine" ] || [[ $mine == *" $1 "* ]] || return 0
  python3 "tests/vm/test_$1.py" "${@:2}"
  rm -f /work/vm/*.qcow2 /work/vm/*.qcow2.vars
  ran="$ran $1"
  echo "time: $((SECONDS - began)) s for $1"
  echo "disk: $(df -h --output=avail /work | tail -1 | tr -d ' ') free after $1"
}
if [ -z "$mine" ]; then
  bash tests/vm/build-fixtures.sh
  VERSION=0.1.0 PROFILE=dev bash packaging/package.sh iso
  [ "$part" != build ] || exit 0
fi
vm boot "$o/thermopylae-os_0.1.0.raw" 0.1.0
vm net "$o/thermopylae-os_0.1.0.raw"
vm router "$o/thermopylae-os_0.1.0.raw"
vm wanflap "$o/thermopylae-os_0.1.0.raw"
vm vpn "$o/thermopylae-os_0.1.0.raw"
vm pppoe "$o/thermopylae-os_0.1.0.raw"
vm queues "$o/thermopylae-os_0.1.0.raw"
vm vlans "$o/thermopylae-os_0.1.0.raw"
vm switch "$o/thermopylae-os_0.1.0.raw"
vm dhcp "$o/thermopylae-os_0.1.0.raw"
vm services "$o/thermopylae-os_0.1.0.raw"
vm dns "$o/thermopylae-os_0.1.0.raw"
vm fast "$o/thermopylae-os_0.1.0.raw"
vm emergency "$o/thermopylae-os_0.1.0.raw"
vm console "$o/thermopylae-os_0.1.0.raw"
vm countries "$o/thermopylae-os_0.1.0.raw"
vm subnets "$o/thermopylae-os_0.1.0.raw"
vm ipv6 "$o/thermopylae-os_0.1.0.raw"
vm api "$o/thermopylae-os_0.1.0.raw"
vm dashboard "$o/thermopylae-os_0.1.0.raw"
vm terminal "$o/thermopylae-os_0.1.0.raw"
vm capture "$o/thermopylae-os_0.1.0.raw"
vm tools "$o/thermopylae-os_0.1.0.raw"
vm speed "$o/thermopylae-os_0.1.0.raw"
vm dyndns "$o/thermopylae-os_0.1.0.raw"
vm tunnel "$o/thermopylae-os_0.1.0.raw"
vm tftp "$o/thermopylae-os_0.1.0.raw"
vm report "$o/thermopylae-os_0.1.0.raw"
vm etc "$o/thermopylae-os_0.1.0.raw"
vm cloudinit "$o/thermopylae-os_0.1.0.raw"
vm alerts "$o/thermopylae-os_0.1.0.raw"
vm assistant "$o/thermopylae-os_0.1.0.raw"
vm ping "$o/thermopylae-os_0.1.0.raw"
vm packages "$o/thermopylae-os_0.1.0.raw"
vm netbird "$o/thermopylae-os_0.1.0.raw"
vm vpn_ranges "$o/thermopylae-os_0.1.0.raw"
# Without ZT_CONTROLLER, its part with a ZeroTier controller is skipped.
vm zerotier "$o/thermopylae-os_0.1.0.raw"
vm zabbix "$o/thermopylae-os_0.1.0.raw"
vm beszel "$o/thermopylae-os_0.1.0.raw"
vm wireguard "$o/thermopylae-os_0.1.0.raw"
vm crowdsec "$o/thermopylae-os_0.1.0.raw"
vm suricata "$o/thermopylae-os_0.1.0.raw"
vm containers "$o/thermopylae-os_0.1.0.raw"
vm dns_blocking "$o/thermopylae-os_0.1.0.raw"
vm dns_limits "$o/thermopylae-os_0.1.0.raw"
vm game_cache "$o/thermopylae-os_0.1.0.raw"
vm controllers "$o/thermopylae-os_0.1.0.raw"
vm container_walls "$o/thermopylae-os_0.1.0.raw"
vm attack "$o/thermopylae-os_0.1.0.raw"
vm failure "$o/thermopylae-os_0.1.0.raw"
vm iso "$o/dist/thermopylae-os_0.1.0_$(uname -m | sed 's/x86_64/amd64/').iso" 0.1.0
vm update /work/out
vm update_faults /work/out 4
vm keys /work/out
vm cloud /work/out
vm signing
# test_upgrade.py needs an image of an older version, so it runs before a release, by hand.
if [ -n "$mine" ]; then
  [ "$(wc -w <<<"$ran")" = "$(wc -w <<<"$mine")" ] || { echo "part $part is$mine, but only$ran ran" >&2; exit 1; }
  echo "PART $part OF THE VM TESTS PASSED:$ran"
else
  echo ALL VM TESTS PASSED
fi
