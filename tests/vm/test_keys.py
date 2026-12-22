#!/usr/bin/env python3
"""New signing keys over the years (internal/keys), with throwaway keys only: a
forged rotation is refused; a router two generations of keys behind walks the
chain and installs an update; keys that expired give a clear message, and can
still introduce the next ones; a revoked key is refused, and introduces no keys
even with a signature dated before its revocation.
Usage: test_keys.py <out dir>   Needs the dev builds 0.1.0 and 0.1.1 of build-fixtures.sh."""
import json, os, shutil, subprocess, sys, time
from vm import ARCH, VM, clone, install_log, online, step

out, root, work = sys.argv[1], "/work/vm/keys-updates", "/work/vm/keys"
arch = {"x86_64": "x86-64", "aarch64": "arm64"}[ARCH]
gen1 = "/work/keys"  # the development keys the images were built with


def sh(cmd, **env):
    p = subprocess.run(cmd, shell=True, capture_output=True, text=True, env={**os.environ, **env})
    assert p.returncode == 0, f"{cmd}: {p.stdout}{p.stderr}"
    return p.stdout


def keys(name, generation, previous=None, valid_until=None):
    d = f"{work}/{name}"
    sh(f"bash release/create-keys --test {d}", GENERATION=str(generation), PREVIOUS=previous or "")
    if valid_until:  # before it signs or is signed: it is part of the statement
        sh(f"jq --arg u {valid_until} '.valid_until = $u' {d}/generation.json > {d}/g && mv {d}/g {d}/generation.json")
    return d


chain = f"{work}/chain.json"


def rotate(old, new, which="both"):
    sh(f"bash release/rotate-keys {old} {new} {chain} {which}")


def serve(signer, statements=chain):
    """Version 0.1.1, signed with the primary key of signer, with the chain."""
    d = f"{work}/payload"
    shutil.rmtree(d, ignore_errors=True); shutil.copytree(f"{out}/0.1.1-dev/update", d)
    sh(f"GNUPGHOME={signer}/gnupg gpg --batch --yes --quiet --local-user $(cat {signer}/gnupg/primary.fpr) --detach-sign -o {d}/SHA256SUMS.gpg {d}/SHA256SUMS")
    shutil.copy(statements, f"{d}/thermopylae-keys.json")
    print(sh(f"bash server/updates/publish {d} {root} stable {arch}", PUBRING=f"{signer}/import-pubring.pgp").strip())


shutil.rmtree(work, ignore_errors=True); shutil.rmtree(root, ignore_errors=True); os.makedirs(work); os.makedirs(root)
with open(chain, "w") as f:
    json.dump({"statements": []}, f)
log = open("/work/vm/caddy-keys.log", "w")
caddy = subprocess.Popen(["caddy", "run", "--config", "server/updates/Caddyfile", "--adapter", "caddyfile"], stdout=log, stderr=log,
                         env={**os.environ, "UPDATES_SITE": "http://:8000", "UPDATES_ROOT": root, "XDG_DATA_HOME": "/work/vm/caddy", "XDG_CONFIG_HOME": "/work/vm/caddy"})
vm = VM(clone(f"{out}/0.1.0-dev/thermopylae-os_0.1.0.raw", "/work/vm/keys.qcow2"), "keys").start()
ukis = lambda: vm.run("ls /boot/EFI/Linux").split()
system = lambda: json.loads(vm.run("thermo status -json"))["system"]
generation = lambda: '"generation": %d' % json.loads(vm.run("cat /var/lib/thermopylae/keys/trust.json"))["generations"][-1]["generation"]


def check(ok):
    rc, txt = vm.run("thermo update", timeout=120, check=False); print(txt)
    assert (rc == 0) == ok, txt
    return txt


