# `mcp-mexico`

Servidor **MCP (Model Context Protocol)** open-source escrito en Go para consultar y exponer datos abiertos de México hacia LLMs y agentes de IA (Claude Desktop, Cursor, VS Code y clientes HTTP remotos).

En esta **Fase 1** se conecta a la API pública CKAN v3 de [`https://datamx.io`](https://datamx.io) (y cualquier otra instancia compatible con CKAN mediante `--datamx-url`), manteniendo dependencias externas al mínimo usando el SDK oficial [`github.com/modelcontextprotocol/go-sdk`](https://github.com/modelcontextprotocol/go-sdk) y observabilidad opcional con [`github.com/getsentry/sentry-go`](https://github.com/getsentry/sentry-go).

## Características

- **Transporte dual:** `stdio` (por defecto para uso local, con drenado de respuestas en vuelo ante cierre inmediato de `stdin` y `MaxLineLength` acotado) y **Streamable HTTP stateless** en `/mcp` + `/healthz` (liveness) + `/readyz` (readiness con caché y deduplicación de 5 s).
- **Observabilidad segura con Sentry (sin `/metrics` ni `/debug/pprof/`):** los endpoints internos de profiling/métricas se eliminaron para evitar exposición de memoria y ataques de cardinalidad. Cuando se configura `SENTRY_DSN` / `--sentry-dsn`, el servidor reporta panics, errores internos/upstream (`5xx`, timeout, JSON inválido, body > 10 MiB, errores de red) y **Performance Tracing** por llamada MCP y petición HTTP, sin PII y sin consumir cuota en errores de validación del cliente ni `4xx`/`413`/`429`.
- **Logging estricto:** `log/slog` dirigido exclusivamente a `stderr` con logs estructurados por cada llamada MCP (`tool`, `duration_ms`, `is_error`, `cache_hit`, `canceled`).
- **Resiliencia y caché acotada:** cliente HTTP con TLS 1.2+, validación de redirecciones (máx. 3 saltos), timeout no reintentable, backoff exponencial + jitter + piso mínimo en `Retry-After` HTTP-date, y caché LRU + TTL con tope de entradas **y** presupuesto total de memoria (`--cache-max-bytes`, default `32 MiB`) que nunca cachea `success: false`.
- **Defensa en profundidad:**
  - **SSRF endurecido:** bloqueo de todos los rangos especiales IPv4/IPv6 (`0.0.0.0/8`, privadas, loopback, link-local/metadata, CGNAT, NAT64, 6to4, Teredo, documentación/benchmarking), sin credenciales embebidas (`userinfo`) y únicamente puertos estándar `80`/`443` en descargas directas.
  - **Anti-Prompt Injection indirecto:** directiva explícita en `Instructions`, eliminación de caracteres de control/BiDi/Unicode Tags (`U+E0000–U+E007F`), sanitización de URLs (`http`/`https` únicamente) y topes de longitud en descripciones, títulos, errores y columnas (`máx. 50`).
  - **Protección HTTP DoS y CSRF/Origin:** `ReadHeaderTimeout: 10s`, `ReadTimeout: 15s`, `WriteTimeout`, `IdleTimeout: 60s`, `MaxHeaderBytes: 64 KiB`, `MaxRequestBodyBytes` (`413`), semáforo de concurrencia (`--max-concurrent-requests`, `503`), rate limiting por IP con evicción LRU y bucketing IPv6 `/64`, soporte seguro de `X-Forwarded-For` (`--trusted-proxies`), validación estricta de `Origin` / `Sec-Fetch-Site` con `http.CrossOriginProtection` (`403 Forbidden` para orígenes no permitidos), headers de seguridad (`nosniff`, `DENY`, `no-referrer`, `CSP`, `no-store`) y `Vary: Origin` en CORS.
- **Protocolo MCP listo para 2026+:** `Tool.Title` y `ToolAnnotations` (`readOnlyHint`, `idempotentHint`, `destructiveHint: false`, `openWorldHint: true`), `ServerCapabilities` explícitas sin `logging` deprecado (SEP-2577) ni `tools.listChanged` inexacto, y `SetCacheable` para caché de discovery.
- **Validación estricta en español:** errores de parámetros devueltos como `IsError: true` para `organizacion`, `etiqueta`, `id`, `recurso_id`, `orden`, `consulta` (incluye bloqueo de Solr LocalParams `{!...}`, `*:*`, regex `/.../` y exceso de comodines), `limite` y `formato`.
- **Tres formatos de salida:** `toon` (por defecto, compacto), `json` y `markdown`.

## Estructura del Proyecto

```text
.
├── cmd/
│   └── mcp-mexico/
│       ├── main.go             # Punto de entrada, flags CLI, validación fail-fast, Sentry, señales
│       └── main_test.go        # Pruebas unitarias de configuración y flags
├── internal/
│   ├── client/
│   │   ├── cache.go            # Caché LRU + TTL acotada por entradas y bytes
│   │   ├── http.go             # Cliente HTTP resiliente (TLS 1.2+, SSRF, spans Sentry)
│   │   └── telemetry.go        # Rastreador de cache hits/misses por contexto
│   ├── format/
│   │   ├── format.go           # Selección y validación de toon | json | markdown
│   │   ├── markdown.go         # Utilidades de renderizado Markdown
│   │   └── toon.go             # Codificador TOON sin dependencias externas
│   ├── server/
│   │   ├── observability.go    # Rate limiter LRU+IPv6/64, TrustedProxies, CORS, concurrencia, headers
│   │   ├── server.go           # Servidor MCP, Sentry tracing/recovery, cancelación HTTP, /healthz, /readyz
│   │   └── stdio.go            # Transporte stdio con drenado EOF y MaxLineLength acotado
│   ├── telemetry/
│   │   ├── sentry.go           # Inicialización Sentry, scrubbing de PII y filtrado de errores
│   │   └── sentry_test.go      # Pruebas con transporte Sentry mock
│   └── tools/
│       ├── datamx.go           # Búsqueda/detalle CKAN, validación estricta y sanitización anti-injection
│       └── datamx_preview.go   # Vista previa acotada (DataStore / CSV / TSV / JSON / GeoJSON, máx. 50 cols)
├── .dockerignore
├── Dockerfile                  # Build multi-stage (distroless non-root + go mod verify)
├── LICENSE                     # Licencia MIT
├── Makefile                    # Targets de build, test, vet y Docker
└── go.mod
```

## Requisitos y Compilación

- **Go 1.27+**

```bash
# Iniciar servidor local en modo desarrollo (127.0.0.1:8080, race detector, debug logs, CORS para MCP Inspector)
make dev

# Smoke test determinista offline (stdio + http + validación Origin 403)
make smoke

# Gate completo de calidad (gofmt, go vet, go mod verify, staticcheck si está instalado, go test -race)
make check

# Compilar binario en ./bin/mcp-mexico
make build

# Opcional: abrir MCP Inspector interactivo (requiere Node.js / npx)
make dev-inspect
```

## Flags CLI

| Flag | Default | Env / Descripción |
| :--- | :--- | :--- |
| `--version` | `false` | Imprime la versión del servidor y termina. |
| `--transport` | `stdio` | Transporte MCP: `stdio` o `http`. |
| `--host` | `""` | Host/interfaz de escucha en modo `http` (vacío = todas). |
| `--port` | `8080` | Env: `PORT`. Puerto de escucha en modo `http`. |
| `--format` | `toon` | Formato de salida por defecto: `toon`, `json` o `markdown`. |
| `--datamx-url` | `https://datamx.io` | Env: `DATAMX_BASE_URL`. Validada fail-fast (`http`/`https`, sin credenciales). |
| `--http-timeout` | `15s` | Timeout por petición HTTP hacia APIs públicas (no se reintenta). |
| `--http-retries` | `3` | Número máximo de intentos HTTP ante errores transitorios. |
| `--cache-ttl` | `5m` | Tiempo de vida de las respuestas cacheadas (`0` desactiva). |
| `--cache-max-entries` | `500` | Límite de entradas en la caché LRU (`0` desactiva). |
| `--cache-max-bytes` | `33554432` | Presupuesto máximo de memoria en bytes de la caché (`32 MiB`; `0` desactiva). |
| `--cors-allowed-origins` | `""` | Orígenes CORS permitidos separados por coma (vacío = solo same-origin y clientes sin `Origin`; otros reciben `403`). |
| `--rate-limit` | `0` | Peticiones por segundo por IP (o `/64` en IPv6; `0` = desactivado). |
| `--trusted-proxies` | `""` | CIDRs/IPs de proxies confiables para leer `X-Forwarded-For` de forma segura. |
| `--max-request-body-bytes` | `1048576` | Tamaño máximo del body HTTP y líneas `stdio` (`1 MiB`). |
| `--max-concurrent-requests` | `64` | Máximo de peticiones HTTP concurrentes en `/mcp` (`503` al saturarse). |
| `--sentry-dsn` | `""` | Env: `SENTRY_DSN`. Activa errores/panics + tracing en Sentry (vacío = no-op). |
| `--sentry-environment` | `production` | Env: `SENTRY_ENVIRONMENT`. Entorno reportado a Sentry. |
| `--sentry-traces-sample-rate` | `0.1` | Env: `SENTRY_TRACES_SAMPLE_RATE`. Tasa de muestreo de traces (`0`–`1`). |
| `--log-level` | `info` | Nivel de log en `stderr`: `debug`, `info`, `warn`, `error`. |
| `--log-format` | `text` | Formato de log en `stderr`: `text` o `json`. |

## Uso Local (`stdio`)

```bash
./bin/mcp-mexico --transport=stdio --format=toon
```

### Configuración en Clientes MCP

Reemplaza `/ruta/absoluta/a/bin/mcp-mexico` por la ruta real de tu binario compilado.

#### Claude Desktop (`claude_desktop_config.json`)

```json
{
  "mcpServers": {
    "mcp-mexico": {
      "command": "/ruta/absoluta/a/bin/mcp-mexico",
      "args": ["--transport=stdio", "--format=toon"]
    }
  }
}
```

#### Cursor (`.cursor/mcp.json`)

```json
{
  "mcpServers": {
    "mcp-mexico": {
      "command": "/ruta/absoluta/a/bin/mcp-mexico",
      "args": ["--transport=stdio", "--format=toon"]
    }
  }
}
```

#### VS Code (`.vscode/mcp.json`)

```json
{
  "servers": {
    "mcp-mexico": {
      "type": "stdio",
      "command": "/ruta/absoluta/a/bin/mcp-mexico",
      "args": ["--transport=stdio", "--format=toon"]
    }
  }
}
```

## Despliegue Remoto (`http`)

En modo `http`, el servidor expone únicamente:

- `POST /mcp` (y `OPTIONS /mcp` si CORS está configurado): **Streamable HTTP stateless**.
- `GET /healthz`: **liveness** ligero sin dependencias externas.
- `GET /readyz`: **readiness** verificando `/api/3/action/status_show` del upstream (resultado cacheado y deduplicado durante `5 s`).

```bash
SENTRY_DSN="https://tu-dsn@sentry.io/proyecto" \
  ./bin/mcp-mexico --transport=http --port=8080 --trusted-proxies=127.0.0.1/32
```

Verificación rápida:

```bash
curl http://localhost:8080/healthz
# {"name":"mcp-mexico","status":"ok","version":"..."}

curl http://localhost:8080/readyz
# {"name":"mcp-mexico","status":"ready","version":"..."}
```

> **Seguridad:** No se incluye autenticación integrada; en despliegues públicos coloca el servidor detrás de un reverse proxy (Caddy, Nginx, Traefik, Cloudflare) con TLS y control de acceso.

### Docker

```bash
make docker-build
docker run --rm -p 8080:8080 -e SENTRY_DSN="" mcp-mexico:dev
```

## Herramientas Disponibles

Todas las herramientas devuelven los errores de validación y del servicio en español como `IsError: true` (sin filtrar URLs internas) y soportan `formato` (`toon` | `json` | `markdown`).

### 1. `buscar_conjuntos_datos`

Consulta `GET /api/3/action/package_search` en `datamx.io`.

| Parámetro | Tipo | Requerido | Descripción |
| :--- | :--- | :--- | :--- |
| `consulta` | `string` | No | Texto libre (máx. 500 caracteres; bloquea `{!`, `*:*`, regex `/.../` y >2 comodines). |
| `organizacion` | `string` | No | Slug exacto (`^[a-zA-Z0-9._-]{1,128}$`). |
| `etiqueta` | `string` | No | Etiqueta exacta (`^[\p{L}\p{N}._-]{1,128}$`, permite acentos). |
| `limite` | `int` | No | Resultados por página (default `5`, entre `1` y `50`; `0` explícito se rechaza). |
| `inicio` | `int` | No | Offset para paginación (default `0`, mínimo `0`). |
| `orden` | `string` | No | Hasta 3 cláusulas `<campo> <asc|desc>` (`score`, `metadata_modified`, `metadata_created`, `name`, `title`, `views_recent`). |
| `formato` | `string` | No | `toon`, `json` o `markdown`. |

### 2. `obtener_conjunto_datos`

Consulta `GET /api/3/action/package_show?id=<id>` en `datamx.io`.

| Parámetro | Tipo | Requerido | Descripción |
| :--- | :--- | :--- | :--- |
| `id` | `string` | Sí | UUID o slug válido (`^[a-zA-Z0-9._-]{1,200}$`). |
| `max_recursos` | `int` | No | Límite de recursos devueltos (default `25`, entre `1` y `200`). |
| `formato` | `string` | No | `toon`, `json` o `markdown`. |

Devuelve metadatos sanitizados y acotados (`descripcion` máx. 4000 runes, URLs `http`/`https` únicamente), `tamano_legible` y metadatos de truncado.

### 3. `previsualizar_recurso`

Consulta `GET /api/3/action/resource_show?id=<recurso_id>` y devuelve una vista previa tabular acotada (máx. `50` columnas y `50` filas):

- Si `datastore_active: true`, consulta `datastore_search` en CKAN.
- Si no tiene DataStore y el formato es `CSV`, `TSV`, `JSON` o `GEOJSON`, descarga como máximo **256 KiB** usando protección **SSRF** estricta (puertos `80`/`443`, sin `userinfo`, bloqueo completo de IPs no globales/NAT64/6to4/Teredo, máx. 3 redirecciones) y rechaza respuestas con `Content-Type` binario incompatible.

| Parámetro | Tipo | Requerido | Descripción |
| :--- | :--- | :--- | :--- |
| `recurso_id` | `string` | Sí | UUID del recurso (`^[a-zA-Z0-9._-]{1,128}$`). |
| `limite` | `int` | No | Filas a devolver (default `10`, entre `1` y `50`). |
| `inicio` | `int` | No | Fila inicial para paginación (default `0`, mínimo `0`). |
| `consulta` | `string` | No | Filtro de texto opcional (solo DataStore; máx. 200 caracteres). |
| `formato` | `string` | No | `toon`, `json` o `markdown`. |

## Cómo Agregar una Nueva Fuente de Datos

1. Crea un archivo nuevo en `internal/tools/` (por ejemplo `internal/tools/inegi.go`).
2. Implementa `server.ToolProvider` (`Register(s *mcp.Server) error`).
3. Reutiliza `*client.Client` (`GetJSONConditional` / `FetchPrefix`), `internal/format` y `internal/telemetry.CaptureUpstreamError`.
4. Registra el nuevo provider en `cmd/mcp-mexico/main.go`.

## Contribución y Seguridad

- Consulta [CONTRIBUTING.md](CONTRIBUTING.md) para el flujo de desarrollo local, convenciones y guía de nuevos providers.
- Consulta [SECURITY.md](SECURITY.md) para divulgar vulnerabilidades de forma responsable y revisar las garantías de seguridad.

## Licencia

Distribuido bajo la licencia [MIT](LICENSE).
