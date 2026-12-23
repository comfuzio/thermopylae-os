#!/usr/bin/env python3
"""The graphics chip in containers: only where it is allowed, only its render node,
its driver loaded only then, never too fast or too hot, and a machine without
such a chip keeps routing. The temperatures and the speeds are made up.
Usage: test_graphics.py <raw dev image>   Needs no internet and no graphics chip: a
pretend one of the kernel (vgem) has a real render node, but calculates nothing."""
import copy, functools, http.server, os, shutil, sys, threading
from router_lab import CONF, Lab
from ctrimage import build
from vm import step

ROOT = "/work/vm/graphics-server"
shutil.rmtree(ROOT, ignore_errors=True); os.makedirs(ROOT)
REF, USER = "localhost/thermo-test:1", "localhost/thermo-test:user"
build(f"{ROOT}/root.tar", REF, "1"); build(f"{ROOT}/user.tar", USER, "1", user="1000:1000")


class Quiet(http.server.SimpleHTTPRequestHandler):
    def log_message(self, *a): pass


server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), functools.partial(Quiet, directory=ROOT)); threading.Thread(target=server.serve_forever, daemon=True).start()
lab = Lab(sys.argv[1], "graphics"); vm = lab.vm
box = lambda name, n, image=REF, **more: {"name": name, "image": image, "network": "apps", "address": f"10.89.0.{n}", "memory_mb": 64, **more}
base = copy.deepcopy(CONF)
base["networks"].append({"name": "apps", "kind": "containers", "address": "10.89.0.1/24"})
base["containers"] = [box("plain", 10), box("cam", 11)]
conf = copy.deepcopy(base); conf["containers"][1]["graphics"] = True

ct = lambda name: next((x for x in (lab.status().get("containers") or {}).get("list", []) if x["name"] == name), {})
runs = lambda name: ct(name).get("state") == "running"
loaded = lambda m: m in vm.run("lsmod | cut -d' ' -f1").split()
routes = lambda: vm.run("ip netns exec pc ping -c1 -W1 192.0.2.1", check=False)[0] == 0
dri = lambda name: vm.run(f"ls --color=never /proc/$(podman inspect -f '{{{{.State.Pid}}}}' {name})/root/dev/dri 2>/dev/null || true").split()
opens = lambda name: "<nil>" in vm.run(f"podman exec {name} /app fill /dev/dri/renderD128 0")


def sensor(celsius):
    vm.run(f"echo {celsius * 1000} > /run/hwmon/hwmon0/temp1_input")


speeds = lambda: vm.run("cd /run/drm/card1/gt/gt0; for x in min boost max; do echo $(cat rps_${x}_freq_mhz); done").split()
guard = lambda: (lab.status().get("containers") or {}).get("graphics") or {}


def apply(c):
    return vm.run(f"thermo apply {lab.write('c', c)} && thermo confirm", timeout=180)


