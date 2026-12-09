#!/usr/bin/env python3
"""Check the shipping executable outside the checkout; standard library only."""
import hashlib
import json
import pathlib
import re
import selectors
import shutil
import signal
import subprocess
import sys
import tempfile
import time
import urllib.request


ROOT = pathlib.Path(__file__).resolve().parent.parent
# Independent expectations: do not derive this list from the embed declaration.
ASSETS = [
    "index.html", "app.js", "snapshot.js", "graph.js", "layout-worker.js", "style.css",
    "graph.css", "vendor/dagre-1.1.8.min.js", "vendor/dagre-LICENSE",
    "vendor/graphlib-LICENSE", "vendor/README.md",
]


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


def request(url, data=None):
    headers = {"Content-Type": "application/json"} if data else {}
    body = json.dumps(data).encode() if data else None
    req = urllib.request.Request(url, data=body, headers=headers)
    # Local validation must not be routed through a machine's HTTP proxy.
    with urllib.request.build_opener(urllib.request.ProxyHandler({})).open(req, timeout=10) as response:
        require(response.status == 200, f"HTTP status for {url}: {response.status}")
        return response.read(), response.headers.get_content_type()


def start(binary, cwd, port):
    process = subprocess.Popen(
        [str(binary), "serve", "--fixture", "reference", "--port", str(port), "--no-open"],
        cwd=cwd, stdout=subprocess.PIPE, stderr=subprocess.STDOUT,
    )
    output = bytearray()
    try:
        with selectors.DefaultSelector() as ready:
            ready.register(process.stdout, selectors.EVENT_READ)
            deadline = time.monotonic() + 10
            while time.monotonic() < deadline:
                for key, _ in ready.select(timeout=0.1):
                    chunk = key.fileobj.read1(4096)
                    require(chunk, f"Startup exited: {output.decode(errors='replace')}")
                    output.extend(chunk)
                    match = re.search(rb"http://127\.0\.0\.1:([0-9]+)\n", output)
                    if match:
                        return process, match[0].decode().strip(), int(match[1])
        raise RuntimeError(f"Startup timed out: {output.decode(errors='replace')}")
    except BaseException:
        process.kill()
        process.communicate(timeout=5)
        raise


def stop(process, sig):
    process.send_signal(sig)
    try:
        output, _ = process.communicate(timeout=8)
        require(process.returncode == 0, f"Shutdown failed: {output.decode(errors='replace')}")
    finally:
        if process.poll() is None:
            process.kill()
            process.communicate(timeout=5)


def main():
    require(len(sys.argv) == 2, "Usage: python3 scripts/verify-package.py PATH_TO_LDM")
    original = pathlib.Path(sys.argv[1]).resolve(strict=True)
    with tempfile.TemporaryDirectory(prefix="ldm-package-") as temporary:
        cwd = pathlib.Path(temporary).resolve()
        require(not cwd.is_relative_to(ROOT), "TMPDIR must be outside the source checkout")
        binary = cwd / "ldm"
        shutil.copy2(original, binary)
        process, url, port = start(binary, cwd, 0)
        try:
            for asset in ASSETS:
                body, content_type = request(url + "/" + asset)
                require(body == (ROOT / "web" / asset).read_bytes(), f"Embedded bytes differ: {asset}")
                if asset.endswith(".js"):
                    require(content_type in ("text/javascript", "application/javascript"), f"Bad JS MIME: {asset}")
                elif asset.endswith(".css"):
                    require(content_type == "text/css", f"Bad CSS MIME: {asset}")
            index, content_type = request(url + "/")
            require(index == (ROOT / "web/index.html").read_bytes() and content_type == "text/html", "Root page mismatch")
            demo = json.loads(request(url + "/api/v1/demo")[0])
            selection = demo["cases"][0]["selection"]
            snapshot = json.loads(request(url + "/api/v1/map", {"selection": selection})[0])
            expected = json.loads((ROOT / "internal/fixtures/data/reference.json").read_text())["cases"][0]["expected"]
            for field in ("nodes", "edges", "selection", "counts", "cycles", "longestChain"):
                require(snapshot[field] == expected[field], f"Packaged fixture differs: {field}")
        finally:
            stop(process, signal.SIGTERM)
        # Port reuse proves shutdown released the listener; SIGINT covers Ctrl-C.
        process, restarted_url, _ = start(binary, cwd, port)
        try:
            require(restarted_url == url, "Restart did not reuse the chosen port")
            request(restarted_url + "/")
        finally:
            stop(process, signal.SIGINT)
        require(sorted(p.name for p in cwd.iterdir()) == ["ldm"], "Unexpected runtime files")
    print(f"PASS: {len(ASSETS)} embedded assets, root page, fixture map, SIGTERM/SIGINT and port reuse outside checkout")
    print(f"Binary SHA-256: {hashlib.sha256(original.read_bytes()).hexdigest()}")


if __name__ == "__main__":
    main()
