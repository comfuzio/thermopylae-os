#!/usr/bin/env python3
"""Updates that go wrong: the power fails at any moment, the internet or the server goes away, one byte
is changed, the disk is full. The router must come up with one of the two versions and its settings, and
the next try must work. Usage: test_update_faults.py <out dir> [cuts]   Needs dev builds 0.1.0 and 0.1.1."""
import concurrent.futures as cf, json, os, random, shutil, signal, subprocess, sys, time
from vm import ARCH, VM, clone, install_log, online, step

out, cuts = sys.argv[1], int(sys.argv[2]) if len(sys.argv) > 2 else 12
arch, root, W = {"x86_64": "x86-64", "aarch64": "arm64"}[ARCH], "/work/vm/faults", "/work/vm"
seed = int(os.environ.get("SEED", time.time())); rnd = random.Random(seed); print("seed", seed)
shutil.rmtree(root, ignore_errors=True); os.makedirs(root)
publish = lambda d: subprocess.run(["bash", "server/updates/publish", d, root, "stable", arch], check=True, stdout=subprocess.DEVNULL)
publish(f"{out}/0.1.1-dev/update")


def server():
    return subprocess.Popen(["caddy", "run", "--config", "server/updates/Caddyfile", "--adapter", "caddyfile"], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
                            env={**os.environ, "UPDATES_SITE": "http://:8000", "UPDATES_ROOT": root, "XDG_DATA_HOME": f"{W}/caddy", "XDG_CONFIG_HOME": f"{W}/caddy"})


def version(vm): return vm.run(". /etc/os-release; echo $IMAGE_VERSION")


def sane(vm, text):
    """One of the two versions, everything runs, and nothing of the owner's is lost."""
    state, v = vm.wait_booted(), version(vm)
    s = json.loads(vm.run("thermo status -json"))
    files = vm.run("ls /boot/EFI/Linux").split()
    print(f"{text}: {v} {state} {s['mode']}, {files}", flush=True)
    assert state == "running", vm.run("systemctl --failed; journalctl -b -p err --no-pager | tail -20")
    assert v in ("0.1.0", "0.1.1") and s["mode"] == "normal" and s["gen"] == s["confirmed"]
    assert vm.run("cat /etc/keep; thermo show | sha256sum") == WANT, "settings are lost"
    vm.run("for i in $(seq 40); do ping -c1 -W1 10.0.2.2 >/dev/null && ok=1 && break; sleep 1; done; [ -n \"$ok\" ]", timeout=100)
    return v


def install(vm):
    rc, txt = vm.run("thermo update install", timeout=400, check=False)
    assert rc == 0, txt[-600:] + install_log(vm)


def restart(vm):
    vm.p.sendline(b"thermo restart"); vm.login(180)


def finish(vm, text):
    """The next try works, whatever was left behind."""
    if version(vm) == "0.1.0":
        if "0.1.1" not in vm.run("ls /boot/EFI/Linux"): install(vm)
        restart(vm)
    assert sane(vm, f"{text}, then") == "0.1.1"


def overlay(name):
    d = f"{W}/faults-{name}.qcow2"
    for f in (d, f"{d}.vars"):
        if os.path.exists(f): os.remove(f)
    subprocess.run(["qemu-img", "create", "-q", "-f", "qcow2", "-b", BASE, "-F", "qcow2", d], check=True); shutil.copy(f"{BASE}.vars", f"{d}.vars")
    return VM(d, f"f{name}")


def drop(vm):
    vm.kill()
    for f in (vm.disk, f"{vm.disk}.vars"): os.remove(f)


def cut(n, share, late, when=None):
    """The power fails after this share of the installation, this long after the restart into the new version,
    when its boot file appears, or as soon as the router says that it is installed."""
    text = f"cut {n:2} " + (when or (f"{late:.1f} s into the first start" if late else f"at {share:.0%}"))
    vm = overlay(f"c{n}").start(); vm.login(); vm.wait_booted()
    if late:
        install(vm); vm.p.sendline(b"thermo restart"); vm.firmware(); time.sleep(late)
    elif when:
        if "file" in when: vm.p.sendline(b"(until ls /boot/EFI/Linux | grep -q '0.1.1+3-0.efi$'; do sleep 0.02; done; echo; echo IS IN''STALLED) &")
        vm.p.sendline(b"clear; thermo update install"); vm.p.expect(rb"IS INSTALLED|0.1.1 is installed", timeout=200)
    else:
        vm.p.sendline(b"thermo update install"); time.sleep(share * TOOK)
    os.kill(vm.p.pid, signal.SIGKILL); vm.kill(); vm.start(); vm.login(180)
    v = sane(vm, text)
    assert v == "0.1.1" or when != "when it says installed", "it said that the new version is installed"
    finish(vm, text)
    assert all(f.endswith(".efi") for f in vm.run("ls -A /boot/EFI/Linux").split()), vm.run("ls -lA /boot/EFI/Linux")
    drop(vm); return text


