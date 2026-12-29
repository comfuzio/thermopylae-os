#!/usr/bin/env python3
"""Containers on the router: reachable from the LAN and not from the internet, kept
over a restart, updated to a newer image, and one that eats memory does not stop routing.
Usage: test_containers.py <raw dev image>   Needs no internet: the image is made here."""
import copy, functools, http.server, json, os, shutil, sys, threading, time
from router_lab import CONF, W1, Lab
from ctrimage import build
from vm import step

ROOT = "/work/vm/containers-server"
shutil.rmtree(ROOT, ignore_errors=True); os.makedirs(ROOT)
REF = "localhost/thermo-test:1"
build(f"{ROOT}/v1.tar", REF, "1"); build(f"{ROOT}/v2.tar", REF, "2")


class Quiet(http.server.SimpleHTTPRequestHandler):
    def log_message(self, *a): pass


server = http.server.ThreadingHTTPServer(("127.0.0.1", 8000), functools.partial(Quiet, directory=ROOT)); threading.Thread(target=server.serve_forever, daemon=True).start()
lab = Lab(sys.argv[1], "containers"); vm = lab.vm
WEB = "10.89.0.10"
conf = copy.deepcopy(CONF)
conf["networks"].append({"name": "apps", "kind": "containers", "address": "10.89.0.1/24"})
conf["containers"] = [{"name": "web", "image": REF, "network": "apps", "address": WEB, "ports": ["80"], "from": ["lan"],
                       "env": {"NOTE": "first"}, "volumes": ["data:/data"], "memory_mb": 64}]
hog = {"name": "hog", "image": REF, "network": "apps", "address": "10.89.0.11", "command": ["eat"], "memory_mb": 8192}

load = lambda name: vm.run(f"curl -fsS -o /root/{name} http://10.0.2.2:8000/{name} && podman load -q -i /root/{name}", timeout=120)
ask = lambda ns, host=WEB: vm.run(f"ip netns exec {ns} curl -sS -m 3 http://{host}/", check=False)
answers = lambda ns, host=WEB: ask(ns, host)[0] == 0
ct = lambda name: next((x for x in (lab.status().get("containers") or {}).get("list", []) if x["name"] == name), {})
running = lambda name: ct(name).get("state") == "running"
pid = lambda unit: vm.run(f"systemctl show -P MainPID {unit}")
routes = lambda: vm.run("ip netns exec pc ping -c1 -W1 192.0.2.1", check=False)[0] == 0


def apply(c):
    vm.run(f"thermo apply {lab.write('c', c)} && thermo confirm", timeout=180)


