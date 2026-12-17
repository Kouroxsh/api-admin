"""Start the compiled server on loopback with a disposable DB, then test over HTTP."""
import json
import os
import secrets
import socket
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request
from pathlib import Path


def main():
    binary = str(Path(sys.argv[1] if len(sys.argv) > 1 else "api-admin-demo").resolve())
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        port = sock.getsockname()[1]
    base = f"http://127.0.0.1:{port}"
    key, password = secrets.token_urlsafe(24), secrets.token_urlsafe(24)

    def req(path, method="GET", body=None, auth=True):
        headers = {"X-API-Key": key} if auth else {}
        if body is not None:
            headers["Content-Type"] = "application/json"
        request = urllib.request.Request(
            base + path, data=json.dumps(body).encode() if body is not None else None,
            headers=headers, method=method,
        )
        with urllib.request.urlopen(request, timeout=5) as response:
            return response.status, json.load(response)

    with tempfile.TemporaryDirectory() as tmp:
        env = dict(os.environ, API_KEY=key, ADMIN_PASSWORD=password,
                   ADDR=f"127.0.0.1:{port}", DB_PATH=str(Path(tmp) / "smoke.db"))
        proc = subprocess.Popen([binary], env=env, stdout=subprocess.DEVNULL,
                                stderr=subprocess.DEVNULL)
        try:
            for _ in range(60):
                if proc.poll() is not None:
                    raise RuntimeError("Server exited during startup")
                try:
                    assert req("/healthz", auth=False)[0] == 200
                    break
                except (OSError, urllib.error.URLError):
                    time.sleep(0.1)
            else:
                raise RuntimeError("Server unavailable")
            try:
                req("/api/products", auth=False)
            except urllib.error.HTTPError as error:
                assert error.code == 401
            else:
                raise AssertionError("Missing API key accepted")
            code, product = req("/api/products", "POST", {
                "sku": "SMOKE-01", "name": "Integration test", "price": 123000, "stock": 9,
            })
            assert code == 201
            pid = product["data"]["id"]
            code, order = req("/api/orders", "POST", {"product_id": pid, "qty": 2})
            assert code == 201 and order["data"]["total"] == 246000
            oid = order["data"]["id"]
            assert req(f"/api/products/{pid}")[1]["data"]["stock"] == 7
            assert req(f"/api/orders/{oid}/status", "POST", {"status": "cancelled"})[1]["data"]["status"] == "cancelled"
            assert req(f"/api/products/{pid}")[1]["data"]["stock"] == 9
            print("PASS: health, unauthorized access, create product/order, order total, stock decrease and restoration.")
        finally:
            proc.terminate()
            proc.wait(timeout=10)


if __name__ == "__main__":
    main()
