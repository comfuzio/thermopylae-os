#!/usr/bin/env python3
"""Install from the ISO as a DVD, as a USB stick and as a file on a Ventoy stick, then boot the result. Usage: test_iso.py <iso> <version>"""
import os, shutil, subprocess, sys
from vm import VM, step

iso, version = sys.argv[1:3]
media = {"dvd": ["-device", "ide-cd,drive=m,bootindex=0"], "usb": ["-device", "qemu-xhci", "-device", "usb-storage,drive=m,bootindex=0"]}
media["ventoy"] = media["usb"]


def ventoy():
    """What our installer sees of a Ventoy stick: a partition with the files, and one named VTOYEFI. Here that one
    starts our boot file directly, where Ventoy would show its menu. More than 16 GB, so it must not be offered as a target."""
    stick, files, efi, tree = "/work/vm/ventoy.raw", "/work/vm/ventoy-files.img", "/work/vm/ventoy-efi.img", "/work/vm/ventoy-tree"
    for f in (stick, files, efi):
        if os.path.exists(f): os.remove(f)
    shutil.rmtree(tree, ignore_errors=True); os.makedirs(f"{tree}/a folder/routers")
    # Other files, and an ISO of ours with a different version, come first.
    open(f"{tree}/another.iso", "wb").write(b"not really an ISO")
    other = f"{tree}/other"; os.makedirs(f"{other}/payload"); open(f"{other}/payload/sha256", "w").write("0" * 64)
    run = lambda *a: subprocess.run([str(x) for x in a], check=True, stdout=subprocess.DEVNULL)
    run("xorriso", "-as", "mkisofs", "-quiet", "-V", "THERMOPYLAE_OS", "-o", f"{tree}/a-old.iso", other); shutil.rmtree(other)
    shutil.copy(iso, f"{tree}/a folder/routers/new version.ISO")
    run("truncate", "-s", "4G", files); run("mkfs.vfat", "-F", "32", "-n", "VENTOY", files)
    run("mcopy", "-s", "-i", files, *(f"{tree}/{f}" for f in sorted(os.listdir(tree))), "::/"); shutil.rmtree(tree)
    run("osirrox", "-report_about", "WARNING", "-indev", iso, "-extract", "/efi.img", efi); os.chmod(efi, 0o644); run("fatlabel", efi, "VTOYEFI")
    size = os.path.getsize(efi); run("truncate", "-s", "20G", stick)
    subprocess.run(["sfdisk", "-q", stick], input=f"label: dos\nstart=2048, size=8388608, type=7\nstart=8390656, size={size // 512}, type=ef\n", text=True, check=True)
    for image, sector in ((files, 2048), (efi, 8390656)):
        run("dd", f"if={image}", f"of={stick}", "bs=1M", "oflag=seek_bytes", f"seek={sector * 512}", "conv=notrunc,sparse", "status=none"); os.remove(image)
    return stick


def make(kind, disk, more=(), **kw):
    media_if = ",media=cdrom" if kind == "dvd" else ",readonly=on"
    return VM(disk, kind, extra=["-drive", f"if=none,id=m,format=raw,file={medium}{media_if}"] + media[kind] + list(more), **kw)


for kind in media:
    medium = ventoy() if kind == "ventoy" else iso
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
        vm.p.expect(rb"EARLY ACCESS: this version is for testing", timeout=120)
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
