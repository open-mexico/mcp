#!/usr/bin/env python3
"""Deterministic local smoke test for mcp-mexico (stdio + Streamable HTTP).

Uses only the Python 3 standard library and an ephemeral local CKAN mock so it
runs offline without touching live endpoints.
"""

from __future__ import annotations

import argparse
import http.server
import json
import os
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
    "listar_organizaciones",
    "obtener_conjunto_datos",
    "previsualizar_recurso",
    "consultar_datos",
    "resumir_recurso",
}

SMOKE_SCRUBBED_ENV_KEYS = {
    "PORT",
    "MCP_TRANSPORT",
    "MCP_HOST",
    "MCP_PUBLIC_URL",
    "MCP_FORMAT",
    "MCP_PORTALS",
    "MCP_LOG_LEVEL",
    "MCP_LOG_FORMAT",
    "MCP_QUERY_LOG_FILE",
    "MCP_UPSTREAM_LOG_FILE",
    "DATAMX_BASE_URL",
    "INEGI_TOKEN",
    "INEGI_DENUE_TOKEN",
    "INEGI_DENUE_BASE_URL",
    "INEGI_INDICADORES_TOKEN",
    "INEGI_INDICADORES_BASE_URL",
    "INEGI_SAKBE_TOKEN",
    "INEGI_SAKBE_BASE_URL",
    "BANXICO_SIE_TOKEN",
    "BANXICO_SIE_BASE_URL",
    "SENTRY_DSN",
    "SENTRY_ENVIRONMENT",
    "SENTRY_TRACES_SAMPLE_RATE",
}


def clean_smoke_env() -> dict[str, str]:
    """Return an isolated environment so ambient shell tokens/config do not alter offline smoke checks."""
    return {k: v for k, v in os.environ.items() if k not in SMOKE_SCRUBBED_ENV_KEYS}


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
        assert tool.get("outputSchema"), f"{context}: tool {name} missing outputSchema"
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
        {"jsonrpc": "2.0", "id": 4, "method": "resources/list"},
        {"jsonrpc": "2.0", "id": 5, "method": "prompts/list"},
    ]
    payload = "\n".join(json.dumps(r) for r in reqs) + "\n"
    proc = subprocess.Popen(
        [binary, "--transport=stdio", f"--datamx-url={mock_url}"],
        stdin=subprocess.PIPE,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
        env=clean_smoke_env(),
    )
    out, err = proc.communicate(input=payload, timeout=10)
    assert proc.returncode == 0, f"stdio exited {proc.returncode}; stderr={err}"

    lines = [line for line in out.splitlines() if line.strip()]
    assert len(lines) == 5, f"stdio expected 5 JSON-RPC lines, got {len(lines)}: {out!r}"
    frames = [json.loads(line) for line in lines]
    by_id = {f["id"]: f for f in frames}
    assert set(by_id) == {1, 2, 3, 4, 5}, f"unexpected stdio IDs: {frames}"

    server_info = by_id[1]["result"].get("serverInfo", {})
    assert server_info.get("websiteUrl") == "https://mcp.open-mexico.com", (
        f"unexpected stdio serverInfo.websiteUrl: {server_info}"
    )
    caps = by_id[1]["result"].get("capabilities", {})
    assert "logging" not in caps, f"deprecated logging capability present: {caps}"
    tools_cap = caps.get("tools", {})
    assert not tools_cap.get("listChanged"), f"unexpected tools.listChanged=true: {caps}"
    for cap_name in ("resources", "prompts", "completions"):
        assert cap_name in caps, f"missing capability {cap_name}: {caps}"

    assert_tools_payload(by_id[2]["result"]["tools"], "stdio")
    list_text = by_id[3]["result"]["content"][0]["text"]
    assert "total: 28" in list_text, f"stdio listar_portales expected 28 portals, got: {list_text!r}"
    for expected_portal in ("datos_gob_mx,", "sedatu,", "sieg_cdmx,", "monterrey_ide,", "ciga_unam,", "gema,", "datamexico,", "sei_puebla,", "sped_puebla,"):
        assert expected_portal in list_text, f"stdio listar_portales missing {expected_portal}: {list_text!r}"
    list_sc = by_id[3]["result"].get("structuredContent") or {}
    assert list_sc.get("total") == 28, f"stdio listar_portales missing structuredContent.total=28: {list_sc!r}"
    resources = by_id[4]["result"].get("resources") or []
    assert any(r.get("uri") == "mexico://portales" for r in resources), f"stdio missing mexico://portales: {resources}"
    prompts = by_id[5]["result"].get("prompts") or []
    assert len(prompts) >= 3, f"stdio expected >=3 prompts: {prompts}"
    assert any(p.get("name") == "consultar_datos_cuantitativos" for p in prompts), (
        f"stdio missing consultar_datos_cuantitativos: {prompts}"
    )
    print(f"stdio smoke OK: 5 JSON-RPC frames, {len(EXPECTED_TOOLS)} tools (outputSchema + structuredContent), resources, prompts verified; stderr bytes={len(err)}")


