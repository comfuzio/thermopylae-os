#!/usr/bin/env python3
"""The release image must boot healthy, be set up from its console, and offer no way in without a password. Usage: test_release.py <qcow2>"""
import shutil, sys, pexpect
from vm import VM, step

PASSWORD = b"correct-horse-42"   # for this throwaway VM only

disk = "/work/vm/release.qcow2"; shutil.copy(sys.argv[1], disk)
vm = VM(disk, "release").start()
try:
    say = lambda q, a: (vm.p.expect(q, timeout=60), vm.p.sendline(a))
    step("healthy, and the console asks the setup questions")
    vm.p.expect(rb"Finished [^\n]*thermo-health", timeout=180)
    say(rb"Press Enter[^\n]* ", b""); say(rb"User name[^\n]*: ", b"")
    say(rb"at least 10 characters: ", b"short"); say(rb"at least 10 characters: ", PASSWORD); say(rb"Password again: ", PASSWORD)
    say(rb"SSH public key[^\n]*: ", b""); say(rb"goes to the internet[^\n]*: ", b"1"); say(rb"or auto[^\n]*: ", b"")
    say(rb"LAN address of this router[^\n]*: ", b""); vm.p.expect([rb"online. Keep", rb"anyway"], timeout=180); print(vm.p.after.decode())
    vm.p.sendline(b"y"); vm.p.expect(rb"Done. Devices", timeout=60)
    step("the administrator can log in and use sudo")
    vm.p.sendline(b""); say(rb"thermopylae login: ", b"admin"); say(rb"assword: ", PASSWORD)
    vm.p.expect(rb"admin@[^\n]*\$ ", timeout=30); vm.p.sendline(b"sudo thermo status"); say(rb"assword[^\n]*: ", PASSWORD)
    vm.p.expect(rb"wan1 +10\.0\.2\.\d+/24 +(up|down)", timeout=30); print(vm.p.after.decode()); vm.p.sendline(b"exit")
    vm.p.expect(rb"thermopylae login: ", timeout=60)
    step("root login is refused")
    vm.p.sendline(b"root"); vm.p.expect(rb"assword: ", timeout=20); vm.p.sendline(b"")
    assert vm.p.expect([rb"incorrect", rb"root@"], timeout=30) == 0
    print("RELEASE TEST PASSED")
finally:
    vm.kill()
