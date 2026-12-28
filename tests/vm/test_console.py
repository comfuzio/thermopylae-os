#!/usr/bin/env python3
"""The live screen on the monitor and on a serial port: figures, login, and the emergency key.
The keys are pressed on the keyboard of the VM, as the console of Proxmox VE does.
Usage: test_console.py <raw dev image>"""
import copy, json, os, re, socket, sys, time
import pexpect
from router_lab import CONF, Lab
from vm import step

QMP, TTY = "/work/vm/console-qmp.sock", "/work/vm/console-tty.sock"
PICTURES = "/work/vm/console-pictures"; os.makedirs(PICTURES, exist_ok=True)
lab = Lab(sys.argv[1], "console"); vm, wait = lab.vm, lab.wait
vm.extra = ["-qmp", f"unix:{QMP},server=on,wait=off", "-serial", f"unix:{TTY},server=on,wait=off"]
PASSWORD = "lab-Password-1"; qmp = None


def ask(command, **arguments):
    global qmp
    if not qmp:
        s = socket.socket(socket.AF_UNIX); s.connect(QMP); qmp = s.makefile("rw"); qmp.readline(); ask("qmp_capabilities")
    qmp.write(json.dumps({"execute": command, "arguments": arguments}) + "\n"); qmp.flush()
    while True:
        a = json.loads(qmp.readline())
        if "event" not in a:
            assert "error" not in a, a; return a["return"]


def press(*keys):
    for k in keys:
        ask("send-key", keys=[{"type": "qcode", "data": x} for x in k.split("+")]); time.sleep(0.15)


def write(text):
    for c in text: press({"-": "minus", " ": "spc", "\n": "ret"}.get(c, "shift+" + c.lower() if c.isupper() else c))


def picture(name): ask("screendump", filename=f"{PICTURES}/{name}.png", format="png")


def screen(n=1):
    """The text of a monitor's console, with # for what is not ASCII."""
    rows, cols = vm.run(f"stty -F /dev/tty{n} size").split()
    return [l.rstrip() for l in vm.run(f"tr -c ' -~' '#' < /dev/vcs{n} | fold -w {cols}").split("\n")]


def shows(*words, n=1, seconds=20):
    def test():
        text = "\n".join(screen(n)); return all(w in text for w in words)
    try: wait(f"the screen shows {words}", test, seconds)
    except AssertionError: print("\n".join(screen(n))); print(vm.run("journalctl -b -u getty@tty1 --no-pager | tail -20", check=False)[1]); raise


def opens(ns, a, port): return vm.run(f"/root/lab open {ns} {a} {port}").splitlines()[-1] == "yes"


