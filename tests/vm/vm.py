"""Small QEMU driver: boots a thermopylae-os dev image and runs commands on its serial console.
ARCH=aarch64 runs an arm64 image; on another machine it is emulated, and much slower."""
import atexit, os, platform, re, shutil, subprocess, sys, time, pexpect

ARCH = os.environ.get("ARCH", platform.machine())
# Without KVM, or for another architecture, the machine is emulated: about ten
# times slower, so every wait is longer.
NATIVE = ARCH == platform.machine() and os.access("/dev/kvm", os.R_OK | os.W_OK)
SLOW = 1 if NATIVE else 10
if ARCH == "x86_64":
    FIRMWARE = ["-machine", "q35,smm=on", "-global", "driver=cfi.pflash01,property=secure,value=on"]
    CODE, VARS = "/usr/share/edk2/ovmf/OVMF_CODE.secboot.fd", "/usr/share/edk2/ovmf/OVMF_VARS.fd"
elif ARCH == "aarch64":
    # The kernel's console is ttyAMA0, which is this machine's first serial port.
    # The silent build: the other one logs every change of memory attributes,
    # and emulated, it stalled in the middle of that in 3 of 4 CI runs.
    FIRMWARE = ["-machine", "virt"]
    CODE, VARS = "/usr/share/edk2/aarch64/QEMU_EFI-silent-pflash.raw", "/usr/share/edk2/aarch64/vars-template-pflash.raw"
else:
    sys.exit(f"no VM support for {ARCH}")
PROMPT = re.compile(r"READY-\d+-# ")
# From power-on until Linux starts: the firmware, the boot loader and the
# kernel's EFI stub. It has a limit of its own, so that a stuck firmware is
# noticed in minutes, not after the whole boot's time.
# The installer starts with "quiet", so its own first line marks it instead.
HANDOVER = re.compile(rb"EFI stub: |Linux version |thermopylae-os \S+ installer")
FIRMWARE_LIMIT = 60 if NATIVE else 300
# Emulated arm64 sometimes stops for good, at any point of the boot: in the
# firmware, in the kernel. A boot prints something every few seconds, so this
# long without a single byte means it is stuck, not slow.
STALL_LIMIT = 60 if NATIVE else 300
ATTEMPTS = 3  # power-ons per VM, together for both reasons
LOGIN = re.compile(rb"\[root@[^\]]*\][#] |(?:ba)?sh-5[^#\n]*# |root@[^#\n]*# ")


