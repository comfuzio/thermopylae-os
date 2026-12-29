#!/usr/bin/env python3
"""cloud-init with real data: a NoCloud and a ConfigDrive disk, and an imitation of
Hetzner's metadata service. The user, SSH key and host name arrive; the network
settings are left alone, because they are the router's; a second start changes
nothing, and neither does a new instance ID, because all this happens at the first
start only; broken data does not stop the start.
And a router at home whose network offers such metadata takes nothing from it.
Usage: test_cloudinit.py <raw dev image> [nocloud] [configdrive] [broken] [hetzner] [home]"""
import glob, http.server, json, os, shutil, socket, subprocess, sys, threading
from vm import SLOW, VM, clone, step

image = sys.argv[1]


def key(name):
    """A key pair made for this run."""
    f = f"/work/vm/ci-key-{name}"
    if not os.path.exists(f): subprocess.run(["ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", name, "-f", f], check=True)
    return open(f + ".pub").read().strip(), open(f).read()


(KEY, PRIVATE), (OTHER, _) = key("one"), key("two")
PEOPLE = "awk -F: '$3>=1000 && $3<60000' /etc/passwd"


def cloud_config(user, key=KEY, more=""):
    return f"""#cloud-config
users:
  - name: {user}
    groups: [wheel]
    sudo: ["ALL=(ALL) NOPASSWD:ALL"]
    shell: /bin/bash
    ssh_authorized_keys: ["{key}"]
runcmd: ["echo {user} >> /var/lib/ran"]
{more}"""


# Would take the router's own port, if cloud-init were allowed to.
NETWORK = "version: 2\nethernets:\n  all:\n    match: {name: '*'}\n    addresses: [192.0.2.77/24]\n"


def disk(name, label, files):
    """An ISO with these files, as clouds and Proxmox make them."""
    d = f"/work/vm/ci-{name}"; shutil.rmtree(d, ignore_errors=True)
    for f, text in files.items():
        os.makedirs(os.path.dirname(f"{d}/{f}"), exist_ok=True); open(f"{d}/{f}", "w").write(text)
    subprocess.run(["xorriso", "-as", "mkisofs", "-quiet", "-V", label, "-J", "-r", "-o", f"{d}.iso", d], check=True); shutil.rmtree(d)
    return ["-drive", f"if=none,id=ci,format=raw,readonly=on,file={d}.iso", "-device", "scsi-cd,drive=ci"]


def nocloud(name, instance, hostname, user_data, network=NETWORK):
    return disk(name, "cidata", {"meta-data": f"instance-id: {instance}\nlocal-hostname: {hostname}\n", "user-data": user_data, "network-config": network})


def finished(vm):
    """Wait for cloud-init to end, if it runs at all; what it says."""
    vm.wait_booted(); return vm.run("timeout 200 cloud-init status --wait --long; true", timeout=220 * SLOW)


def user(vm, name): return vm.run(f"getent passwd {name}", check=False)[0] == 0


def has_everything(vm, name, hostname, key=KEY):
    assert user(vm, name), finished(vm) + vm.run("journalctl -b --no-pager -u 'cloud-*' | tail -40")
    assert key in vm.run(f"cat ~{name}/.ssh/authorized_keys"), "no SSH key"
    assert vm.run(f"stat -c '%a %U' ~{name}/.ssh/authorized_keys") == f"600 {name}"
    assert vm.run(f"stat -c '%a %U' ~{name}/.ssh") == f"700 {name}"
    assert login(vm, name, "sudo -n id -u") == "0", "the key does not log in"
    assert vm.run("hostname") == hostname, vm.run("hostnamectl")
    assert vm.run("cat /var/lib/ran").splitlines()[-1] == name


def login(vm, name, command, opened=True):
    """Log in from outside, with the key. A router that is not set up has no address,
    and its firewall lets nobody in: both are changed for this, and changed back."""
    vm.run("ip link set $(basename $(dirname $(grep -l 52:54:00:00:00:03 /sys/class/net/*/address))) name ssh0 up; ip addr add 10.9.0.15/24 dev ssh0")
    if opened: vm.run("nft insert rule inet thermopylae input iifname ssh0 tcp dport 22 accept")
    r = subprocess.run(["ssh", "-i", "/work/vm/ci-key-one", "-p", str(PORT), "-o", "StrictHostKeyChecking=no", "-o", "UserKnownHostsFile=/dev/null", "-o", "BatchMode=yes", "-o", "ConnectTimeout=" + ("20" if opened else "8"),
                        f"{name}@127.0.0.1", command], capture_output=True, text=True)
    vm.run("ip addr flush dev ssh0; nft delete rule inet thermopylae input handle $(nft -a list chain inet thermopylae input | sed -n 's/.*ssh0.* handle //p') 2>/dev/null; true"); print(r.stdout, r.stderr[-300:]); return r.stdout.strip()