caddy = server(); BASE = clone(f"{out}/0.1.0-dev/thermopylae-os_0.1.0.raw", f"{W}/faults-base.qcow2")
try:
    step("a router with settings, and how long an update takes")
    vm = VM(BASE, "base").start(); vm.login(); vm.wait_booted(); online(vm); vm.run("echo keep > /etc/keep; sync")
    WANT = vm.run("cat /etc/keep; thermo show | sha256sum")
    vm.p.sendline(b"poweroff"); vm.p.expect(__import__("pexpect").EOF, timeout=90); vm.kill()
    vm = overlay("time").start(); vm.login(); vm.wait_booted(); t = time.time(); install(vm); TOOK = time.time() - t; print(f"{TOOK:.0f} s"); drop(vm)

    step(f"{cuts + 2} power cuts, at random moments of the installation and of the first start")
    late = cuts // 4  # and the others spread over the installation
    jobs = [(i, (i + rnd.random()) / (cuts - late) * 1.05, 0) for i in range(cuts - late)] + [(cuts - late + i, 0, rnd.uniform(1, 14)) for i in range(late)]
    jobs += [(cuts, 0, 0, "when the file appears"), (cuts + 1, 0, 0, "when it says installed")]
    with cf.ThreadPoolExecutor(4) as pool:
        bad = []
        for f in cf.as_completed([pool.submit(cut, *j) for j in jobs]):
            if f.exception(): bad.append(repr(f.exception())[:1500]); print("BAD", bad[-1], flush=True)
    assert not bad, f"{len(bad)} of {len(jobs)} power cuts were not survived"

    vm = overlay("rest").start(); vm.login(); vm.wait_booted()
    def fails(why, during=None):
        t = time.time(); vm.p.sendline(b"thermo update install; echo RC$?-")
        if during: during()
        vm.p.expect(rb"RC(\d+)-", timeout=420); rc, txt = int(vm.p.match.group(1)), vm.p.before.decode(errors="replace").replace("\r", "\n"); vm.p.expect(rb"READY-1-# ")
        print(f"{why}: {rc} after {time.time() - t:.0f} s: {' '.join(txt.split())[-420:]}")
        assert rc != 0, "it was installed"
        assert vm.run("ls /boot/EFI/Linux").split() == ["thermopylae-os_0.1.0.efi"], "something is left that could be started"

    step("the server goes away in the middle")
    def away(): vm.p.expect(rb"installing: 3\d %", timeout=120); caddy.kill(); caddy.wait()
    fails("the server is gone", away); caddy = server(); time.sleep(1)

    step("the internet stands still in the middle")
    def still(): vm.p.expect(rb"installing: 3\d %", timeout=120); caddy.send_signal(signal.SIGSTOP)
    fails("nothing arrives any more", still); caddy.send_signal(signal.SIGCONT)

    step("one changed byte in a file")
    f = next(e.path for e in os.scandir(f"{root}/stable/{arch}/") if e.name.endswith(".root.zst"))
    def flip():
        with open(f, "r+b") as h: h.seek(200_000_000); b = h.read(1); h.seek(-1, 1); h.write(bytes([b[0] ^ 1]))
    served = lambda: subprocess.run(f"curl -sf http://127.0.0.1:8000/stable/{arch}/{os.path.basename(f)} | sha256sum", shell=True, capture_output=True, text=True).stdout.split()[0]
    good = served(); assert good in open(f"{root}/stable/{arch}/SHA256SUMS").read()
    flip(); assert served() != good; fails("one byte is wrong"); flip(); assert served() == good

    step("no space left for data")
    # Reserved, not written: a slow computer needs minutes to write it all. Only the last few MB are written.
    print(vm.run("mkdir /var/fill; for m in 4096 512 64 8 1; do while fallocate -l ${m}M /var/fill/$((i=i+1)) 2>/dev/null; do :; done; done; "
                 "timeout 60 dd if=/dev/zero of=/var/fill/last bs=1M 2>/dev/null; sync; df -BM /var | tail -1", timeout=200))
    assert int(vm.run("df --output=avail -BM /var | tail -1").strip(" M")) < 50, "the disk is not full"
    rc, txt = vm.run("thermo update install", timeout=420, check=False); print("full disk:", rc, " ".join(txt.split())[-400:])
    vm.run("rm -rf /var/fill; sync; systemctl reset-failed thermo-system-install"); assert sane(vm, "after the full disk") == "0.1.0"
    finish(vm, "after all of it"); drop(vm)
    print("UPDATE FAULTS TEST PASSED")
finally:
    if caddy.poll() is None: caddy.send_signal(signal.SIGCONT); caddy.terminate()
