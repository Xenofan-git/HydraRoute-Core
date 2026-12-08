#!/usr/bin/env python3
"""Exercise the actual share-link parser and published Xray with local fixtures.
No provider credentials, external targets, or production services are used.
"""
import copy
import http.server
import json
import os
from pathlib import Path
import socket
import subprocess
import tempfile
import threading
import time
from urllib.parse import quote

XRAY = os.environ["XRAY_BINARY"]
HRPARSE = os.environ["HRPARSE_BINARY"]
os.umask(0o077)


def free_port(kind):
    with socket.socket(socket.AF_INET, kind) as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


class Endpoint(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        self.send_response(200)
        self.end_headers()
        self.wfile.write(b"HRC_SALAMANDER_TEST_OK")

    def log_message(self, *_):
        pass


def run_mode(mode):
    with tempfile.TemporaryDirectory(prefix="hrc-salamander-") as tmp:
        d = Path(tmp)
        cert, key = d / "cert.pem", d / "key.pem"
        subprocess.run(["openssl", "req", "-x509", "-newkey", "rsa:2048",
                        "-nodes", "-days", "1", "-subj", "/CN=localhost",
                        "-addext", "subjectAltName=DNS:localhost",
                        "-keyout", str(key), "-out", str(cert)],
                       stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, check=True)
        httpd = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Endpoint)
        threading.Thread(target=httpd.serve_forever, daemon=True).start()
        udp, socks = free_port(socket.SOCK_DGRAM), free_port(socket.SOCK_STREAM)
        auth, mask_password = "fixture-auth", "fixture+mask&password%"
        processes = []

        def stop(p):
            if p.poll() is None:
                p.terminate()
                try:
                    p.wait(timeout=3)
                except subprocess.TimeoutExpired:
                    p.kill()
                    p.wait()

        def validate(name, config):
            path = d / (name + ".json")
            path.write_text(json.dumps(config))
            r = subprocess.run([XRAY, "run", "-test", "-c", str(path)],
                               capture_output=True, text=True, timeout=15)
            if r.returncode:
                raise RuntimeError(name + " validation failed: " + r.stderr[-2000:] + r.stdout[-2000:])
            print(name + " config PASS", flush=True)
            return path

        def start(name, config):
            path = validate(name, config)
            log = d / (name + ".log")
            with log.open("wb") as file:
                p = subprocess.Popen([XRAY, "run", "-c", str(path)], stdout=file, stderr=file)
            processes.append(p)
            time.sleep(.5)
            if p.poll() is not None:
                raise RuntimeError(name + " exited: " + log.read_text()[-2000:])
            return p

        def transfer():
            return subprocess.run(
                ["curl", "--noproxy", "", "--proxy", f"socks5h://127.0.0.1:{socks}",
                 "--connect-timeout", "4", "--max-time", "7", "-fsS",
                 f"http://127.0.0.1:{httpd.server_port}/"],
                capture_output=True, timeout=10)

        try:
            link = (f"hysteria2://{auth}@127.0.0.1:{udp}?sni=localhost&alpn=h3"
                    f"&obfs={mode}&obfs-password={quote(mask_password, safe='')}&insecure=1#fixture")
            request = {"source": "fixture",
                       "profile": {"id": "fixture", "enabled": True, "port": socks,
                                   "strategy": "leastPing"}, "links": [link]}
            parsed = subprocess.run([HRPARSE], input=json.dumps(request), text=True,
                                    capture_output=True, timeout=15, check=True)
            compiled = json.loads(parsed.stdout)
            validate("compiled-profile", compiled)
            outbounds = [o for o in compiled["outbounds"] if o["protocol"] == "hysteria"]
            assert len(outbounds) == 1
            outbound = outbounds[0]
            stream = outbound["streamSettings"]
            assert stream["hysteriaSettings"]["auth"] == auth
            mask_settings = {"password": mask_password}
            if mode == "gecko":
                mask_settings["packetSize"] = "512-1200"
            assert stream["finalmask"]["udp"] == [
                {"type": "salamander", "settings": mask_settings}]
            assert "allowInsecure" not in stream["tlsSettings"]
            # Trust only the synthetic certificate for this isolated fixture.
            stream["tlsSettings"]["certificates"] = [
                {"certificateFile": str(cert), "usage": "verify"}]
            server = {"log": {"loglevel": "warning"}, "inbounds": [
                {"listen": "127.0.0.1", "port": udp, "protocol": "hysteria",
                 "settings": {"version": 2, "clients": [{"auth": auth}]},
                 "streamSettings": {
                     "network": "hysteria", "security": "tls",
                     "hysteriaSettings": {"version": 2, "auth": auth},
                     "tlsSettings": {"alpn": ["h3"], "certificates": [
                         {"certificateFile": str(cert), "keyFile": str(key)}]},
                     "finalmask": {"udp": [
                         {"type": "salamander", "settings": mask_settings}]}}}],
                "outbounds": [{"protocol": "freedom", "settings": {"firewall": [
                    {"action": "allow", "ip": ["127.0.0.1/32"], "network": "tcp",
                     "port": str(httpd.server_port)}]}}]}
            client = {"log": {"loglevel": "warning"}, "inbounds": [
                {"listen": "127.0.0.1", "port": socks, "protocol": "socks",
                 "settings": {"auth": "noauth"}}], "outbounds": [outbound]}
            start("server", server)
            p = start("client", client)
            r = transfer()
            assert r.returncode == 0 and r.stdout == b"HRC_SALAMANDER_TEST_OK", (
                "payload transfer failed: " + str(r.returncode))
            print("Parsed link / compiled outbound / actual " + mode + " TCP transfer PASS", flush=True)
            stop(p)
            bad = copy.deepcopy(client)
            bad["outbounds"][0]["streamSettings"]["finalmask"]["udp"][0]["settings"]["password"] = "wrong"
            p = start("wrong-mask", bad)
            r = transfer()
            assert r.returncode != 0 and r.stdout != b"HRC_SALAMANDER_TEST_OK"
            print("Wrong mask password negative control PASS", flush=True)
            stop(p)
            bad = copy.deepcopy(client)
            del bad["outbounds"][0]["streamSettings"]["tlsSettings"]["certificates"]
            p = start("untrusted-tls", bad)
            r = transfer()
            assert r.returncode != 0 and r.stdout != b"HRC_SALAMANDER_TEST_OK"
            print("Untrusted TLS certificate negative control PASS", flush=True)
            stop(p)
        finally:
            for p in reversed(processes):
                stop(p)
            httpd.shutdown()
            httpd.server_close()


if __name__ == "__main__":
    for mode in ("salamander", "gecko"):
        print("MODE:", mode, flush=True)
        run_mode(mode)
