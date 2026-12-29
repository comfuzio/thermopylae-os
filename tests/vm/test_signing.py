#!/usr/bin/env python3
"""Release signing, with throwaway keys only: an unsigned build as CI makes it,
signed by release/sign, booted with Secure Boot, and updated with the backup key.
Usage: test_signing.py   Runs in the build container, from the repository."""
import glob, os, shutil, subprocess, sys, pexpect
from vm import ARCH, FIRMWARE_LIMIT, HANDOVER, VM, clone, online, step

work = "/work/signing"
arch = {"x86_64": "x86-64", "aarch64": "arm64"}[ARCH]


def sh(cmd, check=True, **env):
    p = subprocess.run(["bash", "-c", cmd], capture_output=True, text=True, env={**os.environ, **env})
    if check and p.returncode:
        raise AssertionError(f"[{cmd}] exited {p.returncode}:\n{p.stdout[-2000:]}\n{p.stderr[-2000:]}")
    return p


def in_terminal(cmd, **env):
    """As the owner runs it: some tools ask questions, but only in a terminal."""
    out, code = pexpect.run(f"bash -c '{cmd}'", timeout=600, withexitstatus=True, encoding="utf8", env={**os.environ, **env})
    assert code == 0, f"[{cmd}] in a terminal: {'it waits for an answer' if code is None else f'exited {code}'}\n{out[-2000:]}"
    return out


def bundle(d):
    """The hash of a build's list, as the CI log shows it."""
    return sh(f"sha256sum {d}/BUNDLE.SHA256SUMS").stdout.split()[0]


def der(crt):
    return subprocess.run(["openssl", "x509", "-in", crt, "-outform", "DER"], capture_output=True, check=True).stdout


def secure_boot(vm):
    """Log in, and tell whether the firmware checked what it started."""
    vm.login(); assert vm.wait_booted() == "running", vm.run("systemctl --failed")
    sb = vm.run("bootctl status 2>/dev/null | grep -i 'secure boot'"); print(sb)
    # Fedora's arm64 firmware has no Secure Boot.
    assert ARCH != "x86_64" or "Secure Boot: enabled" in sb


def build(version, keys):
    """An unsigned dev build, as CI makes it for a release."""
    out, log = f"{work}/out", f"{work}/build-{version}.log"
    p = sh(f"bash build/image.sh > {log} 2>&1 && bash packaging/package.sh installer >> {log} 2>&1", check=False,
           VERSION=version, PROFILE="dev", SIGN="no", PUBLIC_KEYS=keys, OUT=out)
    if p.returncode:
        raise AssertionError(f"the build of {version} failed:\n{sh(f'tail -40 {log}; df -h {work}').stdout}")
    return f"{out}/{version}-dev"


