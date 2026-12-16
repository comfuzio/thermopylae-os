#!/usr/bin/env python3
"""A/B updates: good, forged, unhealthy, and unbootable.
Usage: test_update.py <out dir>   Needs dev builds 0.1.0, 0.1.1 (good), 0.1.2 (BREAK=health), 0.1.3 (BREAK=early)."""
import functools, http.server, os, shutil, sys, threading
from vm import VM, clone, online, step, wait_wan

out, root = sys.argv[1], "/work/vm/www"


class Handler(http.server.SimpleHTTPRequestHandler):
    def log_message(self, *a): pass


def serve(version, forge=False):
    shutil.rmtree(root, ignore_errors=True)
    shutil.copytree(f"{out}/{version}-dev/update", root)
    if forge:   # valid checksums, but a manifest our key never signed
        with open(f"{root}/SHA256SUMS", "a") as f:
            f.write("0" * 64 + "  extra-file\n")


os.makedirs(root, exist_ok=True)
httpd = http.server.ThreadingHTTPServer(("0.0.0.0", 8000), functools.partial(Handler, directory=root))
threading.Thread(target=httpd.serve_forever, daemon=True).start()

vm = VM(clone(f"{out}/0.1.0-dev/thermopylae-os_0.1.0.raw", "/work/vm/update.qcow2"), "update").start()
version = lambda: vm.run(". /etc/os-release; echo $IMAGE_VERSION")
ukis = lambda: vm.run("ls /boot/EFI/Linux").split()
update = lambda **k: vm.run("/usr/lib/systemd/systemd-sysupdate update 2>&1", timeout=300, **k)
why = lambda: vm.run("journalctl -u 'thermo-*' -n 40 --no-pager -o short-monotonic; ip route; thermo status", check=False)[1]


def reboot(timeout=120):
    vm.p.sendline(b"reboot"); vm.login(timeout); return vm.wait_booted()


try:
    vm.login(); vm.wait_booted(); vm.run("echo keep > /etc/keep"); online(vm)
    # Needs real internet, so it only informs.
    for _ in range(10):
        if vm.run("resolvectl query -4 --cache=no nlnetlabs.nl", timeout=90, check=False)[0] == 0: break
    print("DNS:", vm.run("resolvectl query -4 --cache=no nlnetlabs.nl 2>&1 | head -5; dmesg | grep -ci oom", timeout=90, check=False)[1])

    step("forged manifest is refused")
    serve("0.1.1", forge=True)
    rc, txt = update(check=False); print(txt[-300:])
    assert rc != 0 and ukis() == ["thermopylae-os_0.1.0.efi"]

    step("good update is installed and marked good")
    serve("0.1.1"); rc, txt = update(check=False); assert rc == 0, txt + why()
    print(ukis())
    assert "thermopylae-os_0.1.1+3-0.efi" in ukis()
    assert reboot() == "running", vm.run("systemctl --failed")
    assert version() == "0.1.1" and vm.run("cat /etc/keep") == "keep"
    assert "wan1" in vm.run("thermo status")
    vm.run("systemctl start systemd-bless-boot; sync"); print(ukis())
    assert "thermopylae-os_0.1.1.efi" in ukis()

    for bad, why in (("0.1.2", "unhealthy"), ("0.1.3", "unbootable")):
        step(f"{why} update falls back without help")
        serve(bad); wait_wan(vm); update(); print(ukis())
        assert f"thermopylae-os_{bad}+3-0.efi" in ukis()
        vm.p.sendline(b"reboot")
        # The bad version must fail three times; then 0.1.1 is started by the boot loader.
        vm.p.expect(rb"Welcome to [^\n]*thermopylae-os 0\.1\.1", timeout=600)
        vm.login(); vm.wait_booted()
        print("back on", version(), ukis())
        assert version() == "0.1.1" and f"thermopylae-os_{bad}+0-3.efi" in ukis()
        assert vm.run("cat /etc/keep") == "keep"
        vm.run("systemctl is-active thermo-health postgresql")
    print("UPDATE TEST PASSED")
finally:
    vm.kill(); httpd.shutdown()
