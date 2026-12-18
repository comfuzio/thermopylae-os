#!/usr/bin/env python3
"""First boot, second boot, and idle memory. Usage: test_boot.py <raw image> <version>"""
import sys
from vm import VM, clone, step

raw, version = sys.argv[1:3]
disk = clone(raw, "/work/vm/boot.qcow2")
vm = VM(disk, "boot").start()
why = lambda: vm.run("systemctl --failed --no-legend; for u in $(systemctl --failed --no-legend --plain | cut -d' ' -f1); do journalctl -b -u $u -o short-monotonic --no-pager | tail -25; done", check=False)[1]
try:
    step("first boot"); vm.login()
    state = vm.wait_booted()
    failed = vm.run("systemctl --failed --plain --no-legend || true")
    print(state, failed)
    assert state == "running", why()
    step("secure boot, verity, read-only root")
    print(vm.run("bootctl status 2>/dev/null | grep -iE 'secure boot|current entry'"))
    assert f"IMAGE_VERSION={version}" in vm.run("cat /etc/os-release").replace('"', "")
    assert "verity" in vm.run("dmsetup status root || veritysetup status root")
    assert vm.run("touch /usr/x", check=False)[0] != 0
    step("kernel version"); k = vm.run("uname -r"); print(k)
    assert tuple(map(int, k.split("-")[0].split(".")[:2])) >= (7, 3)
    step("disk layout"); print(vm.run("lsblk -o NAME,SIZE,PARTLABEL,FSTYPE,MOUNTPOINTS"))
    assert vm.run("lsblk -no PARTLABEL | grep -c _empty") == "2"
    step("health check"); print(vm.run("systemctl --no-pager status thermo-health | grep -E 'ok:|FAILED'"))
    step("the screen before login"); screen = vm.run("agetty --show-issue 2>/dev/null"); print(screen)
    assert f"thermopylae-os {version} (slot A), up less than an hour" in screen, "version and slot are missing"
    assert "Setup     not done yet" in screen, "a new router should say that setup is not done"
    step("firewall closed"); assert "policy drop" in vm.run("nft list chain inet thermopylae input")
    vm.run("echo persisted > /etc/test-file; rm -f /root/x; echo hi > /root/x; sync")
    mid = vm.run("cat /etc/machine-id")
    step("idle memory after 60 s"); vm.run("sleep 60", timeout=90)
    used = int(vm.run("awk '/MemTotal/{t=$2}/MemAvailable/{a=$2}END{print int((t-a)/1024)}' /proc/meminfo"))
    print(f"used {used} MB of {vm.run('free -m | awk /Mem:/{print\\$2}')} MB")
    assert used <= 700
    step("second boot"); vm.reboot(); vm.login()
    assert vm.wait_booted() == "running", why()
    assert vm.run("cat /etc/test-file /etc/machine-id").split() == ["persisted", mid]
    print("secure boot:", vm.run("bootctl status 2>/dev/null | grep -i 'secure boot:'"))
    print("BOOT TEST PASSED")
finally:
    vm.kill()