shutil.rmtree(work, ignore_errors=True); os.makedirs(work)
keys, stranger, dev = f"{work}/keys", f"{work}/stranger", f"{work}/dev"
vm = None
try:
    step("throwaway twin keys")
    for k in (keys, stranger, dev):
        sh(f"bash release/create-keys --test {k}")
    print(open(f"{keys}/FINGERPRINTS").read())
    assert sh(f"bash release/create-keys {keys}", check=False).returncode != 0, "release keys over existing ones"
    step("the backup certificate is in KEK and db, so it can still change db; PK is the primary alone")
    backup, primary = der(f"{keys}/secureboot-backup.crt"), der(f"{keys}/secureboot.crt")
    for var, has_backup in (("PK", False), ("KEK", True), ("db", True)):
        auth = open(f"{keys}/auto/{var}.auth", "rb").read()
        assert primary in auth, f"{var} lacks the primary certificate"
        assert (backup in auth) == has_backup, f"{var}: backup certificate {'missing' if has_backup else 'present'}"

    step("an unsigned build, as CI makes it")
    b = build("0.2.0", keys)
    sh(f". release/lib.sh && unsigned {b}/thermopylae-os_0.2.0.efi && unsigned {b}/installer/thermopylae-installer.efi")
    assert not os.path.exists(f"{b}/update") and not os.path.exists(f"{b}/SIGNED")
    assert b"0" * 64 in open(f"{b}/installer/thermopylae-installer.efi", "rb").read(), "the installer's placeholder"

    step("a changed file is refused before signing")
    shutil.copytree(b, f"{work}/changed")
    with open(sh(f"ls {work}/changed/*.root.raw").stdout.strip(), "r+b") as f:
        f.seek(4096); f.write(b"\xff")
    p = sh(f"bash release/sign {work}/changed {keys}", check=False); print(p.stderr.strip())
    assert p.returncode and "does not match" in p.stderr
    shutil.rmtree(f"{work}/changed")

    step("a file that is not in the list is refused, and so is a hash that is not CI's")
    shutil.copytree(b, f"{work}/extra")
    shutil.copy(f"{work}/extra/installer/thermopylae-installer.efi", f"{work}/extra/installer/thermopylae-installer-2.efi")
    p = sh(f"bash release/sign {work}/extra {keys}", check=False, BUNDLE_SHA256=bundle(b)); print(p.stderr.strip())
    assert p.returncode and "thermopylae-installer-2.efi is not in BUNDLE.SHA256SUMS" in p.stderr
    shutil.rmtree(f"{work}/extra")
    p = sh(f"bash release/sign {b} {keys}", check=False, BUNDLE_SHA256="0" * 64); print(p.stderr.strip())
    assert p.returncode and "is not the hash" in p.stderr
    p = sh(f"echo no | bash release/sign {b} {keys}", check=False); print(p.stdout.strip()[-120:], p.stderr.strip())
    assert p.returncode and "not confirmed" in p.stderr and bundle(b) in p.stdout
    assert not os.path.exists(f"{b}/SIGNED"), "a refused build must stay unsigned"

    step("a development image trusts releases too, but a release trusts no other key")
    d = f"{work}/development"; shutil.copytree(b, d)
    # Release keys do not say that they are for tests.
    real = f"{work}/real"; shutil.copytree(dev, real, ignore=shutil.ignore_patterns("S.*"))  # not the sockets of gpg-agent
    sh(f"openssl req -new -x509 -key {real}/secureboot.key -sha256 -days 9 -subj '/CN=thermopylae-os Secure Boot primary (release)/' -out {real}/secureboot.crt")
    p = sh(f"bash release/sign {d} {real}", check=False, BUNDLE_SHA256=bundle(d), ALSO_TRUST=keys); print(p.stderr.strip())
    assert p.returncode and "test keys only" in p.stderr and not os.path.exists(f"{d}/SIGNED")
    print(sh(f"bash release/sign {d} {dev}", BUNDLE_SHA256=bundle(d), ALSO_TRUST=keys).stdout.strip())
    sh(f"sbverify --cert {dev}/secureboot.crt {d}/thermopylae-os_0.2.0.efi")
    sh(f". release/lib.sh && esp_mtools {d}/thermopylae-os_0.2.0.raw && mcopy -n e:/loader/keys/auto/db.auth {work}/both.auth")
    both, own = open(f"{work}/both.auth", "rb").read(), open(f"{keys}/auto/db.auth", "rb").read()
    for k in (dev, keys):
        for c in ("secureboot.crt", "secureboot-backup.crt"): assert der(f"{k}/{c}") in both, f"{k}/{c} is missing in db"
    assert der(f"{dev}/secureboot.crt") not in own, "a release that trusts a development key"
    old = VM(clone(f"{d}/thermopylae-os_0.2.0.raw", f"{work}/development.qcow2"), "development").start()
    shutil.rmtree(d)
    try: secure_boot(old)
    finally: old.kill()

    step("signed with the primary keys, and packaged")
    print(in_terminal(f"bash release/sign {b} {keys}", BUNDLE_SHA256=bundle(b)).strip())
    assert sh(f"bash release/sign {b} {keys}", check=False, BUNDLE_SHA256=bundle(b)).returncode, "signing twice"
    sh(f"bash packaging/package.sh qcow2 iso > {work}/package.log 2>&1", VERSION="0.2.0", PROFILE="dev", OUT=f"{work}/out", KEYS_DIR=keys)
    for f in (f"{b}/thermopylae-os_0.2.0.efi", f"{b}/installer/thermopylae-installer.efi"):
        sh(f"sbverify --cert {keys}/secureboot.crt {f}")
        assert sh(f"sbverify --cert {stranger}/secureboot.crt {f}", check=False).returncode, "verified by another key"
    for d in (f"{b}/update/SHA256SUMS", f"{b}/dist/SHA256SUMS_{'arm64' if ARCH == 'aarch64' else 'amd64'}"):
        sh(f"gpgv --quiet --keyring {keys}/import-pubring.pgp {d}.gpg {d}")
    digest = sh(f"sha256sum {b}/thermopylae-os_0.2.0.raw").stdout.split()[0]
    assert f"thermopylae.image_sha256={digest}".encode() in open(f"{b}/installer/thermopylae-installer.efi", "rb").read()
    esp = sh(f". release/lib.sh && esp_mtools {b}/thermopylae-os_0.2.0.raw && mdir -/ -b e:/loader/keys/auto/ && "
             f"mcopy -n e:/EFI/systemd/$(mdir -/ -b e:/EFI/systemd/ | grep -io 'systemd-boot[a-z0-9]*.efi$') {work}/loader.efi").stdout
    assert "db.auth" in esp; sh(f"sbverify --cert {keys}/secureboot.crt {work}/loader.efi")

    step("a machine that enrolled the development image starts the release, with Secure Boot on")
    disk = clone(f"{b}/thermopylae-os_0.2.0.raw", f"{work}/moved.qcow2"); shutil.copy(old.vars, f"{disk}.vars")
    old = VM(disk, "moved").start()
    try: secure_boot(old)
    finally: old.kill()

    if ARCH == "x86_64":
        step("a machine that trusts only other keys refuses it")
        # Blank firmware starts anything once: it enrolls these keys and restarts.
        sh(f"cp --sparse=always {b}/thermopylae-os_0.2.0.raw {work}/refused.raw && . release/lib.sh && esp_mtools {work}/refused.raw && "
           f"for v in PK KEK db; do mcopy -o {stranger}/auto/$v.auth e:/loader/keys/auto/$v.auth; done")
        old = VM(clone(f"{work}/refused.raw", f"{work}/refused.qcow2"), "refused"); os.remove(f"{work}/refused.raw"); old.spawn()
        try: assert old.p.expect([HANDOVER, rb"Access Denied|Security Violation"], timeout=FIRMWARE_LIMIT) == 1, "it started something that its keys did not sign"
        finally: old.kill()
        print("refused by the firmware")
    for f in glob.glob(f"{work}/development.qcow2*") + glob.glob(f"{work}/moved.qcow2*") + glob.glob(f"{work}/refused.qcow2*"): os.remove(f)

    step("the signed disk boots with Secure Boot, from blank firmware variables")
    vm = VM(clone(f"{b}/thermopylae-os_0.2.0.raw", f"{work}/vm.qcow2"), "signing").start()
    shutil.rmtree(b)  # the machine has its own copy, and the next builds need the room
    secure_boot(vm); online(vm)

    step("an update signed by a stranger is refused, one signed with the backup keys installed")
    root = f"{work}/www"
    for version, k, which in (("0.2.1", stranger, "primary"), ("0.2.2", keys, "backup")):
        u = build(version, keys)
        sh(f"bash release/sign {u} {k} {which}", BUNDLE_SHA256=bundle(u))
        shutil.rmtree(root, ignore_errors=True); os.makedirs(f"{root}/stable")
        shutil.copytree(f"{u}/update", f"{root}/stable/{arch}")
        server = subprocess.Popen([sys.executable, "-m", "http.server", "-d", root, "8000"], stdout=open(f"{work}/server.log", "a"), stderr=subprocess.STDOUT)
        try:
            sh("curl -sf --retry 30 --retry-connrefused --retry-delay 1 -o /dev/null http://127.0.0.1:8000/")  # it takes a moment to start
            rc, out = vm.run("/usr/lib/systemd/systemd-sysupdate update 2>&1", timeout=300, check=False); print(out[-400:])
            efis = vm.run("ls /boot/EFI/Linux")
            if which == "backup":
                assert rc == 0 and f"thermopylae-os_{version}" in efis, "an update signed with the backup key"
            else:
                assert rc != 0 and f"thermopylae-os_{version}" not in efis, "an update signed by a stranger"
        finally:
            server.terminate()
        shutil.rmtree(u)  # 7 GB, and the next build needs the room
    print("SIGNING TEST PASSED")
finally:
    if vm:
        vm.kill()
