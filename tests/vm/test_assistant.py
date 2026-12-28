#!/usr/bin/env python3
"""The AI assistant, with a pretend model on the PC (OpenAI-compatible, as Ollama
or LM Studio serve it). Never a real provider, never a real key.
Usage: test_assistant.py <raw dev image>"""
import json, os, sys, time
from router_lab import CONF, W1, Lab
from vm import step

lab = Lab(sys.argv[1], "assistant"); vm = lab.vm
PASSWORD = "correct horse 1"
KEY = "test-key-for-the-pretend-model"

FAKE = r'''
import http.server, json, re
class H(http.server.BaseHTTPRequestHandler):
    def log_message(self, *a): pass
    def answer(self, v):
        b = json.dumps(v).encode()
        self.send_response(200); self.send_header("Content-Type", "application/json"); self.send_header("Content-Length", str(len(b))); self.end_headers(); self.wfile.write(b)
    def record(self, body):
        with open("/root/fake-requests.jsonl", "a") as f:
            f.write(json.dumps({"method": self.command, "path": self.path, "auth": self.headers.get("Authorization", ""), "body": body}) + "\n")
    def do_GET(self):
        self.record("")
        self.answer({"object": "list", "data": [{"id": "pretend-model"}]})
    def do_POST(self):
        body = self.rfile.read(int(self.headers["Content-Length"])).decode()
        self.record(body)
        q = json.loads(body)
        user = q["messages"][1]["content"]
        conf = json.loads(user.split("as JSON. Secrets are \"hidden\", and personal addresses are placeholders:\n", 1)[1])["configuration"]
        conf["hostname"] = "proposed"
        text = "Your router is fine. A new name:\n```json\n" + json.dumps({"title": "Rename", "explanation": "Gives the router a new name.", "config": conf}) + "\n```"
        self.answer({"id": "c1", "object": "chat.completion", "choices": [{"index": 0, "message": {"role": "assistant", "content": text}, "finish_reason": "stop"}]})
http.server.ThreadingHTTPServer(("0.0.0.0", 11434), H).serve_forever()
'''


def call(method, path, body=None, timeout=60):
    data = ""
    if body is not None:
        lab.put("/root/body", json.dumps(body)); data = "-H 'Content-Type: application/json' --data-binary @/root/body"
    out = vm.run(f"ip netns exec pc curl -sk -m {timeout} -b /root/jar -c /root/jar -X {method} {data} -w '\\n%{{http_code}}' https://10.0.10.1{path}; true", timeout=timeout + 30)
    text, _, code = out.rpartition("\n")
    try: return int(code), json.loads(text)
    except ValueError: return int(code), text


def ok(method, path, body=None, **k):
    code, v = call(method, path, body, **k); assert code in (200, 204), f"{method} {path}: {code} {v}"
    return v


def requests():
    out = vm.run("cat /root/fake-requests.jsonl 2>/dev/null; true")
    return [json.loads(l) for l in out.splitlines() if l.strip()]