try:
    step("a router with two containers, and no graphics chip")
    lab.up(); lab.install(); apply(CONF); lab.wans("wan1", "wan2", "wan3"); vm.run("/root/lab dhcp pc", timeout=60)
    for f in ("root.tar", "user.tar"):
        vm.run(f"curl -fsS -o /root/{f} http://10.0.2.2:{server.server_address[1]}/{f} && podman load -q -i /root/{f}", timeout=120)
    out = apply(base); assert "graphics chip" not in out, out
    lab.wait("both", lambda: runs("plain") and runs("cam"), 120); assert dri("plain") == dri("cam") == []

    step("the setting is accepted with its warning, and only that container does not start")
    out = apply(conf); print(out); assert "cam: This container may use the graphics chip" in out
    lab.wait("no temperature", lambda: ct("cam").get("state") == "failed" and "cannot read the temperature" in ct("cam").get("problem", ""), 60); print(ct("cam"))
    vm.run("mkdir -p /run/hwmon/hwmon0; echo coretemp > /run/hwmon/hwmon0/name"); sensor(50); vm.run("mount --bind /run/hwmon /sys/class/hwmon")
    lab.wait("no chip", lambda: ct("cam").get("state") == "failed" and "no graphics chip that the router supports" in ct("cam").get("problem", ""), 60); print(ct("cam"))
    assert runs("plain") and routes() and "no graphics chip" in vm.run("thermo container")
    assert not loaded("i915"), "the driver stays without a chip"
    assert lab.status()["graphics_chip"] is False, "the web interface would offer the switch"
    assert "graphics chip" not in vm.run(f"thermo apply {lab.write('c', conf)} && thermo confirm", timeout=180), "the warning is for a new permission"

    step("with a chip: its driver is loaded when the container starts, not before")
    vm.run("printf 'module=vgem\\ndriver=faux_driver\\nback=20\\n' > /run/chip && mount --bind /run/chip /usr/share/thermopylae/graphics")
    apply(base); lab.wait("cam", lambda: runs("cam"), 60); assert not loaded("vgem") and dri("cam") == [] and "problem" not in ct("cam")
    apply(conf); lab.wait("no limit", lambda: "speed of the graphics chip cannot be limited" in ct("cam").get("problem", ""), 60); assert loaded("vgem") and not runs("cam")

    step("it starts with a limit of its speed, which the pretend chip gets now")
    vm.run("""mkdir -p /run/drm/renderD128/device /run/drm/card1/device /run/drm/card1/gt/gt0
for x in renderD128 card1; do ln -s /sys/bus/faux/drivers/faux_driver /run/drm/$x/device/driver; done
cd /run/drm/card1/gt/gt0; for x in RPn:100 min:300 max:750 boost:750 RP0:750; do echo ${x#*:} > rps_${x%:*}_freq_mhz; done
mount --bind /run/drm /sys/class/drm""")
    lab.wait("cam", lambda: runs("cam"), 60); assert "problem" not in ct("cam") and speeds() == ["100", "450", "450"], speeds()
    lab.wait("the guard", lambda: guard().get("state") == "normal" and guard()["mhz"] == 450 and guard()["temperature"] == 50, 20); print(guard())
    assert lab.status()["graphics_chip"] is True

    step("it has the render node and nothing else, and the other container has nothing")
    out = vm.run("ls -l --color=never /dev/dri"); print(out); assert "card0" in out
    assert dri("cam") == ["renderD128"] and dri("plain") == []
    assert opens("cam") and not opens("plain")
    # Making the device itself, or changing its rights for the router, does not work.
    assert vm.run("stat -c '%a %U:%G' /dev/dri/renderD128") == "660 root:render"

    step("a program that is not root in its container opens it, too, and only with the setting")
    other = copy.deepcopy(conf); other["containers"] += [box("user", 12, USER, graphics=True), box("nobody", 13, USER, command=["dial", "192.0.2.1:9"])]
    other["containers"][2]["command"] = ["fill", "/dev/dri/renderD128", "0"]
    apply(other); lab.wait("what it says", lambda: "0 MB, <nil>" in vm.run("thermo container logs user"), 60)
    lab.wait("the other", lambda: "192.0.2.1:9" in vm.run("thermo container logs nobody"), 60)

    step("the undo takes the permission back")
    more = copy.deepcopy(conf); more["containers"][0]["graphics"] = True
    vm.run(f"thermo apply {lab.write('m', more)}", timeout=180); lab.wait("plain", lambda: runs("plain") and dri("plain") == ["renderD128"], 60)
    vm.run("thermo rollback", timeout=90); lab.wait("plain without it", lambda: runs("plain") and dri("plain") == [], 120)  # four containers stop and start at once
    assert dri("cam") == ["renderD128"] and routes()

    step("85 °C: the lowest speed, and an alert")
    apply(conf); lab.wait("cam", lambda: runs("cam"), 60); sensor(86)
    lab.wait("slow", lambda: guard().get("state") == "slow", 20); print(vm.run("thermo container"))
    assert runs("cam") and speeds() == ["100", "100", "100"] and lab.told("graphics.heat") == ["cam"], speeds()

    step("95 °C: its containers stop, the others and routing go on")
    sensor(96); lab.wait("stopped", lambda: ct("cam").get("state") == "stopped" and "96 °C" in ct("cam").get("problem", ""), 45); print(ct("cam"))
    assert runs("plain") and routes() and lab.told("graphics.heat") == ["cam"] * 2

    step("no way around it: not by hand, not with a new configuration, not after a restart of netd")
    assert vm.run("thermo container restart cam", check=False)[0] != 0
    vm.run("systemctl start --no-block thermo-container@cam; sleep 4"); assert not runs("cam")
    apply(more); lab.wait("plain, which now wants the chip", lambda: ct("plain").get("state") == "stopped", 45)
    vm.run("systemctl restart thermo-netd"); lab.wait("netd", lambda: guard().get("state") == "stopped", 60); vm.run("sleep 5")
    assert not runs("cam") and not runs("plain"); apply(conf); lab.wait("plain", lambda: runs("plain"), 60); assert not runs("cam")

    step("cool again: it starts by itself, first slowly")
    sensor(60); assert not runs("cam")
    lab.wait("cam", lambda: runs("cam"), 90); lab.wait("its usual speed", lambda: guard().get("state") == "normal" and speeds() == ["100", "450", "450"], 60)

    step("without a temperature it does not go on")
    vm.run("mv /run/hwmon/hwmon0/temp1_input /run/kept"); lab.wait("stopped", lambda: "cannot read the temperature" in ct("cam").get("problem", "") and not runs("cam"), 45)
    vm.run("mv /run/kept /run/hwmon/hwmon0/temp1_input"); lab.wait("cam", lambda: runs("cam"), 90)

    step("a compose file as Frigate has it")
    vm.run("printf 'services:\\n  frigate:\\n    image: ghcr.io/blakeblackshear/frigate:stable\\n    shm_size: 512mb\\n    devices:\\n      - /dev/dri/renderD128:/dev/dri/renderD128\\n' > /root/f.yml")
    out = vm.run("thermo compose /root/f.yml 2>&1"); print(out); assert '"graphics": true' in out and '"shm_mb": 512' in out and "give away the whole router" in out
    assert "/dev/bus/usb is refused" in vm.run("sed -i 's|/dev/dri/renderD128:/dev/dri/renderD128|/dev/bus/usb:/dev/bus/usb|' /root/f.yml; thermo compose /root/f.yml 2>&1", check=False)[1]
    print("GRAPHICS TEST PASSED")
finally:
    vm.kill(); server.shutdown()
