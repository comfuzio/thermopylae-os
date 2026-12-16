#!/usr/bin/env python3
"""Run tests/net/run.sh inside a VM, on our own kernel. Usage: test_net.py <raw dev image>"""
import base64, io, os, sys, tarfile
from vm import VM, clone

here = os.path.dirname(os.path.abspath(__file__)); buf = io.BytesIO()
with tarfile.open(fileobj=buf, mode="w:xz") as t: t.add(f"{here}/../net", "net")
blob = base64.b64encode(buf.getvalue()).decode()
vm = VM(clone(sys.argv[1], "/work/vm/net.qcow2"), "net", cpus=2).start()
try:
    vm.login(); vm.wait_booted(); vm.run("dmesg -n 1")
    for i in range(0, len(blob), 800): vm.run(f"echo {blob[i:i+800]} >> /tmp/n.b64")
    vm.run("base64 -d /tmp/n.b64 | tar -xJ -C /tmp")
    rc, out = vm.run("bash /tmp/net/run.sh 2>&1", timeout=300, check=False)
    print(out); sys.exit(rc)
finally:
    vm.kill()