try:
    vm.login(); vm.wait_booted(); online(vm)
    assert json.loads(vm.run("cat /usr/share/thermopylae/keys/generation.json"))["generation"] == 1

    step("a forged rotation is refused")
    s1 = keys("stranger1", 1)
    s2 = keys("stranger2", 2, s1)
    forged = f"{work}/forged.json"
    sh(f"bash release/rotate-keys {s1} {s2} {forged}")
    serve(s2, forged)
    txt = check(False)
    assert "is refused: it is not signed with any key this router knows" in txt
    assert "new keys that are not signed with keys this router trusts. They were ignored" in txt
    assert generation() == '"generation": 1'
    # systemd checks with what the router trusts, too.
    rc, txt = vm.run("/usr/lib/systemd/systemd-sysupdate update 2>&1", timeout=300, check=False); print(txt[-300:])
    assert rc != 0 and ukis() == ["thermopylae-os_0.1.0.efi"]

    step("a router two generations of keys behind updates")
    g2 = keys("gen2", 2, gen1)
    g3 = keys("gen3", 3, g2)
    rotate(gen1, g2); rotate(g2, g3, "backup")
    # The stranger's statement stays in the chain: it must not get in the way.
    sh(f"jq -s '{{statements: (.[0].statements + .[1].statements)}}' {chain} {forged} > {work}/both.json")
    serve(g3, f"{work}/both.json")
    txt = check(True)
    assert "Version 0.1.1 is available" in txt
    assert generation() == '"generation": 3'
    certs = vm.run("ls /etc/verity.d"); print(certs)
    assert "thermopylae-3-primary.crt" in certs and "thermopylae-1-backup.crt" in certs
    # The new keys are a few seconds old, and the router's clock is an hour behind:
    # a signature is judged by its own date, so that does not matter.
    print(vm.run("systemctl stop systemd-timesyncd; date -s '-1 hour'"))
    rc, txt = vm.run("thermo update install", timeout=300, check=False); print(txt[-300:])
    assert rc == 0, txt + "\n" + install_log(vm)
    print(vm.run("date -s '+1 hour'; systemctl start systemd-timesyncd"))
    assert any(u.startswith("thermopylae-os_0.1.1") for u in ukis()), ukis()

    step("an expired key gives a clear message")
    g4 = keys("gen4", 4, g3, "2020-12-31")
    rotate(g3, g4)
    serve(g4)
    txt = check(False)
    assert "with key" in txt and "which was valid only until 2020-12-31. Nothing was installed" in txt, txt
    assert "generation 4, expired on 2020-12-31" in txt
    for _ in range(15):  # the router looks at this every few seconds
        if any("expired on 2020-12-31" in w for w in system().get("keys", [])): break
        time.sleep(1)
    else: raise AssertionError(system())
    vm.run("for i in $(seq 10); do grep -q 'Keys' /run/thermopylae/console.issue && ok=1 && break; sleep 1; done; [ -n \"$ok\" ]", timeout=20)

    step("expired keys still introduce the next ones")
    g5 = keys("gen5", 5, g4)
    rotate(g4, g5)
    serve(g5)
    txt = check(True)
    assert "The keys of generation 4 expired on 2020-12-31, but they still introduced generation 5" in txt
    assert generation() == '"generation": 5'

    step("a revoked key is refused")
    fpr = open(f"{g5}/gnupg/primary.fpr").read().strip()
    sh(f"bash release/revoke-key {g5} {chain} {fpr} 2020-01-01T00:00:00Z 'a test'")
    print(sh(f"bash server/updates/publish-keys {chain} {root}").strip())
    txt = check(False)
    assert "which was revoked on 2020-01-01 (a test). Nothing was installed" in txt
    assert "thermopylae-1" in vm.run("ls /etc/verity.d"), "the package certificates of older generations stay"

    step("a revoked key introduces no keys, whatever date it writes")
    thief = keys("thief6", 6, g5)
    stolen = f"{work}/stolen.json"
    shutil.copy(chain, stolen)
    # Dated before the revocation's own date, as a thief would.
    with open(f"{g5}/gnupg/gpg.conf", "w") as f:
        f.write("faked-system-time 20190601T000000!\nignore-time-conflict\n")
    sh(f"bash release/rotate-keys {g5} {thief} {stolen} primary")
    os.remove(f"{g5}/gnupg/gpg.conf")
    serve(thief, stolen)
    txt = check(False)
    assert "is refused" in txt and generation() == '"generation": 5', txt
    assert "new keys that are not signed with keys this router trusts" in txt
    print("KEYS TEST PASSED")
finally:
    vm.kill(); caddy.terminate()
