#!/usr/bin/env python3
"""arm64: start the finished image with U-Boot instead of the usual UEFI firmware, from an
NVMe disk and with a device tree. That is how Fedora starts on a Raspberry Pi 5. It says
nothing about the Pi's own chips, which QEMU does not have.
Usage: test_uboot.py <raw dev image> <version>   Needs Fedora's package uboot-images-armv8."""
import sys, pexpect
from vm import SLOW, VM, clone, step

raw, version = sys.argv[1:]


class UBoot(VM):
    def spawn(self):
        args = ["-name", self.name, "-machine", "virt", "-accel", "tcg", "-cpu", self.cpu, "-m", str(self.mem), "-smp", str(self.cpus),
                "-display", "none", "-monitor", "none", "-serial", "stdio", "-bios", "/usr/share/uboot/qemu_arm64/u-boot.bin",
                "-drive", f"if=none,id=d0,format=qcow2,file={self.disk}", "-device", "nvme,drive=d0,serial=1", "-device", "virtio-rng-pci"]
        for i in range(self.nics): args += ["-netdev", f"user,id=n{i}", "-device", f"virtio-net-pci,netdev=n{i},mac=52:54:00:00:00:{i+1:02x}"]
        self.p = pexpect.spawn("qemu-system-aarch64", args, timeout=240 * SLOW, encoding=None); self.p.logfile_read = self.log
        # Its automatic start for this machine looks at other disks first. The Pi's looks at NVMe by itself.
        self.p.expect(rb"stop autoboot"); self.p.send(b"\x1b"); self.p.expect(rb"=> ")
        self.p.send(b"nvme scan; bootflow scan -lb nvme\r")


step("start from NVMe with U-Boot")
vm = UBoot(clone(raw, "/work/vm/uboot.qcow2"), "uboot", cpu="cortex-a72", cpus=2).start()
try:
    vm.login(); state = vm.wait_booted(); print(state); assert state == "running", vm.run("systemctl --failed")
    assert f'IMAGE_VERSION="{version}"' in vm.run("cat /etc/os-release")
    print(vm.run("bootctl status 2>/dev/null | grep -i 'firmware'; ls /boot/EFI/Linux; ls /sys/firmware"))
    assert "devicetree" in vm.run("ls /sys/firmware") and "acpi" not in vm.run("ls /sys/firmware").split()
finally: vm.kill()
print("U-BOOT TEST PASSED")
