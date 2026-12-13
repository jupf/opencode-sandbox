"""Connects stdin/stdout to the fetcher's approval socket.

Started by `ocbox` on the host via `docker exec -i ocbox-fetch python -I /app/approve_bridge.py`.
Only the host (whoever can talk to the Docker daemon) can start it; the
sandbox has no access to this container's /tmp.
Protocol (one JSON object per line):
  fetcher -> host: {"id": 1, "kind": "fetch", "url": "https://...", "host": "docs.example.com", "client": "172.18.0.5"}
  fetcher -> host: {"id": 2, "kind": "search", "query": "...", "host": "api.tavily.com", "client": "172.18.0.5"}
  host -> fetcher: {"id": 1, "allow": true}
  fetcher -> host: {"id": 1, "cancel": true}   (nobody waits any more)
"""

import os
import socket
import sys
import threading
import time

path = os.environ.get("APPROVE_SOCKET", "/tmp/ocbox-approve.sock")
s = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
for _ in range(60):  # the fetcher may still be starting
    try:
        s.connect(path)
        break
    except OSError:
        time.sleep(0.5)
else:
    sys.exit(f"approval socket {path} not available")


def host_to_fetcher() -> None:
    for line in sys.stdin.buffer:
        s.sendall(line)
    s.shutdown(socket.SHUT_WR)


threading.Thread(target=host_to_fetcher, daemon=True).start()
out = sys.stdout.buffer
while data := s.recv(65536):
    out.write(data)
    out.flush()
