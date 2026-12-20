#!/usr/bin/env python3
"""Deterministic local smoke test for mcp-mexico (stdio + Streamable HTTP).

Uses only the Python 3 standard library and an ephemeral local CKAN mock so it
runs offline without touching live endpoints.
"""

from __future__ import annotations

import http.server
import json
import signal
import socket
import subprocess
import sys
import threading
import time
import urllib.error
import urllib.request

EXPECTED_TOOLS = {
    "listar_portales",
    "buscar_conjuntos_datos",
    "obtener_conjunto_datos",
    "previsualizar_recurso",
}


class MockCKANHandler(http.server.BaseHTTPRequestHandler):
    def do_GET(self) -> None:  # noqa: N802
        if self.path.startswith("/api/3/action/status_show"):
            body = json.dumps({"success": True, "result": {"ckan_version": "2.10"}})
            self._send_json(200, body)
        elif self.path.startswith("/api/3/action/package_search"):
            body = json.dumps(
                {
                    "success": True,
                    "result": {
                        "count": 1,
                        "results": [
                            {
                                "id": "ds-smoke",
                                "name": "calidad-aire",
                                "title": "Calidad del aire",
                                "notes": "Datos de prueba.",
                                "metadata_modified": "2026-06-01T00:00:00",
                                "organization": {"name": "sedema", "title": "SEDEMA"},
                                "tags": [{"name": "ambiente"}],
                                "resources": [],
                            }
                        ],
                    },
                }
            )
            self._send_json(200, body)
        else:
            self._send_json(404, json.dumps({"success": False, "error": "not found"}))

    def _send_json(self, code: int, body: str) -> None:
        encoded = body.encode("utf-8")
        self.send_response(code)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(encoded)))
        self.end_headers()
        self.wfile.write(encoded)

    def log_message(self, format: str, *args: object) -> None:
        return


def reserve_free_port() -> int:
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as s:
        s.bind(("127.0.0.1", 0))
        return int(s.getsockname()[1])


def assert_tools_payload(tools: list[dict[str, object]], context: str) -> None:
    by_name = {str(t["name"]): t for t in tools}
    missing = EXPECTED_TOOLS - set(by_name)
    assert not missing, f"{context}: missing tools: {sorted(missing)}"
    for name in sorted(EXPECTED_TOOLS):
        tool = by_name[name]
        assert tool.get("title"), f"{context}: tool {name} missing title"
        ann = tool.get("annotations") or {}
        assert ann.get("readOnlyHint") is True, f"{context}: tool {name} readOnlyHint != True"
        assert ann.get("idempotentHint") is True, f"{context}: tool {name} idempotentHint != True"
        assert ann.get("destructiveHint") is False, f"{context}: tool {name} destructiveHint != False"
        expected_open_world = name != "listar_portales"
        assert ann.get("openWorldHint") is expected_open_world, (
            f"{context}: tool {name} openWorldHint != {expected_open_world}"
        )


def parse_mcp_body(raw: str, content_type: str) -> dict[str, object]:
    if "text/event-stream" in content_type:
        for line in raw.splitlines():
            if line.startswith("data:"):
                return json.loads(line[5:].strip())
        raise AssertionError(f"no SSE data line found in: {raw!r}")
    return json.loads(raw)


def check_stdio(binary: str, mock_url: str) -> None:
    reqs = [
        {
            "jsonrpc": "2.0",
            "id": 1,
            "method": "initialize",
            "params": {
                "protocolVersion": "2025-11-25",
                "capabilities": {},
                "clientInfo": {"name": "smoke", "version": "1.0.0"},
            },
        },
        {"jsonrpc": "2.0", "method": "notifications/initialized"},
        {"jsonrpc": "2.0", "id": 2, "method": "tools/list"},
        {
            "jsonrpc": "2.0",
            "id": 3,
            "method": "tools/call",
            "params": {"name": "listar_portales", "arguments": {}},
        },
    ]
    payload = "\n".join(json.dumps(r) for r in reqs) + "\n"
    proc = subprocess.Popen(
        [binary, "--transport=stdio", f"--datamx-url={mock_url}"],
        stdin=subprocess.PIPE,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
    )
    out, err = proc.communicate(input=payload, timeout=10)
    assert proc.returncode == 0, f"stdio exited {proc.returncode}; stderr={err}"

    lines = [line for line in out.splitlines() if line.strip()]
    assert len(lines) == 3, f"stdio expected 3 JSON-RPC lines, got {len(lines)}: {out!r}"
    frames = [json.loads(line) for line in lines]
    by_id = {f["id"]: f for f in frames}
    assert set(by_id) == {1, 2, 3}, f"unexpected stdio IDs: {frames}"

    caps = by_id[1]["result"].get("capabilities", {})
    assert "logging" not in caps, f"deprecated logging capability present: {caps}"
    tools_cap = caps.get("tools", {})
    assert not tools_cap.get("listChanged"), f"unexpected tools.listChanged=true: {caps}"

    assert_tools_payload(by_id[2]["result"]["tools"], "stdio")
    list_text = by_id[3]["result"]["content"][0]["text"]
    assert "total: 15" in list_text, f"stdio listar_portales expected 15 portals, got: {list_text!r}"
    print(f"stdio smoke OK: 3 JSON-RPC frames, {len(EXPECTED_TOOLS)} tools + listar_portales (15) verified; stderr bytes={len(err)}")


