"""client.py host port [hold]: print the server's greeting. With hold, talk again after 12 s."""
import socket, sys, time
s = socket.create_connection((sys.argv[1], int(sys.argv[2])), timeout=1.5)
print(s.recv(100).decode().strip(), flush=True)
if len(sys.argv) > 3:
    time.sleep(12); s.settimeout(5); s.sendall(b"x"); print(s.recv(100).decode().strip())
