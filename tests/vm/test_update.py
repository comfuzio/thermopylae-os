#!/usr/bin/env python3
"""A/B updates from the real update server (server/updates): good, forged, unhealthy, and unbootable.
Usage: test_update.py <out dir>   Needs dev builds 0.1.0, 0.1.1 (good), 0.1.2 (BREAK=health), 0.1.3 (BREAK=early)."""
import glob, json, os, re, shutil, subprocess, sys, time
from vm import ARCH, VM, clone, install_log, online, step, wait_wan

out, root = sys.argv[1], "/work/vm/updates"
arch = {"x86_64": "x86-64", "aarch64": "arm64"}[ARCH]
publish = lambda release: subprocess.run(["bash", "server/updates/publish", release, root, "stable", arch], capture_output=True, text=True)


def serve(version, forge=False):
    if not forge:
        p = publish(f"{out}/{version}-dev/update"); print(p.stdout.strip()); assert p.returncode == 0, p.stderr
        return
    # Valid checksums, but a manifest our key never signed: the publish script refuses it ...
    fake = "/work/vm/forged"
    shutil.rmtree(fake, ignore_errors=True); shutil.copytree(f"{out}/{version}-dev/update", fake)
    with open(f"{fake}/SHA256SUMS", "a") as f:
        f.write("0" * 64 + "  extra-file\n")
    p = publish(fake); print(p.stderr.strip()); assert p.returncode != 0 and "not signed" in p.stderr
    # ... so an attacker who took over the server puts it there directly.
    shutil.rmtree(f"{root}/snapshots/forged", ignore_errors=True); shutil.copytree(fake, f"{root}/snapshots/forged")
    os.makedirs(f"{root}/stable", exist_ok=True)
    if os.path.lexists(f"{root}/stable/{arch}"): os.remove(f"{root}/stable/{arch}")
    os.symlink("../snapshots/forged", f"{root}/stable/{arch}")


shutil.rmtree(root, ignore_errors=True); os.makedirs(root)
log = open("/work/vm/caddy.log", "w")
caddy = subprocess.Popen(["caddy", "run", "--config", "server/updates/Caddyfile", "--adapter", "caddyfile"], stdout=log, stderr=log,
                         env={**os.environ, "UPDATES_SITE": "http://:8000", "UPDATES_ROOT": root, "XDG_DATA_HOME": "/work/vm/caddy", "XDG_CONFIG_HOME": "/work/vm/caddy"})

vm = VM(clone(f"{out}/0.1.0-dev/thermopylae-os_0.1.0.raw", "/work/vm/update.qcow2"), "update").start()
version = lambda: vm.run(". /etc/os-release; echo $IMAGE_VERSION")
ukis = lambda: vm.run("ls /boot/EFI/Linux").split()
update = lambda **k: vm.run("/usr/lib/systemd/systemd-sysupdate update 2>&1", timeout=300, **k)
why = lambda: vm.run("journalctl -u 'thermo-*' -n 40 --no-pager -o short-monotonic; ip route; thermo status", check=False)[1]


system = lambda: json.loads(vm.run("thermo status -json"))["system"]


def wait_system(key, want, seconds=60):
    end = time.time() + seconds
    while system().get(key) != want:
        assert time.time() < end, f"{key} is not {want}: {system()}"
        time.sleep(1)


def reboot(timeout=120):
    vm.p.sendline(b"thermo restart"); vm.login(timeout); return vm.wait_booted()


