# `mcp-mexico`

Servidor **MCP (Model Context Protocol)** open-source escrito en Go para consultar y exponer datos abiertos de México hacia LLMs y agentes de IA (Claude Desktop, Cursor, VS Code y clientes HTTP remotos).

En esta **Fase 1** se conecta de forma **federada** a **15 portales públicos CKAN v3 de México** (nacional, federal, estatales, municipales y académicos, incluyendo [`https://datamx.io`](https://datamx.io), IMSS, CDMX, Nuevo León, Jalisco, San Luis Potosí, Sonora, Veracruz, Xalapa, Coahuila, Quintana Roo, CentroGeo y UNISON), manteniendo dependencias externas al mínimo usando el SDK oficial [`github.com/modelcontextprotocol/go-sdk`](https://github.com/modelcontextprotocol/go-sdk) y observabilidad opcional con [`github.com/getsentry/sentry-go`](https://github.com/getsentry/sentry-go).

## Características

- **Transporte dual:** `stdio` (por defecto para uso local, con drenado de respuestas en vuelo ante cierre inmediato de `stdin` y `MaxLineLength` acotado) y **Streamable HTTP stateless** en `/mcp` + `/healthz` (liveness) + `/readyz` (readiness con caché y deduplicación de 5 s).
- **Observabilidad segura con Sentry (sin `/metrics` ni `/debug/pprof/`):** los endpoints internos de profiling/métricas se eliminaron para evitar exposición de memoria y ataques de cardinalidad. Cuando se configura `SENTRY_DSN` / `--sentry-dsn`, el servidor reporta panics, errores internos/upstream (`5xx`, timeout, JSON inválido, body > 10 MiB, errores de red) y **Performance Tracing** por llamada MCP y petición HTTP, sin PII y sin consumir cuota en errores de validación del cliente ni `4xx`/`413`/`429`.
- **Logging estricto:** `log/slog` dirigido exclusivamente a `stderr` con logs estructurados por cada llamada MCP (`tool`, `duration_ms`, `is_error`, `cache_hit`, `canceled`).
- **Resiliencia y caché acotada:** cliente HTTP con TLS 1.2+, validación de redirecciones (máx. 3 saltos), timeout no reintentable, backoff exponencial + jitter + piso mínimo en `Retry-After` HTTP-date, y caché LRU + TTL con tope de entradas **y** presupuesto total de memoria (`--cache-max-bytes`, default `32 MiB`) que nunca cachea `success: false`.
- **Defensa en profundidad:**
  - **SSRF endurecido (ambos clientes):** tanto el cliente principal CKAN JSON como las descargas de vista previa validan cada IP resuelta en `DialContext` bloqueando todos los rangos especiales IPv4/IPv6 (`0.0.0.0/8`, privadas, loopback, link-local/metadata, CGNAT, NAT64, 6to4, Teredo, documentación/benchmarking), sin credenciales embebidas (`userinfo`) y únicamente puertos estándar `80`/`443` en descargas directas. Cuando `--datamx-url` apunta explícitamente a un host loopback (p. ej. `make smoke` / `make dev-mock`), solo ese `host:port` exacto se permite en el cliente principal (nunca en descargas directas).
  - **Anti-Prompt Injection indirecto:** directiva explícita en `Instructions`, eliminación de caracteres de control, BiDi, Soft Hyphen (`U+00AD`), invisibles/Word Joiner (`U+2060–U+2064`), Variation Selectors (`U+FE00–U+FE0F`, `U+E0100–U+E01EF`), Interlinear Annotations (`U+FFF9–U+FFFB`) y Unicode Tags (`U+E0000–U+E007F`), sanitización de URLs (`http`/`https` únicamente) y topes de longitud en descripciones, títulos, errores y columnas (`máx. 50`).
  - **Protección HTTP DoS y CSRF/Origin:** `ReadHeaderTimeout: 10s`, `ReadTimeout: 15s`, `WriteTimeout`, `IdleTimeout: 60s`, `MaxHeaderBytes: 64 KiB`, `MaxRequestBodyBytes` (`413`), `BaseContext` ligado al ciclo de vida del servidor, recuperación de panics segura ante streams SSE, semáforo de concurrencia (`--max-concurrent-requests`, `503`), rate limiting por IP con evicción LRU y bucketing IPv6 `/64`, soporte seguro de `X-Forwarded-For` (`--trusted-proxies`), validación estricta de `Origin` / `Sec-Fetch-Site` con `http.CrossOriginProtection` (`403 Forbidden` para orígenes no permitidos), headers de seguridad (`nosniff`, `DENY`, `no-referrer`, `CSP`, `CORP`, `Permissions-Policy`, `no-store`) y `Vary: Origin` en CORS.
- **Protocolo MCP listo para 2026+:** `Tool.Title` y `ToolAnnotations` (`readOnlyHint`, `idempotentHint`, `destructiveHint: false`, `openWorldHint: true`), `ServerCapabilities` explícitas sin `logging` deprecado (SEP-2577) ni `tools.listChanged` inexacto, compatibilidad verificada con **`server/discover`** y llamadas sessionless `2026-07-28`, y `SetCacheable` para caché de discovery (`5m`, `public`).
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
│       ├── portals.go          # Catálogo de los 15 portales CKAN v3 y renderizado de listar_portales
│       ├── datamx.go           # Búsqueda/detalle CKAN federado y single-portal, validación y sanitización
│       └── datamx_preview.go   # Vista previa acotada con auto-resolución multi-portal (DataStore / CSV / TSV / JSON / GeoJSON)
├── .dockerignore
├── Dockerfile                  # Build multi-stage (distroless non-root + go mod verify)
├── LICENSE                     # Licencia MIT
├── Makefile                    # Targets de build, test, vet y Docker
└── go.mod
```

## Requisitos y Compilación

- **Go 1.27+**

```bash
# Ver todos los targets disponibles y variables de entorno
make help

# Iniciar servidor local en modo desarrollo (127.0.0.1:8080, race detector, debug logs, CORS y comandos curl)
# Variables opcionales: DEV_TRANSPORT=http|stdio, DEV_HOST, PORT, DEV_FORMAT, DEV_PORTALS, DEV_LOG_LEVEL, DEV_CACHE_TTL
make dev

# Iniciar entorno local 100% offline respaldado por un mock CKAN local
make dev-mock

# Smoke test determinista offline (stdio + http + 2025-11-25 + 2026-07-28 + --healthcheck + Origin 403)
make smoke

# Gate completo de calidad (gofmt, go vet, go mod verify, staticcheck/govulncheck si están instalados, go test -race -covermode=atomic)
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
| `--healthcheck` | `false` | Verifica `/healthz` del servidor HTTP local (código `0`/`1`, sin escribir en `stdout`; usado por Docker `HEALTHCHECK`). |
| `--transport` | `stdio` | Env: `MCP_TRANSPORT`. Transporte MCP: `stdio` o `http`. |
| `--host` | `""` | Env: `MCP_HOST`. Host/interfaz de escucha en modo `http` (vacío = todas). |
| `--port` | `8080` | Env: `PORT`. Puerto de escucha en modo `http`. |
| `--format` | `toon` | Env: `MCP_FORMAT`. Formato de salida por defecto: `toon`, `json` o `markdown`. |
| `--datamx-url` | `https://datamx.io` | Env: `DATAMX_BASE_URL`. Sobrescribe la URL base del portal `datamx` (validada fail-fast, `http`/`https`, sin credenciales). |
| `--portals` | `""` | Env: `MCP_PORTALS`. IDs de portales CKAN a habilitar separados por coma (vacío = los 15 portales; validados fail-fast). |
| `--federated-timeout` | `8s` | Timeout máximo para búsquedas y resoluciones federadas en múltiples portales. |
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
| `--log-level` | `info` | Env: `MCP_LOG_LEVEL`. Nivel de log en `stderr`: `debug`, `info`, `warn`, `error`. |
| `--log-format` | `text` | Env: `MCP_LOG_FORMAT`. Formato de log en `stderr`: `text` o `json`. |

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
- `GET /readyz`: **readiness** verificando el portal principal (`datamx`, o el primero habilitado; resultado cacheado y deduplicado durante `5 s`).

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

## Portales CKAN Soportados (15 activos)

| ID (`portal`) | Nombre | Ámbito | Entidad | URL base CKAN |
| :--- | :--- | :--- | :--- | :--- |
| `datamx` | Datamx.io | Nacional | Nacional | `https://datamx.io` |
| `imss` | IMSS — Portal de Datos Abiertos | Federal | Nacional | `https://datos.imss.gob.mx` |
| `cdmx` | Portal de Datos Abiertos CDMX | Estatal | Ciudad de México | `https://datos.cdmx.gob.mx` |
| `ciudadanos_cdmx` | Datos Ciudadanos CDMX | Estatal | Ciudad de México | `https://datos.ciudadanos.cdmx.gob.mx` |
| `infocdmx` | INFO CDMX — Datos Abiertos de Transparencia | Estatal | Ciudad de México | `https://datosabiertos.infocdmx.org.mx` |
| `coahuila` | Datos Abiertos Coahuila (SEFIR) | Estatal | Coahuila | `https://datosabiertos.sefircoahuila.gob.mx` |
| `jalisco` | IIEG Jalisco — Plataforma de Datos Abiertos | Estatal | Jalisco | `https://iieg.jalisco.gob.mx/datos-abiertos` |
| `nl` | Catálogo de Datos Abiertos de Nuevo León | Estatal | Nuevo León | `https://catalogodatos.nl.gob.mx` |
| `qroo` | Datos Abiertos Quintana Roo | Estatal | Quintana Roo | `http://datos.qroo.gob.mx` |
| `slp` | Datos Abiertos San Luis Potosí | Estatal | San Luis Potosí | `https://datos.slp.gob.mx` |
| `sonora` | Datos Abiertos Sonora | Estatal | Sonora | `https://datos.sonora.gob.mx` (`package_search?rows=0` como health check; `status_show` devuelve `403`) |
| `veracruz_mun` | Datos Abiertos Municipio de Veracruz | Municipal | Veracruz (Municipio) | `https://datos.veracruzmunicipio.gob.mx` |
| `xalapa` | Datos Abiertos Ayuntamiento de Xalapa | Municipal | Xalapa, Veracruz | `https://datosabiertos.xalapa.gob.mx` |
| `observatoriogeo` | Repositorio del Observatorio Metropolitano CentroGeo | Académico | Nacional (CentroGeo) | `https://repositorio.observatoriogeo.mx` |
| `unison` | Observatorio Tecnológico Mar de Cortés (UNISON) | Académico | Sonora (UNISON) | `https://ot-fmc.unison.mx` |

> **URLs evaluadas y excluidas del catálogo:**
> - `https://transformaciondigital.sonora.gob.mx/direcciones/analisis-de-datos-y-estadistica`: no es un servidor CKAN independiente; incrusta un `<iframe src="https://datos.sonora.gob.mx/">` (ya cubierto por `sonora`).
> - `https://indicadores.cdmx.gob.mx/`: el servidor omite el certificado TLS intermedio (*GoDaddy Secure Certificate Authority - G2*), por lo que clientes con validación TLS estricta lo rechazan; se omite hasta que el upstream corrija su cadena TLS.

## Herramientas Disponibles

Todas las herramientas devuelven los errores de validación y del servicio en español como `IsError: true` (sin filtrar URLs internas) y soportan `formato` (`toon` | `json` | `markdown`).

### 1. `listar_portales`

Lista el catálogo local de portales CKAN v3 habilitados en el servidor (`openWorldHint: false`).

| Parámetro | Tipo | Requerido | Descripción |
| :--- | :--- | :--- | :--- |
| `formato` | `string` | No | `toon`, `json` o `markdown`. |

### 2. `buscar_conjuntos_datos`

Consulta `GET /api/3/action/package_search` en **todos los portales activos en paralelo** (modo federado *best-effort*, con intercalado round-robin, `conteo_por_portal` y `errores_portales` sanitizados si alguno falla), o en un único portal si se especifica `portal` (paginación exacta).

| Parámetro | Tipo | Requerido | Descripción |
| :--- | :--- | :--- | :--- |
| `consulta` | `string` | No | Texto libre (máx. 500 caracteres; bloquea `{!`, `*:*`, regex `/.../` y >2 comodines). |
| `portal` | `string` | No | ID opcional del portal CKAN (ver `listar_portales`) para enfocar y paginar un solo portal. |
| `organizacion` | `string` | No | Slug exacto (`^[a-zA-Z0-9._-]{1,128}$`). |
| `etiqueta` | `string` | No | Etiqueta exacta (`^[\p{L}\p{N}._-]{1,128}$`, permite acentos). |
| `limite` | `int` | No | Resultados por página (default `5`, entre `1` y `50`; `0` explícito se rechaza). |
| `inicio` | `int` | No | Offset para paginación (default `0`, mínimo `0`). |
| `orden` | `string` | No | Hasta 3 cláusulas `<campo> <asc|desc>` (`score`, `metadata_modified`, `metadata_created`, `name`, `title`, `views_recent`). |
| `formato` | `string` | No | `toon`, `json` o `markdown`. |

### 3. `obtener_conjunto_datos`

Consulta `GET /api/3/action/package_show?id=<id>` en el portal indicado o **resuelve automáticamente en paralelo** en todos los portales activos si se omite `portal` (cancelando el resto al primer acierto).

| Parámetro | Tipo | Requerido | Descripción |
| :--- | :--- | :--- | :--- |
| `id` | `string` | Sí | UUID o slug válido (`^[a-zA-Z0-9._-]{1,200}$`). |
| `portal` | `string` | No | ID opcional del portal CKAN para consulta directa o desambiguación. |
| `max_recursos` | `int` | No | Límite de recursos devueltos (default `25`, entre `1` y `200`). |
| `formato` | `string` | No | `toon`, `json` o `markdown`. |

Devuelve metadatos sanitizados y acotados (`descripcion` máx. 4000 runes, URLs `http`/`https` únicamente), `portal`, `tamano_legible` y metadatos de truncado.

### 4. `previsualizar_recurso`

Consulta `GET /api/3/action/resource_show?id=<recurso_id>` (con auto-resolución paralela entre todos los portales si se omite `portal`) y devuelve una vista previa tabular acotada (máx. `50` columnas y `50` filas):

- Si `datastore_active: true`, consulta `datastore_search` en el CKAN del portal dueño.
- Si no tiene DataStore y el formato es `CSV`, `TSV`, `JSON` o `GEOJSON`, descarga como máximo **256 KiB** usando protección **SSRF** estricta (puertos `80`/`443`, sin `userinfo`, bloqueo completo de IPs no globales/NAT64/6to4/Teredo, máx. 3 redirecciones) y rechaza respuestas con `Content-Type` binario incompatible.

| Parámetro | Tipo | Requerido | Descripción |
| :--- | :--- | :--- | :--- |
| `recurso_id` | `string` | Sí | UUID del recurso (`^[a-zA-Z0-9._-]{1,128}$`). |
| `portal` | `string` | No | ID opcional del portal CKAN para consulta directa o desambiguación. |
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
