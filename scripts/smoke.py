"""Exercise bundled cores with a private daemon and a loopback-only tunnel."""
import argparse
import http.server
import threading
import json
import os
from pathlib import Path
import shutil
import socket
import subprocess
import tempfile
import time


def listener():
    sock = socket.socket()
    sock.settimeout(5)
    sock.bind(("127.0.0.1", 0))
    sock.listen()
    return sock


def check_subscription(cli):
    class LocalSubscription(http.server.BaseHTTPRequestHandler):
        mode = "rule"

        def log_message(self, *args):
            pass

        def do_GET(self):
            data = json.dumps({"mode": self.mode, "rules": ["MATCH,DIRECT"]}).encode()
            self.send_response(200)
            self.send_header("Content-Length", str(len(data)))
            self.end_headers()
            self.wfile.write(data)

    with http.server.HTTPServer(("127.0.0.1", 0), LocalSubscription) as server:
        worker = threading.Thread(target=server.serve_forever, daemon=True)
        worker.start()
        try:
            endpoint = "http://127.0.0.1:%d/" % server.server_port
            profile = cli("profile", "add-url", "--name", "updates", "--core",
                          "mihomo", "--url", endpoint)
            assert "source_url" not in profile
            assert all("source_url" not in p for p in cli("profile", "list"))
            cli("core", "start", "updates")
            assert cli("proxy", "mode")["mode"] == "rule"
            LocalSubscription.mode = "direct"
            cli("profile", "update", "updates", "--apply")
            assert cli("proxy", "mode")["mode"] == "direct"
            assert cli("profile", "backups", "updates")
            cli("core", "stop")
            print("Subscription reload OK")
        finally:
            server.shutdown()
            worker.join()


def run(root, binaries):
    os.environ.pop("SSH_CONNECTION", None)
    for key in ("http_proxy", "https_proxy", "all_proxy"):
        os.environ.pop(key, None)
        os.environ.pop(key.upper(), None)
    os.environ["TERMCLASH_ROOT"] = str(root)
    os.environ["TERMCLASH_CONFIG_DIR"] = str(root / "client")
    endpoint = root / "run/termclashd.sock"

    def cli(*args):
        result = subprocess.run([binaries / "termclash", "--socket", endpoint,
                                 "--json", *args], check=True, capture_output=True,
                                timeout=45)
        return json.loads(result.stdout)

    daemon = subprocess.Popen([binaries / "termclashd", "--root", root,
                               "--socket", endpoint, "--dev-allow-non-root"])
    try:
        for _ in range(100):
            if endpoint.exists() or daemon.poll() is not None:
                break
            time.sleep(0.05)
        assert Path(cli("status")["system_proxy"]["path"]).is_relative_to(root)
        for core in ("mihomo", "sing-box"):
            with listener() as probe:
                port = probe.getsockname()[1]
            if core == "mihomo":
                config = {"mixed-port": port, "allow-lan": False, "mode": "rule",
                          "proxy-groups": [{"name": "test", "type": "select",
                                            "proxies": ["DIRECT", "REJECT"]}],
                          "rules": ["MATCH,test"]}
                path = root / "test.yaml"
            else:
                config = {"inbounds": [{"type": "mixed", "listen": "127.0.0.1",
                                        "listen_port": port}],
                          "outbounds": [{"type": "selector", "tag": "test",
                                         "outbounds": ["direct"]},
                                        {"type": "direct", "tag": "direct"}]}
                path = root / "test.json"
            path.write_text(json.dumps(config))
            cli("profile", "import", "--name", core, "--core", core, "--file", path)
            cli("core", "start", core)
            override = root / "override.json"
            override.write_text('{"mode":"direct"}' if core == "mihomo" else '{"log":{"level":"warn"}}')
            cli("profile", "override", core, override)
            assert cli("status")["active"]["pending"]
            cli("core", "reload")
            assert not cli("status")["active"].get("pending")
            cli("profile", "override", core, "--clear")
            cli("core", "reload")
            cli("tun", "check")
            cli("tun", "check", "--route", "192.0.2.1")
            cli("dashboard")
            with listener() as dest, socket.create_connection(("127.0.0.1", port), 5) as client:
                addr = "127.0.0.1:%d" % dest.getsockname()[1]
                client.sendall(f"CONNECT {addr} HTTP/1.1\r\nHost: {addr}\r\n\r\n".encode())
                with dest.accept()[0] as peer:
                    assert b"200" in client.recv(4096)
                    peer.sendall(b"ok")
                    assert client.recv(2) == b"ok"
                    data = cli("dashboard")["dashboard"]
                    assert not data.get("connections_error")
                    rows = data["connections"]["connections"]
                    assert rows and rows[0]["destination_port"] == dest.getsockname()[1]
                    cli("proxy", "groups")
                    cli("doctor")
                    cli("logs")
                    cli("traffic", "history")
                    if core == "mihomo":
                        cli("rules", "list")
                    cli("proxy", "mode")
                    cli("traffic")
                    cli("requests")
                    cli("requests", "close", rows[0]["id"])
            cli("core", "stop")
            print(core, "OK")
        check_subscription(cli)
    finally:
        daemon.terminate()
        daemon.wait(timeout=20)
    backup = root / "private.zip"
    restored = root / "restored"
    cli("backup", "create", backup)
    cli("backup", "verify", backup)
    cli("backup", "restore", backup, restored)
    assert len(list(restored.glob("profiles/*/meta.json"))) == 3
    assert not (restored / "run").exists()
    print("Offline data migration OK")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--bin", type=Path, default=Path("bin"))
    parser.add_argument("--cores", type=Path, default=Path("../cores"))
    args = parser.parse_args()
    with tempfile.TemporaryDirectory() as tmp:
        shutil.copytree(args.cores, Path(tmp) / "cores")
        run(Path(tmp), args.bin.resolve())
