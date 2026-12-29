#!/usr/bin/env python3
"""What a container can reach and take, tried from inside one: the router, the other
networks, the internet, the disk behind the limit, and the variables of others.
Usage: test_container_walls.py <raw dev image>   Needs no internet: the image is made here."""
import copy, hashlib, http.server, json, os, platform, shutil, sys, threading, time
from router_lab import CONF, W1, W2, Lab
from ctrimage import build
from vm import step

ROOT = "/work/vm/container-walls"
shutil.rmtree(ROOT, ignore_errors=True); os.makedirs(ROOT)
REF, PORT = "localhost/thermo-test:1", 8002
build(f"{ROOT}/v1.tar", REF, "1")
MB = 2**20
BIG = os.urandom(MB) * 400   # one layer, larger than the limit below; random, so that btrfs cannot shrink it
digest = lambda b: "sha256:" + hashlib.sha256(b).hexdigest()
image = json.dumps({"architecture": {"x86_64": "amd64", "aarch64": "arm64"}[platform.machine()], "os": "linux", "rootfs": {"type": "layers", "diff_ids": [digest(BIG)]}}).encode()
V2 = "application/vnd.docker.distribution.manifest.v2+json"
manifest = json.dumps({"schemaVersion": 2, "mediaType": V2, "config": {"mediaType": "application/vnd.docker.container.image.v1+json", "size": len(image), "digest": digest(image)},
                       "layers": [{"mediaType": "application/vnd.docker.image.rootfs.diff.tar", "size": len(BIG), "digest": digest(BIG)}]}).encode()
FILES = {"/v1.tar": open(f"{ROOT}/v1.tar", "rb").read(), "/v2/": b"{}", "/v2/big/manifests/1": manifest,
         f"/v2/big/blobs/{digest(image)}": image, f"/v2/big/blobs/{digest(BIG)}": BIG}


class Registry(http.server.BaseHTTPRequestHandler):
    """As much of a registry as one pull needs, and the image for podman load."""
    protocol_version = "HTTP/1.1"
    def log_message(self, *a): pass
    def do_HEAD(self): self.do_GET()
    def do_GET(self):
        if self.path.startswith("/v2/slow/"): time.sleep(15)   # a download that takes its time, and fails
        b = FILES.get(self.path)
        self.send_response(200 if b is not None else 404); b = b or b""
        self.send_header("Content-Type", V2 if "/manifests/" in self.path else "application/octet-stream")
        self.send_header("Docker-Content-Digest", digest(b)); self.send_header("Content-Length", str(len(b))); self.end_headers()
        if self.command == "GET":
            try: self.wfile.write(b)
            except OSError: pass   # the pull was refused, as it should be


server = http.server.ThreadingHTTPServer(("127.0.0.1", PORT), Registry); threading.Thread(target=server.serve_forever, daemon=True).start()
lab = Lab(sys.argv[1], "container-walls"); vm = lab.vm
net = lambda name, address: {"name": name, "kind": "containers", "address": address}
ct = lambda name, network, address, **more: {"name": name, "image": REF, "network": network, "address": address, "memory_mb": 64, **more}
conf = copy.deepcopy(CONF)
conf["networks"] += [net("apps", "10.89.0.1/24"), net("other", "10.90.0.1/24")]
conf["containers"] = [ct("web", "apps", "10.89.0.10", volumes=["data:/data"], env={"PASSWORD": "swordfish", "KEY": "first line\nswordfish two"}), ct("near", "apps", "10.89.0.11"), ct("far", "other", "10.90.0.10", ports=["80"], **{"from": ["lan"]})]
app = lambda args, name="web": vm.run(f"podman exec {name} /thermo-test {args}", timeout=90)
running = lambda: {x["name"]: x["state"] for x in lab.status()["containers"]["list"]} == {"web": "running", "near": "running", "far": "running"}
used = lambda path: int(vm.run(f"du -sm {path} | cut -f1"))


def dial(*to): return dict(line.split(" ", 1) for line in app("dial " + " ".join(to)).splitlines())


