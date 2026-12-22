#!/usr/bin/env python3
"""thermo etc: what you changed in /etc, and going back to the image's version.
Usage: test_etc.py <raw dev image>"""
import sys
from vm import VM, clone, step

vm = VM(clone(sys.argv[1], "/work/vm/etc.qcow2"), "etc").start()
SSHD, DOCKER, ADDED, KEPT = "/etc/ssh/sshd_config.d/10-thermopylae.conf", "/etc/docker/daemon.json", "/etc/thermo-test.conf", "/etc/motd.d/keep"
try:
    vm.login(); assert vm.wait_booted() == "running"
    image_sshd = vm.run(f"cat {SSHD}")
    print(vm.run("thermo etc diff"))  # what the system itself changed at its first start

    step("changes are listed")
    vm.run(f"echo 'PermitRootLogin yes' >> {SSHD}; echo mine > {ADDED}; rm {DOCKER}; mkdir -p /etc/motd.d; echo kept > {KEPT}; sync")
    diff = vm.run("thermo etc diff"); print(diff)
    for want in (f"changed   {SSHD}", f"added     {ADDED}", f"deleted   {DOCKER}"):
        assert want in diff, want
    one = vm.run(f"thermo etc diff {SSHD}"); print(one)
    assert "+PermitRootLogin yes" in one and "--- /etc/ssh" in one

    step("only paths inside /etc, and only changed ones")
    for bad in ("/var/lib/thermopylae/etc/upper", "/etc/../var", "/etc", "/etc/hostname-that-does-not-exist"):
        rc, out = vm.run(f"thermo etc reset {bad}", check=False); print(out)
        assert rc != 0, bad

    step("reset at the next start; one change is kept")
    print(vm.run(f"thermo etc reset {SSHD} {ADDED} {DOCKER}"))
    assert "(reset at the next start)" in vm.run("thermo etc diff")
    vm.p.sendline(b"reboot"); vm.login(); assert vm.wait_booted() == "running", vm.run("systemctl --failed")
    print(vm.run("journalctl -b -u thermo-etc-reset -o cat --no-pager"))
    assert vm.run(f"cat {SSHD}") == image_sshd, "the image's version is back"
    assert vm.run(f"test -e {DOCKER} && test ! -e {ADDED} && echo ok") == "ok"
    assert vm.run(f"cat {KEPT}") == "kept", "what was not reset stays"
    diff = vm.run("thermo etc diff"); print(diff)
    assert SSHD not in diff and ADDED not in diff and DOCKER not in diff and KEPT in diff
    assert vm.run("test -e /var/lib/thermopylae/etc/reset && echo left || echo gone") == "gone"
    print("ETC TEST PASSED")
finally:
    vm.kill()
