"""Run one Go test binary and fail it when it calls the internet.

Used as `go test -exec "python3 /path/to/ci/no_network.py" ./...`: go hands each
package's test binary to it. The binary gets a proxy on this machine that
refuses and writes down every host asked for; Go's HTTP clients never use a
proxy for a loopback address, so fake servers and the database are untouched.

ponytail: a client that ignores the proxy settings is not seen (the page
reader of internal/research dials for itself, and its tests fake the dialer).
"""

import os
import signal
import socket
import socketserver
import subprocess
import sys
import threading

PROXY_VARS = ("HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy")
BYPASS_VARS = ("NO_PROXY", "no_proxy", "ALL_PROXY", "all_proxy")


class Refuse(socketserver.StreamRequestHandler):
    timeout = 5

    def handle(self):
        """Note the target of `CONNECT host:443` or `GET http://host/`, never more: a query may hold a secret."""
        try:
            words = self.rfile.readline(4096).decode("latin-1").split()
        except (TimeoutError, ConnectionError):
            words = []
        target = words[1] if len(words) > 1 else "(a connection without a request)"
        self.server.asked.add(target.split("://")[-1].split("/")[0])
        try:
            self.wfile.write(b"HTTP/1.1 403 Tests make no network calls\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
        except ConnectionError:
            pass


class Proxy(socketserver.ThreadingTCPServer):
    daemon_threads = True
    request_queue_size = socket.SOMAXCONN

    def __init__(self):
        super().__init__(("127.0.0.1", 0), Refuse)
        self.asked = set()


def main(command):
    with Proxy() as proxy:
        threading.Thread(target=proxy.serve_forever, daemon=True).start()
        url = "http://127.0.0.1:%d" % proxy.server_address[1]
        env = {k: v for k, v in os.environ.items() if k not in BYPASS_VARS} | {k: url for k in PROXY_VARS}
        test = subprocess.Popen(command, env=env)
        for sig in (signal.SIGQUIT, signal.SIGTERM):  # go's way to stop a test that hangs
            signal.signal(sig, lambda n, _: test.send_signal(n))
        code = test.wait()
        proxy.shutdown()
    if proxy.asked:
        print("FAIL: tests make no network calls, but %s asked for: %s" % (os.path.relpath(os.getcwd(), os.path.dirname(os.path.dirname(os.path.abspath(__file__)))), ", ".join(sorted(proxy.asked))), file=sys.stderr)
        return code or 1
    return code if code >= 0 else 128 - code


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
