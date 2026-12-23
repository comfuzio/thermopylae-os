"""Run in the tester VM. server: steady flows; client: measure each flow's biggest stall.
Usage: ha_flows.py server | ha_flows.py client <seconds>"""
import socket, sys, threading, time

SRV = "203.0.113.1"


def server():
    # bulk TCP: send numbered 1 KB blocks forever
    def bulk():
        s = socket.create_server((SRV, 80)); 
        while True:
            c, _ = s.accept()
            try:
                n = 0
                while True: c.sendall(b"%08d" % n + b"x" * 1016); n += 1; time.sleep(0.002)
            except OSError: pass
    # a long-lived TCP session (stands for SSH): one small line per 200 ms
    def session():
        s = socket.create_server((SRV, 90))
        while True:
            c, _ = s.accept()
            try:
                n = 0
                while True: c.sendall(b"%d\n" % n); n += 1; time.sleep(0.2)
            except OSError: pass
    # a call: echo every UDP datagram back at once
    def call():
        s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); s.bind((SRV, 9000))
        while True:
            d, who = s.recvfrom(2000); s.sendto(d, who)
    for f in (bulk, session, call): threading.Thread(target=f, daemon=True).start()
    while True: time.sleep(1)


def client(seconds):
    end = time.time() + seconds
    gaps = {"download": 0.0, "session": 0.0, "call": 0.0}
    counts = {"download": 0, "session": 0, "call": 0}

    def tcp(name, port):
        try:
            c = socket.create_connection((SRV, port), 5); c.settimeout(seconds)
            last = time.time()
            while time.time() < end:
                if not c.recv(4096): break
                now = time.time(); gaps[name] = max(gaps[name], now - last); last = now; counts[name] += 1
        except OSError as e: gaps[name] = -1

    def udp():
        s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); s.settimeout(2)
        last = time.time(); n = 0
        while time.time() < end:
            try:
                s.sendto(b"%d" % n, (SRV, 9000)); n += 1; s.recvfrom(100)
                now = time.time(); gaps["call"] = max(gaps["call"], now - last); last = now; counts["call"] += 1
            except OSError: pass
            time.sleep(0.02)

    ts = [threading.Thread(target=tcp, args=("download", 80)), threading.Thread(target=tcp, args=("session", 90)), threading.Thread(target=udp)]
    for t in ts: t.start()
    for t in ts: t.join()
    for k in gaps:
        print(f"{k} max_stall_s={gaps[k]:.2f} samples={counts[k]}")


if sys.argv[1] == "server": server()
else: client(float(sys.argv[2]))
