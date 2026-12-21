# `mcp-mexico` — Servidor MCP de Datos Abiertos de México

[![Go Version](https://img.shields.io/badge/Go-1.27%2B-00ADD8?logo=go&logoColor=white)](go.mod)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)
[![MCP Protocol](https://img.shields.io/badge/MCP-2025--11--25%20%7C%202026--07--28-6B46C1)](https://modelcontextprotocol.io)
[![Portals](https://img.shields.io/badge/Fuentes%20activas-18%20portales%20CKAN%20v3%20%2B%20DKAN%20%28en%20expansi%C3%B3n%29-16A34A)](#fuente-de-datos)
[![Transports](https://img.shields.io/badge/Transports-stdio%20%7C%20Streamable%20HTTP-0F766E)](#cómo-usar)

> **Un solo servidor MCP para consultar todos los datos abiertos publicados en México.** Conecta asistentes de IA y LLMs (Claude Desktop, Cursor, VS Code y clientes HTTP) con un catálogo vivo y en expansión continua de portales públicos mexicanos —actualmente **18 portales verificados (15 CKAN v3 y 3 DKAN)**— mediante el estándar **Model Context Protocol (MCP)**.

## Índice

- [Abstract](#abstract)
- [Descripción](#descripción)
- [Objetivo](#objetivo)
- [Características](#características)
- [Fuente de datos](#fuente-de-datos)
- [Palabras clave](#palabras-clave)
- [Cómo usar](#cómo-usar)
- [Contribución](#contribución)
- [Licencias](#licencias)

---

## Abstract

**`mcp-mexico`** is an open-source, production-hardened **Model Context Protocol (MCP)** server written in **Go 1.27+** designed to serve as a **single unified entry point to discover and query all public open data published across Mexico** from Large Language Models (LLMs) and AI agents (Claude Desktop, Cursor, VS Code, and remote HTTP clients). Rather than configuring separate integrations for every government portal, `mcp-mexico` continuously expands its catalog through modular `ToolProvider` integrations across federal, state, municipal, autonomous, and academic open-data sites. Built with minimal dependencies on the official [`github.com/modelcontextprotocol/go-sdk`](https://github.com/modelcontextprotocol/go-sdk), its current active catalog already provides **federated parallel search**, automatic multi-portal dataset resolution, and bounded tabular resource previews (`DataStore`, `CSV`, `TSV`, `JSON`, `GeoJSON`) across **18 verified Mexican open-data portals (15 CKAN v3 + 3 DKAN)** (`datamx.io`, IMSS, CDMX, Nuevo León, Jalisco, San Luis Potosí, Sonora, Coahuila, Quintana Roo, Veracruz, Xalapa, CentroGeo, UNISON, Puebla, Puebla Capital, and Zapopan). The server supports dual transports (**`stdio`** and stateless **Streamable HTTP** compatible with MCP `2025-11-25` and `2026-07-28`), token-efficient **`TOON`**, `JSON`, and `Markdown` outputs, opt-in PII-scrubbed Sentry observability, and defense-in-depth protections against SSRF, HTTP DoS, CSRF/Origin abuse, and indirect prompt injection.

---

## Descripción

**`mcp-mexico`** es un servidor **MCP (Model Context Protocol)** de código abierto escrito en **Go** concebido para **consultar todos los datos abiertos de México desde un solo servidor**. Permite a agentes de inteligencia artificial y modelos de lenguaje descubrir, consultar y previsualizar información pública publicada por instituciones mexicanas en tiempo real, sin configurar múltiples servidores ni hacer scraping manual por cada sitio.

A través de una arquitectura modular, el servidor va incorporando progresivamente distintos portales y APIs públicas del país (nacionales, federales, estatales, municipales, organismos autónomos y académicos) para que con un mismo MCP se pueda conocer todo lo publicado oficialmente. En su etapa actual integra **18 portales públicos mexicanos (15 CKAN v3 y 3 DKAN)**, manteniendo una base minimalista sin frameworks web externos y solo tres dependencias directas: [`github.com/modelcontextprotocol/go-sdk`](https://github.com/modelcontextprotocol/go-sdk), [`github.com/google/jsonschema-go`](https://github.com/google/jsonschema-go) y observabilidad opcional con [`github.com/getsentry/sentry-go`](https://github.com/getsentry/sentry-go).

### Ficha técnica rápida

| Atributo | Especificación |
| :--- | :--- |
| **Lenguaje** | Go `1.27+` (binario estático, imagen Docker `distroless/static` non-root) |
| **Protocolo** | Model Context Protocol (`2025-03-26`, `2025-11-25` y `2026-07-28` sessionless) |
| **Transportes** | `stdio` (local por defecto) y Streamable HTTP stateless (`/mcp`, `/healthz`, `/readyz`) |
| **Fuentes activas** | 18 portales integrados actualmente (15 CKAN v3 + 3 DKAN) *(catálogo vivo en expansión continua hacia todos los portales públicos de México)* |
| **Herramientas MCP** | `listar_portales`, `buscar_conjuntos_datos`, `obtener_conjunto_datos`, `previsualizar_recurso` |
| **Formatos de salida** | `toon` (por defecto, compacto para LLMs), `json` y `markdown` |
| **Observabilidad** | Sentry opt-in (`SENTRY_DSN`) sin PII; sin `/metrics` ni `/debug/pprof/` |
| **Licencia** | MIT |

### Estructura del proyecto

```text
.
├── .github/
│   ├── dependabot.yml          # Actualizaciones semanales (gomod, github-actions, docker)
│   └── workflows/
│       └── ci.yml              # CI: formato, tidy -diff, lint, govulncheck, tests -race, smoke y Docker
├── cmd/
│   └── mcp-mexico/
│       ├── config.go           # Flags CLI, variables 12-Factor y validación fail-fast
│       ├── main.go             # Punto de entrada, Sentry, JSONL dev logs, ReadinessChecks, señales
│       └── main_test.go        # Pruebas unitarias de configuración, flags y --healthcheck
├── internal/
│   ├── client/
│   │   ├── cache.go            # Caché LRU + TTL acotada por entradas y presupuesto de bytes
│   │   ├── http.go             # Cliente HTTP resiliente (TLS 1.2+, SSRF, singleflight, reintentos, Sentry)
│   │   └── telemetry.go        # Rastreador de cache hits/misses y request_id por contexto
│   ├── format/
│   │   ├── format.go           # Selección y validación de toon | json | markdown
│   │   ├── markdown.go         # Utilidades de renderizado Markdown
│   │   └── toon.go             # Codificador TOON sin dependencias externas
│   ├── server/
│   │   ├── landing.go          # Página raíz (/), /app.js, /favicon.svg, /logo.png, /og-image.jpeg, /llms.txt, /robots.txt, /sitemap.xml
│   │   ├── middleware.go       # Rate limiter LRU+IPv6/64, TrustedProxies, CORS, concurrencia, headers
│   │   ├── server.go           # Servidor MCP, Sentry tracing/recovery, hooks multi-proveedor, /healthz, /readyz
│   │   ├── stdio.go            # Transporte stdio con drenado EOF y MaxLineLength acotado
│   │   └── web/                # Assets embebidos: landing.html, landing.css, landing.js, favicon.svg, open-mexico-logo.png, open-mexico-og.jpeg
│   ├── telemetry/
│   │   ├── devlog.go           # Escritor JSONL concurrente-seguro para trazas locales de desarrollo
│   │   └── sentry.go           # Inicialización Sentry, scrubbing de PII y filtrado de errores
│   └── tools/
│       ├── mcp_helpers.go      # Registro genérico registerTool[In,Out], schemas, anotaciones, progreso y errores
│       ├── sanitize.go         # Sanitización Unicode/URL anti-prompt-injection y utilidades de formato
│       ├── portals.go          # Catálogo de los 18 portales (15 CKAN v3 + 3 DKAN) y renderizado de listar_portales
│       ├── dkan.go             # Adaptadores DKAN 2 (API v1) y DKAN 1 (Drupal 7) para búsqueda, detalle y DataStore
│       ├── dkan_test.go        # Pruebas unitarias DKAN 1/2 y búsqueda federada mixta
│       ├── ckan_models.go      # Estructuras JSON CKAN, flexSize, aliases de formato y errores CKAN
│       ├── ckan_render.go      # Renderizado TOON / JSON / Markdown para búsqueda y detalle
│       ├── ckan_provider.go    # Proveedor federado CKAN/DKAN, validación Solr y resolución multi-portal
│       ├── ckan_preview.go     # Vista previa acotada (DataStore CKAN/DKAN, CSV/TSV/JSON/GeoJSON)
│       └── ckan_resources.go   # Recursos (mexico://...), prompts, Complete por Ref y política de caché
├── scripts/
│   └── smoke.py                # Smoke test offline (stdio + HTTP 2025-11-25/2026-07-28 + --serve mock)
├── .dockerignore
├── .golangci.yml               # Configuración de linters estáticos
├── Dockerfile                  # Build multi-stage (distroless non-root + go mod verify)
├── LICENSE                     # Licencia MIT
├── Makefile                    # Targets de build, dev, smoke, check, lint, vuln, precommit y Docker
└── go.mod
```

---

## Objetivo

El objetivo central de **`mcp-mexico`** es permitir **consultar todos los datos abiertos publicados en México desde un solo servidor MCP**. En lugar de obligar a personas, investigadores, periodistas de datos, desarrolladores cívicos o agentes de IA a conocer y conectar decenas de portales dispersos, el proyecto irá añadiendo de forma progresiva los distintos sitios y APIs públicas del país para que, con un mismo MCP, se pueda descubrir toda la información pública disponible.

En concreto, el proyecto busca:

1. **Concentrar todos los datos públicos de México en un único MCP:** sumar continuamente portales nacionales, federales, estatales, municipales, organismos autónomos, estadísticos y académicos (integrando hoy 18 portales CKAN v3 y DKAN federados y ampliando la cobertura hacia nuevas plataformas y APIs públicas).
2. **Optimizar el consumo por LLMs:** reducir el gasto de tokens y el ruido estructural mediante el formato compacto **`TOON`** (con soporte nativo para `JSON` y `Markdown`) y vistas previas tabulares acotadas.
3. **Garantizar seguridad por defecto en producción:** proteger al operador y al modelo frente a SSRF, inyección de prompts indirecta en metadatos públicos, ataques DoS/CSRF y fugas de PII.
4. **Servir como base auditable y extensible:** mantener una arquitectura limpia en Go con dependencias mínimas (`server.ToolProvider`) que facilite incorporar nuevas fuentes oficiales de México (como INEGI, Banxico, datos.gob.mx u otros catálogos estatales y municipales) sin cambiar el flujo del usuario final.

---

## Características

### Búsqueda federada y auto-resolución multi-portal
- **Consulta en paralelo (*best-effort*):** `buscar_conjuntos_datos` consulta simultáneamente los 18 portales activos (CKAN v3 y DKAN) con intercalado *round-robin*, `conteo_por_portal` y reporte sanitizado de `errores_portales` si algún portal falla, o permite enfocar un solo portal con paginación exacta.
- **Auto-resolución automática:** `obtener_conjunto_datos` y `previsualizar_recurso` resuelven automáticamente el portal propietario en paralelo (cancelando el resto al primer acierto) cuando se omite el parámetro `portal`.

### Transporte dual y protocolo MCP 2026+
- **Modo `stdio` (por defecto):** integración directa con clientes locales, separación estricta `stdout` (solo tramas JSON-RPC) / `stderr` (logs `log/slog`), drenado de respuestas en vuelo al cerrar `stdin` y `MaxLineLength` acotado.
- **Modo Streamable HTTP stateless:** expone únicamente `POST /mcp`, `GET /healthz` (liveness) y `GET /readyz` (readiness con caché y deduplicación de `5 s`).
- **Listo para MCP `2026-07-28`:** declara `Tool.Title`, `ToolAnnotations` (`readOnlyHint`, `idempotentHint`, `destructiveHint: false`, `openWorldHint`), `OutputSchema` y `StructuredContent` tipado (`SEP-2106`) en las 4 herramientas, restricciones `pattern` en `InputSchema`, notificaciones `notifications/progress` en búsquedas federadas, recursos y plantillas URI (`mexico://portales`, `mexico://portal/{portal}`, `mexico://conjunto/{portal}/{id}`), prompts guiados (`explorar_tema_datos_abiertos`, `auditar_conjunto_datos`), autocompletado (`completion/complete`), `ServerCapabilities` explícitas sin `logging` deprecado (SEP-2577), soporte verificado para `server/discover` sessionless y `SetCacheable` (`5m` descubrimiento/estáticos, `1m` conjuntos).

### Seguridad y defensa en profundidad
- **Protección SSRF en ambos clientes HTTP:** tanto el cliente principal CKAN JSON como las descargas de vista previa validan cada IP resuelta en `DialContext`, bloqueando rangos no globales IPv4/IPv6 (`0.0.0.0/8`, privadas, loopback, link-local/metadata, CGNAT, NAT64, 6to4, Teredo, documentación y benchmarking), rechazando `userinfo` y limitando descargas directas a puertos `80`/`443` y `256 KiB`.
- **Defensa contra Prompt Injection indirecto:** directiva explícita en `Instructions` que trata todo contenido externo como no confiable, sanitización Unicode (controles, Soft Hyphen `U+00AD`, BiDi, invisibles/Word Joiner `U+2060–U+2064`, Variation Selectors `U+FE00–U+FE0F` / `U+E0100–U+E01EF`, Interlinear Annotations `U+FFF9–U+FFFB`, Unicode Tags `U+E0000–U+E007F`), validación de URLs (`http`/`https`) y topes estrictos de longitud y columnas (`máx. 50`).
- **Endurecimiento HTTP DoS y CSRF/Origin:** timeouts estrictos (`ReadHeaderTimeout: 10s`, `ReadTimeout: 15s`, `IdleTimeout: 60s`), `MaxHeaderBytes: 64 KiB`, `MaxRequestBodyBytes` (`413`), recuperación de panics segura para streams SSE, semáforo de concurrencia (`503`), rate limiting por IP con evicción LRU y bucketing IPv6 `/64`, `X-Forwarded-For` solo desde `--trusted-proxies`, `http.CrossOriginProtection` (`403 Forbidden`) y headers de seguridad (`CSP`, `CORP`, `Permissions-Policy`, `nosniff`, `DENY`, `no-referrer`, `Vary: Origin`).
- **Validación estricta en español:** rechaza parámetros inválidos como `IsError: true` sin filtrar URLs internas y bloquea operadores Solr peligrosos (`{!...}`, `*:*`, regex `/.../` y exceso de comodines).

### Resiliencia, caché acotada y observabilidad segura
- **Cliente HTTP resiliente:** TLS 1.2+, máximo 3 redirecciones, deduplicación de peticiones idénticas concurrentes en vuelo (*singleflight* con cancelación por conteo de espera), pool HTTP afinado (`MaxIdleConnsPerHost: 16`, `MaxConnsPerHost: 32`), backoff exponencial con jitter, respeto a `Retry-After` y caché LRU + TTL acotada tanto por entradas (`500`) como por memoria (`32 MiB`) sin cachear respuestas `success: false`.
- **Observabilidad con Sentry opt-in (sin `/metrics` ni `/debug/pprof/`):** al configurar `SENTRY_DSN` / `--sentry-dsn`, reporta panics, fallos internos/upstream y *Performance Tracing* sin PII, con redacción automática de query strings y sin consumir cuota por errores `4xx`, `413`, `429` ni fallos parciales federados.

### Formatos optimizados para LLMs
- **`toon` (por defecto):** formato tabular compacto diseñado para ahorrar tokens en ventanas de contexto.
- **`json`:** salida estructurada estándar para integración programática.
- **`markdown`:** tablas y secciones listas para lectura humana directa.

---

## Fuente de datos

`mcp-mexico` sigue un **modelo de catálogo incremental**: su propósito es integrar progresivamente los distintos sitios y APIs de datos públicos de México dentro del mismo servidor MCP (incluyendo futuros providers para instituciones estadísticas, financieras, federales, estatales, municipales y organismos autónomos como INEGI, Banxico u otros portales públicos) para que el usuario siempre acceda a más datos sin cambiar de servidor.

En su cobertura actual, consume endpoints públicos de solo lectura de **CKAN v3** (`package_search`, `package_show`, `resource_show`, `datastore_search` y `status_show`), **DKAN 2.x** (`/api/1/search`, `/api/1/metastore/schemas/dataset/items/{id}`, `/api/1/metastore/schemas/distribution/items/{id}` y `/api/1/datastore/query/{id}`) y **DKAN 1.x** (`current_package_list_with_resources`, `package_show`, `resource_show` y `/api/action/datastore/search.json`), y permite previsualizar recursos en formato **DataStore**, **CSV**, **TSV**, **JSON** y **GeoJSON**.

### Catálogo integrado actualmente (18 portales: 15 CKAN v3 + 3 DKAN)

| ID (`portal`) | Nombre | Plataforma | Ámbito | Entidad | URL base |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `datamx` | Datamx.io | `ckan` | Nacional | Nacional | `https://datamx.io` |
| `imss` | IMSS — Portal de Datos Abiertos | `ckan` | Federal | Nacional | `https://datos.imss.gob.mx` |
| `cdmx` | Portal de Datos Abiertos CDMX | `ckan` | Estatal | Ciudad de México | `https://datos.cdmx.gob.mx` |
| `ciudadanos_cdmx` | Datos Ciudadanos CDMX | `ckan` | Estatal | Ciudad de México | `https://datos.ciudadanos.cdmx.gob.mx` |
| `infocdmx` | INFO CDMX — Datos Abiertos de Transparencia | `ckan` | Estatal | Ciudad de México | `https://datosabiertos.infocdmx.org.mx` |
| `coahuila` | Datos Abiertos Coahuila (SEFIR) | `ckan` | Estatal | Coahuila | `https://datosabiertos.sefircoahuila.gob.mx` |
| `jalisco` | IIEG Jalisco — Plataforma de Datos Abiertos | `ckan` | Estatal | Jalisco | `https://iieg.jalisco.gob.mx/datos-abiertos` |
| `nl` | Catálogo de Datos Abiertos de Nuevo León | `ckan` | Estatal | Nuevo León | `https://catalogodatos.nl.gob.mx` |
| `qroo` | Datos Abiertos Quintana Roo | `ckan` | Estatal | Quintana Roo | `http://datos.qroo.gob.mx` *(HTTP)* |
| `slp` | Datos Abiertos San Luis Potosí | `ckan` | Estatal | San Luis Potosí | `https://datos.slp.gob.mx` |
| `sonora` | Datos Abiertos Sonora | `ckan` | Estatal | Sonora | `https://datos.sonora.gob.mx` *(health check vía `package_search?rows=0`)* |
| `veracruz_mun` | Datos Abiertos Municipio de Veracruz | `ckan` | Municipal | Veracruz (Municipio) | `https://datos.veracruzmunicipio.gob.mx` |
| `xalapa` | Datos Abiertos Ayuntamiento de Xalapa | `ckan` | Municipal | Xalapa, Veracruz | `https://datosabiertos.xalapa.gob.mx` |
| `observatoriogeo` | Repositorio del Observatorio Metropolitano CentroGeo | `ckan` | Académico | Nacional (CentroGeo) | `https://repositorio.observatoriogeo.mx` |
| `unison` | Observatorio Tecnológico Mar de Cortés (UNISON) | `ckan` | Académico | Sonora (UNISON) | `https://ot-fmc.unison.mx` |
| `puebla` | Datos Abiertos Puebla | `dkan2` | Estatal | Puebla | `https://datosabiertos.puebla.gob.mx` |
| `puebla_capital` | Datos Abiertos Puebla Capital | `dkan2` | Municipal | Puebla, Puebla | `https://datos.pueblacapital.gob.mx` |
| `zapopan` | Datos Abiertos Zapopan | `dkan1` | Municipal | Zapopan, Jalisco | `https://datos.zapopan.gob.mx` |

> **URLs evaluadas y excluidas del catálogo:**
> - `https://transformaciondigital.sonora.gob.mx/direcciones/analisis-de-datos-y-estadistica`: no es un servidor CKAN independiente; incrusta un `<iframe src="https://datos.sonora.gob.mx/">` (ya cubierto por `sonora`).
> - `https://indicadores.cdmx.gob.mx/`: omite el certificado TLS intermedio (*GoDaddy Secure Certificate Authority - G2*), por lo que clientes con validación TLS estricta lo rechazan; se omite hasta que el upstream corrija su cadena TLS.
> - `https://datos.guadalajara.gob.mx/`: actualmente redirige a `https://declaracion.guadalajara.gob.mx/login` y devuelve `404 Not Found` en todos los endpoints CKAN v3, DKAN 1/2 y DCAT (`/data.json`); se omite hasta que el municipio restablezca una API pública.

---

## Palabras clave

- **Español (Datos Abiertos y MCP):** todos los datos abiertos de México, un solo servidor MCP, catálogo unificado de datos públicos de México, servidor MCP México, datos abiertos México, Model Context Protocol español, API CKAN v3 México, API DKAN México, búsqueda federada datos públicos, datamx.io, datos abiertos IMSS, datos abiertos CDMX, INFO CDMX, IIEG Jalisco, Nuevo León, Sonora, San Luis Potosí, Coahuila, Quintana Roo, Puebla, Puebla Capital, Zapopan, Veracruz, Xalapa, CentroGeo, UNISON, gobierno abierto, transparencia, tecnología cívica, agentes de IA, Claude Desktop, Cursor, VS Code, formato TOON.
- **English (AI Agents & Engineering):** all Mexico open data single MCP server, unified Mexican public data gateway, Mexico open data MCP server, Model Context Protocol Go server, Mexican government open data API, CKAN v3 DKAN federated search, LLM tools for public data, stateless Streamable HTTP MCP, stdio MCP server, Go 1.27, SSRF protection, indirect prompt injection defense, civic tech Mexico, TOON format.

---

## Cómo usar

### Requisitos previos

- **Go 1.27+** (para compilar y ejecutar desde código fuente).
- **Python 3** *(opcional, solo librería estándar, para `make smoke`)*.
- **Docker** *(opcional, para despliegue en contenedor `distroless`)*.
- **Node.js / `npx`** *(opcional, para explorar herramientas con `make dev-inspect`)*.

### Instalación y compilación rápida

```bash
# Clonar el repositorio
git clone https://github.com/open-mexico/mcp-mexico.git
cd mcp-mexico

# Compilar binario en ./bin/mcp-mexico
make build

# Ver todos los targets disponibles y variables de entorno
make help
```

Comandos útiles de desarrollo y verificación:

```bash
# Servidor local en modo desarrollo (127.0.0.1:8080, race detector, debug logs, CORS, comandos curl y trazas JSONL en ./logs/)
make dev

# Entorno local 100% offline respaldado por un mock CKAN local
make dev-mock

# Smoke test determinista offline (stdio + http + 2025-11-25 + 2026-07-28 + --healthcheck + Origin 403)
make smoke

# Gate completo de calidad (gofmt, go vet, go mod verify, staticcheck/golangci-lint/govulncheck si están instalados, go test -race)
make check

# Gate estricto previo a commit (higiene git, go mod tidy -diff, lint, govulncheck obligatorio, go test -race y smoke E2E)
make precommit

# Sub-gates individuales de lint y escaneo de vulnerabilidades en dependencias
make lint
make vuln

# Abrir MCP Inspector interactivo (requiere Node.js / npx)
make dev-inspect
```

### Uso local (`stdio`) y configuración en clientes MCP

Ejecuta el binario en modo `stdio`:

```bash
./bin/mcp-mexico --transport=stdio --format=toon
```

Reemplaza `/ruta/absoluta/a/bin/mcp-mexico` por la ruta real de tu binario compilado en el cliente MCP que utilices:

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

### Despliegue remoto (`http`) y Docker

En modo `http`, el servidor expone:

- `GET /`: **página principal pública** (guía de instalación para LLMs, explorador en vivo compatible con **WebMCP**, información de **Open México**, catálogo activo de portales, FAQ y JSON-LD).
- `GET /app.js`, `GET /favicon.svg`, `GET /logo.png` y `GET /og-image.jpeg`: script diferido, favicon, logo oficial de Open México e imagen social Open Graph embebidos con caché inmutable.
- `GET /llms.txt`, `GET /robots.txt` y `GET /sitemap.xml`: archivos de descubrimiento para SEO y AEO (*Agentic Browsing*).
- `POST /mcp` (y `OPTIONS /mcp` si CORS está configurado): **Streamable HTTP stateless**.
- `GET /healthz`: **liveness** ligero sin dependencias externas.
- `GET /readyz`: **readiness** verificando el portal principal (`datamx`, o el primero habilitado; cacheado y deduplicado durante `5 s`).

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

Con **Docker** (imagen multi-stage `distroless/static:nonroot` con `HEALTHCHECK` nativo):

```bash
make docker-build
docker run --rm -p 8080:8080 -e SENTRY_DSN="" mcp-mexico:dev
```

> **Seguridad:** No se incluye autenticación HTTP integrada; en despliegues públicos coloca el servidor detrás de un reverse proxy (Caddy, Nginx, Traefik o Cloudflare) con TLS y control de acceso.

### Herramientas MCP disponibles

Todas las herramientas devuelven errores de validación y del servicio en español como `IsError: true` (sin filtrar URLs internas) y aceptan el parámetro `formato` (`toon` | `json` | `markdown`).

#### 1. `listar_portales`
Lista el catálogo local de portales CKAN v3 habilitados en el servidor (`openWorldHint: false`).

| Parámetro | Tipo | Requerido | Descripción |
| :--- | :--- | :--- | :--- |
| `formato` | `string` | No | `toon`, `json` o `markdown`. |

#### 2. `buscar_conjuntos_datos`
Consulta `GET /api/3/action/package_search` en **todos los portales activos en paralelo** (modo federado *best-effort*) o en un único portal si se especifica `portal` (paginación exacta).

| Parámetro | Tipo | Requerido | Descripción |
| :--- | :--- | :--- | :--- |
| `consulta` | `string` | No | Texto libre (máx. 500 caracteres; bloquea `{!`, `*:*`, regex `/.../` y >2 comodines). |
| `portal` | `string` | No | ID opcional del portal CKAN (ver `listar_portales`). |
| `organizacion` | `string` | No | Slug exacto (`^[a-zA-Z0-9._-]{1,128}$`). |
| `etiqueta` | `string` | No | Etiqueta exacta (`^[\p{L}\p{N}._-]{1,128}$`, permite acentos). |
| `limite` | `int` | No | Resultados por página (default `5`, entre `1` y `50`; `0` explícito se rechaza). |
| `inicio` | `int` | No | Offset para paginación (default `0`, mínimo `0`). |
| `orden` | `string` | No | Hasta 3 cláusulas `<campo> <asc\|desc>` (`score`, `metadata_modified`, `metadata_created`, `name`, `title`, `views_recent`). |
| `formato` | `string` | No | `toon`, `json` o `markdown`. |

#### 3. `obtener_conjunto_datos`
Consulta `GET /api/3/action/package_show?id=<id>` en el portal indicado o **resuelve automáticamente en paralelo** entre todos los portales activos si se omite `portal`.

| Parámetro | Tipo | Requerido | Descripción |
| :--- | :--- | :--- | :--- |
| `id` | `string` | Sí | UUID o slug válido (`^[a-zA-Z0-9._-]{1,200}$`). |
| `portal` | `string` | No | ID opcional del portal CKAN para consulta directa o desambiguación. |
| `max_recursos` | `int` | No | Límite de recursos devueltos (default `25`, entre `1` y `200`). |
| `formato` | `string` | No | `toon`, `json` o `markdown`. |

#### 4. `previsualizar_recurso`
Consulta `GET /api/3/action/resource_show?id=<recurso_id>` (con auto-resolución multi-portal si se omite `portal`) y devuelve una vista previa tabular acotada (máx. `50` columnas y `50` filas) usando `datastore_search` o descarga directa segura (`CSV`, `TSV`, `JSON`, `GEOJSON`, tope `256 KiB`).

| Parámetro | Tipo | Requerido | Descripción |
| :--- | :--- | :--- | :--- |
| `recurso_id` | `string` | Sí | UUID del recurso (`^[a-zA-Z0-9._-]{1,128}$`). |
| `portal` | `string` | No | ID opcional del portal CKAN para consulta directa o desambiguación. |
| `limite` | `int` | No | Filas a devolver (default `10`, entre `1` y `50`). |
| `inicio` | `int` | No | Fila inicial para paginación (default `0`, mínimo `0`). |
| `consulta` | `string` | No | Filtro de texto opcional (solo DataStore; máx. 200 caracteres). |
| `formato` | `string` | No | `toon`, `json` o `markdown`. |

#### Ejemplos de consultas con un asistente de IA

- *"¿Qué portales de datos abiertos de México tienes disponibles?"* → invoca `listar_portales`.
- *"Busca conjuntos de datos recientes sobre calidad del aire o transporte público en CDMX y Nuevo León."* → invoca `buscar_conjuntos_datos`.
- *"Muéstrame los recursos y metadatos del conjunto de datos de asegurados del IMSS."* → invoca `obtener_conjunto_datos`.
- *"Previsualiza las primeras 10 filas del recurso CSV y resume sus columnas principales."* → invoca `previsualizar_recurso`.

### Flags CLI y variables de entorno (12-Factor)

| Flag | Default | Env / Descripción |
| :--- | :--- | :--- |
| `--version` | `false` | Imprime la versión del servidor y termina. |
| `--healthcheck` | `false` | Verifica `/healthz` local (código `0`/`1`, sin escribir en `stdout`; usado por Docker `HEALTHCHECK`). |
| `--transport` | `stdio` | Env: `MCP_TRANSPORT`. Transporte MCP: `stdio` o `http`. |
| `--host` | `""` | Env: `MCP_HOST`. Host/interfaz de escucha en modo `http` (vacío = todas). |
| `--port` | `8080` | Env: `PORT`. Puerto de escucha en modo `http`. |
| `--public-url` | `""` | Env: `MCP_PUBLIC_URL`. URL pública base para canonical, sitemap, `llms.txt` y snippets de instalación (vacío = autodetectar de forma segura). |
| `--format` | `toon` | Env: `MCP_FORMAT`. Formato de salida por defecto: `toon`, `json` o `markdown`. |
| `--datamx-url` | `https://datamx.io` | Env: `DATAMX_BASE_URL`. Sobrescribe la URL base del portal `datamx` (validada fail-fast). |
| `--portals` | `""` | Env: `MCP_PORTALS`. IDs de portales de datos abiertos (CKAN/DKAN) a habilitar separados por coma (vacío = los 18 portales). |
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
| `--query-log-file` | `""` | Env: `MCP_QUERY_LOG_FILE`. Archivo JSONL opcional para registrar entradas y salidas de todos los métodos MCP con `request_id` (activado por defecto en `make dev` en `logs/mcp-queries.jsonl`). |
| `--upstream-log-file` | `""` | Env: `MCP_UPSTREAM_LOG_FILE`. Archivo JSONL opcional para registrar peticiones/respuestas a APIs externas, descargas de preview y `cache_hit` correlacionados por `request_id` (activado por defecto en `make dev` en `logs/upstream-api.jsonl`; excluye `/readyz`). |

### Preguntas frecuentes (FAQ)

- **¿Se agregarán más portales y fuentes de datos públicos de México?**
  Sí. La meta de `mcp-mexico` es que puedas consultar **todos los datos abiertos publicados en México desde un solo servidor MCP**. Los 18 portales actuales (15 CKAN v3 y 3 DKAN) son parte del catálogo vivo; el proyecto está diseñado para incorporar progresivamente nuevos portales y APIs públicas mexicanas sin cambiar tu configuración de cliente.
- **¿Necesito una API key para usar `mcp-mexico`?**
  No. Los 18 portales configurados (CKAN v3 y DKAN) son públicos y de solo lectura; solo requieres una cuenta externa si decides activar opcionalmente `SENTRY_DSN` para monitoreo.
- **¿Qué formato de salida consume menos tokens en Claude, Cursor o ChatGPT?**
  `toon` (activo por defecto) serializa tablas y metadatos de forma más compacta que `json` o `markdown`, reduciendo el consumo de contexto del LLM.
- **¿Puedo limitar el servidor a un subconjunto de portales?**
  Sí. Usa `--portals=cdmx,imss,jalisco` (o la variable `MCP_PORTALS`) para habilitar únicamente los portales que necesites.
- **¿Es seguro exponer `mcp-mexico` en internet?**
  Incluye protección SSRF, anti-prompt injection, rate limiting LRU, `Origin`/CSRF `403` y límites de concurrencia, pero **no incluye autenticación integrada**. Para despliegues públicos, colócalo detrás de un reverse proxy con TLS y control de acceso.

---

## Contribución

Las contribuciones de la comunidad son bienvenidas. Para mantener el repositorio auditable y estable:

1. **Revisa las guías:** lee [CONTRIBUTING.md](CONTRIBUTING.md), [AGENTS.md](AGENTS.md) y el [Código de Conducta](CODE_OF_CONDUCT.md) antes de abrir un pull request.
2. **Respeta las convenciones de idioma:** código Go, identificadores, comentarios, logs (`slog`) y commits en **inglés**; nombres/descripciones de herramientas MCP, salidas al LLM y `README.md` en **español**.
3. **Ejecuta el gate de verificación:** asegúrate de que `make precommit` (incluye `govulncheck`, linters, `go test -race` y `make smoke`) pase sin errores antes de hacer commit o abrir un pull request.
4. **Registra cambios visibles:** actualiza [CHANGELOG.md](CHANGELOG.md) bajo `[Unreleased]`.

### Cómo agregar una nueva fuente de datos

1. Crea un archivo nuevo en `internal/tools/` (por ejemplo `internal/tools/inegi.go`).
2. Implementa `server.ToolProvider` (`Register(s *mcp.Server) error`).
3. Reutiliza `*client.Client` (`GetJSONConditional` / `FetchPrefix`), `internal/format` (`toon`, `json`, `markdown`), `internal/telemetry.CaptureUpstreamError` y las anotaciones de solo lectura.
4. Registra el provider y su verificación de *readiness* en `cmd/mcp-mexico/main.go`.
5. Actualiza `README.md` y `AGENTS.md` en el mismo pull request.

### Reporte de vulnerabilidades

No abras issues públicos para fallos de seguridad. Consulta [SECURITY.md](SECURITY.md) para reportar vulnerabilidades de forma privada vía **GitHub Security Advisories**.

---

## Licencias

- **Código fuente (`mcp-mexico`):** distribuido bajo la **[Licencia MIT](LICENSE)** (`Copyright (c) 2026 Open Mexico / mcp-mexico contributors`). Puedes usar, copiar, modificar, distribuir y desplegar el software libremente conservando el aviso de copyright y licencia.
- **Datos públicos (fuentes upstream):** los conjuntos de datos, metadatos y recursos consultados pertenecen a sus respectivas instituciones públicas y portales de origen en México, y se rigen por los términos de uso y licencias abiertas declarados en cada dataset (habitualmente *Libre Uso MX* o *Creative Commons*). `mcp-mexico` actúa únicamente como intermediario de consulta de solo lectura y no reclama propiedad sobre los datos recuperados.
- **Dependencias de terceros:** las librerías declaradas en [go.mod](go.mod) se distribuyen bajo sus respectivas licencias de código abierto.
