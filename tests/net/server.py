"""Answer every TCP connection with our name and the client address; echo after that."""
import socket, sys, threading
name = sys.argv[1]
def serve(port):
    s = socket.socket(socket.AF_INET6); s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
    s.setsockopt(socket.IPPROTO_IPV6, socket.IPV6_V6ONLY, 0); s.bind(("::", port)); s.listen(64)
    while True: threading.Thread(target=talk, args=s.accept(), daemon=True).start()
def talk(c, addr):
    try:
        c.sendall(f"{name} {addr[0].removeprefix('::ffff:')}\n".encode())
        while c.recv(64): c.sendall(f"still {name}\n".encode())
    except OSError: pass
for p in sys.argv[2:]: threading.Thread(target=serve, args=(int(p),)).start()
