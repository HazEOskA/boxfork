"""A command that prints nothing for a long time, behind a proxy that ends a
connection with no traffic, as nginx does with proxy_read_timeout.

The SDK sets no time limit of its own, so only the daemon, or something
between it and the client, ends the wait. Each test runs against the sync
client and against the async one.
"""

import contextlib
import json
import os
import socket
import subprocess
import sys
import threading
import unittest

sys.path.insert(0, os.path.join(os.path.dirname(__file__), "..", "src"))

from boxfork import APIError, BoxforkError, DaemonUnreachable

import clients
from test_sdk import key_of

#: The test servers: one whose stream of a command gets an empty line each
#: 0.1 s of silence, and one with the daemon's own beat of 15 s.
SERVERS = {}


def setUpModule():
    binary = os.environ.get("BOXFORK_TESTSERVER") or os.path.join(
        os.path.dirname(__file__), "..", "..", "..", "bin", "boxfork-testserver")
    for name, flags in (("beat", ["--stream-beat", "100ms"]), ("plain", [])):
        proc = subprocess.Popen([binary, "--gpus", "0", *flags], stdin=subprocess.PIPE, stdout=subprocess.PIPE)
        hello = json.loads(proc.stdout.readline())
        SERVERS[name] = (proc, hello["url"], key_of(hello), hello["dir"])


def tearDownModule():
    clients.close()
    for proc, *_ in SERVERS.values():
        proc.stdin.close()
        proc.wait(timeout=10)
        proc.stdout.close()


class IdleProxy:
    """A proxy in front of a daemon that ends a connection once the daemon
    sends it nothing for ``idle`` seconds. With ``gateway`` it first answers
    504 to a request that got no byte of its answer, as nginx does."""

    def __init__(self, test, url, idle, gateway=False):
        host, port = url.rsplit("/", 1)[1].rsplit(":", 1)
        self._to, self._idle, self._gateway = (host, int(port)), idle, gateway
        self._listener = socket.create_server(("127.0.0.1", 0))
        self.url = "http://127.0.0.1:%d" % self._listener.getsockname()[1]
        threading.Thread(target=self._accept, daemon=True).start()
        test.addCleanup(self._listener.close)

    def _accept(self):
        while True:
            try:
                down, _ = self._listener.accept()
            except OSError:
                return
            threading.Thread(target=self._carry, args=(down,), daemon=True).start()

    def _carry(self, down):
        up = socket.create_connection(self._to)
        # False from each byte of a request until the first byte of its answer.
        answered = [False]

        def ask():
            # An error of either socket is the end of the connection.
            with contextlib.suppress(OSError):
                for data in iter(lambda: down.recv(65536), b""):
                    answered[0] = False
                    up.sendall(data)
        threading.Thread(target=ask, daemon=True).start()
        up.settimeout(self._idle)
        with contextlib.suppress(OSError):
            if self._answers(up, down, answered) and self._gateway and not answered[0]:
                down.sendall(b"HTTP/1.1 504 Gateway Time-out\r\nContent-Type: text/html\r\nContent-Length: 22\r\n"
                             b"Connection: close\r\n\r\n<h1>504 Time-out</h1>\r\n")
        for s in (up, down):
            with contextlib.suppress(OSError):
                s.shutdown(socket.SHUT_RDWR)
            s.close()

    @staticmethod
    def _answers(up, down, answered):
        """Carry what the daemon sends until it ends the connection, or
        sends nothing for the idle time: True for the idle time."""
        while True:
            try:
                data = up.recv(65536)
            except socket.timeout:
                return True
            if not data:
                return False
            answered[0] = True
            down.sendall(data)


class TestALongSilentCommand(unittest.TestCase):
    client = "sync"

    def sandbox(self, server, idle, gateway=False):
        """A sandbox of that server, reached through a proxy, and a command of
        1.5 s of silence that counts its runs in a file."""
        _proc, url, key, folder = SERVERS[server]
        proxy = IdleProxy(self, url, idle, gateway)
        sbx = clients.CLIENTS[self.client].Sandbox.create(url=proxy.url, api_key=key)
        self.addCleanup(lambda: clients.CLIENTS[self.client].Sandbox.connect(sbx.id, url=url, api_key=key).kill())
        runs = os.path.join(folder, "runs-%s-%s" % (self.client, self.id().rsplit(".", 1)[1]))
        open(runs, "w").close()
        return sbx, "echo run >> %s; sleep 1.5; echo done" % runs, runs

    def runs(self, path):
        with open(path) as f:
            return len(f.read().split())

    def test_a_streamed_silent_command_outlives_a_proxy_that_ends_idle_connections(self):
        sbx, cmd, runs = self.sandbox("beat", 0.5)
        got = []
        res = sbx.run(cmd, on_stdout=got.append)
        self.assertEqual((res.exit_code, res.stdout, "".join(got)), (0, "done\n", "done\n"))
        self.assertEqual(self.runs(runs), 1)

    def test_a_command_that_a_proxy_cuts_says_what_cut_it(self):
        sbx, cmd, runs = self.sandbox("plain", 0.5)
        with self.assertRaises(DaemonUnreachable) as raised:
            sbx.run(cmd)
        said = str(raised.exception)
        for words in ("was lost before the answer came", "proxy", "did not send it again"):
            self.assertIn(words, said)
        self.assertNotIn("could not be reached", said)
        with self.assertRaises(BoxforkError) as raised:
            sbx.run(cmd, on_stdout=lambda _text: None)
        self.assertIs(type(raised.exception), BoxforkError)
        for words in ("the connection ended before the command did", "proxy", "stops a command"):
            self.assertIn(words, str(raised.exception))
        # Each command went to the daemon one time.
        self.assertEqual(self.runs(runs), 2)

    def test_the_gateway_timeout_of_a_proxy_is_not_taken_for_the_daemon(self):
        sbx, cmd, _runs = self.sandbox("plain", 0.5, gateway=True)
        with self.assertRaises(APIError) as raised:
            sbx.run(cmd)
        self.assertEqual(raised.exception.status, 504)
        self.assertIn("did not come from the boxfork daemon", str(raised.exception))
        self.assertIn("proxy", str(raised.exception))


class TestALongSilentCommandAsync(TestALongSilentCommand):
    client = "async"


if __name__ == "__main__":
    unittest.main()
