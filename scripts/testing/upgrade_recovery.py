"""Run only against synthetic, disposable data and local container processes."""
import hashlib
import http.server
import json
import os
from pathlib import Path
import socket
import sqlite3
import subprocess
import sys
import threading
import time
import urllib.error
import urllib.request

engine, work_arg, legacy, legacy_schema = sys.argv[1:]
legacy_schema = int(legacy_schema)
work = Path(work_arg)
data = work / "data"
secrets = work / "secrets"
data.mkdir(mode=0o700)
secrets.mkdir(mode=0o700)
(secrets / "panel-key").write_text("synthetic-mounted-key\n")
(secrets / "panel-key").chmod(0o600)
containers = []


def command(*args, check=True):
    return subprocess.run([engine, *map(str, args)], check=check, capture_output=True,
                          text=True, timeout=60)


class Panel(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        body = json.dumps({"data": [], "meta": {"pagination": {
            "current_page": 1, "total_pages": 1, "total": 0}}}).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.end_headers()
        self.wfile.write(body)

    def log_message(self, *_):
        pass


panel = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Panel)
threading.Thread(target=panel.serve_forever, daemon=True).start()
with socket.socket() as s:
    s.bind(("127.0.0.1", 0))
    port = s.getsockname()[1]
origin = f"http://127.0.0.1:{port}"
identity = ["--userns=keep-id"] if engine == "podman" else []
identity += [f"--user={os.getuid()}:{os.getgid()}"]
base = ["run", "--read-only", "--cap-drop=ALL", "--security-opt=no-new-privileges",
        "--network=host", "--tmpfs=/tmp:rw,nosuid,nodev,noexec,size=8m", *identity,
        f"--volume={data}:/data", f"--volume={secrets}:/secrets:ro"]
# Exact same runtime base as the production Dockerfile, without rebuilding Go
# in a container: all three mounted binaries above were built with CGO disabled.
image = "docker.io/library/alpine:3.24"


def run_server(binary, database="router.db", expect_start=True, ready=False):
    name = f"pmr-upgrade-{os.getpid()}-{len(containers)}"
    containers.append(name)
    environment = {
        "SERVER_HOST": "127.0.0.1", "SERVER_PORT": str(port),
        "DATABASE_PATH": f"/data/{database}", "ROUTER_BACKEND": "infrared",
        "INFRARED_PROXIES_PATH": "/data/proxies",
        "INFRARED_RELOAD_MARKER_PATH": "/data/control/reload",
        "SECRETS_DIRECTORY": "/secrets", "DASHBOARD_AUTH_ENABLED": "false",
        "ROUTER_MANUAL_CIDRS": "192.0.2.0/24",
        "RETRY_ATTEMPTS": "1", "LOGGING_FORMAT": "json",
    }
    args = [*base, "--detach", "--name", name, f"--volume={work / binary}:/testbin:ro",
            "--entrypoint=/testbin"]
    for key, value in environment.items():
        args += [f"--env=PELICAN_MC_ROUTER_{key}={value}"]
    command(*args, image)
    if expect_start:
        for _ in range(150):
            try:
                with urllib.request.urlopen(origin + "/health", timeout=1) as response:
                    assert response.status == 200
                if ready:
                    with urllib.request.urlopen(origin + "/ready", timeout=1) as response:
                        assert response.status == 200
                    try:
                        urllib.request.urlopen(origin + "/api/v1/setup", timeout=1)
                        raise AssertionError("bootstrap remained available")
                    except urllib.error.HTTPError as error:
                        assert error.code == 404
                return name
            except (OSError, urllib.error.URLError):
                time.sleep(0.1)
        raise AssertionError("disposable service did not start")
    for _ in range(100):
        state = command("inspect", "--format={{.State.Status}}", name).stdout.strip()
        if state == "exited":
            assert command("inspect", "--format={{.State.ExitCode}}", name).stdout.strip() != "0"
            return name
        time.sleep(0.1)
    raise AssertionError("old binary did not refuse the future database")


def stop(name):
    command("stop", "--time=10", name)


def recovery(operation, source, target=None):
    args = [*base, "--rm", f"--volume={work / 'recovery'}:/testbin:ro",
            "--entrypoint=/testbin", image, "-operation", operation,
            "-source", f"/data/{source}"]
    if target:
        args += ["-target", f"/data/{target}"]
    command(*args)