try:
    vm.login(); vm.wait_booted(); vm.run("echo keep > /etc/keep"); online(vm)
    # Needs real internet, so it only informs.
    for _ in range(10):
        if vm.run("resolvectl query -4 --cache=no nlnetlabs.nl", timeout=90, check=False)[0] == 0: break
    print("DNS:", vm.run("resolvectl query -4 --cache=no nlnetlabs.nl 2>&1 | head -5; dmesg | grep -ci oom", timeout=90, check=False)[1])

    step("an optional package, to see that updates and fallbacks leave it alone")
    good = "/work/vm/packages/good"  # made by test_packages.py
    if not os.path.exists(f"{good}/index.json"):
        subprocess.run(["bash", "packages/build", "/work/vm/packages/tree"], check=True, stdout=subprocess.DEVNULL)
        subprocess.run(["bash", "packages/sign", "/work/vm/packages/tree", good, "/work/keys/packages.key", "/work/keys/packages.crt"], check=True, stdout=subprocess.DEVNULL)
    print(subprocess.run(["bash", "server/updates/publish-packages", good, root], check=True, capture_output=True, text=True).stdout.strip())
    vm.run("thermo package install tailscale && thermo confirm", timeout=240)
    def packaged():
        vm.run("for i in $(seq 30); do thermo status | grep -q 'not logged in' && ok=1 && break; sleep 1; done; [ -n \"$ok\" ] && systemctl is-active thermo-tailscale", timeout=90)
    packaged()

    step("forged manifest is refused")
    serve("0.1.1", forge=True)
    rc, txt = update(check=False); print(txt[-300:])
    assert rc != 0 and ukis() == ["thermopylae-os_0.1.0.efi"]
    rc, txt = vm.run("thermo update", check=False); print(txt)
    assert rc != 0 and "is refused: it was changed after it was signed" in txt and "is available" not in txt
    assert "update" not in system()

    step("good update is installed and marked good")
    serve("0.1.1")
    # The router finds it by itself. After the failure above it would wait an hour.
    vm.run("systemctl restart thermo-netd"); wait_system("update", "0.1.1", 90)
    vm.run("for i in $(seq 10); do grep -q 'version 0.1.1 is available' /run/thermopylae/console.issue && ok=1 && break; sleep 1; done; [ -n \"$ok\" ]", timeout=20)
    assert ukis() == ["thermopylae-os_0.1.0.efi"], "looking must not install"
    txt = vm.run("thermo update"); print(txt); assert "What is new in 0.1.1:\n\n- Test build 0.1.1" in txt and "What is new in 0.1.0" not in txt
    rc, txt = vm.run("thermo update install", timeout=300, check=False); print(txt[-600:]); assert rc == 0, txt + "\n" + install_log(vm) + why()
    assert len(re.findall(r"installing: [1-9]\d* %", txt)) > 2, "no progress was shown"
    print(ukis()); wait_system("ready", "0.1.1"); assert "update" not in system() and version() == "0.1.0"
    # Nothing else may be lost by the restart.
    vm.run("sed 's/\"version\":1,/\"version\":1,\"hostname\":\"other\",/' /root/c.json > /root/o.json; thermo apply -t 120 /root/o.json")
    rc, txt = vm.run("thermo restart", check=False); print(txt); assert rc != 0 and "waiting for confirmation" in txt
    vm.run("thermo rollback")
    assert "thermopylae-os_0.1.1+3-0.efi" in ukis()
    assert reboot() == "running", vm.run("systemctl --failed")
    assert version() == "0.1.1" and vm.run("cat /etc/keep") == "keep"
    assert vm.run("grep '^== ' /usr/share/thermopylae/changelog.txt").split("\n") == ["== 0.1.1 ==", "== 0.1.0 =="]
    assert "wan1" in vm.run("thermo status"); packaged()
    vm.run("systemctl start systemd-bless-boot; sync"); print(ukis())
    assert "thermopylae-os_0.1.1.efi" in ukis()

    for bad, why in (("0.1.2", "unhealthy"), ("0.1.3", "unbootable")):
        step(f"{why} update falls back without help")
        serve(bad); wait_wan(vm); rc, txt = vm.run("thermo update install", timeout=300, check=False); print(txt[-200:]); assert rc == 0, txt + "\n" + install_log(vm)
        print(ukis())
        assert f"thermopylae-os_{bad}+3-0.efi" in ukis()
        vm.p.sendline(b"thermo restart")
        # The bad version must fail three times; then 0.1.1 is started by the boot loader.
        vm.p.expect(rb"Welcome to [^\n]*thermopylae-os 0\.1\.1", timeout=600)
        vm.login(); vm.wait_booted()
        print("back on", version(), ukis())
        assert version() == "0.1.1" and f"thermopylae-os_{bad}+0-3.efi" in ukis()
        assert vm.run("cat /etc/keep") == "keep"; packaged()
        vm.run("systemctl is-active thermo-health postgresql")
        wait_system("failed", bad); wait_wan(vm)
        txt = vm.run("thermo update"); print(txt)
        assert f"Version {bad} did not start" in txt and "nothing newer" in txt, "a version that failed here must not be offered again"

    step("older versions stay on the server, and it keeps no visitor logs")
    pool = sorted(os.path.basename(f) for f in glob.glob(f"{root}/pool/{arch}/*")); print(pool)
    assert any("0.1.1" in f for f in pool) and any("0.1.3" in f for f in pool)
    assert subprocess.run(["curl", "-sf", "-o", "/dev/null", "http://127.0.0.1:8000/snapshots/"]).returncode != 0, "only the channels and the pool are served"
    logged = open("/work/vm/caddy.log").read(); print(logged[-500:])
    assert "10.0.2" not in logged and "SHA256SUMS" not in logged, "the server logs its visitors"
    print("UPDATE TEST PASSED")
finally:
    vm.kill(); caddy.terminate()