class VM:
    def __init__(self, disk, name, mem=2048, cpus=1, nics=2, cpu="host", extra=()):
        if not NATIVE and cpu == "host":  # "host" needs KVM
            # arm64 runs on a Cortex-A72, an ARMv8.0 processor, so that a kernel
            # or program built for newer ones fails here. It also has no pointer
            # authentication, which is slow to emulate. A second processor lets
            # QEMU use a second host thread.
            cpu = "cortex-a72" if ARCH == "aarch64" else "max"
            cpus = max(cpus, 2)
        self.disk, self.name, self.mem, self.cpus, self.nics, self.cpu = disk, name, mem, cpus, nics, cpu
        self.extra, self.p, self.vars, self.attempt = list(extra), None, f"{disk}.vars", 1
        self.log = open(f"{disk}.{name}.log", "ab")
        if not os.path.exists(self.vars):
            # Blank variables = setup mode, like Proxmox with pre-enrolled-keys=0.
            shutil.copy(VARS, self.vars)

    def start(self):
        """Power on, and wait until the firmware has started Linux."""
        self.spawn()
        self.firmware()
        return self

    def reboot(self):
        """Restart from the shell, through the firmware again."""
        self.p.sendline(b"reboot")
        self.firmware()

    def firmware(self):
        """Wait for Linux to start. A firmware that hangs is powered off and
        started again, and the log says so: retries must never be silent."""
        while True:
            t = time.time()
            try:
                self.p.expect(HANDOVER, timeout=FIRMWARE_LIMIT)
                print(f"vm {self.name}: Linux started {time.time() - t:.0f} s after the firmware", flush=True)
                return
            except pexpect.TIMEOUT:
                self.power_cycle(f"the firmware did not start Linux within {FIRMWARE_LIMIT} s")

    def power_cycle(self, why):
        """Start again after a hang, at most ATTEMPTS times in all, and say so."""
        last = (self.p.before or b"")[-160:].decode(errors="replace").replace("\r", "")
        if self.attempt >= ATTEMPTS:
            raise AssertionError(f"vm {self.name}: still stuck after {ATTEMPTS} attempts: {why}. Last output: {last!r}")
        self.attempt += 1
        print(f"vm {self.name}: RETRY: {why} (attempt {self.attempt} of {ATTEMPTS}). Last output: {last!r}", flush=True)
        self.kill()
        self.spawn()

    def spawn(self):
        args = ["-name", self.name, *FIRMWARE, "-accel", "kvm" if NATIVE else "tcg", "-cpu", self.cpu,
                "-m", str(self.mem), "-smp", str(self.cpus), "-display", "none", "-monitor", "none",
                "-serial", "stdio",
                "-drive", f"if=pflash,format=raw,unit=0,readonly=on,file={CODE}",
                "-drive", f"if=pflash,format=raw,unit=1,file={self.vars}",
                "-drive", f"if=none,id=d0,format=qcow2,file={self.disk},discard=unmap",
                "-device", "virtio-scsi-pci", "-device", "scsi-hd,drive=d0",
                "-device", "virtio-rng-pci",
                # Only our tests say this: development images ask 10.0.2.2 for updates here, and nowhere else.
                "-smbios", "type=1,family=thermopylae-os VM test"]
        for i in range(self.nics):
            args += ["-netdev", f"user,id=n{i}", "-device", f"virtio-net-pci,netdev=n{i},mac=52:54:00:00:00:{i+1:02x}"]
        self.p = pexpect.spawn(f"qemu-system-{ARCH}", args + self.extra, timeout=240 * SLOW, encoding=None)
        self.p.logfile_read = self.log

    def login(self, timeout=120):
        """Wait for the autologin shell and give it a prompt we can match. A
        boot that prints nothing for STALL_LIMIT is stuck: start it again."""
        end = time.time() + timeout * SLOW
        while True:
            self.log.flush()
            seen = self.log.tell()
            try:
                self.p.expect(LOGIN, timeout=max(1, min(STALL_LIMIT, end - time.time())))
                break
            except pexpect.TIMEOUT:
                self.log.flush()
                if self.log.tell() == seen:
                    self.power_cycle(f"no output at all for {STALL_LIMIT} s while booting")
                    self.firmware()
                    end = time.time() + timeout * SLOW
                elif time.time() >= end:
                    raise
        self.n = 0
        self.p.sendline(b"stty -echo cols 300; export SYSTEMD_PAGER=cat PAGER=cat SYSTEMD_COLORS=0; PS1='READY-''1-# '; PROMPT_COMMAND=")
        self.p.expect(rb"READY-1-# ", timeout=30 * SLOW)
        return self

    def run(self, cmd, timeout=60, check=True):
        timeout *= SLOW
        self.n += 1
        mark = f"__END{self.n}__"
        self.p.sendline(f"{cmd}\necho {mark[:5]}''{mark[5:]}:$?".encode())
        self.p.expect(rf"{mark}:(\d+)".encode(), timeout=timeout)
        out = self.p.before.decode(errors="replace").replace("\r", "").replace("READY-1-# ", "").strip()
        rc = int(self.p.match.group(1))
        self.p.expect(rb"READY-1-# ", timeout=30 * SLOW)
        if check and rc:
            raise AssertionError(f"[{cmd}] exited {rc}:\n{out}")
        return out if check else (rc, out)

    def wait_booted(self, timeout=180):
        """Block until boot jobs are done; returns the system state."""
        return self.run("systemctl is-system-running --wait || true", timeout=timeout).splitlines()[-1]

    def kill(self):
        if self.p and self.p.isalive():
            try:
                self.p.close(force=True)
            except pexpect.ExceptionPexpect:
                # After SIGKILL, pexpect waits a tenth of a second. A VM with
                # gigabytes of memory, on a busy host, can take longer to go.
                for _ in range(300):
                    if not self.p.isalive():
                        return
                    time.sleep(0.1)
                raise


def wait_wan(vm):
    vm.run("for i in $(seq 30); do ping -c1 -W1 10.0.2.2 && exit_ok=1 && break; sleep 1; done; [ -n \"$exit_ok\" ]", timeout=90)


def online(vm):
    """Give the router its simplest configuration: the first card is the WAN, the second the LAN."""
    conf = ('{"version":1,"ports":[{"name":"wan1","mac":"52:54:00:00:00:01","role":"wan"},{"name":"lan1","mac":"52:54:00:00:00:02","role":"lan","network":"lan"}],'
            '"networks":[{"name":"lan","vlan":1,"address":"192.168.10.1/24","management":true}],"wans":[{"port":"wan1","path":1,"addressing":"dhcp","check":["10.0.2.2"]}],"dns":{"tls_upstreams":["86.54.11.100@unfiltered.joindns4.eu"]}}')
    vm.run(f"echo '{conf}' > /root/c.json; thermo apply /root/c.json && thermo confirm")
    wait_wan(vm)


def install_log(vm):
    """Why an installation of a new version failed: only the journal says it."""
    return "the router's clock: " + vm.run("date -u; journalctl -u thermo-system-install -o short-precise --no-pager | tail -40", check=False)[1]


def tidy(disk):
    """Removes a disk when the test has passed: 1 to 6 GB each. After a failure it stays, to be looked at."""
    if not hasattr(sys, "last_type"):
        for f in (disk, f"{disk}.vars"):
            if os.path.exists(f):
                os.remove(f)


def clone(raw, dst, size="16G"):
    atexit.register(tidy, dst)
    for f in (dst, f"{dst}.vars"):
        if os.path.exists(f):
            os.remove(f)
    subprocess.run(["qemu-img", "convert", "-O", "qcow2", raw, dst], check=True)
    subprocess.run(["qemu-img", "resize", "-q", dst, size], check=True)
    return dst


def step(msg):
    print(f"== {msg}", flush=True)