def inspect(database, migrations):
    with sqlite3.connect(data / database) as db:
        assert db.execute("PRAGMA integrity_check").fetchone() == ("ok",)
        assert db.execute("SELECT count(*) FROM schema_migrations").fetchone()[0] == migrations
        assert db.execute("SELECT value FROM settings WHERE key='router.domain'").fetchone()[0] == "upgrade.example.test"
        assert db.execute("SELECT value FROM settings WHERE key='pelican.secret_name'").fetchone()[0] == "panel-key"
        assert db.execute("SELECT hostname FROM route_policy_aliases WHERE server_uuid='upgrade-fixture'").fetchone()[0] == "alias.upgrade.example.test"
        assert db.execute("SELECT revision FROM route_policies WHERE server_uuid='upgrade-fixture'").fetchone()[0] == 3
        if legacy_schema >= 11:
            raw = db.execute("SELECT server_configuration FROM route_policies WHERE server_uuid='upgrade-fixture'").fetchone()[0]
            assert json.loads(raw) == MANUAL_FIXTURE
        if legacy_schema >= 18:
            if migrations >= 19:
                assert db.execute("SELECT credential FROM dns_accounts WHERE id='default'").fetchone() == (DNS_CIPHERTEXT,)
                row = db.execute("SELECT document,revision,ownership_marker FROM dns_scopes WHERE id='default'").fetchone()
                assert json.loads(row[0]) == DNS_DOCUMENT and row[1:] == (DNS_REVISION, DNS_MARKER)
                assert db.execute("SELECT provider_id FROM dns_owned_records WHERE scope='default'").fetchone() == (DNS_RECORD,)
            else:
                row = db.execute("SELECT document,revision,ownership_marker,credential FROM dns_configuration").fetchone()
                assert json.loads(row[0]) == DNS_DOCUMENT and row[1:] == (DNS_REVISION, DNS_MARKER, DNS_CIPHERTEXT)
                assert db.execute("SELECT provider_id FROM dns_owned_records").fetchone() == (DNS_RECORD,)
        assert not db.execute("PRAGMA foreign_key_check").fetchall()
        assert all(len(row[0]) == 64 for row in db.execute("SELECT checksum FROM schema_migrations"))


DNS_REVISION = 12
DNS_CIPHERTEXT = "opaque-legacy-ciphertext-preservation-fixture"
DNS_MARKER = "pelican-mc-router:fixture"
DNS_RECORD = "a" * 32
DNS_DOCUMENT = {"enabled": False, "zone_id": "b" * 32, "zone_name": "upgrade.example.test",
                "records": [{"name": "primary.upgrade.example.test", "type": "A", "content": "192.0.2.50", "ttl": 300}]}

MANUAL_FIXTURE = {
    "manual": True, "name": "Upgrade fixture", "backend_host": "192.0.2.44",
    "backend_port": 25565, "allocation_id": 0, "disabled": False, "force_minecraft": False,
}


def check_manual_routes():
    if legacy_schema >= 11:
        files = list((data / "proxies").glob("*.yml"))
        assert len(files) == 1, "expected one owned Infrared configuration"
        rendered = files[0].read_text()
        for value in ("primary.upgrade.example.test", "alias.upgrade.example.test", "192.0.2.44:25565"):
            assert value in rendered


try:
    old = run_server("old-server")
    stop(old)
    with sqlite3.connect(data / "router.db") as db:
        db.executemany("INSERT INTO settings(key,value) VALUES (?,?)", [
            ("setup.completed", "true"), ("pelican.url", f"http://127.0.0.1:{panel.server_port}/api/application"),
            ("pelican.secret_name", "panel-key"), ("router.domain", "upgrade.example.test")])
        db.execute("INSERT INTO route_policies(server_uuid,primary_hostname,revision) VALUES ('upgrade-fixture','primary.upgrade.example.test',3)")
        db.execute("INSERT INTO route_policy_aliases VALUES ('upgrade-fixture','alias.upgrade.example.test')")
        if legacy_schema >= 11:
            db.execute("UPDATE route_policies SET server_configuration=? WHERE server_uuid='upgrade-fixture'", (json.dumps(MANUAL_FIXTURE),))
        if legacy_schema >= 18:
            db.execute("INSERT INTO dns_configuration(singleton,revision,document,credential,ownership_marker) VALUES (1,?,?,?,?)",
                       (DNS_REVISION, json.dumps(DNS_DOCUMENT), DNS_CIPHERTEXT, DNS_MARKER))
            db.execute("INSERT INTO dns_owned_records VALUES (?,?,'A',?)",
                       (DNS_DOCUMENT["zone_id"], DNS_DOCUMENT["records"][0]["name"], DNS_RECORD))
    old = run_server("old-server", ready=True)
    stop(old)
    inspect("router.db", legacy_schema)
    check_manual_routes()
    recovery("integrity", "router.db")
    recovery("backup", "router.db", "before-upgrade.db")
    upgraded = run_server("server", ready=True)
    stop(upgraded)
    inspect("router.db", 19)
    check_manual_routes()
    recovery("integrity", "router.db")
    upgraded = run_server("server", ready=True)
    stop(upgraded)
    inspect("router.db", 19)
    before = hashlib.sha256((data / "router.db").read_bytes()).digest()
    run_server("old-server", expect_start=False)
    assert hashlib.sha256((data / "router.db").read_bytes()).digest() == before
    recovery("restore", "before-upgrade.db", "rollback.db")
    recovery("compact", "rollback.db")
    inspect("rollback.db", legacy_schema)
    rollback = run_server("old-server", database="rollback.db", ready=True)
    stop(rollback)
    inspect("rollback.db", legacy_schema)
    check_manual_routes()
    print(f"{engine}: actual {legacy} -> candidate -> restart -> future-schema refusal -> verified backup/restore -> {legacy} rollback passed")
finally:
    for name in reversed(containers):
        command("rm", "--force", name, check=False)
    panel.shutdown()
    panel.server_close()
