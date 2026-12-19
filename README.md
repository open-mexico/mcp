# `mcp-mexico`

Servidor **MCP (Model Context Protocol)** open-source escrito en Go para consultar y exponer datos abiertos de México hacia LLMs y agentes de IA (Claude Desktop, Cursor, VS Code y clientes HTTP remotos).

En esta **Fase 1 (MVP)** se conecta a la API pública CKAN v3 de [`https://datamx.io`](https://datamx.io) (y cualquier otra instancia compatible con CKAN mediante `--datamx-url`), manteniendo dependencias externas al mínimo usando el SDK oficial [`github.com/modelcontextprotocol/go-sdk`](https://github.com/modelcontextprotocol/go-sdk).

## Características

- **Transporte dual:** `stdio` (por defecto para uso local) y **Streamable HTTP stateless** en `/mcp` + `/healthz` (para VPS o Serverless).
- **Logging estricto:** `log/slog` dirigido exclusivamente a `stderr` para no contaminar la comunicación JSON-RPC en `stdout`.
- **Resiliencia y caché:** cliente HTTP configurable con timeout, reintentos con backoff exponencial y jitter (en errores de red, `429` y `5xx`, respetando `Retry-After`) y caché en memoria thread-safe LRU + TTL.
- **Tres formatos de salida seleccionables:** `toon` (por defecto, compacto para ahorrar tokens), `json` y `markdown`, configurables globalmente con `--format` o por llamada con el parámetro `formato`.
- **Arquitectura modular:** fácil de extender con nuevas fuentes (INEGI, Banxico, datos.gob.mx, etc.) implementando `server.ToolProvider`.

## Estructura del Proyecto

```text
.
├── cmd/
│   └── mcp-mexico/
│       └── main.go             # Punto de entrada, flags CLI, slog->stderr, señales
├── internal/
│   ├── client/
│   │   ├── cache.go            # Caché en memoria LRU + TTL thread-safe
│   │   └── http.go             # Cliente HTTP resiliente con reintentos y caché
│   ├── format/
│   │   ├── format.go           # Selección y validación de toon | json | markdown
│   │   ├── markdown.go         # Utilidades de renderizado Markdown
│   │   └── toon.go             # Codificador TOON sin dependencias externas
│   ├── server/
│   │   └── server.go           # Servidor MCP, interfaz ToolProvider, stdio y HTTP
│   └── tools/
│       └── datamx.go           # Herramientas CKAN para datamx.io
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
| `--http-timeout` | `15s` | Timeout por petición HTTP hacia APIs públicas. |
| `--http-retries` | `3` | Número máximo de intentos HTTP ante errores transitorios. |
| `--cache-ttl` | `5m` | Tiempo de vida de las respuestas cacheadas (`0` desactiva). |
| `--cache-max-entries` | `500` | Límite de entradas en la caché LRU (`0` desactiva). |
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

En modo `http`, el servidor levanta un endpoint **Streamable HTTP stateless** en `/mcp` (apto para escalado horizontal y plataformas Serverless sin sesiones *sticky*) y un health check en `GET /healthz`.

```bash
./bin/mcp-mexico --transport=http --port=8080
```

Verificación rápida:

```bash
curl http://localhost:8080/healthz
# {"name":"mcp-mexico","status":"ok","version":"..."}
```

> **Seguridad:** En esta Fase 1 no se incluye autenticación integrada; en despliegues públicos coloca el servidor detrás de un reverse proxy (Caddy, Nginx, Traefik, Cloudflare) con TLS y control de acceso.

### Docker

```bash
make docker-build
docker run --rm -p 8080:8080 mcp-mexico:dev
```

## Herramientas Disponibles

### 1. `buscar_conjuntos_datos`

Consulta `GET /api/3/action/package_search` en `datamx.io`.

| Parámetro | Tipo | Requerido | Descripción |
| :--- | :--- | :--- | :--- |
| `consulta` | `string` | No | Texto libre de búsqueda (ej. `transporte`, `salud`). |
| `organizacion` | `string` | No | Slug de organización (`fq=organization:<valor>`). |
| `etiqueta` | `string` | No | Etiqueta (`fq=tags:<valor>`). |
| `limite` | `int` | No | Resultados por página (default `5`, máx `50`). |
| `inicio` | `int` | No | Offset para paginación (default `0`). |
| `orden` | `string` | No | Orden CKAN (ej. `score desc`, `metadata_modified desc`). |
| `formato` | `string` | No | `toon`, `json` o `markdown` (sobrescribe `--format`). |

Ejemplo en **TOON** (por defecto):

```text
fuente: https://datamx.io
consulta: transporte
total: 12
inicio: 0
limite: 5
mostrados: 1
conjuntos[1]{id,nombre,titulo,organizacion,num_recursos,formatos,actualizado,url,descripcion}:
  uuid-1,rutas-transporte,Rutas de transporte público,SEMOVI,3,CSV|GEOJSON,2026-03-10,https://datamx.io/dataset/rutas-transporte,Red oficial de transporte.
```

Ejemplo en **Markdown**:

```markdown
## Resultados en https://datamx.io

- **Consulta:** transporte
- **Total encontrados:** 12
- **Mostrados:** 1 (inicio: 0, límite: 5)

| Nombre | Título | Organización | Recursos | Formatos | Actualizado | URL |
| --- | --- | --- | --- | --- | --- | --- |
| rutas-transporte | Rutas de transporte público | SEMOVI | 3 | CSV, GEOJSON | 2026-03-10 | https://datamx.io/dataset/rutas-transporte |
```

### 2. `obtener_conjunto_datos`

Consulta `GET /api/3/action/package_show?id=<id>` en `datamx.io`.

| Parámetro | Tipo | Requerido | Descripción |
| :--- | :--- | :--- | :--- |
| `id` | `string` | Sí | UUID o nombre corto (`slug`) del conjunto de datos. |
| `formato` | `string` | No | `toon`, `json` o `markdown` (sobrescribe `--format`). |

Devuelve metadatos completos (organización, licencia, fechas, etiquetas, URL) y la tabla/lista de recursos descargables (`id`, `nombre`, `formato`, `tamano`, `actualizado`, `url`, `descripcion`).

## Cómo Agregar una Nueva Fuente de Datos

1. Crea un archivo nuevo en `internal/tools/` (por ejemplo `internal/tools/inegi.go`).
2. Implementa la interfaz `server.ToolProvider`:
   ```go
   func (p *INEGIProvider) Register(s *mcp.Server) error
   ```
3. Reutiliza `*client.Client` para HTTP/caché y el paquete `internal/format` para soportar `toon`, `json` y `markdown`.
4. Registra el nuevo provider en `cmd/mcp-mexico/main.go` dentro de `Providers: []server.ToolProvider{...}`.

## Licencia

Distribuido bajo la licencia [MIT](LICENSE).