try:
    step("a router with a network for containers, and a small web server in it")
    lab.up(); lab.install()
    apply(CONF); lab.wans("wan1", "wan2", "wan3")   # before that there is no DHCP, and no way to the image
    vm.run("/root/lab dhcp pc", timeout=60); vm.run("/root/lab dhcp iot", timeout=60)
    load("v1.tar")
    apply(conf); lab.wans("wan1", "wan2", "wan3")
    lab.wait("the container", lambda: running("web"), 120)
    lab.wait("its answer", lambda: answers("pc"), 30)
    out = ask("pc")[1]; print(out)
    assert "version=1" in out and "note=first" in out, out
    vm.run("ip link show ct-apps")

    step("only the LAN reaches it: not the IoT network, not the internet")
    assert not answers("iot"), "the IoT network is not in from"
    vm.run("ip -n isp route replace 10.89.0.0/24 via 198.51.100.2")
    assert not answers("isp"), "the internet reaches a container"
    assert not answers("isp", W1), "the router's WAN address answers on port 80"
    # It reaches the internet itself, as a device on a network does.
    assert vm.run("nsenter -t $(podman inspect -f '{{.State.Pid}}' web) -n ping -c1 -W2 192.0.2.1", check=False)[0] == 0

    step("root in the container is nobody on the router")
    host_uid = int(vm.run("stat -c %u /proc/$(podman inspect -f '{{.State.Pid}}' web)"))
    assert host_uid >= 2147483647, host_uid
    assert "uid=0" in ask("pc")[1]

    step("a port forward makes it reachable from the internet, and nothing else does")
    fwd = copy.deepcopy(conf); fwd["forwards"] = [{"wan": "wan1", "protocol": "tcp", "port": 8080, "to": WEB, "to_port": 80}]
    apply(fwd)
    lab.wait("the forward", lambda: vm.run(f"ip netns exec isp curl -sS -m 3 http://{W1}:8080/", check=False)[0] == 0, 30)
    assert not answers("isp"), "the forward opened more than its port"
    apply(conf)

    step("it is still there after a restart, with its data")
    vm.kill(); lab.up(); lab.wans("wan1", "wan2", "wan3")
    vm.run("/root/lab dhcp pc", timeout=60); vm.run("/root/lab dhcp iot", timeout=60)   # the lab's devices are new, too
    lab.wait("the container", lambda: running("web"), 120)
    lab.wait("its answer", lambda: answers("pc"), 30)
    assert "note=first" in ask("pc")[1]

    step("a newer image: updated by hand, the data stays")
    load("v2.tar")
    print(vm.run("thermo container update web", timeout=300))
    lab.wait("version 2", lambda: "version=2" in ask("pc")[1], 60)
    assert "note=first" in ask("pc")[1]
    assert ct("web").get("update", {}).get("result") == "updated", ct("web")
    print(vm.run("thermo container update web", timeout=300))
    assert ct("web")["update"]["result"] == "newest", ct("web")

    step("shared memory: 64 MB, or the size that is set, and it counts towards the container's memory")
    fill = lambda name: vm.run(f"podman exec {name} /thermo-test fill /dev/shm/x 200")
    shared = copy.deepcopy(conf); shared["containers"][0]["memory_mb"] = 192
    apply(shared); lab.wait("the container", lambda: running("web") and answers("pc"), 60)
    # "fill" writes 1 MB at a time, and also counts the one that did not fit.
    # Podman's usual size is 65,000,000 bytes, a little under 62 MB.
    out = fill("web"); print("usual size:", out); assert out.startswith(("62 MB, ", "63 MB, ")) and "no space left" in out, out
    shared["containers"][0]["shm_mb"] = 96
    shared["containers"].append({"name": "full", "image": REF, "network": "apps", "address": "10.89.0.13", "command": ["fill", "/dev/shm/x", "200"], "memory_mb": 64, "shm_mb": 64})
    apply(shared); lab.wait("the container", lambda: running("web") and answers("pc"), 60)
    out = fill("web"); print("set to 96 MB:", out); assert out.startswith("97 MB, ") and "no space left" in out, out
    # 64 MB of shared memory and the program itself are more than 64 MB together.
    lab.wait("the kernel stops the other one", lambda: "/thermo-container@full.service" in vm.run("journalctl -k -o cat | grep 'oom-kill:' || true"), 60)
    apply(conf); lab.wait("the container", lambda: running("web") and answers("pc"), 60)

    step("extra safety: a container can ask for no-new-privileges")
    nnp = lambda: vm.run("awk '/NoNewPrivs/{print $2}' /proc/$(podman inspect -f '{{.State.Pid}}' web)/status").strip()
    assert nnp() == "0", "no-new-privileges must be off by default"
    safe = copy.deepcopy(conf); safe["containers"][0]["no_new_privs"] = True
    apply(safe); lab.wait("the container", lambda: running("web") and answers("pc"), 60)
    assert nnp() == "1", "no-new-privileges was not set when the container asked for it"
    apply(conf); lab.wait("the container", lambda: running("web") and answers("pc"), 60)

    step("a container that eats all memory: it is stopped, routing goes on")
    netd, api = pid("thermo-netd"), pid("thermo-api")
    hungry = copy.deepcopy(conf); hungry["containers"].append(hog)
    apply(hungry)
    lab.wait("the first kill", lambda: int(vm.run("systemctl show -P NRestarts thermo-container@hog")) >= 1, 180)
    end, lost = time.time() + 60, 0
    while time.time() < end:
        lost += not routes()
        assert lab.status()["wans"], "thermo status stops answering"
        time.sleep(1)
    print("pings lost while it ate:", lost)
    assert lost <= 3, lost
    assert answers("pc"), "the other container stops"
    assert (pid("thermo-netd"), pid("thermo-api")) == (netd, api), "the router's own services were hit"
    kills = vm.run("journalctl -k -o cat | grep -i 'oom-kill:' || true")
    print(kills[-600:])
    assert kills and all("/containers.slice/" in x for x in kills.splitlines() if "oom-kill:" in x), kills
    used = int(vm.run("cat /sys/fs/cgroup/containers.slice/memory.peak")) // 2**20
    total = int(vm.run("awk '/MemTotal/{print int($2/1024)}' /proc/meminfo"))
    print(f"containers took at most {used} of {total} MiB")
    assert used <= total // 2 + 16, used

    step("removed: its unit stops, the others go on")
    apply(conf)
    lab.wait("hog gone", lambda: vm.run("systemctl is-active thermo-container@hog", check=False)[0] != 0, 60)
    if not answers("pc"):
        # web did not answer from the LAN right after an unrelated container was removed.
        # The cause is NOT known. Do not guess it here: gather the facts so the next
        # failure in CI shows what actually happened, then fail without hiding it.
        curl_rc = {0: "ok", 6: "dns-fail", 7: "connect: refused/unreachable",
                   28: "timeout", 52: "empty-reply", 56: "recv-fail"}
        # ask web from the LAN (pc) and from the router itself at the same instant.
        probe_cmd = (
            'p(){ [ "$1" = root ] && pre= || pre="ip netns exec $1"; '
            'code=$($pre curl -sS -m 3 -o /dev/null -w "%{http_code}" http://' + WEB + '/ 2>/tmp/e.$1); '
            'rc=$?; echo "$1 rc=$rc code=$code err=$(tr "\\n" " " </tmp/e.$1)"; }; '
            'p pc >/tmp/r.pc & p root >/tmp/r.root & wait; cat /tmp/r.pc /tmp/r.root'
        )
        dump_cmd = (
            "echo '== ip neigh =='; ip neigh || true; "
            "echo '== ip -br link =='; ip -br link || true; "
            "echo '== bridge link =='; bridge link || true; "
            "echo '== nft list ruleset =='; nft list ruleset || true; "
            "echo '== conntrack (web) =='; conntrack -L 2>/dev/null | grep '" + WEB + "' || true; "
            "echo '== web unit =='; systemctl show -p MainPID,NRestarts,SubState,ActiveEnterTimestamp --value thermo-container@web.service || true; "
            "echo '== oom-kills =='; journalctl -k -o cat | grep -i 'oom-kill:\\|Killed process' | tail -5 || true; "
            "echo '== netd =='; journalctl -u thermo-netd -o cat --no-pager | tail -12 || true"
        )

        def grab(cmd):
            # a failing command must not stop the rest, nor the raise that follows.
            try:
                r = vm.run(cmd, check=False)
                return r[1] if isinstance(r, tuple) else r
            except Exception as e:
                return "<diagnostic failed: %r>" % (e,)

        # the first probe must be the moment of the failure, before the slow lists run.
        trace = ["at failure: " + grab(probe_cmd).replace("\n", " | ")]
        dumps = grab(dump_cmd)
        for w in (0.2, 0.5, 1, 2, 5):
            time.sleep(w)
            trace.append("+%ss (after the lists): %s" % (w, grab(probe_cmd).replace("\n", " | ")))
        raise AssertionError(
            "web did not answer from the LAN right after the hog was removed. "
            "The cause is not known; the facts follow.\n"
            "curl exit codes: " + repr(curl_rc) + "\n"
            "pc and router asked together:\n  " + "\n  ".join(trace) + "\n\n"
            + dumps
        )

    step("a problem report has nothing that a container was told, or wrote")
    talks = copy.deepcopy(conf); talks["containers"].append({"name": "talker", "image": REF, "network": "apps", "address": "10.89.0.12",
        "command": ["dial", "127.0.0.1:9", "command-Secret-7:1"], "env": {"DB_PASSWORD": "container-Secret-5", "PIN": "471147"}})
    apply(talks); lab.wait("what it writes", lambda: "127.0.0.1:9 refused" in vm.run("thermo container logs talker"), 60)
    vm.run("logger -p daemon.warning -t a-service 'container-Secret-5 was refused'; journalctl --sync; thermo report -all /root/report", timeout=120)
    found = vm.run("grep -n 'container-Secret-5\\|command-Secret-7\\|471147\\|127.0.0.1:9 refused' /root/report", check=False)[1]; assert not found, found
    assert int(vm.run("grep -c 'DB_PASSWORD\\|a-service.* was refused' /root/report")) >= 2, "the report lacks what helps"
    apply(conf)
    # The lab has no update server, so the download of the package "system" fails.
    failed = vm.run("systemctl --failed --no-legend --plain | grep -v 'thermo-container@hog' || true"); assert failed == "", failed
    print("CONTAINERS TEST PASSED")
finally:
    vm.kill(); server.shutdown()
