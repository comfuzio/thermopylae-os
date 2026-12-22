#!/usr/bin/env python3
"""The problem report: useful, and without a single secret, wherever that secret also turned up.
Usage: test_report.py <raw dev image> [file for the report]"""
import copy, json, shlex, sys, time
from router_lab import CONF, Lab
from vm import step

lab = Lab(sys.argv[1], "report"); vm = lab.vm
PASSWORD = "correct horse 1"
OLD, PPP, USER, HOOK = "former-Secret-77", 'pp"p &pw 9', "customer4711@isp.example", "https://discord.com/api/webhooks/1234567890/hook-Secret_Part-0123456789"
BOT, TYPED, CLIENT = "7654321:AAbbCCddEEffGGhhIIjjKKllMMnnOOppQQr", "typedMyPassw0rd", "option61-login"
PARTS = {"system", "status", "config", "history", "network", "firewall", "services", "warnings", "log", "kernel", "before"}


def call(method, path, body=None):
    data = ""
    if body is not None:
        lab.put("/root/body", json.dumps(body)); data = "-H 'Content-Type: application/json' --data-binary @/root/body"
    code = vm.run(f"ip netns exec pc curl -sk -m 100 -b /root/jar -c /root/jar -X {method} {data} -o /root/answer -w '%{{http_code}}' https://10.0.10.1{path}; true", timeout=120)
    return int(code.strip()[-3:])


def leaks(where, secrets):
    """The secrets that are in a file, looked for in the file itself and not in what the terminal made of it."""
    lab.put("/root/secrets.json", json.dumps(secrets))
    return json.loads(vm.run(f"python3 -c \"import json; t = open('{where}').read(); print(json.dumps([s for s in json.load(open('/root/secrets.json')) if s in t or json.dumps(s)[1:-1] in t]))\"").splitlines()[-1])


def clean(where, secrets):
    for s in leaks(where, secrets):
        print(f"LEAK {s!r}:", vm.run(f"grep -noF -m5 -- {shlex.quote(s)} {where} | cat; tr ',' '\\n' < {where} | grep -F -m3 -- {shlex.quote(s)} | cut -c1-600 | cat"))
    return leaks(where, secrets) == []


def has(where, text): return leaks(where, [text]) == [text]


def apply(name, conf): path = lab.write(name, conf); vm.run(f"thermo apply {path} && thermo confirm", timeout=120)