def http_request(
    url: str,
    method: str = "GET",
    data: dict[str, object] | None = None,
    headers: dict[str, str] | None = None,
) -> tuple[int, dict[str, str], str]:
    body = json.dumps(data).encode("utf-8") if data is not None else None
    req = urllib.request.Request(url, data=body, method=method, headers=headers or {})
    try:
        with urllib.request.urlopen(req, timeout=5) as resp:
            return resp.status, {k.lower(): v for k, v in resp.headers.items()}, resp.read().decode("utf-8")
    except urllib.error.HTTPError as exc:
        return exc.code, {k.lower(): v for k, v in exc.headers.items()}, exc.read().decode("utf-8")


def check_http(binary: str, mock_url: str) -> None:
    port = reserve_free_port()
    base = f"http://127.0.0.1:{port}"
    proc = subprocess.Popen(
        [binary, "--transport=http", "--host=127.0.0.1", f"--port={port}", f"--datamx-url={mock_url}"],
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
    )
    try:
        ready = False
        for _ in range(40):
            if proc.poll() is not None:
                _, err = proc.communicate(timeout=2)
                raise AssertionError(f"http server exited early ({proc.returncode}): {err}")
            try:
                status, headers, _ = http_request(f"{base}/healthz")
                if status == 200:
                    assert headers.get("x-content-type-options") == "nosniff", f"missing nosniff: {headers}"
                    assert "default-src 'none'" in headers.get("content-security-policy", ""), f"missing CSP: {headers}"
                    ready = True
                    break
            except OSError:
                time.sleep(0.05)
        assert ready, f"http server did not become ready on {base}"

        status, _, body = http_request(f"{base}/readyz")
        assert status == 200 and '"ready"' in body, f"/readyz failed: {status} {body}"

        mcp_headers = {
            "Content-Type": "application/json",
            "Accept": "application/json, text/event-stream",
            "MCP-Protocol-Version": "2025-11-25",
        }
        status, headers, body = http_request(
            f"{base}/mcp",
            method="POST",
            data={
                "jsonrpc": "2.0",
                "id": 1,
                "method": "initialize",
                "params": {
                    "protocolVersion": "2025-11-25",
                    "capabilities": {},
                    "clientInfo": {"name": "smoke-http", "version": "1.0.0"},
                },
            },
            headers=mcp_headers,
        )
        assert status == 200, f"HTTP initialize failed: {status} {body}"
        init_frame = parse_mcp_body(body, headers.get("content-type", ""))
        assert "logging" not in init_frame["result"].get("capabilities", {}), f"logging present: {init_frame}"

        status, headers, body = http_request(
            f"{base}/mcp",
            method="POST",
            data={"jsonrpc": "2.0", "id": 2, "method": "tools/list"},
            headers=mcp_headers,
        )
        assert status == 200, f"HTTP tools/list failed: {status} {body}"
        tools_frame = parse_mcp_body(body, headers.get("content-type", ""))
        assert_tools_payload(tools_frame["result"]["tools"], "http")

        evil_headers = dict(mcp_headers)
        evil_headers["Origin"] = "https://evil.example"
        status, _, body = http_request(
            f"{base}/mcp",
            method="POST",
            data={"jsonrpc": "2.0", "id": 3, "method": "tools/list"},
            headers=evil_headers,
        )
        assert status == 403, f"expected 403 for disallowed Origin, got {status}: {body}"

        proc.send_signal(signal.SIGTERM)
        rc = proc.wait(timeout=5)
        assert rc == 0, f"http server did not shut down cleanly on SIGTERM (exit {rc})"
        print(f"http smoke OK: /healthz, /readyz, /mcp, Origin 403, SIGTERM clean on {base}")
    finally:
        if proc.poll() is None:
            proc.kill()
            proc.wait(timeout=5)


def main() -> int:
    binary = sys.argv[1] if len(sys.argv) > 1 else "./bin/mcp-mexico"
    mock = http.server.ThreadingHTTPServer(("127.0.0.1", 0), MockCKANHandler)
    mock_port = mock.server_address[1]
    thread = threading.Thread(target=mock.serve_forever, daemon=True)
    thread.start()
    try:
        mock_url = f"http://127.0.0.1:{mock_port}"
        check_stdio(binary, mock_url)
        check_http(binary, mock_url)
    finally:
        mock.shutdown()
        mock.server_close()
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
