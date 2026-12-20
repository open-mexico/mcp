# Security Policy

## Supported Versions

| Version | Supported |
| :--- | :--- |
| `main` (unreleased / latest) | Yes |

## Reporting a Vulnerability

Please **do not** open a public GitHub issue for security vulnerabilities.

Instead, report vulnerabilities privately through **GitHub Security Advisories** on this repository (Security → Advisories → Report a vulnerability).

When reporting, please include:
- A clear description of the vulnerability and potential impact.
- Minimal reproduction steps (request payload, CLI flags, or test case).
- Any suggested remediation if known.

We aim to acknowledge reports within **72 hours** and provide a status update or fix plan within **7 business days**.

## Security Architecture & Guarantees

`mcp-mexico` is built with defense-in-depth for exposing open-data APIs to LLMs and agents:

- **Strict `stdio` isolation:** `os.Stdout` carries only MCP JSON-RPC frames; all logs go to `os.Stderr`.
- **Streamable HTTP Origin/CSRF protection:** Disallowed `Origin` headers and cross-site `Sec-Fetch-Site` requests are rejected with `403 Forbidden`.
- **No public debug/metrics endpoints:** `/metrics` and `/debug/pprof/` are intentionally not exposed. Observability uses opt-in Sentry (`SENTRY_DSN`) with PII disabled, query strings redacted, and tracing quota protection.
- **SSRF defense:** Preview downloads reject `userinfo`, restrict ports to `80`/`443`, cap redirects at 3 hops, disable proxies, validate every resolved IP against non-public IPv4/IPv6 ranges, and cap response bodies at `256 KiB`.
- **Indirect prompt-injection defense:** Tool instructions treat external data as untrusted; text is stripped of control characters, BiDi overrides, zero-width invisibles, and Unicode Tags (`U+E0000–U+E007F`).
- **No built-in HTTP authentication:** Deploy behind a reverse proxy (Caddy, Nginx, Traefik, Cloudflare) with TLS and access control when exposing `/mcp` to untrusted networks.