def setup_wants_an_administrator(vm):
    """What "thermo setup" on the console asks first. root is a name that is taken."""
    out = vm.run("printf 'root\\n' | timeout 20 thermo setup; true"); print(out[-300:])
    assert "administrator" not in out or "already in use" in out, out
    return "Create the administrator" in out


def network_untouched(vm):
    out = vm.run("ip -br addr; ls /etc/systemd/network /run/systemd/network /etc/NetworkManager 2>/dev/null; true"); print(out)
    assert "192.0.2.77" not in out and "cloud-init" not in out, "cloud-init set up the network"
    assert vm.run("systemctl is-active thermo-netd") == "active"


with socket.socket() as s: s.bind(("127.0.0.1", 0)); PORT = s.getsockname()[1]
SSH = ["-netdev", f"user,id=ssh,net=10.9.0.0/24,hostfwd=tcp:127.0.0.1:{PORT}-10.9.0.15:22", "-device", "virtio-net-pci,netdev=ssh,mac=52:54:00:00:00:03"]


def start(name, extra, fresh=True, **kw):
    d = f"/work/vm/cloudinit-{name}.qcow2"
    vm = VM(clone(image, d) if fresh else d, f"cloudinit-{name}", extra=extra + SSH, **kw).start(); vm.login()
    return vm


def off(vm): vm.run("sync"); vm.kill()


def test_nocloud():
    step("NoCloud: user, key, host name, and no network settings")
    vm = start("nocloud", nocloud("a", "server-1", "from-cloud", cloud_config("anna")))
    try:
        print(finished(vm)); has_everything(vm, "anna", "from-cloud"); network_untouched(vm)
        assert not user(vm, "fedora"), "cloud-init made Fedora's default user"
        assert login(vm, "anna", "id -u", opened=False) == "", "the firewall lets SSH in before the setup"
        # With only a key, anna cannot use the web interface or the console. With a password, anna is the administrator.
        assert setup_wants_an_administrator(vm), "nobody can log in to the web interface"
        vm.run("echo anna:only-for-this-test | chpasswd"); assert not setup_wants_an_administrator(vm)
        state = vm.run("systemctl is-system-running", check=False)[1]; assert state == "running", vm.run("systemctl --failed")
        keys = vm.run("cat /etc/ssh/ssh_host_*_key.pub"); vm.run("echo mine >> ~anna/kept; passwd -l root")
        off(vm)
        step("a second start changes nothing")
        # The router has a name of its own by now, and anna another key.
        vm = start("nocloud", nocloud("a", "server-1", "from-cloud", cloud_config("anna")), fresh=False)
        finished(vm); has_everything(vm, "anna", "from-cloud"); assert vm.run("cat /var/lib/ran") == "anna", "it ran twice"
        assert vm.run("cat /etc/ssh/ssh_host_*_key.pub") == keys and vm.run("cat ~anna/kept") == "mine"
        vm.run(f"echo '{OTHER}' > ~anna/.ssh/authorized_keys")
        conf = {"version": 1, "hostname": "gate", "ports": [{"name": "wan1", "mac": "52:54:00:00:00:01", "role": "wan"}, {"name": "lan1", "mac": "52:54:00:00:00:02", "role": "lan", "network": "lan"}],
                "networks": [{"name": "lan", "vlan": 1, "address": "192.168.10.1/24", "management": True}], "wans": [{"port": "wan1", "path": 1, "addressing": "dhcp", "check": ["10.0.2.2"]}], "dns": {"tls_upstreams": ["86.54.11.100@unfiltered.joindns4.eu"]}}
        vm.run(f"echo '{json.dumps(conf)}' > /root/c.json; thermo apply /root/c.json && thermo confirm"); assert vm.run("hostname") == "gate"
        off(vm)
        vm = start("nocloud", nocloud("a", "server-1", "from-cloud", cloud_config("anna")), fresh=False); finished(vm)
        assert vm.run("hostname") == "gate", "the cloud's name replaced the router's own: " + vm.run("hostname")
        assert vm.run("cat ~anna/.ssh/authorized_keys") == OTHER, "the removed key came back"
        assert json.loads(vm.run("thermo status -json").splitlines()[-1])["mode"] == "normal"
        off(vm)
        step("a changed instance ID changes nothing: data counts at the first start only")
        vm = start("nocloud", nocloud("b", "server-2", "second", cloud_config("bert")), fresh=False); print(finished(vm))
        assert user(vm, "anna") and not user(vm, "bert") and vm.run("cat /var/lib/ran") == "anna"
        assert json.loads(vm.run("thermo status -json").splitlines()[-1])["gen"] >= 1 and vm.run("ip -4 -br addr | grep -c 192.168.10.1") == "1"
        assert vm.run("hostname") == "gate", "the cloud's name replaced the router's own"
        off(vm)
        step("without the disk, it starts as before")
        vm = start("nocloud", [], fresh=False); finished(vm); assert vm.run("cat /var/lib/ran") == "anna" and user(vm, "anna")
    finally: vm.kill()