try:
    lab.up(); lab.install()
    vm.run(f"thermo apply {lab.write('first', CONF)} && thermo confirm", timeout=120); lab.wans("wan1", "wan2", "wan3")
    # By hand, before there is a container: the limit must not depend on who comes first.
    vm.run(f"curl -fsS -o /root/v1.tar http://10.0.2.2:{PORT}/v1.tar && podman load -q -i /root/v1.tar", timeout=120)
    vm.run(f"thermo apply {lab.write('c', conf)} && thermo confirm", timeout=180)
    lab.wait("the containers", running, 120)
    vm.run("/root/lab dhcp pc", timeout=60); vm.run("/root/lab dhcp iot", timeout=60)
    host = {ns: vm.run(f"ip -n {ns} -4 -o addr show scope global | awk '{{print $4}}' | cut -d/ -f1 | head -1").strip() for ns in ("pc", "iot")}
    print(host)
    for ns in ("pc", "iot", "isp"):
        vm.run(f"systemd-run -q ip netns exec {ns} python3 -m http.server -d /run/systemd 8088")

    step("from inside a container: the internet answers, and the router's own network neighbours do not")
    lab.wait("the internet", lambda: dial("192.0.2.1:8088") == {"192.0.2.1:8088": "open"}, 30)
    # Each of them does answer to somebody who may ask.
    for ns in ("pc", "iot"):
        vm.run(f"curl -fsS -m 3 -o /dev/null http://{host[ns]}:8088/")
    near = [f"{host[ns]}:8088" for ns in ("pc", "iot")] + ["10.90.0.10:80"]
    got = dial(*near); print(got)
    assert set(got.values()) == {"no answer"}, got
    assert vm.run("ip netns exec pc curl -fsS -m 3 http://10.90.0.10/").startswith("version=1"), "the LAN may reach that one"

    step("from inside a container: the router gives names, and nothing else, at any of its addresses")
    vm.run("curl -ksS -m 3 -o /dev/null https://10.0.10.1/ && ip netns exec pc curl -ksS -m 3 -o /dev/null https://10.0.10.1/")
    mine = ["10.89.0.1", "10.0.10.1", "10.0.20.1", "10.90.0.1", W1, W2]
    listening = sorted({int(x) for x in vm.run("ss -Hltn | awk '{print $4}' | sed 's/.*://'").split()} | {22, 443})
    print("the router listens on", listening)
    got = dial(*(f"{a}:{p}" for a in mine for p in listening)); print({k: v for k, v in got.items() if v != "no answer"})
    assert got["10.89.0.1:53"] == "open", got
    assert all(k.endswith(":53") for k, v in got.items() if v != "no answer"), got

    step("a container in the same network answers: they are neighbours, as devices of one network are")
    assert dial("10.89.0.11:80") == {"10.89.0.11:80": "open"}

    step("nobody on the router but root reads the variables of a container")
    assert "swordfish" in vm.run("cat /run/thermopylae/containers/web.json")
    code, out = vm.run("setpriv --reuid 65534 --regid 65534 --clear-groups grep -rs swordfish /run/thermopylae", check=False)
    assert "swordfish" not in out, "everybody may read a container's variables"
    has = vm.run("tr '\\0\\n' '|/' < /proc/$(podman inspect -f '{{.State.Pid}}' web)/environ"); print(has)
    assert "PASSWORD=swordfish|" in has and "KEY=first line/swordfish two|" in has, "the container has other variables than the configuration"
    # Podman's command line can be read by all, for as long as the download of an image takes.
    vm.run(f"printf '[[registry]]\\nlocation = \"10.0.2.2:{PORT}\"\\ninsecure = true\\n' > /etc/containers/registries.conf.d/test.conf")
    slow = copy.deepcopy(conf); slow["containers"].append(ct("slow", "apps", "10.89.0.12", image=f"10.0.2.2:{PORT}/slow:1", env=conf["containers"][0]["env"]))
    vm.run(f"thermo apply {lab.write('slow', slow)} && thermo confirm", timeout=180)
    lines = lambda: vm.run("setpriv --reuid 65534 --regid 65534 --clear-groups sh -c 'cat /proc/[0-9]*/cmdline 2>/dev/null' | tr '\\0' '\\n'")
    seen = []
    lab.wait("the download", lambda: seen.append(lines()) or "/slow:1" in seen[-1], 30)
    assert "swordfish" not in seen[-1], "a container's variables are on a command line"
    vm.run(f"thermo apply {lab.write('c', conf)} && thermo confirm", timeout=180)
    assert vm.run("ls /run/thermopylae/containers").count("slow") == 0, "the variables of a removed container stay"

    step("the disk behind the limit: no way around it from inside a container")
    assert lab.status()["containers"]["storage_limit"] > 0, "there is no limit"
    for how in ("sub", "free free"):
        out = app(f"subvolume /data {how}"); print(out)
        assert "nil" not in out, "a container makes a btrfs subvolume, outside of the limit"
    vm.run("btrfs filesystem sync /var")
    now = int(vm.run("btrfs qgroup show --raw /var | awk '$1 == \"1/1\" {print $2}'") or 0)   # what is there already
    vm.run(f"btrfs qgroup limit {now + 100 * MB} 1/1 /var")
    out = app("fill /data/big 300"); print(out)
    assert "quota" in out and int(out.split()[0]) <= 110, out

    step("the limit also holds for a new subvolume, whoever makes it")
    vm.run("cp $(podman mount web)/thermo-test /root/walls && podman unmount web && install -m 755 /root/walls /run/walls && install -d -o 65534 /var/lib/containers/thermo/web/mine")
    nobody = "setpriv --reuid 65534 --regid 65534 --clear-groups --bounding-set=-all /run/walls"
    print(vm.run(f"{nobody} subvolume /var/lib/containers/thermo/web/mine sub"))
    out = vm.run(f"{nobody} fill /var/lib/containers/thermo/web/mine/sub/big 300", timeout=90); print(out)
    assert "quota" in out and int(out.split()[0]) <= 110, out

    step("a download counts towards the limit")
    vm.run("systemd-run -q --unit=watch sh -c 'while :; do du -sm /var/tmp | cut -f1 >> /run/seen; ls /var/lib/containers/downloads >> /run/names; sleep 0.1; done'")
    code, out = vm.run(f"podman pull -q --retry 0 10.0.2.2:{PORT}/big:1", timeout=120, check=False); print(out[-300:])
    vm.run("systemctl stop watch")
    most = max(int(x) for x in vm.run("sort -un /run/seen").split()); print(f"at most {most} MB in /var/tmp;", vm.run("sort -u /run/names | tail -3"))
    assert most < 20, "downloads go to /var/tmp, outside of the limit"
    assert code != 0 and "quota" in out, out

    step("the setup again, as after a restart: what an interrupted download left goes, the limit is back")
    left = "/var/lib/containers/downloads/container_images_left"
    vm.run(f"echo x > {left}; thermo container-setup; test ! -e {left}", timeout=60)
    limit = int(vm.run("btrfs qgroup show --raw -r /var | awk '$1 == \"1/1\" {print $4}'"))
    assert limit == lab.status()["containers"]["storage_limit"] > 0, limit
    lab.wait("the containers", running, 60)
    print("CONTAINER WALLS TEST PASSED")
finally:
    vm.kill(); server.shutdown()
