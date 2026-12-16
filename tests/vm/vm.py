"""Small QEMU driver: boots a thermopylae-os dev image and runs commands on its serial console."""
import os, re, shutil, subprocess, sys, pexpect

OVMF = "/usr/share/edk2/ovmf"
PROMPT = re.compile(r"READY-\d+-# ")


class VM:
    def __init__(self, disk, name, mem=2048, cpus=1, nics=2, cpu="host", extra=()):
        self.disk, self.name, self.mem, self.cpus, self.nics, self.cpu = disk, name, mem, cpus, nics, cpu
        self.extra, self.p, self.vars = list(extra), None, f"{disk}.vars"
        self.log = open(f"{disk}.{name}.log", "ab")
        if not os.path.exists(self.vars):
            # Blank variables = setup mode, like Proxmox with pre-enrolled-keys=0.
            shutil.copy(f"{OVMF}/OVMF_VARS.fd", self.vars)

    def start(self):
        args = ["-name", self.name, "-machine", "q35,smm=on,accel=kvm", "-cpu", self.cpu,
                "-m", str(self.mem), "-smp", str(self.cpus), "-display", "none", "-monitor", "none",
                "-serial", "stdio",
                "-global", "driver=cfi.pflash01,property=secure,value=on",
                "-drive", f"if=pflash,format=raw,unit=0,readonly=on,file={OVMF}/OVMF_CODE.secboot.fd",
                "-drive", f"if=pflash,format=raw,unit=1,file={self.vars}",
                "-drive", f"if=none,id=d0,format=qcow2,file={self.disk},discard=unmap",
                "-device", "virtio-scsi-pci", "-device", "scsi-hd,drive=d0",
                "-device", "virtio-rng-pci"]
        for i in range(self.nics):
            args += ["-netdev", f"user,id=n{i}", "-device", f"virtio-net-pci,netdev=n{i},mac=52:54:00:00:00:{i+1:02x}"]
        self.p = pexpect.spawn("qemu-system-x86_64", args + self.extra, timeout=240, encoding=None)
        self.p.logfile_read = self.log
        return self

    def login(self, timeout=120):
        """Wait for the autologin shell and give it a prompt we can match."""
        self.p.expect(rb"\[root@[^\]]*\][#] |(?:ba)?sh-5[^#\n]*# |root@[^#\n]*# ", timeout=timeout)
        self.n = 0
        self.p.sendline(b"stty -echo cols 300; export SYSTEMD_PAGER=cat PAGER=cat SYSTEMD_COLORS=0; PS1='READY-''1-# '; PROMPT_COMMAND=")
        self.p.expect(rb"READY-1-# ", timeout=30)
        return self

    def run(self, cmd, timeout=60, check=True):
        self.n += 1
        mark = f"__END{self.n}__"
        self.p.sendline(f"{cmd}\necho {mark[:5]}''{mark[5:]}:$?".encode())
        self.p.expect(rf"{mark}:(\d+)".encode(), timeout=timeout)
        out = self.p.before.decode(errors="replace").replace("\r", "").replace("READY-1-# ", "").strip()
        rc = int(self.p.match.group(1))
        self.p.expect(rb"READY-1-# ", timeout=30)
        if check and rc:
            raise AssertionError(f"[{cmd}] exited {rc}:\n{out}")
        return out if check else (rc, out)

    def wait_booted(self, timeout=180):
        """Block until boot jobs are done; returns the system state."""
        return self.run("systemctl is-system-running --wait || true", timeout=timeout).splitlines()[-1]

    def kill(self):
        if self.p and self.p.isalive():
            self.p.close(force=True)


def wait_wan(vm):
    vm.run("for i in $(seq 30); do ping -c1 -W1 10.0.2.2 && exit_ok=1 && break; sleep 1; done; [ -n \"$exit_ok\" ]", timeout=90)


def online(vm):
    """Give the router its simplest configuration: the first card is the WAN, the second the LAN."""
    conf = ('{"version":1,"ports":[{"name":"wan1","mac":"52:54:00:00:00:01","role":"wan"},{"name":"lan1","mac":"52:54:00:00:00:02","role":"lan","network":"lan"}],'
            '"networks":[{"name":"lan","vlan":1,"address":"192.168.10.1/24","management":true}],"wans":[{"port":"wan1","path":1,"addressing":"dhcp","check":["10.0.2.2"]}],"dns":{"tls_upstreams":["86.54.11.100@unfiltered.joindns4.eu"]}}')
    vm.run(f"echo '{conf}' > /root/c.json; thermo apply /root/c.json && thermo confirm")
    wait_wan(vm)


def clone(raw, dst, size="16G"):
    for f in (dst, f"{dst}.vars"):
        if os.path.exists(f):
            os.remove(f)
    subprocess.run(["qemu-img", "convert", "-O", "qcow2", raw, dst], check=True)
    subprocess.run(["qemu-img", "resize", "-q", dst, size], check=True)
    return dst


def step(msg):
    print(f"== {msg}", flush=True)
