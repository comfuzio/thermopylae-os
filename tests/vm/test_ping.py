#!/usr/bin/env python3
"""Ping history: latency, jitter and loss per WAN, from the health check's own
pings. Delay and loss added at the provider with tc netem show in the numbers,
and the history survives a restart and a crash.
Usage: test_ping.py <raw dev image>"""
import json, sys, time
from router_lab import CONF, Lab
from vm import step

lab = Lab(sys.argv[1], "ping"); vm = lab.vm
PASSWORD = "correct horse 1"
SIZE = 16 + (1800 + 10080 + 35040) * 24  # one file, see internal/ping


def call(path):
    out = vm.run(f"ip netns exec pc curl -sk -m 20 -b /root/jar -w '\\n%{{http_code}}' 'https://10.0.10.1{path}'; true", timeout=50)
    text, _, code = out.rpartition("\n")
    return int(code), text


def history(span="1h"):
    code, text = call(f"/api/ping?range={span}"); assert code == 200, (code, text)
    return json.loads(text)


def seen(h, path, target, since=0):
    """sent, lost, average ms and the highest jitter of one series since a time."""
    pts = [p for s in h["series"] if (s["path"], s["target"]) == (path, target) for p in s["points"] if p["t"] >= since]
    sent, lost = sum(p["sent"] for p in pts), sum(p["lost"] for p in pts)
    got = [(p["ms"], p["sent"] - p["lost"]) for p in pts if "ms" in p]
    ms = sum(a * n for a, n in got) / max(1, sum(n for _, n in got))
    return sent, lost, ms, max([p.get("jitter", 0) for p in pts] or [0])


def now(): return int(vm.run("date +%s"))


try:
    step("a router with three WANs, and someone logged in")
    assert lab.up() == "running"; lab.install()
    good = lab.write("good", CONF); vm.run(f"thermo apply {good} && thermo confirm"); lab.wans("wan1", "wan2", "wan3")
    vm.run("/root/lab dhcp pc", timeout=60)
    vm.run(f"useradd -m -G wheel admin; echo 'admin:{PASSWORD}' | chpasswd")
    lab.put("/root/login", json.dumps({"user": "admin", "password": PASSWORD}))
    assert vm.run("ip netns exec pc curl -sk -c /root/jar -o /dev/null -w '%{http_code}' -H 'Content-Type: application/json' --data-binary @/root/login https://10.0.10.1/api/login") == "204"

    step("the health check's pings are kept: targets and gateways")
    time.sleep(30)
    h = history(); print(h["range"], h["step"], [(s["path"], s["target"], len(s["points"])) for s in h["series"]])
    assert h["step"] == 6 and {(s["path"], s["target"]) for s in h["series"]} == {
        ("wan1", "gateway"), ("wan1", "192.0.2.1"), ("wan2", "gateway"), ("wan2", "192.0.2.1"), ("wan3", "gateway"), ("wan3", "10.0.2.2")}
    for path, target in (("wan1", "192.0.2.1"), ("wan1", "gateway"), ("wan2", "192.0.2.1")):
        sent, lost, ms, _ = seen(h, path, target); print(path, target, sent, lost, f"{ms:.2f} ms")
        assert sent >= 10 and lost == 0 and 0 < ms < 20, (path, target, sent, lost, ms)
    assert call("/api/ping?range=2h")[0] == 400

    step("150 ms more, ±20 ms, and 20 % loss on wan1 only")
    vm.run("ip netns exec isp tc qdisc replace dev w1 root netem delay 150ms 20ms loss 20%")
    t0 = now() + 4; time.sleep(64)
    h = history()
    sent, lost, ms, jitter = seen(h, "wan1", "192.0.2.1", t0); print("wan1", sent, lost, f"{ms:.1f} ms, jitter up to {jitter} ms")
    assert sent >= 25 and 130 < ms < 250 and jitter > 3, (sent, ms, jitter)
    gsent, glost, gms, _ = seen(h, "wan1", "gateway", t0); print("wan1's gateway", gsent, glost, f"{gms:.1f} ms")
    assert gms > 130, "the gateway's answers come through the same delay"
    # Both together: of 28 pings, none is lost by chance in one of 500 runs; of 56, in one of 250,000.
    assert 1 <= lost + glost <= (sent + gsent) // 2, (sent, lost, gsent, glost)
    sent, lost, ms, _ = seen(h, "wan2", "192.0.2.1", t0); print("wan2", sent, lost, f"{ms:.2f} ms")
    assert sent >= 25 and lost == 0 and ms < 20, "wan2 is not affected"

    step("back to normal")
    vm.run("ip netns exec isp tc qdisc del dev w1 root"); t1 = now() + 4; time.sleep(20)
    sent, lost, ms, _ = seen(history(), "wan1", "192.0.2.1", t1); print("wan1", sent, lost, f"{ms:.2f} ms")
    assert sent >= 5 and lost == 0 and ms < 20

    step("as CSV, and the day's view in minutes")
    code, text = call("/api/ping.csv?range=1d"); rows = text.strip().splitlines(); print(rows[0]); print(rows[1])
    assert code == 200 and rows[0] == "time,path,kind,target,sent,lost,loss_percent,latency_ms,jitter_ms,max_ms"
    # The day's points last two minutes, so one may hold slow and normal pings: its slowest ping tells, and the sums must agree.
    wan1 = [r.split(",") for r in rows[1:] if r.split(",")[1:4] == ["wan1", "wan", "192.0.2.1"]]; slow = [r for r in wan1 if r[9] and float(r[9]) > 130]
    print(len(slow), "points with slow pings:", slow); assert slow and sum(int(r[5]) for r in slow) >= 1 and all(int(r[5]) <= int(r[4]) for r in wan1)
    hour, whole = seen(history(), "wan1", "192.0.2.1"), seen(history("1d"), "wan1", "192.0.2.1"); print("hour", hour, "day", whole)
    assert 0 <= whole[0] - hour[0] <= 5 and whole[1] == hour[1] and abs(whole[2] - hour[2]) < 5, "the day's view holds the same pings"
    day = history("1d"); assert day["step"] == 120

    step("the history survives a restart of the daemon, and a crash")
    before = seen(history("1d"), "wan1", "192.0.2.1")
    vm.run("systemctl restart thermo-netd"); lab.wans("wan1", "wan2", "wan3")
    after = seen(history("1d"), "wan1", "192.0.2.1"); print(before, after)
    assert after[0] >= before[0] and after[1] >= before[1], "a stop must write what was not written yet"
    files = vm.run("stat -c '%s %n' /var/lib/thermopylae/ping/*.ring").splitlines(); print("\n".join(files))
    assert len(files) == 6 and all(int(f.split()[0]) == SIZE for f in files)
    vm.kill(); assert lab.up() == "running"; lab.wans("wan1", "wan2", "wan3")
    vm.run("/root/lab dhcp pc", timeout=60)
    assert vm.run("ip netns exec pc curl -sk -c /root/jar -o /dev/null -w '%{http_code}' -H 'Content-Type: application/json' --data-binary @/root/login https://10.0.10.1/api/login") == "204"
    sent, lost, ms, _ = seen(history("1d"), "wan1", "192.0.2.1"); print(sent, lost, f"{ms:.1f} ms")
    assert sent >= after[0] and lost >= after[1] and ms > 30, "what was read before the crash is still there, the slow minute too"
    print("PING TEST PASSED")
finally:
    vm.kill()
