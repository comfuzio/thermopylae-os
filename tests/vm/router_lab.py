"""The router lab: a dev image with the small world of lab/lab around it."""
import json, os, time
from vm import VM, clone

CONF = {
    "version": 1, "hostname": "gate",
    "ports": [
        {"name": "wan1", "mac": "02:00:00:00:00:01", "role": "wan"},
        {"name": "wan2", "mac": "02:00:00:00:00:02", "role": "wan"},
        {"name": "wan3", "mac": "52:54:00:00:00:01", "role": "wan"},
        {"name": "lan1", "mac": "02:00:00:00:00:03", "role": "lan", "network": "lan"},
        {"name": "trunk1", "mac": "02:00:00:00:00:04", "role": "trunk", "network": "lan", "tagged": ["iot"]},
    ],
    "networks": [
        {"name": "lan", "vlan": 10, "address": "10.0.10.1/24", "management": True, "dhcp": {"start": "10.0.10.100", "end": "10.0.10.200"}},
        {"name": "iot", "vlan": 20, "address": "10.0.20.1/24", "dhcp": {"start": "10.0.20.100", "end": "10.0.20.200"}},
    ],
    "wans": [
        {"port": "wan1", "path": 1, "addressing": "static", "address": "198.51.100.2/24", "gateway": "198.51.100.1", "check": ["192.0.2.1"], "down_kbit": 200000, "up_kbit": 200000},
        {"port": "wan2", "path": 2, "addressing": "static", "address": "203.0.113.2/24", "gateway": "203.0.113.1", "check": ["192.0.2.1"]},
        {"port": "wan3", "path": 3, "addressing": "dhcp", "tier": 2, "check": ["10.0.2.2"]},
    ],
    "groups": [{"name": "private", "members": [{"wan": "wan1"}]}],
    "rules": [{"network": "iot", "via": "private"}],
}
W1, W2 = "198.51.100.2", "203.0.113.2"


class Lab:
    def __init__(self, image, name):
        self.vm = VM(clone(image, f"/work/vm/{name}.qcow2"), name)

    def up(self):
        """Boot, and return the state of the system."""
        self.vm.start().login(); state = self.vm.wait_booted(); self.vm.run("dmesg -n 1")
        return state

    def put(self, path, text):
        self.vm.run(f"cat > {path} <<'END_OF_FILE'\n{text}\nEND_OF_FILE\nsync {path}")

    def write(self, name, conf):
        self.put(f"/root/{name}.json", json.dumps(conf, indent=1))
        return f"/root/{name}.json"

    def install(self):
        """Create the world around the router, now and at every boot."""
        self.put("/root/lab", open(f"{os.path.dirname(os.path.abspath(__file__))}/lab/lab").read()); self.vm.run("chmod +x /root/lab")
        self.put("/etc/systemd/system/lab.service", "[Unit]\nBefore=thermo-netd.service\nAfter=systemd-udevd.service\n[Service]\nType=oneshot\nRemainAfterExit=yes\nExecStart=/root/lab up\n[Install]\nWantedBy=thermo-netd.service")
        self.put("/etc/systemd/system/internet@.service", "[Unit]\nRequires=lab.service\nAfter=lab.service\n[Service]\nExecStart=/root/lab serve %i\n[Install]\nWantedBy=multi-user.target")
        self.vm.run("systemctl daemon-reload; systemctl enable lab internet@isp internet@vps; systemctl start lab internet@isp internet@vps || { journalctl -u lab -n 15 --no-pager -o cat; false; }")

    def status(self):
        return json.loads(self.vm.run("thermo status -json").splitlines()[-1])

    def api(self, op, args=None):
        """What netd tells the web interface, asked at its socket."""
        self.put("/root/ask", json.dumps({"op": op, "args": args}))
        out = json.loads(self.vm.run("ncat -U /run/thermopylae/api/netd.sock < /root/ask").splitlines()[-1])
        assert not out.get("error"), out
        return out.get("data")

    def vpn_devices(self, kind, name=""):
        """The devices in one VPN, by name, as the page Devices shows them."""
        v = next(x for x in self.api("vpn-devices") if x["kind"] == kind and x.get("name", "") == name); print(v)
        assert v["up"] and not v.get("problem"), v
        return {x.get("name") or x["addresses"][0]: x for x in v["devices"]}

    def told(self, kind):
        """What the router told about events of this kind, the oldest first."""
        return [e.get("subject", "") for e in self.api("events", 0) if e.get("kind") == kind]

    def wait(self, what, test, seconds=30):
        end = time.time() + seconds
        def ok():
            try: return test()
            except AssertionError: return False   # a daemon is restarting
        while not ok():
            assert time.time() < end, f"gave up waiting: {what}\n" + self.vm.run("thermo status; journalctl -u 'thermo-*' -n 30 --no-pager; echo 'The providers:'; journalctl -u 'isp-*' -n 30 --no-pager")
            time.sleep(1)

    def sources(self, ns):
        """{source address: connections} as the internet sees a namespace."""
        out = self.vm.run(f"/root/lab from {ns}", timeout=90).splitlines()[-1]
        return {k: int(v) for k, v in (x.split("=") for x in out.split())}

    def wans(self, *up):
        self.wait(f"WANs {up}", lambda: {w["port"] for w in self.status()["wans"] if w["up"]} == set(up))
