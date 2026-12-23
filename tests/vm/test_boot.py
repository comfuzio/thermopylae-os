#!/usr/bin/env python3
"""First boot, second boot, and idle memory. Usage: test_boot.py <raw image> <version>"""
import sys
from vm import ARCH, VM, clone, step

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
    sb = vm.run("bootctl status 2>/dev/null | grep -iE 'secure boot|current entry'"); print(sb)
    # Blank firmware variables: systemd-boot enrolls our keys, then the firmware
    # checks every boot file. Fedora's arm64 firmware has no Secure Boot.
    if ARCH == "x86_64":
        assert "Secure Boot: enabled" in sb, "the boot files are not signed with the enrolled key"
    assert f"IMAGE_VERSION={version}" in vm.run("cat /etc/os-release").replace('"', "")
    assert "verity" in vm.run("dmsetup status root || veritysetup status root")
    assert vm.run("touch /usr/x", check=False)[0] != 0
    step("kernel version"); k = vm.run("uname -r"); print(k)
    assert tuple(map(int, k.split("-")[0].split(".")[:2])) >= (7, 3)
    step("disk layout"); print(vm.run("lsblk -o NAME,SIZE,PARTLABEL,FSTYPE,MOUNTPOINTS"))
    assert vm.run("lsblk -no PARTLABEL | grep -c _empty") == "2"
    step("health check"); print(vm.run("systemctl --no-pager status thermo-health | grep -E 'ok:|FAILED'"))
    step("the screen before login, in colour"); screen = vm.run("agetty --show-issue 2>/dev/null"); print(screen)
    assert "\x1b[" in screen, "no colours"
    screen = vm.run(r"agetty --show-issue 2>/dev/null | sed 's/\x1b\[[0-9;]*m//g'")
    assert f"thermopylae-os {version} (slot A), up less than an hour" in screen, "version and slot are missing"
    assert "Testing   early access" in screen, "early access is not said"
    assert "Setup     not done yet" in screen, "a new router should say that setup is not done"
    step("a device that is plugged in does not write over what someone types")
    out = vm.run("echo '<6>PLUGGED-IN' > /dev/kmsg; echo '<3>BAD-CABLE' > /dev/kmsg; sleep 1; dmesg | grep -cE 'PLUGGED-I[N]|BAD-CABL[E]'")
    assert out.splitlines()[-1] == "2" and "] PLUGGED" not in out and "] BAD" not in out, out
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

    step("the graphics driver: there, never loaded by itself, and its device is not open to every program")
    loaded = lambda m: m in vm.run("lsmod | cut -d' ' -f1").split()
    assert not loaded("i915")
    vm.run("modprobe vgem && udevadm settle") # a pretend chip with a render node of its own
    node = vm.run("stat -c '%a %U:%G' /dev/dri/renderD*"); print(node); assert node == "660 root:render"
    vm.run("modprobe -r vgem")
    if ARCH == "x86_64":
        assert vm.run("ls --color=never /usr/lib/firmware/i915").split() == ["adlp_dmc.bin.xz", "adlp_guc_70.bin.xz", "tgl_guc_70.bin.xz", "tgl_huc.bin.xz"]
        wants = vm.run("modinfo -F firmware i915").split()
        assert {"i915/adlp_dmc.bin", "i915/adlp_guc_70.bin", "i915/tgl_guc_70.bin", "i915/tgl_huc.bin"} <= set(wants), wants
        # As for a chip that appears: the name that udev looks up leads to no driver.
        assert "i915" in vm.run("modprobe -R pci:v00008086d000046D1sv00000000sd00000000bc03sc00i00 2>&1; modinfo -F alias i915 | grep -i 46d1")
        assert vm.run("modprobe -b pci:v00008086d000046D1sv00000000sd00000000bc03sc00i00; lsmod | grep -c '^i915 ' || true").splitlines()[-1] == "0"
        vm.run("modprobe i915"); assert loaded("i915"), "it does not load when it is asked for"
        vm.run("modprobe -r i915")

    step("a quiet boot")
    noise = vm.run("journalctl -b -p warning -o cat --no-pager | grep -E 'already exists and is not a directory|non-existent unit dev-virtio' || true")
    assert noise == "", f"warnings that should be gone:\n{noise}"
    # The filter for dhcpcd's repeated MTU line must match what dhcpcd really says.
    assert vm.run("grep -ac 'advertised MTU %[du] is greater than link MTU' /usr/bin/dhcpcd || true") != "0", "dhcpcd words it differently now"
    vm.kill()

    step("the QEMU guest agent starts when its channel is there, without being enabled")
    sock = "/work/vm/boot-qga.sock"
    vm = VM(disk, "boot", extra=["-device", "virtio-serial", "-chardev", f"socket,id=qga0,path={sock},server=on,wait=off",
                                 "-device", "virtserialport,chardev=qga0,name=org.qemu.guest_agent.0"]).start()
    vm.login(); vm.wait_booted()
    assert vm.run("systemctl is-active qemu-guest-agent || true") == "active", vm.run("systemctl status qemu-guest-agent --no-pager | head -8", check=False)[1]
    vm.kill()

    step("an image written to a disk that is too small says so, and stops")
    vm = VM(clone(raw, "/work/vm/boot-small.qcow2", size="8G"), "small").start()
    vm.p.expect(rb"thermopylae-os cannot start: the disk /dev/\S+ is [0-9.]+ GB, and it needs at least [0-9.]+ GB", timeout=300)
    print(vm.p.after.decode())
    i = vm.p.expect([rb"System halted", rb"early boot failed"], timeout=120)
    assert i == 0, "it should halt with the message on the screen, not reboot"
    print("BOOT TEST PASSED")
finally:
    vm.kill()
