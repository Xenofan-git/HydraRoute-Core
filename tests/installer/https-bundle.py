"""Private HTTPS bundle and release-metadata fixture on a disposable CI bridge."""
import functools
import http.server
import json
from pathlib import Path
import ssl
import sys

RELEASE_PATH = "/repos/Xenofan-git/HydraRoute-Core/releases/latest"


class FixtureHandler(http.server.SimpleHTTPRequestHandler):
    def __init__(self, *args, release_status, **kwargs):
        self.release_status = Path(release_status)
        super().__init__(*args, **kwargs)

    def do_GET(self):
        if self.headers.get("Host", "").lower() != "api.github.com":
            return super().do_GET()
        if self.path != RELEASE_PATH:
            self.send_error(404)
            return
        if self.headers.get("User-Agent") != "HydraRoute-Core-Updater":
            self.send_error(400)
            return
        status = self.release_status.read_text().strip()
        if status == "403":
            code, data = 403, {"message": "CI fixture: release API forbidden"}
        elif status == "200":
            code, data = 200, {
                "tag_name": "v1.0.2",
                "body": "CI fixture: current stable release",
                "draft": False,
                "prerelease": False,
                "assets": [],
            }
        else:
            self.send_error(500)
            return
        body = json.dumps(data).encode()
        self.send_response(code)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)
        print(f"LXC_RELEASE_API_FIXTURE_RESPONSE={code}", flush=True)


def main():
    directory, cert, key, release_status = sys.argv[1:]
    handler = functools.partial(FixtureHandler, directory=directory, release_status=release_status)
    with http.server.ThreadingHTTPServer(("10.0.3.1", 18443), handler) as server:
        context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        context.load_cert_chain(cert, key)
        server.socket = context.wrap_socket(server.socket, server_side=True)
        server.serve_forever()


if __name__ == "__main__":
    main()
