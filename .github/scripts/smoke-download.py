"""Start the extracted server against local forge and ACP fixtures, then use its CLI."""
from contextlib import closing
from http.client import HTTPConnection
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import re
import secrets
import signal
import sqlite3
import ssl
import subprocess
import sys
import tempfile
import threading
import time
from urllib.parse import urlsplit


def adapter():
    for line in sys.stdin:
        request = json.loads(line)
        if "id" not in request:
            continue
        if request["method"] == "initialize":
            result = {"protocolVersion": 1}
        elif request["method"] == "session/new":
            result = {"sessionId": "fixture", "modes": {"currentModeId": "read-only",
                      "availableModes": [{"id": "read-only", "name": "Read only"}]}}
        else:
            raise ValueError(f"Unexpected ACP request {request['method']}")
        print(json.dumps({"jsonrpc": "2.0", "id": request["id"], "result": result}), flush=True)


class GitLab(BaseHTTPRequestHandler):
    def do_GET(self):
        path = urlsplit(self.path).path
        if self.headers.get("PRIVATE-TOKEN") != self.server.token:
            self.send_error(401)
            return
        if path not in ("/api/v4/user", "/api/v4/projects"):
            self.send_error(404)
            return
        body = b'{"id":1}' if path.endswith("/user") else b"[]"
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)


def serve_forge(directory):
    cert = directory / "cert.pem"
    key = directory / "key.pem"
    config = directory / "openssl.conf"
    config.write_text("[req]\nprompt=no\ndistinguished_name=subject\nx509_extensions=ext\n"
                      "[subject]\nCN=localhost\n[ext]\nsubjectAltName=IP:127.0.0.1\n"
                      "extendedKeyUsage=serverAuth\nbasicConstraints=critical,CA:FALSE\n")
    subprocess.run(["openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "1",
                    "-config", str(config), "-out", str(cert), "-keyout", str(key)],
                   check=True, stdout=subprocess.DEVNULL, stderr=subprocess.PIPE)
    tls = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    tls.load_cert_chain(cert, key)
    forge = ThreadingHTTPServer(("127.0.0.1", 0), GitLab)
    forge.socket = tls.wrap_socket(forge.socket, server_side=True)
    forge.token = secrets.token_hex(24)
    threading.Thread(target=forge.serve_forever, daemon=True).start()
    return forge, cert


def stop_server(process):
    if process.poll() is None:
        try:
            if os.name == "nt":
                process.send_signal(signal.CTRL_BREAK_EVENT)
            else:
                process.terminate()
            process.wait(timeout=12)
        except (OSError, subprocess.TimeoutExpired):
            process.kill()
            process.wait(timeout=10)


def smoke(binaries, revision, directory):
    extension = ".exe" if os.name == "nt" else ""
    client = binaries / ("gomlin" + extension)
    server = binaries / ("gomlin-server" + extension)
    forge, cert = serve_forge(directory)
    with closing(forge):
        try:
            token = secrets.token_hex(32)
            state = directory / "state"
            operator = directory / "operator.token"
            operator.write_text(token)
            credential = directory / "forge.token"
            credential.write_text(forge.token)
            skill = directory / "SKILL.md"
            skill.write_text("# Native archive fixture\n")
            config = directory / "server.json"
            config.write_text(json.dumps({
                "listen": "127.0.0.1:0", "state_dir": str(state), "api_token_file": str(operator),
                "gitlab": {"url": f"https://127.0.0.1:{forge.server_port}", "group": "fixture",
                           "token_file": str(credential)},
                "poll_seconds": 30, "max_tickets": 1, "max_runners": 1,
                "skills": {"native-smoke": {"path": str(skill)}},
                "profiles": {"fixture": {"provider": "local",
                                         "command": [sys.executable, str(Path(__file__).resolve()), "--adapter"]}},
                "policy": {"planner": "planner", "workflow": ["ci"],
                           "roles": {"planner": {"kind": "planner", "agent": "fixture", "skills": ["native-smoke"]}},
                           "max_tickets": 1, "max_runners": 1, "repair_limit": 0}
            }))
            subprocess.run([server, "--check-config", "--config", config], check=True, timeout=15)
            env = dict(os.environ, SSL_CERT_FILE=str(cert), SSL_CERT_DIR=str(directory / "unused"))
            env["GODEBUG"] = ",".join(filter(None, (env.get("GODEBUG"), "x509sslcertoverrideplatform=1")))
            log_path = directory / "server.log"
            with log_path.open("wb") as log:
                process = subprocess.Popen([server, "--foreground", "--config", config], env=env,
                                           stdout=log, stderr=subprocess.STDOUT,
                                           creationflags=subprocess.CREATE_NEW_PROCESS_GROUP if os.name == "nt" else 0)
                try:
                    deadline = time.monotonic() + 60
                    while time.monotonic() < deadline and process.poll() is None:
                        match = re.search(r"ready at (127\.0\.0\.1:\d+)", log_path.read_text(errors="replace"))
                        if match:
                            url = "http://" + match[1]
                            response = subprocess.run([client, "--server", url, "--token-file", operator, "skills"],
                                                      capture_output=True, text=True, timeout=10)
                            if response.returncode == 0 and response.stdout.splitlines() == ["native-smoke"]:
                                break
                        time.sleep(0.25)
                    else:
                        raise RuntimeError("The packaged client could not read skills from the server.\n"
                                           + log_path.read_text(errors="replace"))
                    with closing(HTTPConnection(match[1], timeout=5)) as api:
                        api.request("GET", "/v1/status", headers={"Authorization": "Bearer " + token})
                        response = api.getresponse()
                        if response.status != 200 or json.load(response)["commit"] != revision:
                            raise RuntimeError("The server reported the wrong source revision")
                    with closing(sqlite3.connect((state / "runs.db").as_uri() + "?mode=ro", uri=True)) as db:
                        if not db.execute("SELECT name FROM sqlite_master WHERE type='table' AND name='runs'").fetchone():
                            raise RuntimeError("The packaged server did not create its SQLite run table")
                finally:
                    stop_server(process)
        finally:
            forge.shutdown()


if __name__ == "__main__":
    if sys.argv[1:] == ["--adapter"]:
        adapter()
    else:
        with tempfile.TemporaryDirectory() as tmp:
            smoke(Path(sys.argv[1]).resolve(), sys.argv[2], Path(tmp).resolve())
        print("Native client/server smoke passed, including authenticated HTTP and SQLite")
