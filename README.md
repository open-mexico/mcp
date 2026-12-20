# `mcp-mexico`

Servidor **MCP (Model Context Protocol)** open-source escrito en Go para consultar y exponer datos abiertos de México hacia LLMs y agentes de IA (Claude Desktop, Cursor, VS Code y clientes HTTP remotos).

En esta **Fase 1** se conecta a la API pública CKAN v3 de [`https://datamx.io`](https://datamx.io) (y cualquier otra instancia compatible con CKAN mediante `--datamx-url`), manteniendo dependencias externas al mínimo usando el SDK oficial [`github.com/modelcontextprotocol/go-sdk`](https://github.com/modelcontextprotocol/go-sdk).

## Características

- **Transporte dual:** `stdio` (por defecto para uso local, con drenado de respuestas en vuelo ante cierre inmediato de `stdin`) y **Streamable HTTP stateless** en `/mcp` + `/healthz` (liveness) + `/readyz` (readiness contra upstream).
- **Logging y observabilidad:** `log/slog` dirigido exclusivamente a `stderr`, logs estructurados por cada llamada MCP (`tool`, `duration_ms`, `is_error`, `cache_hit`, `canceled`), y endpoints opcionales `/metrics` (Prometheus text) y `/debug/pprof/`.
- **Resiliencia y caché:** cliente HTTP configurable con timeout (sin reintentar timeouts ni respuestas mayores a 10 MiB), reintentos con backoff exponencial, jitter y piso mínimo en `Retry-After` HTTP-date, y caché en memoria thread-safe LRU + TTL que no cachea respuestas CKAN con `success: false`.
- **Seguridad y validación estricta:** validación en español como `IsError: true` para `organizacion`, `etiqueta`, `orden`, `consulta`, `limite` y `formato`; límites HTTP (`WriteTimeout`, `IdleTimeout`, `MaxHeaderBytes`, `MaxRequestBodyBytes` con 413), CORS y rate limiting por IP configurables; y protección SSRF en la vista previa directa de recursos.
- **Tres formatos de salida seleccionables:** `toon` (por defecto, compacto para ahorrar tokens), `json` y `markdown`, configurables globalmente con `--format` o por llamada con el parámetro `formato`.
- **Instrucciones integradas:** el servidor expone `Instructions` en español durante `initialize` para guiar el flujo de descubrimiento, detalle y vista previa.
- **Arquitectura modular:** fácil de extender con nuevas fuentes (INEGI, Banxico, datos.gob.mx, etc.) implementando `server.ToolProvider`.

## Estructura del Proyecto

```text
.
├── cmd/
│   └── mcp-mexico/
│       ├── main.go             # Punto de entrada, flags CLI, slog->stderr, señales
│       └── main_test.go        # Pruebas unitarias de configuración y flags
├── internal/
│   ├── client/
│   │   ├── cache.go            # Caché en memoria LRU + TTL thread-safe
│   │   ├── http.go             # Cliente HTTP resiliente, caché condicional y FetchPrefix SSRF-safe
│   │   └── telemetry.go        # Rastreador de cache hits/misses por contexto
│   ├── format/
│   │   ├── format.go           # Selección y validación de toon | json | markdown
│   │   ├── markdown.go         # Utilidades de renderizado Markdown
│   │   └── toon.go             # Codificador TOON sin dependencias externas
│   ├── server/
│   │   ├── observability.go    # Métricas Prometheus, rate limiter IP, CORS, statusRecorder
│   │   ├── server.go           # Servidor MCP, cancelación HTTP, /healthz, /readyz, /metrics
│   │   └── stdio.go            # Transporte stdio con drenado de respuestas al recibir EOF
│   └── tools/
│       ├── datamx.go           # Búsqueda y detalle CKAN con validación estricta en español
│       └── datamx_preview.go   # Vista previa acotada (DataStore / CSV / TSV / JSON / GeoJSON)
├── .dockerignore
├── Dockerfile                  # Build multi-stage (distroless non-root)
├── LICENSE                     # Licencia MIT
├── Makefile                    # Targets de build, test, vet y Docker
└── go.mod
```

## Requisitos y Compilación

- **Go 1.27+**

```bash
# Compilar binario en ./bin/mcp-mexico
make build

# O directamente con Go
go build -o ./bin/mcp-mexico ./cmd/mcp-mexico

# Ejecutar análisis estático y pruebas con race detector
make vet
make test
```

## Flags CLI

| Flag | Default | Descripción |
| :--- | :--- | :--- |
| `--transport` | `stdio` | Transporte MCP: `stdio` o `http`. |
| `--host` | `""` | Host/interfaz de escucha en modo `http` (vacío = todas). |
| `--port` | `8080` | Puerto de escucha en modo `http`. |
| `--format` | `toon` | Formato de salida por defecto: `toon`, `json` o `markdown`. |
| `--datamx-url` | `https://datamx.io` | URL base CKAN (también lee la env `DATAMX_BASE_URL`). |
| `--http-timeout` | `15s` | Timeout por petición HTTP hacia APIs públicas (no se reintenta). |
| `--http-retries` | `3` | Número máximo de intentos HTTP ante errores transitorios. |
| `--cache-ttl` | `5m` | Tiempo de vida de las respuestas cacheadas (`0` desactiva). |
| `--cache-max-entries` | `500` | Límite de entradas en la caché LRU (`0` desactiva). |
| `--cors-allowed-origins` | `""` | Orígenes CORS permitidos separados por coma en modo `http` (vacío = desactivado). |
| `--rate-limit` | `0` | Límite de peticiones por segundo por IP en modo `http` (`0` desactiva). |
| `--max-request-body-bytes` | `1048576` | Tamaño máximo permitido del body HTTP en bytes (`1 MiB`). |
| `--enable-metrics` | `false` | Habilita `GET /metrics` (formato Prometheus) en modo `http`. |
| `--enable-pprof` | `false` | Habilita `/debug/pprof/` en modo `http`. |
| `--log-level` | `info` | Nivel de log en `stderr`: `debug`, `info`, `warn`, `error`. |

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

En modo `http`, el servidor levanta un endpoint **Streamable HTTP stateless** en `/mcp` (apto para escalado horizontal y plataformas Serverless sin sesiones *sticky*), liveness en `GET /healthz`, y readiness (verificando `/api/3/action/status_show` del upstream) en `GET /readyz`.

```bash
./bin/mcp-mexico --transport=http --port=8080 --enable-metrics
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
docker run --rm -p 8080:8080 mcp-mexico:dev
```

## Herramientas Disponibles

Todas las herramientas devuelven los errores de validación y del servicio en español como `IsError: true` (sin filtrar URLs internas) y soportan `formato` (`toon` | `json` | `markdown`).

### 1. `buscar_conjuntos_datos`

Consulta `GET /api/3/action/package_search` en `datamx.io`.

| Parámetro | Tipo | Requerido | Descripción |
| :--- | :--- | :--- | :--- |
| `consulta` | `string` | No | Texto libre de búsqueda (máx. 500 caracteres; rechaza comodines puros como `*:*`). |
| `organizacion` | `string` | No | Slug exacto (`^[a-zA-Z0-9._-]{1,128}$`, sin espacios ni operadores Solr). |
| `etiqueta` | `string` | No | Etiqueta exacta (`^[\p{L}\p{N}._-]{1,128}$`, permite acentos, sin espacios ni operadores Solr). |
| `limite` | `int` | No | Resultados por página (default `5`, entre `1` y `50`; `0` explícito se rechaza). |
| `inicio` | `int` | No | Offset para paginación (default `0`, mínimo `0`). |
| `orden` | `string` | No | Hasta 3 cláusulas `<campo> <asc|desc>`. Campos permitidos: `score`, `metadata_modified`, `metadata_created`, `name`, `title`, `views_recent`. |
| `formato` | `string` | No | `toon`, `json` o `markdown` (sobrescribe `--format`). |

Incluye paginación explícita (`hay_mas`, `siguiente_inicio`), normalización de formatos (`CSV"` → `CSV`, `VND.MS-EXCEL` → `XLS`), etiquetas en TOON y descripción en Markdown.

### 2. `obtener_conjunto_datos`

Consulta `GET /api/3/action/package_show?id=<id>` en `datamx.io`.

| Parámetro | Tipo | Requerido | Descripción |
| :--- | :--- | :--- | :--- |
| `id` | `string` | Sí | UUID o nombre corto (`slug`) del conjunto de datos. |
| `max_recursos` | `int` | No | Límite de recursos devueltos (default `25`, entre `1` y `200`). |
| `formato` | `string` | No | `toon`, `json` o `markdown` (sobrescribe `--format`). |

Devuelve metadatos completos (omitiendo campos vacíos en TOON), `tamano_legible` (`2.0 KB`, `5.0 MB`), y metadatos de truncado (`total_recursos`, `recursos_mostrados`, `recursos_truncados`).

### 3. `previsualizar_recurso`

Consulta `GET /api/3/action/resource_show?id=<recurso_id>` y devuelve una vista previa tabular acotada:

- Si `datastore_active: true`, consulta `datastore_search` en CKAN.
- Si no tiene DataStore y el formato es `CSV`, `TSV`, `JSON` o `GEOJSON`, descarga como máximo **256 KiB** usando un cliente con protección **SSRF** (solo `http`/`https`, bloqueo de IPs privadas, loopback, link-local/metadata y CGNAT, máximo 3 redirecciones).

| Parámetro | Tipo | Requerido | Descripción |
| :--- | :--- | :--- | :--- |
| `recurso_id` | `string` | Sí | UUID del recurso obtenido mediante `obtener_conjunto_datos`. |
| `limite` | `int` | No | Filas a devolver (default `10`, entre `1` y `50`). |
| `inicio` | `int` | No | Fila inicial para paginación (default `0`, mínimo `0`). |
| `consulta` | `string` | No | Filtro de texto opcional (aplicado solo en DataStore; máx. 200 caracteres). |
| `formato` | `string` | No | `toon`, `json` o `markdown` (sobrescribe `--format`). |

## Cómo Agregar una Nueva Fuente de Datos

1. Crea un archivo nuevo en `internal/tools/` (por ejemplo `internal/tools/inegi.go`).
2. Implementa la interfaz `server.ToolProvider`:
   ```go
   func (p *INEGIProvider) Register(s *mcp.Server) error
   ```
3. Reutiliza `*client.Client` (`GetJSONConditional`) y el paquete `internal/format` para soportar `toon`, `json` y `markdown`.
4. Registra el nuevo provider en `cmd/mcp-mexico/main.go` dentro de `Providers: []server.ToolProvider{...}`.

## Licencia

Distribuido bajo la licencia [MIT](LICENSE).