def test_no_retrigger():
    step("a router that never saw cloud data ignores a cidata disk plugged in later")
    # First boot with no cidata disk at all: cloud-init must still be switched off,
    # so it does not act on data that turns up after the router is in service.
    vm = start("retrigger", [])
    try:
        finished(vm)
        assert vm.run("test -e /etc/cloud/cloud-init.disabled && echo yes || echo no").splitlines()[-1] == "yes", \
            "cloud-init was left on after a first boot without data"
        assert not user(vm, "fedora")
        off(vm)
        # Now a cidata disk appears and the router restarts: it must be ignored.
        vm = start("retrigger", nocloud("late", "late-1", "taken-over", cloud_config("mallory")), fresh=False)
        finished(vm)
        assert not user(vm, "mallory"), "a cidata disk plugged in later made a user"
        assert vm.run("hostname") != "taken-over", "a cidata disk plugged in later set the host name"
    finally:
        vm.kill()


def test_configdrive():
    step("ConfigDrive: as OpenStack makes it")
    meta = {"uuid": "11111111-2222-3333-4444-555555555555", "hostname": "drive", "name": "drive", "public_keys": {"mine": KEY}}
    net = {"links": [{"id": "l0", "type": "phy", "ethernet_mac_address": "52:54:00:00:00:01"}], "networks": [{"id": "n0", "type": "ipv4", "link": "l0", "ip_address": "192.0.2.77", "netmask": "255.255.255.0", "routes": []}], "services": []}
    files = {"openstack/latest/meta_data.json": json.dumps(meta), "openstack/latest/user_data": cloud_config("carla"), "openstack/latest/network_data.json": json.dumps(net)}
    vm = start("configdrive", disk("drive", "config-2", files))
    try:
        print(finished(vm)); has_everything(vm, "carla", "drive"); network_untouched(vm)
    finally: vm.kill()


def test_broken():
    for what, extra in {
        "user data that is no YAML": nocloud("x1", "broken-1", "x", "#cloud-config\nusers: [ {name: dora\n  : : :\n"),
        "bytes instead of text": nocloud("x2", "broken-2", "x", "\x00\x01\x02" * 2000, network="\x7f\x00"),
        "no instance ID, and names that no system allows": disk("x3", "cidata", {"meta-data": "local-hostname: '../../etc; reboot'\n", "user-data": cloud_config("'../root'")}),
    }.items():
        step("broken: " + what)
        vm = start("broken", extra)
        try:
            print(finished(vm)); print("failed units:", vm.run("systemctl --failed --plain --no-legend; true"))
            assert vm.run(PEOPLE) == "", "an account came out of broken data"
            network_untouched(vm); assert "thermopylae" in vm.run("hostname; true") or vm.run("hostname").isalnum(), vm.run("hostname")
            assert vm.run("systemctl is-active thermo-netd thermo-api postgresql").split() == ["active"] * 3
            assert vm.run("cat /etc/sudoers.d/* 2>/dev/null; true") == "" and vm.run("cat ~root/.ssh/authorized_keys 2>/dev/null; true") == ""
            off(vm); vm = start("broken", extra, fresh=False); assert vm.wait_booted() == "running", vm.run("systemctl --failed")
        finally: vm.kill()


# ---- Hetzner's metadata service, as its documentation and cloud-init's own code describe it
asked = []
META = f"""hostname: hetzner-1
instance-id: 4711
availability-zone: fsn1-dc14
region: eu-central
local-ipv4: ""
public-ipv4: 192.0.2.77
public-keys: ["{KEY}"]
network-config:
  version: 1
  config:
    - {{type: physical, name: eth0, mac_address: "52:54:00:00:00:01", subnets: [{{type: static, address: 192.0.2.77/32}}]}}
"""


