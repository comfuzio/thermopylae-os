#!/usr/bin/env python3
"""Install from the ISO as a DVD, as a USB stick, from a stick with its files (Rufus) and as a file on a Ventoy stick, then boot the result. Usage: test_iso.py <iso> <version> [medium...]
On arm64 the VM has no IDE, so the DVD drive is on SCSI. Emulated, one medium takes long enough."""
import os, shutil, subprocess, sys
from vm import ARCH, SLOW, VM, step

iso, version = sys.argv[1:3]
X86 = ARCH == "x86_64"
media = {"dvd": ["-device", ("ide-cd" if X86 else "scsi-cd") + ",drive=m,bootindex=0"], "usb": ["-device", "qemu-xhci", "-device", "usb-storage,drive=m,bootindex=0"]}
ADAPTER = ["-netdev", "user,id=a", "-device", "usb-net,netdev=a,mac=52:54:00:00:00:09"]  # a network adapter on USB
media["rufus"] = media["ventoy"] = media["usb"]
# A real stick can take many seconds to appear, and the installer is faster than that.
media["usb"] = media["usb"] + ["-smbios", "type=11,value=io.systemd.stub.kernel-cmdline-extra=usb-storage.delay_use=8"]


def rufus():
    """What Rufus makes in its "ISO mode": one FAT32 partition with the ISO's files and those of its boot image. FAT
    cuts the name to 11 letters. More than 16 GB, so it must not be offered as a target."""
    stick, files, tree = "/work/vm/rufus.raw", "/work/vm/rufus-files.img", "/work/vm/rufus-tree"
    for f in (stick, files):
        if os.path.exists(f): os.remove(f)
    subprocess.run(["bash", "-ec", f"""rm -rf {tree}; osirrox -report_about WARNING -indev '{iso}' -extract / {tree}; chmod -R u+w {tree}
mcopy -s -i {tree}/efi.img ::/EFI {tree}/; truncate -s 2G {files}; mkfs.vfat -F 32 -n THERMOPYLAE {files}; mcopy -s -i {files} {tree}/* ::/; rm -r {tree}
truncate -s 20G {stick}; echo 'start=2048, size=4194304, type=EBD0A0A2-B9E5-4433-87C0-68B6B72699C7' | sfdisk -q -X gpt {stick}
dd if={files} of={stick} bs=1M seek=1 conv=notrunc,sparse status=none; rm {files}"""], check=True, stdout=subprocess.DEVNULL)
    return stick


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


def offered(vm):
    """The disks that the installer lists, once it asks for a number."""
    vm.p.expect(rb"Type its number", timeout=120 * SLOW)
    return [l.strip() for l in vm.p.before.decode(errors="replace").splitlines() if " GB " in l]


for kind in sys.argv[3:] or media:
    medium = {"ventoy": ventoy, "rufus": rufus}.get(kind, lambda: iso)()
    disk = f"/work/vm/iso-{kind}.qcow2"
    for f in (disk, disk + ".vars"):
        if os.path.exists(f): os.remove(f)
    subprocess.run(["qemu-img", "create", "-q", "-f", "qcow2", disk, "16G"], check=True)
    if kind == "dvd":
        step("one network port is refused")
        vm = make(kind, disk, nics=1).start(); vm.p.expect(rb"at least two network ports", timeout=120 * SLOW); vm.kill()
        if X86:
            step("a CPU below x86-64-v3 is refused")
            vm = make(kind, disk, cpu="qemu64,+svm").start(); vm.p.expect(rb"x86-64-v3 is required", timeout=120); vm.kill()
        step("a disk that is too small is listed as such, and refused")
        small = "/work/vm/iso-small.qcow2"
        subprocess.run(["qemu-img", "create", "-q", "-f", "qcow2", small, "8G"], check=True)
        vm = make(kind, disk, more=["-drive", f"if=none,id=s,format=qcow2,file={small}", "-device", "scsi-hd,drive=s"]).start()
        try:
            lines = offered(vm); print("\n".join(lines))
            assert [l.split()[0] for l in lines] == ["1", "-"] and "too small, at least 16 GB" in lines[1] and "looks empty" in lines[0], lines
            for wrong in (b"2", b"0", b"-", b"", b"sda", b"1 2"):
                vm.p.sendline(wrong); vm.p.expect(rb"There is no disk with that number", timeout=30)
            vm.p.sendline(b"1"); vm.p.expect(rb"Type ERASE to install", timeout=30); vm.p.sendline(b"")
            vm.p.expect(rb"Nothing was changed", timeout=30); assert len(offered(vm)) == 2
        finally:
            vm.kill()
    if kind == "usb":
        step("one network port and an adapter on USB are enough")
        vm = make(kind, disk, nics=1, more=ADAPTER).start()
        try: offered(vm)
        finally: vm.kill()
    step(f"install from {kind}")
    vm = make(kind, disk).start()
    try:
        vm.p.expect(rb"EARLY ACCESS: this version is for testing", timeout=120 * SLOW)
        lines = offered(vm); print("\n".join(lines)); assert [l.split()[0] for l in lines] == ["1"], "only the disk, never the medium"
        vm.p.sendline(b"1"); vm.p.expect(rb"Type ERASE to install")
        vm.p.sendline(b"ERASE")
        vm.p.expect(rb"Installed\. Remove the medium", timeout=300 * SLOW)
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
