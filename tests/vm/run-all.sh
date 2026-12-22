#!/bin/bash
# Everything that needs a VM. Takes about 25 minutes on 16 cores, without the kernel build.
set -euo pipefail
cd "$(dirname "$0")/../.."; mkdir -p /work/vm; o=/work/out/0.1.0-dev
bash tests/vm/build-fixtures.sh
VERSION=0.1.0 PROFILE=dev bash packaging/package.sh iso
python3 tests/vm/test_boot.py "$o/thermopylae-os_0.1.0.raw" 0.1.0
python3 tests/vm/test_net.py "$o/thermopylae-os_0.1.0.raw"
python3 tests/vm/test_router.py "$o/thermopylae-os_0.1.0.raw"
python3 tests/vm/test_vpn.py "$o/thermopylae-os_0.1.0.raw"
python3 tests/vm/test_pppoe.py "$o/thermopylae-os_0.1.0.raw"
python3 tests/vm/test_queues.py "$o/thermopylae-os_0.1.0.raw"
python3 tests/vm/test_vlans.py "$o/thermopylae-os_0.1.0.raw"
python3 tests/vm/test_switch.py "$o/thermopylae-os_0.1.0.raw"
python3 tests/vm/test_services.py "$o/thermopylae-os_0.1.0.raw"
python3 tests/vm/test_dns.py "$o/thermopylae-os_0.1.0.raw"
python3 tests/vm/test_fast.py "$o/thermopylae-os_0.1.0.raw"
python3 tests/vm/test_ipv6.py "$o/thermopylae-os_0.1.0.raw"
python3 tests/vm/test_api.py "$o/thermopylae-os_0.1.0.raw"
python3 tests/vm/test_capture.py "$o/thermopylae-os_0.1.0.raw"
python3 tests/vm/test_tools.py "$o/thermopylae-os_0.1.0.raw"
python3 tests/vm/test_report.py "$o/thermopylae-os_0.1.0.raw"
python3 tests/vm/test_etc.py "$o/thermopylae-os_0.1.0.raw"
python3 tests/vm/test_alerts.py "$o/thermopylae-os_0.1.0.raw"
python3 tests/vm/test_ping.py "$o/thermopylae-os_0.1.0.raw"
python3 tests/vm/test_packages.py "$o/thermopylae-os_0.1.0.raw"
python3 tests/vm/test_netbird.py "$o/thermopylae-os_0.1.0.raw"
# Without ZT_CONTROLLER, its part with a ZeroTier controller is skipped.
python3 tests/vm/test_zerotier.py "$o/thermopylae-os_0.1.0.raw"
python3 tests/vm/test_wireguard.py "$o/thermopylae-os_0.1.0.raw"
python3 tests/vm/test_crowdsec.py "$o/thermopylae-os_0.1.0.raw"
python3 tests/vm/test_suricata.py "$o/thermopylae-os_0.1.0.raw"
python3 tests/vm/test_containers.py "$o/thermopylae-os_0.1.0.raw"
python3 tests/vm/test_container_walls.py "$o/thermopylae-os_0.1.0.raw"
python3 tests/vm/test_iso.py "$o/dist/thermopylae-os_0.1.0_$(uname -m | sed 's/x86_64/amd64/').iso" 0.1.0
python3 tests/vm/test_update.py /work/out
python3 tests/vm/test_keys.py /work/out
python3 tests/vm/test_cloud.py /work/out
python3 tests/vm/test_signing.py
# test_upgrade.py needs an image of an older version, so it runs before a release, by hand.
echo ALL VM TESTS PASSED