def http_request_raw(
    url: str,
    method: str = "GET",
    data: dict[str, object] | None = None,
    headers: dict[str, str] | None = None,
) -> tuple[int, dict[str, str], bytes]:
    body = json.dumps(data).encode("utf-8") if data is not None else None
    req = urllib.request.Request(url, data=body, method=method, headers=headers or {})
    try:
        with urllib.request.urlopen(req, timeout=5) as resp:
            return resp.status, {k.lower(): v for k, v in resp.headers.items()}, resp.read()
    except urllib.error.HTTPError as exc:
        return exc.code, {k.lower(): v for k, v in exc.headers.items()}, exc.read()


def http_request(
    url: str,
    method: str = "GET",
    data: dict[str, object] | None = None,
    headers: dict[str, str] | None = None,
) -> tuple[int, dict[str, str], str]:
    status, resp_headers, raw = http_request_raw(url, method=method, data=data, headers=headers)
    return status, resp_headers, raw.decode("utf-8")


def check_http(binary: str, mock_url: str) -> None:
    port = reserve_free_port()
    base = f"http://127.0.0.1:{port}"
    smoke_env = clean_smoke_env()
    proc = subprocess.Popen(
        [binary, "--transport=http", "--host=127.0.0.1", f"--port={port}", f"--datamx-url={mock_url}"],
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
        env=smoke_env,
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

        # Verify root landing page (SEO/AEO/WebMCP/author) and companion discovery assets.
        status, headers, body = http_request(f"{base}/")
        assert status == 200, f"GET / failed: {status}"
        assert "text/html" in headers.get("content-type", ""), f"GET / bad content-type: {headers}"
        assert "unsafe-inline" not in headers.get("content-security-policy", ""), f"GET / CSP allows unsafe-inline: {headers}"
        for needle in (
            "Arturo Ortega",
            "@macarthuror",
            "Open México",
            'toolname="buscar_conjuntos_datos"',
            "listar_organizaciones",
            "consultar_datos",
            "resumir_recurso",
            "application/ld+json",
            'property="og:image"',
            'name="twitter:card" content="summary_large_image"',
            "/gtm-init.js?v=",
            "https://www.googletagmanager.com/gtm.js?id=GTM-TX6GVNBJ",
        ):
            assert needle in body, f"GET / missing {needle!r}"

        for asset_path, expected_ct in (
            ("/llms.txt", "text/markdown"),
            ("/robots.txt", "text/plain"),
            ("/sitemap.xml", "application/xml"),
            ("/styles.css", "text/css"),
            ("/theme.js", "text/javascript"),
            ("/gtm-init.js", "text/javascript"),
            ("/app.js", "text/javascript"),
            ("/favicon.svg", "image/svg+xml"),
            ("/logo.png", "image/png"),
            ("/og-image.jpeg", "image/jpeg"),
        ):
            a_status, a_headers, a_body = http_request_raw(f"{base}{asset_path}")
            assert a_status == 200 and len(a_body) > 0, f"GET {asset_path} failed: {a_status}"
            assert expected_ct in a_headers.get("content-type", ""), f"GET {asset_path} unexpected ct: {a_headers}"

        m_status, _, _ = http_request(f"{base}/metrics")
        assert m_status == 404, f"GET /metrics expected 404, got {m_status}"

        hc_proc = subprocess.run(
            [binary, "--healthcheck", "--host=127.0.0.1", f"--port={port}"],
            capture_output=True,
            text=True,
            timeout=5,
            check=False,
            env=smoke_env,
        )
        assert hc_proc.returncode == 0, f"--healthcheck failed ({hc_proc.returncode}): {hc_proc.stderr}"
        assert hc_proc.stdout == "", f"--healthcheck polluted stdout: {hc_proc.stdout!r}"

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
        init_server_info = init_frame["result"].get("serverInfo", {})
        assert init_server_info.get("websiteUrl") == "https://mcp.open-mexico.com", (
            f"unexpected http serverInfo.websiteUrl: {init_server_info}"
        )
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

        # Verify 2026-07-28 sessionless server/discover + direct tools/call (SEP-2567 / SEP-2577).
        v2026_disc_headers = dict(mcp_headers)
        v2026_disc_headers["MCP-Protocol-Version"] = "2026-07-28"
        v2026_disc_headers["Mcp-Method"] = "server/discover"
        status, headers, body = http_request(
            f"{base}/mcp",
            method="POST",
            data={
                "jsonrpc": "2.0",
                "id": 10,
                "method": "server/discover",
                "params": {
                    "_meta": {
                        "io.modelcontextprotocol/protocolVersion": "2026-07-28",
                        "io.modelcontextprotocol/clientCapabilities": {},
                    }
                },
            },
            headers=v2026_disc_headers,
        )
        assert status == 200, f"server/discover failed: {status} {body}"
        disc_frame = parse_mcp_body(body, headers.get("content-type", ""))
        disc_result = disc_frame["result"]
        assert disc_result.get("ttlMs") == 300_000, f"unexpected ttlMs: {disc_result}"
        assert disc_result.get("cacheScope") == "public", f"unexpected cacheScope: {disc_result}"
        assert "2026-07-28" in disc_result.get("supportedVersions", []), f"missing 2026-07-28: {disc_result}"
        assert "logging" not in disc_result.get("capabilities", {}), f"logging present in discover: {disc_result}"

        v2026_call_headers = dict(mcp_headers)
        v2026_call_headers["MCP-Protocol-Version"] = "2026-07-28"
        v2026_call_headers["Mcp-Method"] = "tools/call"
        v2026_call_headers["Mcp-Name"] = "buscar_conjuntos_datos"
        status, headers, body = http_request(
            f"{base}/mcp",
            method="POST",
            data={
                "jsonrpc": "2.0",
                "id": 11,
                "method": "tools/call",
                "params": {
                    "_meta": {
                        "io.modelcontextprotocol/protocolVersion": "2026-07-28",
                        "io.modelcontextprotocol/clientCapabilities": {},
                    },
                    "name": "buscar_conjuntos_datos",
                    "arguments": {"consulta": "aire", "portal": "datamx"},
                },
            },
            headers=v2026_call_headers,
        )
        assert status == 200, f"2026-07-28 sessionless tools/call failed: {status} {body}"
        assert "calidad-aire" in body, f"expected calidad-aire in 2026-07-28 tools/call: {body}"
        call_frame = parse_mcp_body(body, headers.get("content-type", ""))
        assert call_frame["result"].get("structuredContent", {}).get("total") == 1, f"missing structuredContent on 2026-07-28 tools/call: {call_frame}"

        v2026_res_headers = dict(mcp_headers)
        v2026_res_headers["MCP-Protocol-Version"] = "2026-07-28"
        v2026_res_headers["Mcp-Method"] = "resources/list"
        status, headers, body = http_request(
            f"{base}/mcp",
            method="POST",
            data={
                "jsonrpc": "2.0",
                "id": 12,
                "method": "resources/list",
                "params": {
                    "_meta": {
                        "io.modelcontextprotocol/protocolVersion": "2026-07-28",
                        "io.modelcontextprotocol/clientCapabilities": {},
                    }
                },
            },
            headers=v2026_res_headers,
        )
        assert status == 200 and "mexico://portales" in body, f"2026-07-28 resources/list failed: {status} {body}"

        v2026_prompt_headers = dict(mcp_headers)
        v2026_prompt_headers["MCP-Protocol-Version"] = "2026-07-28"
        v2026_prompt_headers["Mcp-Method"] = "prompts/list"
        status, headers, body = http_request(
            f"{base}/mcp",
            method="POST",
            data={
                "jsonrpc": "2.0",
                "id": 13,
                "method": "prompts/list",
                "params": {
                    "_meta": {
                        "io.modelcontextprotocol/protocolVersion": "2026-07-28",
                        "io.modelcontextprotocol/clientCapabilities": {},
                    }
                },
            },
            headers=v2026_prompt_headers,
        )
        assert status == 200 and "explorar_tema_datos_abiertos" in body, f"2026-07-28 prompts/list failed: {status} {body}"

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
        print(f"http smoke OK: /healthz, --healthcheck, /readyz, /mcp (2025-11-25 + 2026-07-28), Origin 403, SIGTERM clean on {base}")
    finally:
        if proc.poll() is None:
            proc.kill()
            proc.wait(timeout=5)


def serve_mock(binary: str, mock_url: str, host: str, port: int) -> int:
    print(f"Starting offline mock dev environment on http://{host}:{port} ...")
    print(f"  Mock CKAN    : {mock_url}")
    print(f"  MCP endpoint : http://{host}:{port}/mcp")
    print(f"  Liveness     : http://{host}:{port}/healthz")
    print(f"  Readiness    : http://{host}:{port}/readyz")
    print("  Press Ctrl+C to stop.")
    print("")
    print(f"  curl -s -X POST http://{host}:{port}/mcp -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' -H 'MCP-Protocol-Version: 2026-07-28' -H 'Mcp-Method: server/discover' -d '{{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"server/discover\",\"params\":{{\"_meta\":{{\"io.modelcontextprotocol/protocolVersion\":\"2026-07-28\",\"io.modelcontextprotocol/clientCapabilities\":{{}}}}}}}}'")
    print(f"  curl -s -X POST http://{host}:{port}/mcp -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' -H 'MCP-Protocol-Version: 2026-07-28' -H 'Mcp-Method: tools/call' -H 'Mcp-Name: buscar_conjuntos_datos' -d '{{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"tools/call\",\"params\":{{\"_meta\":{{\"io.modelcontextprotocol/protocolVersion\":\"2026-07-28\",\"io.modelcontextprotocol/clientCapabilities\":{{}}}},\"name\":\"buscar_conjuntos_datos\",\"arguments\":{{\"consulta\":\"aire\"}}}}}}'")
    print("", flush=True)

    proc = subprocess.Popen(
        [
            binary,
            "--transport=http",
            f"--host={host}",
            f"--port={port}",
            "--portals=datamx",
            f"--datamx-url={mock_url}",
            "--log-level=debug",
            "--cors-allowed-origins=http://localhost:6274,http://127.0.0.1:6274",
        ],
        env=clean_smoke_env(),
    )

    def _forward_signal(signum: int, _frame: object) -> None:
        if proc.poll() is None:
            proc.send_signal(signum)

    signal.signal(signal.SIGINT, _forward_signal)
    signal.signal(signal.SIGTERM, _forward_signal)
    try:
        return proc.wait()
    finally:
        if proc.poll() is None:
            proc.terminate()
            proc.wait(timeout=5)


def main() -> int:
    parser = argparse.ArgumentParser(description="Offline smoke test and mock dev server for mcp-mexico.")
    parser.add_argument("binary_pos", nargs="?", help="Path to mcp-mexico binary")
    parser.add_argument("--binary", default="./bin/mcp-mexico", help="Path to mcp-mexico binary")
    parser.add_argument("--serve", action="store_true", help="Run offline mock CKAN + mcp-mexico until interrupted")
    parser.add_argument("--host", default="127.0.0.1", help="Host to bind in --serve mode")
    parser.add_argument("--port", type=int, default=8080, help="Port to bind in --serve mode")
    args = parser.parse_args()
    binary = args.binary_pos or args.binary

    mock = http.server.ThreadingHTTPServer(("127.0.0.1", 0), MockCKANHandler)
    mock_port = mock.server_address[1]
    thread = threading.Thread(target=mock.serve_forever, daemon=True)
    thread.start()
    try:
        mock_url = f"http://127.0.0.1:{mock_port}"
        if args.serve:
            return serve_mock(binary, mock_url, args.host, args.port)
        check_stdio(binary, mock_url)
        check_http(binary, mock_url)
    finally:
        mock.shutdown()
        mock.server_close()
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
