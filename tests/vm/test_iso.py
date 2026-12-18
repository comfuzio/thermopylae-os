#!/usr/bin/env python3
"""Install from the ISO as a DVD and as a USB stick, then boot the result. Usage: test_iso.py <iso> <version>"""
import os, subprocess, sys
from vm import VM, step

iso, version = sys.argv[1:3]
media = {"dvd": ["-device", "ide-cd,drive=m,bootindex=0"], "usb": ["-device", "qemu-xhci", "-device", "usb-storage,drive=m,bootindex=0"]}


def make(kind, disk, more=(), **kw):
    media_if = ",media=cdrom" if kind == "dvd" else ",readonly=on"
    return VM(disk, kind, extra=["-drive", f"if=none,id=m,format=raw,file={iso}{media_if}"] + media[kind] + list(more), **kw)


for kind in media:
    disk = f"/work/vm/iso-{kind}.qcow2"
    for f in (disk, disk + ".vars"):
        if os.path.exists(f): os.remove(f)
    subprocess.run(["qemu-img", "create", "-q", "-f", "qcow2", disk, "16G"], check=True)
    if kind == "dvd":
        step("one network port is refused")
        vm = make(kind, disk, nics=1).start(); vm.p.expect(rb"at least two network ports", timeout=120); vm.kill()
        step("a CPU below x86-64-v3 is refused")
        vm = make(kind, disk, cpu="qemu64,+svm").start(); vm.p.expect(rb"x86-64-v3 is required", timeout=120); vm.kill()
        step("a disk that is too small is listed as such, and refused")
        small = "/work/vm/iso-small.qcow2"
        subprocess.run(["qemu-img", "create", "-q", "-f", "qcow2", small, "8G"], check=True)
        vm = make(kind, disk, more=["-drive", f"if=none,id=s,format=qcow2,file={small}", "-device", "scsi-hd,drive=s"]).start()
        try:
            vm.p.expect(rb"Disk to install to: ", timeout=120)
            lines = vm.p.before.decode(errors="replace").splitlines(); print("\n".join(l for l in lines if " GB " in l))
            tiny = [l.split()[0] for l in lines if "too small" in l]; assert len(tiny) == 1, lines
            vm.p.sendline(tiny[0].encode()); vm.p.expect(rb"is too small: thermopylae-os needs a disk of at least 16 GB", timeout=30)
        finally:
            vm.kill()
    step(f"install from {kind}")
    vm = make(kind, disk).start()
    try:
        vm.p.expect(rb"Disk to install to: ", timeout=120)
        names = [l.split()[0] for l in vm.p.before.decode(errors="replace").splitlines() if " GB " in l and "too small" not in l]
        print("offered:", names); assert len(names) == 1
        vm.p.sendline(names[0].encode()); vm.p.expect(rb"to continue: ")
        vm.p.sendline(b"ERASE " + names[0].encode())
        vm.p.expect(rb"Installed\. Remove the medium", timeout=300)
    finally:
        vm.kill()
    step("boot the installed disk")
    vm = VM(disk, f"{kind}-installed").start()
    try:
        vm.login(); state = vm.wait_booted(); print(state)
        assert state == "running", vm.run("systemctl --failed")
        assert f'IMAGE_VERSION="{version}"' in vm.run("cat /etc/os-release")
    finally:
        vm.kill()
print("ISO TEST PASSED")
