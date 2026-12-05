"""Run the actual install.sh port probe against disposable loopback sockets."""
import pathlib
import socket
import subprocess
import sys
import unittest

INSTALL = pathlib.Path(__file__).resolve().parents[2] / "deploy/install.sh"
PROBE = INSTALL.read_text().split("<<'PYPORT'", 1)[1].split("\n", 1)[1].split("\nPYPORT", 1)[0]


def probe(port):
    source = PROBE.replace(", 17890)", f", {port})")
    assert source != PROBE
    return subprocess.run([sys.executable, "-c", source, ""], capture_output=True, text=True, timeout=5)


class PortProbe(unittest.TestCase):
    def listener(self, host="127.0.0.1"):
        sock = socket.socket()
        self.addCleanup(sock.close)
        sock.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
        sock.bind((host, 0))
        sock.listen()
        return sock

    def test_refuses_foreign_listener_including_wildcard(self):
        for addr in ("127.0.0.1", "0.0.0.0"):
            with self.subTest(addr=addr):
                prior = self.listener(addr)
                result = probe(prior.getsockname()[1])
                self.assertEqual(result.returncode, 1)
                self.assertIn("Cannot bind", result.stderr)

    def test_reuses_port_with_only_recently_closed_connection(self):
        prior = self.listener()
        port = prior.getsockname()[1]
        with socket.create_connection(("127.0.0.1", port), timeout=2) as client:
            conn, _ = prior.accept()
            with conn:
                conn.shutdown(socket.SHUT_WR)
                self.assertEqual(client.recv(1), b"")
                client.shutdown(socket.SHUT_WR)
                self.assertEqual(conn.recv(1), b"")
        prior.close()
        with socket.socket() as old_probe:
            with self.assertRaises(OSError):
                old_probe.bind(("127.0.0.1", port))
        result = probe(port)
        self.assertEqual(result.returncode, 0, result.stderr)


if __name__ == "__main__":
    unittest.main()