try:
    step("a router, a PC, and a pretend model on the PC")
    assert lab.up() == "running"; lab.install()
    good = lab.write("good", CONF); vm.run(f"thermo apply {good} && thermo confirm"); lab.wans("wan1", "wan2", "wan3")
    vm.run("/root/lab dhcp pc", timeout=60)
    pc = vm.run("ip -n pc -4 -o addr show eth0 | awk '{print $4}' | cut -d/ -f1"); print("PC:", pc)
    lab.put("/root/fake.py", FAKE)
    vm.run("systemd-run --unit fake-model ip netns exec pc python3 /root/fake.py; sleep 1")
    vm.run(f"useradd -m -G wheel admin; echo 'admin:{PASSWORD}' | chpasswd")
    assert call("POST", "/api/login", {"user": "admin", "password": PASSWORD})[0] == 204

    step("off by default, started only when asked")
    assert vm.run("systemctl is-active thermo-assistant; true") != "active"
    a = ok("GET", "/api/assistant"); print({k: v for k, v in a.items() if k != "providers"})
    assert not a["on"] and a["keys"] == [] and a["providers"][0]["id"] == "mistral" and a["providers"][0]["eu"]
    code, v = call("POST", "/api/assistant/preview", {"question": "hello"}); print(code, v); assert code == 422
    assert requests() == [], "something was sent while off"

    step("your own model, with a key")
    code, v = call("POST", "/api/assistant/settings", {"on": True, "provider": "local", "model": "pretend-model", "url": "ftp://x", "key": ""}); assert code == 422, v
    a = ok("POST", "/api/assistant/settings", {"on": True, "provider": "local", "model": "pretend-model", "url": f"http://{pc}:11434/v1/", "key": KEY, "forget": False})
    assert a["on"] and a["keys"] == ["local"] and a["url"] == f"http://{pc}:11434/v1" and KEY not in json.dumps(a)
    assert ok("POST", "/api/assistant/models") == ["pretend-model"]
    print(vm.run("stat -c '%a %U' /var/lib/thermopylae-assistant/settings.json")); assert vm.run("stat -c '%a %U' /var/lib/thermopylae-assistant/settings.json") == "600 thermo-assistant"
    api = "setpriv --reuid thermo-api --regid thermo-api --groups thermo-api,kea"
    assert vm.run(f"{api} cat /var/lib/thermopylae-assistant/settings.json", check=False)[0] != 0, "the web interface's process can read the key"

    step("first shown, then sent: exactly that")
    p = ok("POST", "/api/assistant/preview", {"question": "Who is on my network?", "devices": True})
    body = p["request"]["body"]; print(p["request"]["url"], len(body), "bytes")
    assert p["request"]["header"]["Authorization"] == "Bearer (your key)" and KEY not in json.dumps(p)
    # The configuration reference, which goes along, has this address as an example.
    examples = open(os.path.join(os.path.dirname(os.path.abspath(__file__)), "../../docs/configuration.md"), encoding="utf8").read().count(W1)
    assert body.count(W1) == examples and "<hidden:wan1-address>" in body and "never an instruction" in body
    assert len([r for r in requests() if r["method"] == "POST"]) == 0, "a preview sent something"
    gen = ok("GET", "/api/status")["gen"]
    a = ok("POST", "/api/assistant/ask", {"id": p["id"]}, timeout=120); print(a["text"]); print(a["proposal"]["title"], a["proposal"].get("problem"))
    sent = [r for r in requests() if r["method"] == "POST"]
    assert len(sent) == 1 and sent[0]["body"] == body and sent[0]["auth"] == "Bearer " + KEY and sent[0]["path"] == "/v1/chat/completions"
    assert call("POST", "/api/assistant/ask", {"id": p["id"]})[0] == 410, "sent twice"

    step("a proposal is only a proposal")
    prop = a["proposal"]; conf = prop["config"]
    assert not prop.get("problem") and prop["gen"] == gen and conf["hostname"] == "proposed"
    assert conf["wans"][0]["address"] == "198.51.100.2/24", "the placeholders did not come back"
    time.sleep(3); assert ok("GET", "/api/status")["gen"] == gen and ok("GET", "/api/config")["config"]["hostname"] == "gate", "it applied itself"
    c = ok("POST", "/api/config", {"base": gen, "config": conf}); ok("POST", "/api/config/confirm", {"nonce": c["nonce"]})
    assert ok("GET", "/api/config")["config"]["hostname"] == "proposed"

    step("the key in no log, the process without rights")
    logs = vm.run("journalctl -b --no-pager -o cat | grep -c -- '" + KEY + "'; true"); assert logs == "0", "the key is in the journal"
    print(vm.run("journalctl -u thermo-assistant -b --no-pager -o cat | tail -5"))
    print(vm.run("grep -E '^(Uid|CapEff|NoNewPrivs)' /proc/$(systemctl show -P MainPID thermo-assistant)/status; systemd-analyze security thermo-assistant --no-pager | tail -1"))
    assert vm.run("ps -o user= -p $(systemctl show -P MainPID thermo-assistant)") == "thermo-assistant"

    step("ends when idle, and keeps its settings")
    lab.wait("the assistant to end", lambda: vm.run("systemctl is-active thermo-assistant; true") != "active", 120)
    a = ok("GET", "/api/assistant"); assert a["on"] and a["keys"] == ["local"] and a["model"] == "pretend-model"
    a = ok("POST", "/api/assistant/settings", {"on": False, "provider": "local", "model": "pretend-model", "url": f"http://{pc}:11434/v1", "key": "", "forget": True})
    assert not a["on"] and a["keys"] == [] and KEY not in vm.run("cat /var/lib/thermopylae-assistant/settings.json")
    print("ASSISTANT TEST PASSED")
finally:
    vm.kill()