try:
    assert lab.up() == "running"; lab.install(); vm.run(f"useradd -m -G wheel admin; echo 'admin:{PASSWORD}' | chpasswd")
    step("a new router asks its questions first"); shows("Press Enter to set up this router")
    conf = copy.deepcopy(CONF); conf["rules"] = []
    vm.run(f"thermo apply {lab.write('start', conf)} && thermo confirm", timeout=90); lab.wans("wan1", "wan2", "wan3")
    vm.run("/root/lab dhcp pc", timeout=60)
    press("ret"); shows("gate login:", "CPU", "Memory", "Storage", "IOPS", "wan3", "https://10.0.10.1", "F9  Under attack?", "4 cores" if vm.cpus == 4 else "1 core")
    s = screen(); print("\n".join(s)); size = vm.run("stty -F /dev/tty1 size").split(); print("size", size)
    assert "#####" in "".join(s[:3]) or "### #" in s[0], "no large letters"
    assert next(i for i, l in enumerate(s) if "gate login:" in l) == int(size[0]) - 2, "the login is not at the bottom"

    step("the figures move: traffic and the disk")
    # The lab's other ports are made of software, and the screen shows only real ones: wan3 is one.
    vm.run("systemd-run -q --unit pull sh -c 'ping -q -i 0.002 -s 1400 10.0.2.2 & for i in $(seq 100); do dd if=/dev/zero of=/var/tmp/x bs=1M count=20 oflag=direct status=none; sleep 0.3; done'")
    wait("the disk is written", lambda: any(re.search(r"write [\d.]+ MB/s", l) for l in screen()), 20)
    wait("traffic is shown", lambda: any(re.match(r"wan3 +in +[\d.]+ Mbit/s +out +[\d.]+ Mbit/s", l) for l in screen()), 20)
    time.sleep(8); picture("busy")

    step("it costs next to nothing")
    cpu = lambda: int(vm.run("systemctl show getty@tty1 -p CPUUsageNSec --value"))
    vm.run("systemctl stop pull; rm -f /var/tmp/x"); a = cpu(); time.sleep(20); used = (cpu() - a) / 20e7; mem = int(vm.run("systemctl show getty@tty1 -p MemoryCurrent --value")) / 1e6
    print(f"{used:.2f} % of one core, {mem:.0f} MB"); assert used < 2 and mem < 60

    step("what the kernel writes over it goes away again")
    vm.run("printf '\\033[3;1HGARBAGE-GARBAGE' > /dev/tty1"); wait("it is drawn anew", lambda: "GARBAGE" not in "\n".join(screen()), 15)

    step("login on the monitor, and then a normal shell")
    write("admix"); press("backspace"); write("n"); shows("gate login: admin"); write("\n"); shows("Password:"); picture("password")
    write(PASSWORD + "\n"); shows("[admin@gate"); write("tty\n"); shows("/dev/tty1"); picture("shell")
    assert vm.run("stat -c %U /dev/tty1") == "admin"
    assert vm.run("stty -F /dev/tty1 -a | grep -wo 'icanon\\|echo\\|isig\\|icrnl' | sort | xargs") == "echo icanon icrnl isig", "the terminal is not as usual"
    write("exit\n"); shows("gate login:", "F9  Under attack?")

    step("a wrong password, and a name that would be an option")
    write("admin\n"); shows("Password:"); write("wrong\n"); shows("Login incorrect"); vm.run("systemctl restart getty@tty1")
    shows("F9  Under attack?"); write("-froot\n"); shows("This is not a user name."); assert "root@" not in "\n".join(screen())

    step("another console has it as well"); vm.run("systemctl start getty@tty2"); press("ctrl+alt+f2"); shows("gate login:", "CPU", n=2); press("ctrl+alt+f1")

    step("a serial port, as the terminal of Proxmox VE: 80 by 24, or what the terminal says")
    vm.run("mkdir -p /run/systemd/system/serial-getty@ttyS1.service.d; { echo '[Service]'; echo 'ExecStart='; grep -h '^ExecStart=-' /usr/lib/systemd/system/serial-getty@.service.d/10-thermopylae.conf; } > /run/systemd/system/serial-getty@ttyS1.service.d/99-z.conf; systemctl daemon-reload; systemctl start serial-getty@ttyS1")
    t = pexpect.spawn("socat", ["-,raw,echo=0", f"UNIX-CONNECT:{TTY}"], encoding="utf-8", timeout=40); t.delaybeforesend = 0.3
    t.expect(r"\x1b\[23;1Hgate login: "); t.send("\x1b[40;120R"); t.expect(r"\x1b\[39;1Hgate login: ")
    t.send("admin\r"); t.expect("Password:"); time.sleep(1); t.send(PASSWORD + "\r"); t.expect(r"\[admin@gate"); t.send("tty\r"); t.expect("/dev/ttyS1"); t.send("exit\r"); t.expect("Under attack")

    step("F9 asks, and any other key is no"); assert opens("pc", "192.0.2.5", 80)
    press("f9", "f9", "f9"); shows("Y = yes"); picture("asks"); press("n"); shows("Nothing was cut."); assert opens("pc", "192.0.2.5", 80)
    press("f9"); shows("Y = yes"); time.sleep(16); press("y"); time.sleep(1); assert opens("pc", "192.0.2.5", 80), "an old question was answered"
    press("backspace"); shows("F9  Under attack?")

    step("F9 and Y cut everything")
    press("f9", "shift+y"); shows("Every connection is cut"); assert not opens("pc", "192.0.2.5", 80) and not opens("pc", "10.0.10.1", 443)
    shows("Emergency since", "only the console stays"); time.sleep(16); shows("EMERGENCY: connections are cut"); picture("emergency")

    step("it ends after a login"); write("admin\n"); shows("Password:"); write(PASSWORD + "\n"); shows("[admin@gate")
    write("sudo thermo emergency off\n"); shows("password for admin"); write(PASSWORD + "\n"); shows("The emergency is over"); write("exit\n"); shows("F9  Under attack?")
    wait("connections work", lambda: opens("pc", "192.0.2.5", 80), 20)

    step("without the live screen there is a plain login")
    vm.run("mount --bind /usr/bin/false /usr/bin/thermo; systemctl restart getty@tty1"); shows("gate login:", "https://10.0.10.1"); assert "F9" not in "\n".join(screen())
    write("admin\n"); shows("Password:"); write(PASSWORD + "\n"); shows("[admin@gate"); vm.run("umount /usr/bin/thermo")
    print("CONSOLE TEST PASSED")
finally:
    vm.kill()