try:
    assert lab.up() == "running"; lab.install(); provider = vm.run("cat /root/provider.conf")
    key, psk = (next(l.split(" = ")[1].strip() for l in provider.splitlines() if l.startswith(x)) for x in ("PrivateKey", "PresharedKey"))
    peer = next(l.split(" = ")[1].strip() for l in provider.splitlines() if l.startswith("PublicKey"))
    conf = copy.deepcopy(CONF); conf["alerts"] = {"channels": [{"name": "team", "type": "discord", "url": HOOK, "events": ["config.failed"]}, {"name": "bot", "type": "telegram", "token": BOT, "chat": "12345", "events": ["config.failed"]}]}
    conf["wans"][1] = {"port": "wan2", "path": 2, "addressing": "pppoe", "username": USER, "password": OLD}; apply("old", conf)
    conf["wans"][1]["password"] = PPP; conf["wans"][2]["dhcp"] = {"client_id": CLIENT}
    conf["vpns"] = [{"name": "sweden", "path": 10, "endpoint": "100.64.9.2:51820", "address": "10.64.0.2", "dns": "10.64.0.1", "private_key": key, "preshared_key": psk, "public_key": peer}]; apply("good", conf)
    lab.wans("wan1", "wan3"); vm.run("ip netns exec pc hostnamectl --version >/dev/null; ip netns exec pc dhcpcd -4 -1 -L -q -h anns-laptop -c /bin/true -t 30 eth0", timeout=60)
    vm.run(f"useradd -m -G wheel admin; echo 'admin:{PASSWORD}' | chpasswd")

    step("secrets turn up in the logs, as they do in real life")
    for i, s in enumerate((OLD, PPP, USER, HOOK, BOT, CLIENT, key, psk)):
        lab.put("/root/line", f"test {i}: refused by the other side: {s} (try again)"); vm.run("systemd-cat -p warning -t a-service < /root/line; systemd-run -q --wait --unit thermo-logs-$RANDOM cat /root/line; sed 's/^/<3>/' /root/line > /dev/kmsg")
    vm.run(f"logger -p authpriv.warning -t sshd 'Failed password for invalid user {TYPED} from 198.51.100.77 port 22'; logger -p auth.warning -t login 'FAILED LOGIN for {TYPED}'")
    vm.run("logger -p daemon.warning -t a-service 'peer 198.51.100.77 and 198.51.100.77, card 02:aa:bb:cc:dd:01, mail ann@example.org, host Anns-Laptop, address 2001:db8:77::5'")
    vm.run("echo '<4>usb 1-1: SerialNumber: 4C5300012903' > /dev/kmsg; echo \"<4>machine $(cat /etc/machine-id)\" > /dev/kmsg")
    vm.run("logger -p daemon.warning -t a-service 'GET /x?token=abcdef123456 Authorization: Bearer qwertyuiop99 https://login.tailscale.com/a/0a1b2c3d4e'; journalctl --sync")
    secrets = [OLD, PPP, USER, HOOK, HOOK.rsplit("/", 1)[1], BOT, BOT.split(":")[1], CLIENT, key, psk, TYPED, PASSWORD, "abcdef123456", "qwertyuiop99", "0a1b2c3d4e", "4C5300012903"]
    people = ["198.51.100.77", "02:aa:bb:cc:dd:01", "ann@example.org", "Anns-Laptop", "2001:db8:77::5", "198.51.100.2", "02:00:00:00:00:01", vm.run("cat /etc/machine-id").strip()]
    found = vm.run("journalctl -b --no-pager > /root/journal; echo ok"); assert leaks("/root/journal", secrets[:3]) == secrets[:3], "the test itself does not work"

    step("the browser's report")
    assert call("POST", "/api/report", {}) == 401
    assert call("POST", "/api/login", {"user": "admin", "password": PASSWORD}) == 204
    began = time.time(); assert call("POST", "/api/report", {}) == 200; print(f"{time.time() - began:.1f} s, {vm.run('stat -c %s /root/answer').strip()} bytes")
    assert clean("/root/answer", secrets + people)
    names = json.loads(vm.run("jq -c '[.sections[].name]' /root/answer | cat").splitlines()[-1]); assert set(names) == PARTS, names
    print(vm.run("jq -r '.sections[] | select(.name == \"system\") | .text' /root/answer | cat"))
    vm.run("jq -r '.sections[].text' /root/answer > /root/text")
    wanted = ("refused by the other side: [removed] (try again)", "peer [public address", "10.0.10.1/24", "chain forward", "thermo-netd.service", "Linux version", "[mail address 1]", '"mode": "normal"', '"private_key": [removed]')
    missing = [w for w in wanted if not has("/root/text", w)]
    assert not missing, (missing, vm.run("jq -r '.sections[] | \"== \\(.name) \\(.text | length)\", (.text | split(\"\\n\") | .[:3][])' /root/answer | cut -c1-200 | cat; journalctl -b -k --no-pager | wc -l"))
    failed = vm.run("grep -n '^(.*: exit status' /root/text | cat").strip()   # how the report says that a command of its own failed
    assert not failed, failed
    vm.run("jq -r '.sections[] | \"\\n===== \\(.name) =====\\n\\(.text)\"' /root/answer > /root/web.txt")

    step("with names and addresses, if someone wants that; never with secrets")
    assert call("POST", "/api/report", {"hide": False}) == 200
    assert clean("/root/answer", secrets) and leaks("/root/answer", people) == people

    step("on the console, when the network daemon is what is broken")
    vm.run("systemctl stop thermo-netd; thermo report /root/console.txt; systemctl start thermo-netd", timeout=120)
    assert clean("/root/console.txt", secrets + people) and has("/root/console.txt", "The network daemon does not answer") and has("/root/console.txt", "===== kernel =====")
    assert vm.run("stat -c %a /root/console.txt").strip() == "600" and vm.run("runuser -u admin -- thermo report", check=False)[0] != 0
    if len(sys.argv) > 2:   # for a person to read
        open(sys.argv[2], "w").write(vm.run("cat /root/web.txt", timeout=120))
    print("REPORT TEST PASSED")
finally:
    vm.kill()
