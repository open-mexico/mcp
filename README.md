<!-- PROJECT SHIELDS -->
[![Contributors][contributors-shield]][contributors-url]
[![Forks][forks-shield]][forks-url]
[![Stargazers][stars-shield]][stars-url]
[![Issues][issues-shield]][issues-url]
[![MIT License][license-shield]][license-url]
[![LinkedIn][linkedin-shield]][linkedin-url]

[![Go Version](https://img.shields.io/badge/Go-1.27%2B-00ADD8?style=flat-square&logo=go&logoColor=white)](go.mod)
[![MCP Protocol](https://img.shields.io/badge/MCP-2025--11--25%20%7C%202026--07--28-6B46C1?style=flat-square)](https://modelcontextprotocol.io)
[![Servidor en vivo](https://img.shields.io/badge/Servidor%20en%20vivo-mcp.open--mexico.com-2563EB?style=flat-square)](https://mcp.open-mexico.com)
[![Portales activos](https://img.shields.io/badge/Fuentes%20activas-27%20portales%20%28en%20expansi%C3%B3n%29-16A34A?style=flat-square)](#fuente-de-datos)
[![Transports](https://img.shields.io/badge/Transports-stdio%20%7C%20Streamable%20HTTP-0F766E?style=flat-square)](#instalacion-y-uso)

<br />
<div align="center">
  <img src="internal/server/web/open-mexico-logo.png" alt="Logo de Open México" width="110" />
  <h1>mcp-mexico 🇲🇽</h1>
  <p>
    <strong>Un solo servidor MCP para consultar todos los datos abiertos publicados en México desde tu asistente de IA.</strong>
    <br />
    Conecta Claude, ChatGPT, Cursor o VS Code en segundos con <code>https://mcp.open-mexico.com/mcp</code> (o en local por <code>stdio</code>) a <strong>27 fuentes públicas verificadas</strong> —sin registro, sin API keys y en expansión continua.
  </p>
  <p>
    <a href="https://mcp.open-mexico.com">🌐 Servidor en vivo</a>
    ·
    <a href="#instalacion-y-uso">🚀 Cómo empezar</a>
    ·
    <a href="#que-puedes-preguntar">💬 Ejemplos</a>
    ·
    <a href="#fuente-de-datos">📊 27 Fuentes</a>
    ·
    <a href="https://github.com/open-mexico/mcp/issues">🐛 Reportar error</a>
    ·
    <a href="https://github.com/open-mexico/mcp/issues">✨ Solicitar función</a>
  </p>
</div>

---

### 🧭 Índice rápido

[¿Cómo funciona?](#como-funciona) · [Abstract (English)](#abstract) · [Descripción](#descripcion) · [¿Qué puedes preguntar?](#que-puedes-preguntar) · [Objetivo](#objetivo) · [Características](#caracteristicas) · [Instalación y Uso](#instalacion-y-uso) · [Herramientas MCP](#herramientas-mcp) · [Fuente de Datos](#fuente-de-datos) · [FAQ](#faq) · [Ecosistema Open México](#ecosistema-open-mexico) · [Palabras Clave](#palabras-clave) · [Contribuir](#contribuir) · [Licencias](#licencias) · [Patrocinadores](#patrocinadores)

---

<a id="como-funciona"></a>
## ⚡ ¿Cómo funciona?

En lugar de entrar portal por portal y descargar archivos pesados a mano, conectas tu asistente de IA una sola vez a **`mcp-mexico`** y haces preguntas en español:

```mermaid
flowchart LR
    U["👤 Tu pregunta"] --> AI["🤖 Tu Asistente de IA (Claude, ChatGPT, Cursor, VS Code)"]
    AI <-->|"MCP (HTTP o stdio)"| MCP["🇲🇽 mcp-mexico — Busca, filtra y resume"]
    subgraph MX["27 fuentes oficiales de México (en expansión)"]
        direction TB
        F1["🏛️ Nacionales y Federales (datos.gob.mx, IMSS, Data México...)"]
        F2["🏙️ Estatales y Municipales (CDMX, Jalisco, Nuevo León, Puebla...)"]
        F3["🗺️ Geoespaciales y Académicas (SEDATU, UNAM, CentroGeo...)"]
    end
    MCP <-->|"Consulta en paralelo"| MX
```

---

<a id="abstract"></a>
## 🔑 Abstract (English)

**`mcp-mexico`** is an open-source, production-hardened **Model Context Protocol (MCP)** server written in **Go 1.27+** designed to serve as a **single unified entry point to discover and query all public open data published across Mexico** from Large Language Models (LLMs) and AI agents (Claude, ChatGPT, Cursor, VS Code, and remote HTTP clients — hosted live at **[https://mcp.open-mexico.com](https://mcp.open-mexico.com)** with stateless MCP endpoint `https://mcp.open-mexico.com/mcp` and agent manifest [`https://mcp.open-mexico.com/llms.txt`](https://mcp.open-mexico.com/llms.txt)). Rather than configuring separate integrations for every government portal, `mcp-mexico` continuously expands its catalog through modular `ToolProvider` integrations across federal, state, municipal, autonomous, and academic open-data sites.

Built with minimal dependencies on the official [`github.com/modelcontextprotocol/go-sdk`](https://github.com/modelcontextprotocol/go-sdk), its current active catalog provides **federated parallel search** (with opaque cursor pagination, k-way sorting, and facets), institution discovery, automatic multi-portal dataset resolution, tabular filtering/projection/deduplication, statistical column profiling, and bounded resource previews (`DataStore`, `CSV`, `TSV`, `JSON`, `GeoJSON`, `XLSX`, `ZIP`, with automatic `Windows-1252`/`UTF-16` → `UTF-8` transcoding) across **27 verified Mexican open-data sources (16 CKAN v3 + 3 DKAN + 3 GeoNode + 1 ArcGIS Hub + 1 OGC WFS + 1 Tesseract OLAP + 2 OpenAPI REST APIs)** (`datamx.io`, `datos.gob.mx`, IMSS, CDMX, Nuevo León, Jalisco, San Luis Potosí, Sonora, Coahuila, Quintana Roo, Veracruz, Xalapa, CentroGeo, UNISON, Puebla, Puebla Capital, Zapopan, IDE SEDATU, SIEG CDMX, ADMIDE Monterrey, CIGA UNAM, GEMA SECIHTI, Data México, SEI Puebla, and SPED Puebla). The server supports dual transports (**`stdio`** and stateless **Streamable HTTP** compatible with MCP `2025-11-25` and `2026-07-28`), token-efficient **`TOON`**, `JSON`, and `Markdown` outputs, opt-in PII-scrubbed Sentry observability, and defense-in-depth protections against SSRF, HTTP DoS, CSRF/Origin abuse, and indirect prompt injection.

---

<a id="descripcion"></a>
## 📍 Descripción

Buscar datos públicos en México suele significar abrir decenas de portales distintos, lidiar con archivos con codificaciones rotas y descargar hojas gigantes solo para revisar unas cuantas filas.

**`mcp-mexico`** resuelve eso con una idea simple: **un solo servidor MCP para consultar todos los datos abiertos publicados en México** directamente desde tu asistente de IA. Ya seas periodista de datos, investigador, estudiante, desarrollador cívico o simplemente quieras consultar información oficial, puedes hacer preguntas en lenguaje natural y dejar que tu IA busque, filtre y resuma los datos en vivo.

El catálogo está vivo y crece de forma continua mediante una arquitectura modular en **Go** (sin frameworks web externos y con solo 3 dependencias directas: [`go-sdk`](https://github.com/modelcontextprotocol/go-sdk), [`jsonschema-go`](https://github.com/google/jsonschema-go) y [`sentry-go`](https://github.com/getsentry/sentry-go) opcional). Hoy conecta **27 fuentes públicas verificadas (16 CKAN v3, 3 DKAN, 3 GeoNode, 1 ArcGIS Hub, 1 OGC WFS, 1 Tesseract OLAP y 2 APIs REST OpenAPI)** y está preparado para sumar progresivamente más fuentes oficiales del país.

### Ficha técnica rápida

| Atributo | Especificación |
| :--- | :--- |
| **Servidor público** | [https://mcp.open-mexico.com](https://mcp.open-mexico.com) (endpoint MCP: `https://mcp.open-mexico.com/mcp` · guía LLM: [`/llms.txt`](https://mcp.open-mexico.com/llms.txt)) |
| **Lenguaje** | Go `1.27+` (binario estático, imagen Docker `distroless/static` non-root) |
| **Protocolo** | Model Context Protocol (`2025-03-26`, `2025-11-25` y `2026-07-28` sessionless) |
| **Transportes** | `stdio` (local por defecto) y Streamable HTTP stateless (`/mcp`, `/healthz`, `/readyz`) |
| **Fuentes activas** | **27 fuentes integradas** (16 CKAN v3 + 3 DKAN + 3 GeoNode + 1 ArcGIS Hub + 1 OGC WFS + 1 Tesseract + 2 REST APIs) *(catálogo vivo en expansión continua)* |
| **Herramientas MCP** | `listar_portales`, `buscar_conjuntos_datos`, `listar_organizaciones`, `obtener_conjunto_datos`, `previsualizar_recurso`, `consultar_datos`, `resumir_recurso` |
| **Formatos tabulares** | `DataStore` (CKAN/DKAN), `CSV`, `TSV`, `JSON`, `GeoJSON`, `XLSX` y `ZIP` (transcodificación automática `Windows-1252` / `UTF-16` → `UTF-8`) |
| **Formatos de salida** | `toon` (por defecto, compacto para ahorrar tokens), `json` y `markdown` |
| **Observabilidad** | Sentry opt-in (`SENTRY_DSN`) sin PII; sin `/metrics` ni `/debug/pprof/` |
| **Licencia** | MIT |

---

<a id="que-puedes-preguntar"></a>
## 💬 ¿Qué puedes preguntarle a tu IA?

Una vez conectado `mcp-mexico` a Claude Desktop, Cursor o VS Code, puedes pedirle cosas como:

- *"¿Qué portales de datos abiertos de México tienes disponibles?"* → usa `listar_portales`.
- *"¿Qué dependencias publican datos sobre salud o movilidad en CDMX?"* → usa `listar_organizaciones`.
- *"Busca conjuntos estatales en formato XLSX actualizados desde 2025 sobre presupuesto e incluye facetas."* → usa `buscar_conjuntos_datos`.
- *"Muéstrame los recursos y cuáles tienen DataStore activo en el conjunto de asegurados del IMSS."* → usa `obtener_conjunto_datos`.
- *"Perfila las columnas, rangos de fechas y promedios del archivo Excel antes de filtrarlo."* → usa `resumir_recurso`.
- *"Filtra el recurso por `entidad='Jalisco'`, proyecta municipio y monto, y ordénalo de mayor a menor."* → usa `consultar_datos`.

---

<a id="objetivo"></a>
## 🎯 Objetivo

El objetivo central de **`mcp-mexico`** es permitir **consultar todos los datos abiertos publicados en México desde un solo servidor MCP**, sin obligar a las personas ni a los agentes de IA a conocer y configurar decenas de portales dispersos.

1. **Concentrar los datos públicos de México en un único punto de acceso:** sumar progresivamente portales nacionales, federales, estatales, municipales, organismos autónomos, estadísticos y académicos (integrando hoy 27 fuentes CKAN v3, DKAN, GeoNode, ArcGIS Hub, OGC WFS, Tesseract OLAP y OpenAPI REST federadas y ampliando la cobertura hacia nuevas plataformas y APIs públicas).
2. **Ahorrar tokens en cada consulta:** usar el formato tabular compacto **`TOON`** por defecto (además de `JSON` y `Markdown`) y vistas previas acotadas para no saturar la ventana de contexto del LLM.
3. **Seguridad por defecto en producción:** proteger al operador y al modelo frente a SSRF, inyección de prompts indirecta en metadatos públicos, ataques DoS/CSRF y fugas de PII.
4. **Arquitectura limpia, auditable y extensible:** facilitar la incorporación de nuevas fuentes oficiales de México (como INEGI, Banxico, datos.gob.mx u otros catálogos estatales y municipales) mediante `server.ToolProvider` sin cambiar la configuración del usuario final.

---

<a id="caracteristicas"></a>
## 🔍 Características

- 🔎 **Búsqueda federada en paralelo:** consulta simultáneamente las **27 fuentes activas** (o filtra por `ambito`, `formato_recurso` y rango de fechas) con ordenamiento *k-way* o *round-robin*, cursores opacos (`cursor` / `siguiente_cursor`), `incluir_facetas`, `conteo_por_portal` y reporte sanitizado de `errores_portales`.
- 🏛️ **Descubrimiento institucional y auto-resolución:** encuentra dependencias publicadoras con `listar_organizaciones` y consulta datasets o recursos usando `portal:id` o dejando que el servidor resuelva automáticamente el portal propietario en paralelo.
- 📊 **Análisis cuantitativo sin salir del chat:** filtra filas, proyecta columnas, ordena, extrae valores únicos (`consultar_datos`) y perfila tipos, nulos, rangos, promedios y top valores (`resumir_recurso`) sobre `DataStore`, `CSV`, `TSV`, `JSON`, `GeoJSON`, `XLSX` y `ZIP` con transcodificación automática `Windows-1252` / `UTF-16` → `UTF-8`.
- ⚡ **Optimizado para LLMs (`TOON`, `JSON` y `Markdown`):** salida **`toon`** por defecto para reducir el consumo de tokens, `json` para integración programática y `markdown` para lectura humana directa.
- 🔌 **Transporte dual y MCP `2026-07-28`:** funciona en modo **`stdio`** local (separación estricta `stdout`/`stderr`) y en **Streamable HTTP stateless** (`/mcp`, `/healthz`, `/readyz` y landing pública con soporte **WebMCP**, `/llms.txt`, `/robots.txt` y `/sitemap.xml`), incluyendo `OutputSchema` / `StructuredContent` (`SEP-2106`), `notifications/progress`, recursos URI (`mexico://...`), 3 prompts guiados y autocompletado nativo.
- 🛡️ **Seguridad y resiliencia de nivel producción:** protección SSRF con validación de IP en `DialContext` y `ControlContext`, defensa anti-*prompt injection* y escape Markdown/TOON, caché LRU + TTL acotada en entradas y memoria, *singleflight* anti-estampida y observabilidad opcional con Sentry sin PII.

<details>
<summary><strong>🔐 Ver detalles técnicos de seguridad, resiliencia y protocolo MCP</strong></summary>

#### Protocolo MCP `2026-07-28` y transporte
- **Modo `stdio` (por defecto):** separación estricta `stdout` (solo tramas JSON-RPC) / `stderr` (logs `log/slog`), drenado de respuestas en vuelo al cerrar `stdin` y `MaxLineLength` acotado.
- **Modo Streamable HTTP stateless:** expone `GET /` (landing y explorador WebMCP), `POST /mcp`, `GET /healthz` (liveness) y `GET /readyz` (readiness con fallback multi-portal, contexto desacoplado y caché de `5 s`), con drenado limpio durante `SIGTERM`.
- **Listo para MCP `2026-07-28`:** declara `Tool.Title`, `ToolAnnotations` (`readOnlyHint`, `idempotentHint`, `destructiveHint: false`, `openWorldHint`), `OutputSchema` y `StructuredContent` tipado (`SEP-2106`) en las 7 herramientas, restricciones `pattern` en `InputSchema`, notificaciones `notifications/progress` en búsquedas federadas, recursos y plantillas URI (`mexico://portales`, `mexico://portal/{portal}`, `mexico://conjunto/{portal}/{id}`), 3 prompts guiados (`explorar_tema_datos_abiertos`, `auditar_conjunto_datos`, `consultar_datos_cuantitativos`), autocompletado (`portal`, `formato`, `ambito`), `ServerCapabilities` explícitas sin `logging` deprecado (SEP-2577), soporte verificado para `server/discover` sessionless y `SetCacheable` (`5m` descubrimiento/estáticos, `1m` conjuntos).

#### Seguridad y defensa en profundidad
- **Protección SSRF en ambos clientes HTTP:** tanto el cliente principal JSON como las descargas tabulares desactivan variables de proxy (`Proxy: nil`), validan cada IP resuelta en `DialContext` y verifican el socket conectado en `ControlContext`, bloqueando rangos no globales IPv4/IPv6 (`0.0.0.0/8`, privadas, loopback, link-local/metadata, CGNAT, 6to4 relay `192.88.99.0/24`, NAT64, `::/96`, SIIT `::ffff:0:0:0/96`, 6to4, Teredo, ORCHID, site-local `fec0::/10`, documentación y benchmarking), rechazando `userinfo` y restringiendo puertos y tamaños (`256 KiB` texto, `2 MiB` comprimido con límites anti-*zip-bomb* en `XLSX`/`ZIP`).
- **Defensa contra Prompt Injection y exfiltración Markdown:** directiva explícita en `Instructions` que trata todo contenido externo como no confiable, sanitización completa de caracteres Unicode `Cf`/invisibles/BiDi, escape de imágenes/enlaces/HTML en `Markdown` (`EscapeMarkdownCell` / `EscapeMarkdownText`) y separadores `U+2028`/`U+2029` en `TOON`, validación SQL-safe de columnas en `DataStore`, validación de URLs (`http`/`https`) y topes estrictos de longitud y columnas (`máx. 50`).
- **Endurecimiento HTTP DoS y CSRF/Origin:** `ReadHeaderTimeout: 10s`, deadline de lectura acotado exclusivamente a la subida del body (`ResponseController.SetReadDeadline`, sin abortar herramientas lentas), `IdleTimeout: 60s`, `MaxHeaderBytes: 64 KiB`, `MaxRequestBodyBytes` (`413`), recuperación de panics segura para streams SSE (re-lanzando `http.ErrAbortHandler`), semáforo de concurrencia (`503`) antes de Sentry, rate limiting por IP con evicción LRU y bucketing IPv6 `/64`, unión segura de encabezados `X-Forwarded-For` solo desde `--trusted-proxies`, `http.CrossOriginProtection` + `--public-url` (`403 Forbidden`) y headers de seguridad (`CSP`, `CORP`, `Permissions-Policy`, `nosniff`, `DENY`, `no-referrer`, `Vary: Origin`).
- **Validación estricta en español:** rechaza parámetros inválidos como `IsError: true` sin filtrar URLs internas y bloquea operadores Solr peligrosos (`{!...}`, `*:*`, regex `/.../` y exceso de comodines).

#### Resiliencia, caché acotada y observabilidad segura
- **Cliente HTTP resiliente:** TLS 1.2+, máximo 3 redirecciones, deduplicación de peticiones idénticas concurrentes en vuelo (*singleflight* con cancelación por conteo de espera), pool HTTP afinado (`MaxIdleConnsPerHost: 16`, `MaxConnsPerHost: 32`), backoff exponencial con jitter, respeto a `Retry-After` y caché LRU + TTL acotada tanto por entradas (`500`) como por memoria (`32 MiB`) sin cachear respuestas `success: false`.
- **Observabilidad con Sentry opt-in (sin `/metrics` ni `/debug/pprof/`):** al configurar `SENTRY_DSN` / `--sentry-dsn`, reporta panics, fallos internos/upstream y *Performance Tracing* sin PII, con redacción automática de query strings y sin consumir cuota por errores `4xx`, `413`, `429` ni fallos parciales federados.

</details>

<details>
<summary><strong>🗂️ Ver estructura del proyecto</strong></summary>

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
│   │   ├── http.go             # Router Streamable HTTP, deadline de lectura del body, protección Host/rebinding y apagado con drenado
│   │   ├── landing.go          # Página raíz (/) memoizada + gzip, /styles.css, /theme.js, /app.js, /favicon.svg, /logo.png, /og-image.jpeg, /llms.txt, /robots.txt, /sitemap.xml
│   │   ├── middleware.go       # Rate limiter LRU+IPv6/64, TrustedProxies multi-XFF, CORS/Origin, concurrencia, headers
│   │   ├── observability.go    # Spans Sentry de baja cardinalidad, recuperación de panics y trazas JSONL por método MCP
│   │   ├── readiness.go        # Endpoints /healthz y /readyz con caché/coalescing de 5s y contexto desacoplado
│   │   ├── server.go           # Configuración del servidor MCP, capabilities explícitas y hooks multi-proveedor
│   │   ├── stdio.go            # Transporte stdio con drenado EOF y MaxLineLength acotado
│   │   └── web/                # Assets embebidos: landing.gohtml, landing.css, theme.js, landing.js, favicon.svg, open-mexico-logo.png, open-mexico-og.jpeg
│   ├── telemetry/
│   │   ├── devlog.go           # Escritor JSONL concurrente-seguro (0600 + rotación de 64 MiB) para trazas locales
│   │   └── sentry.go           # Inicialización Sentry, scrubbing recursivo de PII y clasificador multi-error
│   └── tools/
│       ├── adapter.go          # Interfaz unificada catalogAdapter (CKAN v3, DKAN 1/2, GeoNode 1/2, ArcGIS Hub, WFS, Tesseract y Puebla REST)
│       ├── mcp_helpers.go      # Registro genérico registerTool[In,Out], schemas, anotaciones, progreso y errores
│       ├── sanitize.go         # Sanitización Unicode Cf/URL/HTML y transcodificación Windows-1252/UTF-16 -> UTF-8
│       ├── portals.go          # Catálogo de las 27 fuentes activas y renderizado de listar_portales
│       ├── dkan.go             # Adaptadores DKAN 2 (API v1) y DKAN 1 (Drupal 7) para búsqueda, detalle y DataStore
│       ├── dkan_test.go        # Pruebas unitarias DKAN 1/2 y búsqueda federada mixta
│       ├── geonode.go          # Adaptadores GeoNode v2 (REST API v2 + ows_url) y GeoNode v1 (Tastypie) con recursos WFS CSV/GeoJSON
│       ├── geonode_test.go     # Pruebas unitarias GeoNode v1/v2 y búsqueda federada mixta
│       ├── arcgishub.go        # Adaptador ArcGIS Hub (DCAT-US 1.1 + Hub Download API v1 CSV/GeoJSON)
│       ├── wfs.go              # Adaptador OGC Web Feature Service (GetCapabilities XML + GetFeature CSV/GeoJSON)
│       ├── tesseract.go        # Adaptador Tesseract OLAP multidimensional (Data México /cubes y /data.csv|.jsonrecords)
│       ├── puebla_api.go       # Adaptadores REST JSON OpenAPI para SEI Puebla (Fichas/XLSX) y SPED Puebla (series anuales)
│       ├── ckan_models.go      # Estructuras JSON CKAN, flexSize, aliases de formato y extracción de errores 4xx/409
│       ├── ckan_render.go      # Renderizado TOON / JSON / Markdown para búsqueda, facetas y detalle
│       ├── ckan_provider.go    # Proveedor federado CKAN/DKAN, cursores, k-way merge, filtros y resolución multi-portal
│       ├── ckan_tabular.go     # Lector tabular directo acotado para CSV, TSV, JSON, GeoJSON, XLSX y ZIP
│       ├── ckan_preview.go     # Vista previa acotada con fallback automático DataStore -> archivo directo
│       ├── ckan_orgs.go        # Herramienta listar_organizaciones (descubrimiento de dependencias publicadoras)
│       ├── ckan_query.go       # Herramienta consultar_datos (filtrado, proyección, ordenamiento y valores distintos)
│       ├── ckan_summary.go     # Herramienta resumir_recurso (perfilado de tipos, nulos, rangos, promedio y top valores)
│       ├── ckan_resources.go   # Recursos (mexico://...), 3 prompts guiados, Complete por Ref y política de caché
│       ├── denue_models.go     # Modelos y catálogos estáticos (entidades y estratos) para INEGI DENUE v1
│       ├── denue_provider.go   # Proveedor opt-in INEGI DENUE v1 (4 herramientas denue_*, recurso, prompt y completions)
│       ├── denue_render.go     # Renderizado TOON / JSON / Markdown para resultados y fichas del DENUE
│       └── denue_provider_test.go # Pruebas unitarias offline de INEGI DENUE v1
├── scripts/
│   └── smoke.py                # Smoke test offline (stdio + HTTP 2025-11-25/2026-07-28 + --serve mock)
├── .dockerignore
├── .golangci.yml               # Configuración de linters estáticos
├── Dockerfile                  # Build multi-stage (distroless non-root + go mod verify)
├── LICENSE                     # Licencia MIT
├── Makefile                    # Targets de build, dev, smoke, check, lint, vuln, precommit y Docker
└── go.mod
```

</details>

---

<a id="instalacion-y-uso"></a>
<a id="cómo-usar"></a>
## 🚀 Instalación y Uso

### 1. Conexión inmediata al servidor público (sin instalar nada)

El servidor oficial en producción está disponible de forma gratuita y sin registro en **[https://mcp.open-mexico.com](https://mcp.open-mexico.com)**:

- **Endpoint MCP (Streamable HTTP stateless):** `https://mcp.open-mexico.com/mcp`
- **Especificación compacta para agentes (`llms.txt`):** `https://mcp.open-mexico.com/llms.txt`

Elige tu cliente de IA:

- **Claude.ai / Claude Desktop (Conector remoto):** abre *Configuración → Conectores → Agregar conector personalizado* y pega `https://mcp.open-mexico.com/mcp` *(o en `claude_desktop_config.json` vía `mcp-remote`)*:

```json
{
  "mcpServers": {
    "mcp-mexico": {
      "command": "npx",
      "args": ["-y", "mcp-remote", "https://mcp.open-mexico.com/mcp"]
    }
  }
}
```

- **ChatGPT (Conector remoto):** abre *Configuración → Conectores* (o *Aplicaciones* en modo desarrollador), añade un conector personalizado y pega `https://mcp.open-mexico.com/mcp`.

- **Cursor** (`.cursor/mcp.json`):

```json
{
  "mcpServers": {
    "mcp-mexico": {
      "url": "https://mcp.open-mexico.com/mcp"
    }
  }
}
```

- **VS Code** (`.vscode/mcp.json`):

```json
{
  "servers": {
    "mcp-mexico": {
      "type": "http",
      "url": "https://mcp.open-mexico.com/mcp"
    }
  }
}
```

- **Claude Code** (terminal):

```bash
claude mcp add --transport http mcp-mexico https://mcp.open-mexico.com/mcp
```

- **Gemini CLI** (`~/.gemini/settings.json`):

```json
{
  "mcpServers": {
    "mcp-mexico": {
      "httpUrl": "https://mcp.open-mexico.com/mcp"
    }
  }
}
```

- **Prueba rápida con `curl` (`MCP 2026-07-28`):**

```bash
curl -s https://mcp.open-mexico.com/healthz
curl -s -X POST https://mcp.open-mexico.com/mcp \
  -H 'Content-Type: application/json' \
  -H 'Accept: application/json, text/event-stream' \
  -H 'MCP-Protocol-Version: 2026-07-28' \
  -H 'Mcp-Method: server/discover' \
  -d '{"jsonrpc":"2.0","id":1,"method":"server/discover","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}}}'
```

---

### 2. Ejecución local por `stdio` (compilando desde código fuente)

Requisitos para compilar localmente: **Go 1.27+** *(opcional: Docker para contenedor `distroless`, Python 3 para `make smoke` y Node.js/`npx` para `make dev-inspect`)*.

```bash
git clone https://github.com/open-mexico/mcp.git
cd mcp
make build
```

Esto genera el binario estático en `./bin/mcp-mexico`. Reemplaza `/ruta/absoluta/a/bin/mcp-mexico` por la ruta real de tu binario:

- **Claude Desktop** (`claude_desktop_config.json`) o **Cursor** (`.cursor/mcp.json`):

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

- **VS Code** (`.vscode/mcp.json`):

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

También puedes ejecutarlo directamente desde terminal:

```bash
./bin/mcp-mexico --transport=stdio --format=toon
```

### 3. Autohospedaje HTTP y Docker

Si prefieres operar tu propia instancia remota (con landing pública, explorador **WebMCP**, `/llms.txt` y endpoint MCP stateless), configura `--public-url` / `MCP_PUBLIC_URL` con tu dominio público (por ejemplo `https://mcp.open-mexico.com` en producción):

```bash
./bin/mcp-mexico \
  --transport=http \
  --port=8080 \
  --public-url=https://mcp.open-mexico.com \
  --trusted-proxies=127.0.0.1/32
```

O con **Docker** (imagen multi-stage `distroless/static:nonroot` con `HEALTHCHECK` nativo):

```bash
make docker-build
docker run --rm -p 8080:8080 \
  -e MCP_PUBLIC_URL="https://mcp.open-mexico.com" \
  -e SENTRY_DSN="" \
  mcp-mexico:dev
```

*(Para pruebas locales en `http://localhost:8080`, omite `--public-url` / `MCP_PUBLIC_URL` y el servidor autodetectará el `Host` automáticamente).*

Verificación local rápida:

```bash
curl http://localhost:8080/healthz   # {"name":"mcp-mexico","status":"ok","version":"..."}
curl http://localhost:8080/readyz    # {"name":"mcp-mexico","status":"ready","version":"..."}
```

> [!NOTE]
> **Rutas HTTP expuestas:** `GET /` (landing + explorador WebMCP + JSON-LD), `GET /styles.css`, `GET /theme.js`, `GET /app.js`, `/favicon.svg`, `/logo.png`, `/og-image.jpeg`, `GET /llms.txt` (`/llm.txt` → `301`), `/robots.txt`, `/sitemap.xml`, `POST /mcp` (Streamable HTTP stateless), `GET /healthz` y `GET /readyz`.
>
> **Seguridad:** No se incluye autenticación HTTP integrada; en despliegues públicos coloca el servidor detrás de un reverse proxy (Caddy, Nginx, Traefik o Cloudflare) con TLS y control de acceso.

<details>
<summary><strong>🛠️ Comandos útiles de desarrollo y verificación (Makefile)</strong></summary>

```bash
# Ver todos los targets disponibles y variables de entorno
make help

# Servidor local en modo desarrollo (127.0.0.1:8080, race detector, debug logs, CORS, curl hints y trazas JSONL en ./logs/)
make dev

# Entorno local 100% offline respaldado por un mock CKAN local
make dev-mock

# Smoke test determinista offline (stdio + http + 2025-11-25 + 2026-07-28 + --healthcheck + Origin 403)
make smoke

# Gate completo de calidad (gofmt, go vet, go mod verify, linters, govulncheck, go test -race)
make check

# Gate estricto previo a commit (higiene git, go mod tidy -diff, lint, govulncheck obligatorio, go test -race y smoke E2E)
make precommit

# Sub-gates individuales de lint y escaneo de vulnerabilidades
make lint
make vuln

# Abrir MCP Inspector interactivo (requiere Node.js / npx)
make dev-inspect

# Generar binarios precompilados multiplataforma + SHA256SUMS.txt en ./dist/ (ignorado por Git)
make dist
```

</details>

<details>
<summary><strong>⚙️ Flags CLI y variables de entorno (12-Factor)</strong></summary>

| Flag | Default | Env / Descripción |
| :--- | :--- | :--- |
| `--version` | `false` | Imprime la versión del servidor y termina. |
| `--healthcheck` | `false` | Verifica `/healthz` local (código `0`/`1`, sin escribir en `stdout`; usado por Docker `HEALTHCHECK`). |
| `--transport` | `stdio` | Env: `MCP_TRANSPORT`. Transporte MCP: `stdio` o `http`. |
| `--host` | `""` | Env: `MCP_HOST`. Host/interfaz de escucha en modo `http` (vacío = todas). |
| `--port` | `8080` | Env: `PORT`. Puerto de escucha en modo `http`. |
| `--public-url` | `""` | Env: `MCP_PUBLIC_URL`. URL pública base para canonical, sitemap, `llms.txt` y snippets de instalación (ej. `https://mcp.open-mexico.com`; vacío = autodetectar de forma segura). |
| `--format` | `toon` | Env: `MCP_FORMAT`. Formato de salida por defecto: `toon`, `json` o `markdown`. |
| `--datamx-url` | `https://datamx.io` | Env: `DATAMX_BASE_URL`. Sobrescribe la URL base del portal `datamx` (validada fail-fast). |
| `--inegi-token` | `""` | Env: `INEGI_TOKEN`. Token compartido gratuito del Portal de Desarrolladores del INEGI (`https://www.inegi.org.mx/servicios/api_indicadores.html`); habilita simultáneamente **INEGI DENUE v1** (4 herramientas `denue_*`) e **INEGI Indicadores v2.0 BISE/BIE** (3 herramientas `inegi_*`). |
| `--inegi-denue-token` | `""` | Env: `INEGI_DENUE_TOKEN`. Override opcional de token específico solo para INEGI DENUE v1 (vacío = hereda `INEGI_TOKEN` si existe). |
| `--inegi-denue-url` | `https://www.inegi.org.mx` | Env: `INEGI_DENUE_BASE_URL`. Sobrescribe la URL base de la API INEGI DENUE v1 (validada fail-fast). |
| `--inegi-indicadores-token` | `""` | Env: `INEGI_INDICADORES_TOKEN`. Override opcional de token específico solo para INEGI Indicadores v2.0 BISE/BIE (vacío = hereda `INEGI_TOKEN` si existe). |
| `--inegi-indicadores-url` | `https://www.inegi.org.mx` | Env: `INEGI_INDICADORES_BASE_URL`. Sobrescribe la URL base de la API INEGI Indicadores v2.0 (validada fail-fast). |
| `--inegi-sakbe-token` | `""` | Env: `INEGI_SAKBE_TOKEN`. Token gratuito independiente para **INEGI Ruteo Sakbé v3.1** (generado en `https://gaia.inegi.org.mx/sakbe_v3.1/genera_token.jsp`); habilita las 5 herramientas `sakbe_*` (vacío = desactivado). |
| `--inegi-sakbe-url` | `https://gaia.inegi.org.mx` | Env: `INEGI_SAKBE_BASE_URL`. Sobrescribe la URL base de la API INEGI Sakbé v3.1 (validada fail-fast). |
| `--banxico-sie-token` | `""` | Env: `BANXICO_SIE_TOKEN`. Token gratuito `Bmx-Token` de **Banco de México SIE v1** (generado en `https://www.banxico.org.mx/SieAPIRest/service/v1/token`); habilita las 4 herramientas `banxico_*` (vacío = desactivado). |
| `--banxico-sie-url` | `https://www.banxico.org.mx` | Env: `BANXICO_SIE_BASE_URL`. Sobrescribe la URL base de la API SIE v1 de Banco de México (validada fail-fast). |
| `--portals` | `""` | Env: `MCP_PORTALS`. IDs de fuentes de datos abiertos a habilitar separados por coma (vacío = las 27 fuentes activas). |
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

</details>

---

<a id="herramientas-mcp"></a>
## 🧰 Herramientas MCP disponibles

Todas las herramientas son de solo lectura, devuelven errores en español como `IsError: true` (sin filtrar URLs internas) y aceptan el parámetro `formato` (`toon` | `json` | `markdown`).

| Herramienta | ¿Para qué sirve? |
| :--- | :--- |
| `listar_portales` | Lista las fuentes públicas de datos abiertos habilitadas en el servidor. |
| `buscar_conjuntos_datos` | Busca datasets en paralelo en las 27 fuentes (o en una sola) con filtros por ámbito, organización, etiqueta, formato, fechas, cursores y facetas. |
| `listar_organizaciones` | Descubre secretarías, dependencias e instituciones publicadoras con su slug (`organizacion_id`) y conteo de datasets. |
| `obtener_conjunto_datos` | Obtiene la ficha completa de un dataset (metadatos, licencia, etiquetas y recursos con `datastore_activo`), con auto-resolución multi-portal. |
| `previsualizar_recurso` | Devuelve una muestra tabular acotada (máx. 50 columnas × 50 filas) desde `DataStore` o archivo directo (`CSV`, `TSV`, `JSON`, `GeoJSON`, `XLSX`, `ZIP`). |
| `consultar_datos` | Filtra filas por igualdad exacta o texto libre, proyecta columnas, ordena y obtiene valores únicos (`distintos`) sin descargar todo el archivo. |
| `resumir_recurso` | Perfila columnas (`numero`, `fecha`, `booleano`, `texto`, `vacio`), nulos, valores únicos, mínimo, máximo, promedio y los 5 valores más frecuentes. |
| `denue_buscar_cerca` *(opt-in INEGI DENUE)* | Busca unidades económicas alrededor de una coordenada (`latitud`, `longitud`) en un radio de hasta `5,000` metros (requiere `INEGI_TOKEN` o `INEGI_DENUE_TOKEN`). |
| `denue_buscar` *(opt-in INEGI DENUE)* | Busca establecimientos por palabra clave, entidad (`00`–`32`), municipio, localidad, clave SCIAN y/o estrato de personal con paginación (`BuscarEntidad`, `Nombre` y `BuscarAreaActEstr`). |
| `denue_obtener_ficha` *(opt-in INEGI DENUE)* | Obtiene el detalle completo de un establecimiento del DENUE por su identificador numérico `id` (`Ficha`). |
| `denue_cuantificar` *(opt-in INEGI DENUE)* | Devuelve el conteo rápido de establecimientos por actividad SCIAN, área geográfica y estrato (`Cuantificar`). |
| `inegi_buscar_catalogo_indicadores` *(opt-in INEGI Indicadores)* | Busca sin consumir cuota HTTP en el catálogo curado de indicadores oficiales del INEGI (`BISE` y `BIE-BISE`: Población, PIB, IGAE, INPC, Desocupación ENOE, Vivienda, Educación, Seguridad; requiere `INEGI_TOKEN` o `INEGI_INDICADORES_TOKEN`). |
| `inegi_consultar_indicador` *(opt-in INEGI Indicadores)* | Consulta el dato más reciente (`recientes=true`) o serie histórica (`recientes=false`) de hasta 10 indicadores del INEGI con auto-resolución entre `BISE` y `BIE-BISE`. |
| `inegi_metadatos_indicador` *(opt-in INEGI Indicadores)* | Obtiene nombre (`CL_INDICATOR`), unidad (`CL_UNIT`), frecuencia (`CL_FREQ`), tema (`CL_TOPIC`) y última actualización de un indicador del INEGI. |
| `banxico_buscar_catalogo` *(opt-in Banxico SIE)* | Busca sin consumir cuota `Bmx-Token` en el catálogo curado de series frecuentes del SIE de Banco de México (tipo de cambio FIX, Tasa objetivo, TIIE, CETES, INPC/inflación, UDIS, remesas y reservas; requiere `BANXICO_SIE_TOKEN`). |
| `banxico_datos_oportunos` *(opt-in Banxico SIE)* | Obtiene el último dato publicado por Banco de México para hasta 20 series del SIE simultáneamente, con transformación porcentual opcional (`PorcObsAnt`, `PorcAnual`, `PorcAcumAnual`). |
| `banxico_serie_historica` *(opt-in Banxico SIE)* | Consulta observaciones históricas del SIE de Banco de México entre `fecha_inicio` y `fecha_fin` (`YYYY-MM-DD`). |
| `banxico_metadatos_series` *(opt-in Banxico SIE)* | Consulta título limpio, periodicidad, tipo de cifra, unidad y vigencia de hasta 20 series del SIE de Banco de México. |
| `sakbe_buscar_destinos` *(opt-in INEGI Sakbé)* | Busca ciudades, localidades, aeropuertos, puertos, fronteras y sitios turísticos en la Red Nacional de Caminos (`buscadestino`; requiere `INEGI_SAKBE_TOKEN`). |
| `sakbe_buscar_tramo_cercano` *(opt-in INEGI Sakbé)* | Localiza el tramo vial ruteable (`id_red`, `source`, `target`) más cercano a una coordenada `(latitud, longitud)` (`buscalinea`). |
| `sakbe_calcular_ruta` *(opt-in INEGI Sakbé)* | Calcula distancia, tiempo estimado, peajes de casetas por tipo de vehículo/ejes excedentes y gasto estimado de combustible (`optima`, `cuota` o `libre`, GeoJSON opcional). |
| `sakbe_itinerario_ruta` *(opt-in INEGI Sakbé)* | Devuelve el itinerario carretero paso a paso con giros y costo individual por caseta (`detalle_o`, `detalle_c`, `detalle_l`). |
| `sakbe_combustibles` *(opt-in INEGI Sakbé)* | Consulta los precios promedio de referencia por litro (`Magna`, `Premium`, `Diésel`) en INEGI Sakbé (`combustible`). |

<details>
<summary><strong>📖 Ver referencia completa de parámetros de las 7 herramientas MCP</strong></summary>

#### 1. `listar_portales`
Lista el catálogo local de portales de datos abiertos (CKAN v3, DKAN y GeoNode) habilitados en el servidor (`openWorldHint: false`).

| Parámetro | Tipo | Requerido | Descripción |
| :--- | :--- | :--- | :--- |
| `formato` | `string` | No | `toon`, `json` o `markdown`. |

#### 2. `buscar_conjuntos_datos`
Busca conjuntos de datos en **todos los portales activos en paralelo** (modo federado *best-effort* con ordenamiento *k-way* o *round-robin*, cursores opacos y facetas opcionales) o en un único portal si se especifica `portal` (paginación exacta).

| Parámetro | Tipo | Requerido | Descripción |
| :--- | :--- | :--- | :--- |
| `consulta` | `string` | No | Texto libre (máx. 500 caracteres; bloquea `{!`, `*:*`, regex `/.../` y >2 comodines). |
| `portal` | `string` | No | ID opcional del portal (ver `listar_portales`). |
| `ambito` | `string` | No | Filtra portales por nivel en modo federado: `nacional`, `federal`, `estatal`, `municipal` o `academico`. |
| `organizacion` | `string` | No | Slug o nombre de la organización publicadora (permite acentos y espacios; ver `listar_organizaciones`). |
| `etiqueta` | `string` | No | Etiqueta temática (permite acentos y espacios, ej. `salud pública`). |
| `formato_recurso` | `string` | No | Filtra conjuntos que contengan archivos en un formato específico (ej. `CSV`, `JSON`, `XLSX`, `GEOJSON`). |
| `modificado_desde` | `string` | No | Fecha mínima de actualización en formato ISO `YYYY-MM-DD`. |
| `modificado_hasta` | `string` | No | Fecha máxima de actualización en formato ISO `YYYY-MM-DD`. |
| `limite` | `int` | No | Resultados por página (default `5`, entre `1` y `50`). |
| `inicio` | `int` | No | Offset para paginación (default `0`, entre `0` y `10000`). |
| `cursor` | `string` | No | Cursor opaco (`siguiente_cursor`) para avanzar de página sin saltos en búsquedas federadas. |
| `orden` | `string` | No | Hasta 3 cláusulas `<campo> <asc\|desc>` (`score`, `metadata_modified`, `metadata_created`, `name`, `title`, `views_recent`). |
| `incluir_facetas` | `bool` | No | Si es `true`, agrega conteos de organizaciones, formatos y etiquetas frecuentes. |
| `formato` | `string` | No | `toon`, `json` o `markdown`. |

#### 3. `listar_organizaciones`
Descubre las secretarías, dependencias e instituciones publicadoras de un portal junto con su `id` (slug exacto para el filtro `organizacion`) y número de conjuntos publicados.

| Parámetro | Tipo | Requerido | Descripción |
| :--- | :--- | :--- | :--- |
| `portal` | `string` | No | ID del portal a consultar (por defecto `datamx` o el primer portal activo). |
| `busqueda` | `string` | No | Filtro de texto insensible a acentos por nombre, siglas o descripción (ej. `salud`, `movilidad`). |
| `limite` | `int` | No | Organizaciones a devolver (default `25`, entre `1` y `100`). |
| `inicio` | `int` | No | Offset para paginación (default `0`, entre `0` y `10000`). |
| `formato` | `string` | No | `toon`, `json` o `markdown`. |

#### 4. `obtener_conjunto_datos`
Obtiene la ficha completa de un conjunto de datos (`organizacion_id`, licencia, etiquetas y recursos con `datastore_activo`) en el portal indicado o **resuelve automáticamente en paralelo** entre todos los portales activos si se omite `portal`.

| Parámetro | Tipo | Requerido | Descripción |
| :--- | :--- | :--- | :--- |
| `id` | `string` | Sí | UUID, slug o identificador global `portal:id` (ej. `cdmx:afluencia-diaria-metro`). |
| `portal` | `string` | No | ID opcional del portal para consulta directa o desambiguación. |
| `max_recursos` | `int` | No | Límite de recursos devueltos (default `25`, entre `1` y `200`). |
| `formato` | `string` | No | `toon`, `json` o `markdown`. |

#### 5. `previsualizar_recurso`
Devuelve una vista previa tabular acotada (máx. `50` columnas y `50` filas) usando `DataStore` (con fallback automático al archivo directo si el DataStore no está activo) o descarga segura (`CSV`, `TSV`, `JSON`, `GeoJSON`, `XLSX` y `ZIP`).

| Parámetro | Tipo | Requerido | Descripción |
| :--- | :--- | :--- | :--- |
| `recurso_id` | `string` | Sí | UUID o identificador global `portal:recurso_id`. |
| `portal` | `string` | No | ID opcional del portal para consulta directa o desambiguación. |
| `limite` | `int` | No | Filas a devolver (default `10`, entre `1` y `50`). |
| `inicio` | `int` | No | Fila inicial para paginación (default `0`, entre `0` y `10000`). |
| `consulta` | `string` | No | Filtro de texto opcional (máx. 200 caracteres). |
| `formato` | `string` | No | `toon`, `json` o `markdown`. |

#### 6. `consultar_datos`
Filtra filas por igualdad exacta de columnas (`filtros`) o texto libre (`consulta`), proyecta un subconjunto de columnas (`campos`), ordena numérica o alfabéticamente (`orden`) y extrae combinaciones únicas (`distintos`) tanto en `DataStore` como en archivos directos (`CSV`, `TSV`, `JSON`, `GeoJSON`, `XLSX`, `ZIP`).

| Parámetro | Tipo | Requerido | Descripción |
| :--- | :--- | :--- | :--- |
| `recurso_id` | `string` | Sí | UUID o identificador global `portal:recurso_id`. |
| `portal` | `string` | No | ID opcional del portal (auto-resuelto si se omite). |
| `filtros` | `object` | No | Mapa `{columna: valor}` (máx. 10 pares, ej. `{"entidad":"Jalisco","anio":"2025"}`). |
| `consulta` | `string` | No | Filtro de texto libre sobre las filas (máx. 200 caracteres). |
| `campos` | `string[]` | No | Columnas específicas a proyectar para ahorrar tokens. |
| `orden` | `string` | No | Ordenamiento por columna: `<columna> asc` o `<columna> desc`. |
| `distintos` | `bool` | No | Si es `true`, elimina filas duplicadas (ideal para listar categorías o entidades únicas). |
| `limite` | `int` | No | Filas a devolver (default `20`, entre `1` y `100`). |
| `inicio` | `int` | No | Offset de filas (default `0`, entre `0` y `10000`). |
| `formato` | `string` | No | `toon`, `json` o `markdown`. |

#### 7. `resumir_recurso`
Perfila estructural y estadísticamente un recurso tabular: infiere el tipo de cada columna (`numero`, `fecha`, `booleano`, `texto`, `vacio`), contabiliza valores no nulos, nulos y únicos en la muestra, y calcula mínimo, máximo, promedio numérico y los 5 valores más frecuentes.

| Parámetro | Tipo | Requerido | Descripción |
| :--- | :--- | :--- | :--- |
| `recurso_id` | `string` | Sí | UUID o identificador global `portal:recurso_id`. |
| `portal` | `string` | No | ID opcional del portal (auto-resuelto si se omite). |
| `campos` | `string[]` | No | Subconjunto opcional de columnas a perfilar (por defecto hasta 50 columnas). |
| `max_filas_muestra` | `int` | No | Filas de muestra a analizar (default `200`, entre `10` y `500`). |
| `formato` | `string` | No | `toon`, `json` o `markdown`. |

</details>

---

<a id="fuente-de-datos"></a>
## 📊 Fuente de Datos

`mcp-mexico` sigue un **modelo de catálogo incremental**: su propósito es integrar progresivamente los distintos sitios y APIs de datos públicos de México dentro del mismo servidor MCP (incluyendo futuros providers para instituciones estadísticas, financieras, federales, estatales, municipales y organismos autónomos como INEGI, Banxico u otros portales públicos) para que siempre accedas a más datos sin cambiar de servidor.

En su cobertura actual, consume endpoints públicos de solo lectura de **CKAN v3** (`package_search`, `package_show`, `resource_show`, `datastore_search`, `/datastore/dump/{id}` y `status_show`), **DKAN 2.x** (`/api/1/search`, `/api/1/metastore/schemas/dataset/items/{id}`, `/api/1/metastore/schemas/distribution/items/{id}` y `/api/1/datastore/query/{id}`), **DKAN 1.x** (`current_package_list_with_resources`, `package_show`, `resource_show` y `/api/action/datastore/search.json`), **GeoNode v2** (`/api/v2/datasets/`, `/api/v2/datasets/{pk}`, `/api/v2/groups/` y GeoServer WFS incluyendo `ows_url` externo), **GeoNode v1** (`/api/layers/`, `/api/layers/{id}/`, `/api/groups/` y GeoServer WFS), **ArcGIS Hub** (`/api/feed/dcat-us/1.1.json`, `/api/search/v1/collections/dataset` y `/api/download/v1/items/{id}/csv`), **OGC WFS** (`GetCapabilities` XML y `GetFeature` CSV/GeoJSON), **Tesseract OLAP** (`/cubes`, `/data.csv` y `/data.jsonrecords`) y **APIs REST OpenAPI estatales** (`/api/v1/metadata`, `/api/v1/indicadores` y exportaciones `.xlsx`).

### Catálogo integrado actualmente (27 fuentes: 16 CKAN v3 + 3 DKAN + 3 GeoNode + 1 ArcGIS Hub + 1 OGC WFS + 1 Tesseract + 2 APIs REST)

| ID (`portal`) | Nombre | Plataforma | Ámbito | Entidad | URL base |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `datamx` | Datamx.io | `ckan` | Nacional | Nacional | `https://datamx.io` |
| `datos_gob_mx` | datos.gob.mx — Plataforma Nacional de Datos Abiertos (ATDT) | `ckan` | Federal | Nacional | `https://www.datos.gob.mx` |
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
| `sedatu` | IDE SEDATU — Infraestructura de Datos Espaciales | `geonode2` | Federal | Nacional | `https://ide.sedatu.gob.mx` |
| `sieg_cdmx` | SIEG CDMX — Sistema de Información Estadística y Geográfica | `geonode1` | Estatal | Ciudad de México | `https://sieg.cdmx.gob.mx` |
| `monterrey_ide` | ADMIDE Monterrey — Infraestructura de Datos Espaciales | `geonode2` | Municipal | Monterrey, Nuevo León | `https://admide.monterrey.gob.mx` |
| `ciga_unam` | CIGA UNAM — Geoportal Epidemiológico y Territorial | `arcgishub` | Académico | Nacional (UNAM) | `https://ciga-coronavirus-mexico-ciga-unam.hub.arcgis.com` |
| `gema` | GEMA — Geoportal Socioambiental (SECIHTI / CONAHCYT) | `wfs` | Federal | Nacional | `https://gema.conahcyt.mx` |
| `datamexico` | Data México — Secretaría de Economía | `tesseract` | Federal | Nacional | `https://www.economia.gob.mx/apidatamexico/tesseract` |
| `sei_puebla` | SEI Puebla — Sistema Estatal de Información (Fichas Municipales) | `puebla_sei` | Estatal | Puebla | `https://sei.puebla.gob.mx/fichas` |
| `sped_puebla` | SPED Puebla — Indicadores de Planeación y Evaluación del Desarrollo | `puebla_sped` | Estatal | Puebla | `https://sped.puebla.gob.mx` |

<details>
<summary><strong>ℹ️ URLs evaluadas y excluidas temporalmente del catálogo (auditoría de 78 sitios nacionales)</strong></summary>

- **Redundantes o ya cubiertas por una fuente activa:**
  - `https://transformaciondigital.sonora.gob.mx/direcciones/analisis-de-datos-y-estadistica`: incrusta o remite a `datos.sonora.gob.mx` (cubierto por `sonora`).
  - `https://datosabiertos.nl.gob.mx/`: portada institucional VÍA vinculada a `catalogodatos.nl.gob.mx` (cubierto por `nl`).
  - `https://repodatos.atdt.gob.mx/`: almacenamiento de archivos de `datos.gob.mx` (`403` Akamai en raíz; sus datos se consultan vía `datastore_search` y `/datastore/dump/{id}` en `datos_gob_mx`).
  - `https://datos.inah.gob.mx/datos-abiertos/`: descargas CSV estáticas sin API (`/data.json` `404`), federadas en `datos_gob_mx`.
  - `https://app.semovi.cdmx.gob.mx/visor_sitp/`: consumidor de `datos.cdmx.gob.mx` (`404 Not Found` en nginx).
- **Requieren token personal de registro (fuera del catálogo por defecto sin API keys):**
  - `https://www.inegi.org.mx/app/descarga/default.html`: el navegador de descarga masiva no expone catálogo DCAT público y las APIs REST BIE/BISE y DENUE requieren token personal de desarrollador.
- **Inaccesibles, TLS inválido, suspendidas o dadas de baja:**
  - `https://indicadores.cdmx.gob.mx/`: cadena TLS incompleta (falta certificado intermedio *GoDaddy G2*), rechazada por validación TLS estricta.
  - `https://datos.guadalajara.gob.mx/`: responde `401 Unauthenticated` en raíz y `404` en rutas CKAN, DKAN y DCAT (`mapas.guadalajara.gob.mx` sin DNS).
  - `https://pal-coneval.hub.arcgis.com/`: `410 Gone` en API v3, `404` en DCAT y `401 Unauthorized` en OGC Search tras la transición CONEVAL → INEGI.
  - `https://nuevoleon.opendatasoft.com/`: `404` (*"This domain could not be found - Huwise"*).
  - `https://historico.datos.gob.mx/` y `https://bicentenario.scjn.gob.mx/`: bloqueados con `403` por WAF (Akamai / Imperva Incapsula).
  - `https://datos.jalisco.gob.mx/` (`NXDOMAIN`), `https://mide.jalisco.gob.mx/` (`500`), `https://seplan.app.jalisco.gob.mx/indicadores` (`404`), `https://datos.bcs.gob.mx/` (`suspendedpage.cgi`), `http://datos.edomex.gob.mx/` (timeout TCP) y `http://datos.morelos.gob.mx/` (redirige a `/access-denied`).
- **Portales web o repositorios de descarga directa sin API pública de catálogo (34 sitios):**
  - `datos.hidalgo.gob.mx` (ruteo `/api/public` devuelve HTML estático con `0` datasets cargados), `sinav30.conagua.gob.mx:8080` (puerto no estándar `:8080` sin API abierta), `datos.monterrey.gob.mx` (SPA sin API abierta; la IDE municipal opera en `monterrey_ide`), `serviciosatlas.sgirpc.cdmx.gob.mx` (`atlas.cdmx.gob.mx`), `sgm.gob.mx/GeoInfoMexGobMx`, `transparenciapresupuestaria.gob.mx/Datos-Abiertos`, `cuentapublica.hacienda.gob.mx`, `comprasmx.buengobierno.gob.mx`, `plataformadetransparencia.org.mx`, `gob.mx/sesnsp`, `dgis.salud.gob.mx`, `sniiv.sedatu.gob.mx`, `consultapublicarnpdno.segob.gob.mx`, `portal.ine.mx`, `ine.mx`, `dgej.cjf.gob.mx`, `te.gob.mx/pie`, `labpoliticas.hidalgo.gob.mx`, `transparenciafiscal.jalisco.gob.mx`, `datosabiertos.queretaro.gob.mx`, `oaxaca.gob.mx` (transparencia y SEMOVI), `transparencia.yucatan.gob.mx`, `evaluacion.puebla.gob.mx`, `transparencia.sinaloa.gob.mx`, `bajacalifornia.gob.mx/sei`, `paz.guanajuato.gob.mx`, `transparencia.guanajuato.gob.mx`, `sicipms.chihuahua.gob.mx`, `portal.secogem.gob.mx`, `veracruz.gob.mx` (participación y finanzas PAE), `tizayuca.gob.mx/datos-abiertos` y `atotonilcodetula.gob.mx`.

</details>

---

<a id="faq"></a>
## ❓ Preguntas Frecuentes (FAQ)

- **¿Se agregarán más portales y fuentes de datos públicos de México?**
  Sí. La meta de `mcp-mexico` es que puedas consultar **todos los datos abiertos publicados en México desde un solo servidor MCP**. Las 27 fuentes actuales (16 CKAN v3, 3 DKAN, 3 GeoNode, 1 ArcGIS Hub, 1 OGC WFS, 1 Tesseract OLAP y 2 APIs REST OpenAPI) forman parte de un catálogo vivo al que se suman progresivamente nuevos portales y APIs públicas mexicanas sin cambiar tu configuración de cliente.
- **¿Necesito instalar algo, crear una cuenta o pedir una API key para usar `mcp-mexico`?**
  No. Puedes conectarte directamente al servidor público oficial en `https://mcp.open-mexico.com/mcp` sin instalar nada ni registrarte. Las 27 fuentes configuradas por defecto son públicas y de solo lectura; solo requieres una cuenta externa si autohospedas y decides activar opcionalmente `SENTRY_DSN` para monitoreo.
- **¿Qué formato de salida consume menos tokens en Claude, Cursor o ChatGPT?**
  `toon` (activo por defecto) serializa tablas y metadatos de forma más compacta que `json` o `markdown`, reduciendo el consumo de contexto del LLM.
- **¿Puedo limitar el servidor a un subconjunto de portales?**
  Sí. Usa `--portals=cdmx,imss,jalisco` (o la variable `MCP_PORTALS`) para habilitar únicamente los portales que necesites.
- **¿Es seguro exponer `mcp-mexico` en internet?**
  Incluye protección SSRF, anti-*prompt injection*, rate limiting LRU, `Origin`/CSRF `403` y límites de concurrencia, pero **no incluye autenticación integrada**. Para despliegues públicos, colócalo detrás de un reverse proxy con TLS y control de acceso.

---

<a id="ecosistema-open-mexico"></a>
## 🌐 Ecosistema Open México

`mcp-mexico` forma parte de **[Open México](https://github.com/open-mexico)**, una iniciativa de código abierto enfocada en facilitar el acceso a datos públicos y geográficos de México. Conoce nuestros otros proyectos:

- **[go-mexpost](https://github.com/open-mexico/go-mexpost):** microservicio backend ultrarrápido en Go con SQLite embebido para consultar códigos postales, colonias y geocodificación inversa de México.
- **[sepomex-db-generator](https://github.com/open-mexico/sepomex-db-generator):** pipeline ETL reproducible en Python que transforma los datos oficiales de SEPOMEX en bases SQLite y archivos GeoJSON listos para producción.
- **[mexico-geojson](https://github.com/open-mexico/mexico-geojson):** colección completa de archivos GeoJSON con la delimitación geográfica de los estados y colonias de México.
- **[Mexico-SHP](https://github.com/open-mexico/Mexico-SHP):** mapas vectoriales de los estados de México en formato Shapefile (`.shp`) listos para software GIS.

---

<a id="palabras-clave"></a>
## 🔑 Palabras Clave

- **Español (Datos Abiertos y MCP):** todos los datos abiertos de México, un solo servidor MCP, catálogo unificado de datos públicos de México, servidor MCP México, datos abiertos México, Open México, Model Context Protocol español, API CKAN v3 México, API DKAN México, API GeoNode México, búsqueda federada datos públicos, datamx.io, datos abiertos IMSS, datos abiertos CDMX, INFO CDMX, IDE SEDATU, SIEG CDMX, IIEG Jalisco, Nuevo León, Sonora, San Luis Potosí, Coahuila, Quintana Roo, Puebla, Puebla Capital, Zapopan, Veracruz, Xalapa, CentroGeo, UNISON, gobierno abierto, transparencia, tecnología cívica, agentes de IA, Claude Desktop, Cursor, VS Code, formato TOON.
- **English (AI Agents & Engineering):** all Mexico open data single MCP server, unified Mexican public data gateway, Mexico open data MCP server, Open Mexico, Model Context Protocol Go server, Mexican government open data API, CKAN v3 DKAN GeoNode federated search, LLM tools for public data, stateless Streamable HTTP MCP, stdio MCP server, Go 1.27, SSRF protection, indirect prompt injection defense, civic tech Mexico, TOON format.

---

<a id="contribuir"></a>
## 🤝 Contribuir

¡Las contribuciones de la comunidad son lo que hace crecer a Open México! Si quieres sumar un portal público, mejorar herramientas o corregir un bug:

1. **Revisa las guías:** lee [CONTRIBUTING.md](CONTRIBUTING.md), [AGENTS.md](AGENTS.md) y el [Código de Conducta](CODE_OF_CONDUCT.md) antes de abrir un pull request.
2. **Respeta las convenciones de idioma:** código Go, identificadores, comentarios, logs (`slog`) y commits en **inglés**; nombres/descripciones de herramientas MCP, salidas al LLM y `README.md` en **español**.
3. **Ejecuta el gate de verificación:** asegúrate de que `make precommit` (incluye `govulncheck`, linters, `go test -race` y `make smoke`) pase sin errores antes de abrir tu PR.
4. **Registra cambios visibles:** actualiza [CHANGELOG.md](CHANGELOG.md) bajo `[Unreleased]`.

### 🤖 Guía para IA (LLM Agents)

Si vas a usar agentes de IA para contribuir código en este repositorio, revisa primero **[AGENTS.md](AGENTS.md)** (arquitectura, invariantes de seguridad, reglas de `stdout`/`stderr` y pruebas requeridas).

<details>
<summary><strong>➕ Cómo agregar una nueva fuente de datos</strong></summary>

1. Crea un archivo nuevo en `internal/tools/` (por ejemplo `internal/tools/inegi.go`).
2. Implementa `server.ToolProvider` (`Register(s *mcp.Server) error`).
3. Reutiliza `*client.Client` (`GetJSONConditional` / `FetchPrefix`), `internal/format` (`toon`, `json`, `markdown`), `internal/telemetry.CaptureUpstreamError` y las anotaciones de solo lectura.
4. Registra el provider y su verificación de *readiness* en `cmd/mcp-mexico/main.go`.
5. Actualiza `README.md`, `AGENTS.md` y `CHANGELOG.md` en el mismo pull request.

</details>

### 🔒 Reporte de vulnerabilidades

No abras issues públicos para fallos de seguridad. Consulta [SECURITY.md](SECURITY.md) para reportar vulnerabilidades de forma privada vía **GitHub Security Advisories**.

---

<a id="licencias"></a>
## 📄 Licencias

- **Código fuente (`mcp-mexico`):** distribuido bajo la **[Licencia MIT](LICENSE)** (`Copyright (c) 2026 Open Mexico / mcp-mexico contributors`). Puedes usar, copiar, modificar, distribuir y desplegar el software libremente conservando el aviso de copyright y licencia.
- **Datos públicos (fuentes upstream):** los conjuntos de datos, metadatos y recursos consultados pertenecen a sus respectivas instituciones públicas y portales de origen en México, y se rigen por los términos de uso y licencias abiertas declarados en cada dataset (habitualmente *Libre Uso MX* o *Creative Commons*). `mcp-mexico` actúa únicamente como intermediario de consulta de solo lectura y no reclama propiedad sobre los datos recuperados.
- **Dependencias de terceros:** las librerías declaradas en [go.mod](go.mod) se distribuyen bajo sus respectivas licencias de código abierto.

---

## 🤗 Expresiones de Gratitud

- Comparte este proyecto con otros desarrolladores, periodistas, investigadores y entusiastas de los datos abiertos 🗣📢
- Da una estrella ⭐ al repositorio si te ha sido útil
- Propón nuevos portales públicos de México para seguir ampliando el catálogo 🇲🇽

**Made with ❤️ by [macarthuror](https://github.com/macarthuror) · [Open México](https://github.com/open-mexico)**

---

<a id="patrocinadores"></a>
## 💜 Patrocinadores

<div align="center">
  <p>
    <strong>Gracias a <a href="https://increde.mx">INCREDE (increde.mx)</a> por patrocinar este proyecto y la aportación del servidor</strong> que ayuda a mantener los datos abiertos de México accesibles para toda la comunidad.
  </p>
  <p>
    <a href="https://increde.mx">
      <img src="https://img.shields.io/badge/Patrocinado%20por-INCREDE%20%7C%20increde.mx-6B46C1?style=for-the-badge" alt="Patrocinado por INCREDE — increde.mx" />
    </a>
  </p>
  <p>
    <sub><a href="https://increde.mx">INCREDE</a> — Ingeniería de software a medida, inteligencia artificial empresarial, ciberseguridad y modernización tecnológica en México.</sub>
  </p>
</div>

<!-- MARKDOWN LINKS & IMAGES -->
[contributors-shield]: https://img.shields.io/github/contributors/open-mexico/mcp.svg?style=flat-square
[contributors-url]: https://github.com/open-mexico/mcp/graphs/contributors
[forks-shield]: https://img.shields.io/github/forks/open-mexico/mcp.svg?style=flat-square
[forks-url]: https://github.com/open-mexico/mcp/network/members
[stars-shield]: https://img.shields.io/github/stars/open-mexico/mcp.svg?style=flat-square
[stars-url]: https://github.com/open-mexico/mcp/stargazers
[issues-shield]: https://img.shields.io/github/issues/open-mexico/mcp.svg?style=flat-square
[issues-url]: https://github.com/open-mexico/mcp/issues
[license-shield]: https://img.shields.io/github/license/open-mexico/mcp.svg?style=flat-square
[license-url]: https://github.com/open-mexico/mcp/blob/main/LICENSE
[linkedin-shield]: https://img.shields.io/badge/-LinkedIn-black.svg?style=flat-square&logo=linkedin&colorB=555
[linkedin-url]: https://www.linkedin.com/in/macarthuror/
