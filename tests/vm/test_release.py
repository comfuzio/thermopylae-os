#!/usr/bin/env python3
"""The release image must boot healthy and offer no way in without a password. Usage: test_release.py <qcow2>"""
import shutil, sys, pexpect
from vm import VM, step

disk = "/work/vm/release.qcow2"; shutil.copy(sys.argv[1], disk)
vm = VM(disk, "release").start()
try:
    step("healthy and waiting at a login prompt")
    vm.p.expect(rb"Finished [^\n]*thermo-health", timeout=180)
    vm.p.sendline(b""); vm.p.expect(rb"thermopylae login: ", timeout=60)
    step("root login is refused")
    vm.p.sendline(b"root"); vm.p.expect(rb"assword: ", timeout=20); vm.p.sendline(b"")
    assert vm.p.expect([rb"incorrect", rb"root@"], timeout=30) == 0
    print("RELEASE TEST PASSED")
finally:
    vm.kill()