class Metadata(http.server.BaseHTTPRequestHandler):
    def log_message(self, *a): pass
    def do_GET(self):
        asked.append(self.path)
        body = {"/hetzner/v1/metadata": META, "/hetzner/v1/metadata/instance-id": "4711", "/hetzner/v1/metadata/private-networks": "[]", "/hetzner/v1/userdata": self.server.user_data,
                # What other clouds would ask for, should this ever look like one of them.
                "/latest/meta-data/instance-id": "i-1", "/latest/user-data": cloud_config("emil"), "/openstack/latest/user_data": cloud_config("emil"), "/user-data": cloud_config("emil"), "/meta-data": "instance-id: i-1\n"}.get(self.path)
        body, code = (body or "").encode(), 404 if body is None else 200 if body else 204  # 204: there is none
        self.send_response(code); self.send_header("Content-Length", str(len(body))); self.end_headers(); self.wfile.write(body)


def metadata_network(user_data=cloud_config("emil")):
    """The first card is in a network that gives out addresses and has the service at 169.254.169.254."""
    s = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Metadata); s.user_data = user_data; threading.Thread(target=s.serve_forever, daemon=True).start(); asked.clear()
    return ["-netdev", f"user,id=m0,net=169.254.0.0/16,host=169.254.0.2,dns=169.254.0.3,dhcpstart=169.254.0.15,guestfwd=tcp:169.254.169.254:80-cmd:nc 127.0.0.1 {s.server_port}",
            "-device", "virtio-net-pci,netdev=m0,mac=52:54:00:00:00:01", "-netdev", "user,id=m1", "-device", "virtio-net-pci,netdev=m1,mac=52:54:00:00:00:02"]


def test_hetzner():
    step("Hetzner: the metadata service of a rented server")
    vm = start("hetzner", metadata_network() + ["-smbios", "type=1,manufacturer=Hetzner,product=vServer,serial=4711"], nics=0)
    try:
        print(finished(vm)); print(asked); assert "/hetzner/v1/userdata" in asked, vm.run("journalctl -b --no-pager -u 'cloud-*' | tail -40; cat /run/cloud-init/ds-identify.log")
        has_everything(vm, "emil", "hetzner-1"); network_untouched(vm)
    finally: vm.kill()
    step("Hetzner: only an SSH key was chosen, and no user data")
    vm = start("hetzner2", metadata_network("") + ["-smbios", "type=1,manufacturer=Hetzner,product=vServer,serial=4711"], nics=0)
    try:
        print(finished(vm)); assert vm.run(PEOPLE) == "", "an account that nobody asked for"
        assert login(vm, "root", "id -u") == "0", "the key does not log in"; network_untouched(vm)
        assert setup_wants_an_administrator(vm)
    finally: vm.kill()


def test_home():
    step("at home: the same service on the network, but the router is no rented server")
    net = metadata_network(); vm = start("home", net, nics=0)
    try:
        print(finished(vm))
        # The router uses this network for its internet connection, and could reach the service.
        conf = {"version": 1, "ports": [{"name": "wan1", "mac": "52:54:00:00:00:01", "role": "wan"}, {"name": "lan1", "mac": "52:54:00:00:00:02", "role": "lan", "network": "lan"}],
                "networks": [{"name": "lan", "vlan": 1, "address": "192.168.10.1/24", "management": True}], "wans": [{"port": "wan1", "path": 1, "addressing": "dhcp", "check": ["169.254.0.2"]}], "dns": {"tls_upstreams": ["86.54.11.100@unfiltered.joindns4.eu"]}}
        vm.run(f"echo '{json.dumps(conf)}' > /root/c.json; thermo apply /root/c.json && thermo confirm; sleep 5")
        got = vm.run("curl -s -m 10 --interface wan1 http://169.254.169.254/hetzner/v1/metadata/instance-id; true"); print("by hand:", got); assert got == "4711", "the service cannot be reached, so this proves nothing"
        off(vm); asked.clear()
        for name in ("a second start", "a third start"):
            vm = start("home", net, fresh=False, nics=0); print(name, finished(vm))
            assert vm.run(PEOPLE) == "" and asked == [], (asked, vm.run("cat /etc/passwd"))
            assert vm.run("cat /root/.ssh/authorized_keys 2>/dev/null; true") == ""
            off(vm)
    finally: vm.kill()


for t in sys.argv[2:] or ["nocloud", "no_retrigger", "configdrive", "broken", "hetzner", "home"]:
    globals()["test_" + t]()
    for f in glob.glob("/work/vm/cloudinit-*.qcow2*"): os.remove(f)
print("CLOUD-INIT TEST PASSED")
