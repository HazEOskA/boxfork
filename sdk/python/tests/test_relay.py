"""How the relay of the SDK tests counts and closes connections.

A test of the async client reads ``relay.most`` to see that the client keeps
to its limit of connections. The count is exact only if a connection the
client closed stops counting at once, because a client closes a connection
and opens the next one in the same breath. The relay reads the end of a
closed connection some steps later, after it closed its own half of it.
"""

import asyncio
import os
import socket
import ssl
import sys
import tempfile
import time
import unittest

sys.path.insert(0, os.path.dirname(__file__))

from relay import Relay, certificate


def accepted(relay, n, within=10.0):
    """How many connections the relay accepted, once it accepted ``n`` of them."""
    deadline = time.monotonic() + within
    while relay.accepted < n and time.monotonic() < deadline:
        time.sleep(0.01)
    return relay.accepted


class TestTheCount(unittest.TestCase):
    """The relay needs no daemon here: it relays to a socket that listens and
    reads nothing, because these tests send no request."""

    def setUp(self):
        nowhere = socket.socket()
        nowhere.bind(("127.0.0.1", 0))
        nowhere.listen(8)
        self.addCleanup(nowhere.close)
        self.relay = Relay(self, target="http://127.0.0.1:%d" % nowhere.getsockname()[1])

    def connect(self):
        sock = socket.create_connection(("127.0.0.1", self.relay.port))
        self.addCleanup(sock.close)
        return sock

    def test_a_connection_the_client_closed_does_not_count(self):
        first = self.connect()
        self.assertEqual(accepted(self.relay, 1), 1)
        with self.relay.held():
            first.close()
            self.connect()
        self.assertEqual(accepted(self.relay, 2), 2)
        self.assertEqual(self.relay.most, 1)

    def test_connections_the_client_keeps_do_count(self):
        self.connect()
        self.assertEqual(accepted(self.relay, 1), 1)
        with self.relay.held():
            self.connect()
        self.assertEqual(accepted(self.relay, 2), 2)
        self.assertEqual(self.relay.most, 2)


class TestTheTLSCleanup(unittest.TestCase):
    """The relay ends real TLS connections and stops its event loop."""

    def setUp(self):
        self.client = self.peer = None
        self.shutdown_started = self.shutdown_waiter = None
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        cert, key = certificate(folder.name)
        tls = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        tls.load_cert_chain(cert, key)
        upstream = socket.create_server(("127.0.0.1", 0))
        upstream.settimeout(10)
        self.addCleanup(upstream.close)
        # Keep the peers open until Relay.close runs. A test of a pending
        # TLS shutdown must not finish it by closing the client first.
        self.addCleanup(self.close_peers)
        self.addCleanup(self.check_stopped)
        self.relay = Relay(self, tls, target="http://127.0.0.1:%d" % upstream.getsockname()[1])
        client_tls = ssl.create_default_context(cafile=cert)
        self.client = client_tls.wrap_socket(
            socket.create_connection(("127.0.0.1", self.relay.port), timeout=10), server_hostname="localhost")
        self.peer, _ = upstream.accept()
        self.peer.settimeout(10)
        # Both directions went through TLS and the relay before it is ended.
        self.client.sendall(b"a")
        self.assertEqual(self.peer.recv(1), b"a")
        self.peer.sendall(b"b")
        self.assertEqual(self.client.recv(1), b"b")

        async def client_writer():
            self.assertEqual(len(self.relay._clients), 1)
            return next(iter(self.relay._clients))
        self.writer = self.relay._call(client_writer())

    def close_peers(self):
        for peer in (self.client, self.peer):
            if peer is not None:
                peer.close()

    def check_stopped(self):
        self.assertFalse(self.relay._thread.is_alive(), "the relay thread stayed after close")
        self.assertTrue(self.relay._loop.is_closed(), "the relay event loop stayed after close")
        if self.shutdown_started is not None:
            self.assertTrue(self.shutdown_waiter.done(), "the TLS shutdown still waits for the client")
            self.shutdown_waiter.result()
            self.assertLess(time.monotonic() - self.shutdown_started, 5,
                            "the relay waited for the TLS shutdown timeout")

    def finished(self):
        self.assertEqual(self.peer.recv(1), b"")

        async def closed():
            await asyncio.wait_for(self.writer.wait_closed(), 10)
            await asyncio.wait_for(asyncio.gather(*self.relay._tasks), 10)
        self.relay._call(closed())
        # Relay.close, registered by Relay itself, now meets a writer whose
        # TLS connection has ended, not one still waiting for a callback.

    def test_a_relay_closes_after_a_tls_client_has_closed(self):
        self.client.unwrap().close()
        self.finished()

    def test_a_relay_closes_after_a_tls_client_was_reset(self):
        self.relay.reset_clients()
        self.client.close()
        self.finished()

    def test_a_relay_aborts_a_tls_shutdown_that_the_client_does_not_finish(self):
        async def start_close():
            self.writer.close()
            self.assertTrue(self.writer.is_closing())
            waiter = asyncio.create_task(self.writer.wait_closed())
            await asyncio.sleep(0)
            self.assertFalse(waiter.done(), "the TLS shutdown ended without a reply from the client")
            return waiter
        self.shutdown_waiter = self.relay._call(start_close())
        self.shutdown_started = time.monotonic()


if __name__ == "__main__":
    unittest.main()
