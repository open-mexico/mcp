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
[![Fuentes activas](https://img.shields.io/badge/Fuentes%20activas-28%20portales%20%2B%204%20APIs%20oficiales%20%28en%20expansi%C3%B3n%29-16A34A?style=flat-square)](#fuente-de-datos)
[![Herramientas MCP](https://img.shields.io/badge/Herramientas%20MCP-hasta%2023%20%28solo%20lectura%29-0F766E?style=flat-square)](#herramientas-mcp)

<br />
<div align="center">
  <img src="internal/server/web/open-mexico-logo.png" alt="Logo de Open México" width="110" />
  <h1>mcp-mexico 🇲🇽</h1>
  <p>
    <strong>Un solo servidor MCP para consultar todos los datos abiertos publicados en México desde tu asistente de IA.</strong>
    <br />
    Conecta Claude, ChatGPT, Cursor o VS Code en segundos con <code>https://mcp.open-mexico.com/mcp</code> (o en local por <code>stdio</code>) a <strong>28 portales y catálogos públicos sin llave</strong> + <strong>4 APIs oficiales especializadas de INEGI y Banco de México</strong> —en expansión continua.
  </p>
  <p>
    <a href="https://mcp.open-mexico.com">🌐 Servidor en vivo</a>
    ·
    <a href="#instalacion-y-uso">🚀 Cómo empezar</a>
    ·
    <a href="#que-puedes-preguntar">💬 Ejemplos</a>
    ·
    <a href="#fuente-de-datos">📊 32 Fuentes</a>
    ·
    <a href="#herramientas-mcp">🧰 23 Herramientas</a>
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
    subgraph MX["Hasta 32 fuentes oficiales de México (en expansión)"]
        direction TB
        F1["🏛️ Nacionales y Federales (datos.gob.mx, IMSS, Data México...)"]
        F2["🏙️ Estatales y Municipales (CDMX, Jalisco, Nuevo León, Puebla...)"]
        F3["🗺️ Geoespaciales y Académicas (SEDATU, GEMA, UNAM, CentroGeo...)"]
        F4["📊 Economía, Negocios y Ruteo (INEGI Indicadores, DENUE, Sakbé y Banxico SIE)"]
    end
    MCP <-->|"Consulta en paralelo"| MX
```

---

<a id="abstract"></a>
## 🔑 Abstract (English)

**`mcp-mexico`** is an open-source, production-hardened **Model Context Protocol (MCP)** server written in **Go 1.27.5+** designed to serve as a **single unified entry point to discover and query all public open data published across Mexico** from Large Language Models (LLMs) and AI agents (Claude, ChatGPT, Cursor, VS Code, Claude Code, Gemini CLI, and remote HTTP clients — hosted live at **[https://mcp.open-mexico.com](https://mcp.open-mexico.com)** with stateless MCP endpoint `https://mcp.open-mexico.com/mcp` and agent manifest [`https://mcp.open-mexico.com/llms.txt`](https://mcp.open-mexico.com/llms.txt)). Rather than configuring separate integrations for every government portal, `mcp-mexico` continuously expands its catalog through modular `ToolProvider` integrations across federal, state, municipal, autonomous, statistical, financial, and academic open-data sites.

Built with minimal dependencies on the official [`github.com/modelcontextprotocol/go-sdk`](https://github.com/modelcontextprotocol/go-sdk), its active catalog integrates **up to 32 official Mexican data sources and 23 read-only Spanish MCP tools**:
- **28 zero-key federated public portals & APIs (7 tools)** across **11 platform adapters** (16 CKAN v3 + 3 DKAN + 3 GeoNode + 1 ArcGIS Hub + 1 ArcGIS REST + 1 OGC WFS + 1 Tesseract OLAP + 2 OpenAPI REST APIs: `datos.gob.mx`, `datamx.io`, Data México, IMSS, CDMX, Nuevo León, Jalisco, San Luis Potosí, Sonora, Coahuila, Quintana Roo, Veracruz, Xalapa, CentroGeo, UNISON, Puebla, Puebla Capital, Zapopan, IDE SEDATU, SIEG CDMX, ADMIDE Monterrey, CIGA UNAM, SGIRPC Atlas de Riesgos CDMX, GEMA SECIHTI, SEI Puebla, and SPED Puebla) with parallel search, opaque cursor pagination, k-way sorting, facets, institution discovery, tabular filtering/projection/deduplication, column profiling, and bounded previews (`DataStore`, `CSV`, `TSV`, `JSON`, `GeoJSON`, `XLSX`, `ZIP`, with automatic `Windows-1252`/`UTF-16` → `UTF-8` transcoding).
- **4 opt-in official token APIs (16 specialized tools):** **INEGI Indicadores v2.0 (`BISE` & `BIE-BISE`)**, **INEGI DENUE v1** (5+ million economic units), **Banco de México SIE v1** (exchange rates, policy rates, CETES, TIIE, inflation, UDIS, remittances, reserves), and **INEGI Sakbé v3.1** (Red Nacional de Caminos highway routing, toll booths, and fuel estimates).

The server supports dual transports (**`stdio`** and stateless **Streamable HTTP** compatible with MCP `2025-11-25` and `2026-07-28`), token-efficient **`TOON`**, `JSON`, and `Markdown` outputs, SSRF-safe TLS AIA intermediate certificate chasing, opt-in PII- and token-scrubbed Sentry observability, and defense-in-depth protections against SSRF, HTTP DoS, CSRF/Origin abuse, and indirect prompt injection.

---

<a id="descripcion"></a>
## 📍 Descripción

Buscar datos públicos en México suele significar abrir decenas de portales distintos, lidiar con archivos con codificaciones rotas, aprender múltiples APIs gubernamentales y descargar hojas gigantes solo para revisar unas cuantas cifras.

**`mcp-mexico`** resuelve eso con una idea simple: **un solo servidor MCP para consultar todos los datos abiertos publicados en México** directamente desde tu asistente de IA. Ya seas periodista de datos, economista, investigador, estudiante, desarrollador cívico o simplemente quieras consultar información oficial, puedes hacer preguntas en lenguaje natural y dejar que tu IA busque, filtre, cruce y resuma los datos en vivo.

El catálogo está vivo y crece de forma continua mediante una arquitectura modular en **Go** (sin frameworks web externos y con solo 3 dependencias directas: [`go-sdk`](https://github.com/modelcontextprotocol/go-sdk), [`jsonschema-go`](https://github.com/google/jsonschema-go) y [`sentry-go`](https://github.com/getsentry/sentry-go) opcional). Hoy integra **28 fuentes públicas abiertas sin llave** (16 CKAN v3, 3 DKAN, 3 GeoNode, 1 ArcGIS Hub, 1 ArcGIS REST, 1 OGC WFS, 1 Tesseract OLAP y 2 APIs REST OpenAPI) más **4 APIs oficiales especializadas** (**INEGI Indicadores v2.0**, **INEGI DENUE v1**, **Banco de México SIE v1** e **INEGI Ruteo Sakbé v3.1** — **hasta 32 fuentes y 23 herramientas MCP**), y sigue sumando progresivamente más fuentes oficiales del país.

### Ficha técnica rápida

| Atributo | Especificación |
| :--- | :--- |
| **Servidor público** | [https://mcp.open-mexico.com](https://mcp.open-mexico.com) (endpoint MCP: `https://mcp.open-mexico.com/mcp` · guía LLM: [`/llms.txt`](https://mcp.open-mexico.com/llms.txt)) |
| **Lenguaje** | Go `1.27.5+` (binario estático multiplataforma, imagen Docker `distroless/static` non-root) |
| **Protocolo** | Model Context Protocol (`2025-03-26`, `2025-11-25` y `2026-07-28` sessionless) + WebMCP en navegador |
| **Transportes** | `stdio` (local por defecto) y Streamable HTTP stateless (`/mcp`, `/healthz`, `/readyz`) |
| **Fuentes activas** | **28 portales abiertos** (16 CKAN v3 + 3 DKAN + 3 GeoNode + 1 ArcGIS Hub + 1 ArcGIS REST + 1 OGC WFS + 1 Tesseract + 2 REST APIs) **+ 4 APIs oficiales opt-in** (INEGI Indicadores, INEGI DENUE, Banxico SIE e INEGI Sakbé — **hasta 32 fuentes**, en expansión continua) |
| **Herramientas MCP** | **7 base** (`listar_portales`, `buscar_conjuntos_datos`, `listar_organizaciones`, `obtener_conjunto_datos`, `previsualizar_recurso`, `consultar_datos`, `resumir_recurso`) **+ 16 especializadas** (`denue_*`, `inegi_*`, `banxico_*`, `sakbe_*` — **hasta 23 herramientas**) |
| **Recursos y Prompts** | Hasta **7 recursos URI** (`mexico://...`) y **7 prompts guiados en español** con autocompletado nativo |
| **Formatos tabulares** | `DataStore` (CKAN/DKAN + `/datastore/dump`), `CSV`, `TSV`, `JSON`, `GeoJSON`, `XLSX` y `ZIP` (transcodificación automática `Windows-1252` / `UTF-16` → `UTF-8`) |
| **Formatos de salida** | `toon` (por defecto, compacto para ahorrar tokens), `json` y `markdown` + `StructuredContent` (`SEP-2106`) |
| **Observabilidad** | Sentry opt-in (`SENTRY_DSN`) sin PII, con redacción de tokens y *fingerprinting* por portal; sin `/metrics` ni `/debug/pprof/` |
| **Licencia** | MIT |

---

<a id="que-puedes-preguntar"></a>
## 💬 ¿Qué puedes preguntarle a tu IA?

Una vez conectado `mcp-mexico` a Claude, ChatGPT, Cursor o VS Code, puedes hacer consultas en español como:

- **Catálogo nacional, estatal y municipal (28 portales abiertos):**
  - *"¿Qué portales y plataformas de datos abiertos de México tienes disponibles?"* → usa `listar_portales`.
  - *"¿Qué dependencias publican datos sobre salud o movilidad en CDMX o datos.gob.mx?"* → usa `listar_organizaciones`.
  - *"Busca conjuntos federales y estatales en XLSX o CSV actualizados desde 2025 sobre presupuesto e incluye facetas."* → usa `buscar_conjuntos_datos`.
  - *"Perfila las columnas y filtra el recurso de asegurados del IMSS o comercio exterior en Data México para Jalisco."* → usa `obtener_conjunto_datos`, `resumir_recurso` y `consultar_datos`.
- **Economía, inflación y mercados financieros (Banco de México SIE e INEGI Indicadores):**
  - *"¿Cuál es el tipo de cambio FIX actual, la tasa objetivo de Banxico, CETES a 28 días, la UDI y las remesas más recientes?"* → usa `banxico_buscar_catalogo` y `banxico_datos_oportunos`.
  - *"Muéstrame la evolución de la inflación anual y el PIB trimestral de México en los últimos 3 años."* → usa `banxico_serie_historica` e `inegi_consultar_indicador`.
- **Negocios, empleos y territorio (INEGI DENUE):**
  - *"¿Cuántas farmacias o cafeterías hay registradas en Guadalajara o a 1 km del Ángel de la Independencia?"* → usa `denue_cuantificar` y `denue_buscar_cerca`.
- **Rutas carreteras, casetas y combustible (INEGI Sakbé v3.1):**
  - *"Calcula la ruta en automóvil de Ciudad de México a Monterrey por cuota vs. libre, con costo total de casetas y gasolina."* → usa `sakbe_buscar_destinos`, `sakbe_combustibles`, `sakbe_calcular_ruta` y `sakbe_itinerario_ruta`.

---

<a id="objetivo"></a>
## 🎯 Objetivo

El objetivo central de **`mcp-mexico`** es permitir **consultar todos los datos abiertos publicados en México desde un solo servidor MCP**, sin obligar a las personas ni a los agentes de IA a conocer y configurar decenas de portales y APIs dispersas.

1. **Concentrar los datos públicos de México en un único punto de acceso:** integrar en un mismo servidor catálogos nacionales, federales, estatales, municipales, geoespaciales, estadísticos, económicos y académicos (conectando hoy 28 portales abiertos más 4 APIs oficiales de INEGI y Banco de México, y sumando continuamente nuevas fuentes públicas del país).
2. **Ahorrar tokens en cada consulta:** usar el formato tabular compacto **`TOON`** por defecto (además de `JSON` y `Markdown`), catálogos curados sin gasto de cuota HTTP y vistas previas acotadas para no saturar la ventana de contexto del LLM.
3. **Seguridad por defecto en producción:** proteger al operador y al modelo frente a SSRF, inyección de prompts indirecta en metadatos públicos, ataques DoS/CSRF, fugas de PII y exposición accidental de tokens de API.
4. **Arquitectura limpia, auditable y extensible:** facilitar la incorporación continua de nuevas fuentes oficiales de México (organismos constitucionales autónomos, secretarías federales, congresos y más portales estatales/municipales) mediante `server.ToolProvider` sin cambiar la configuración del usuario final.

---

<a id="caracteristicas"></a>
## 🔍 Características

- 🔎 **Búsqueda federada en paralelo (28 portales y catálogos sin llave):** consulta simultáneamente **16 portales CKAN v3** (incluyendo `datos.gob.mx` con fallback `/datastore/dump`), **3 DKAN**, **3 GeoNode**, **1 ArcGIS Hub** (`CIGA UNAM`), **1 ArcGIS REST** (`SGIRPC Atlas de Riesgos CDMX`), **1 OGC WFS** (`GEMA SECIHTI`), **1 Tesseract OLAP** (`Data México`) y **2 APIs REST OpenAPI** (`SEI` y `SPED Puebla`) con ordenamiento *k-way* o *round-robin*, cursores opacos (`cursor` / `siguiente_cursor`), `incluir_facetas`, `conteo_por_portal` y `errores_portales` sanitizados.
- 🏦 **APIs oficiales de INEGI y Banco de México integradas (opt-in con tokens gratuitos):** un solo `INEGI_TOKEN` habilita **INEGI DENUE v1** (4 herramientas `denue_*` sobre 5+ millones de unidades económicas) e **INEGI Indicadores v2.0 `BISE`/`BIE-BISE`** (3 herramientas `inegi_*` con auto-resolución entre bancos); `BANXICO_SIE_TOKEN` habilita **Banco de México SIE v1** (4 herramientas `banxico_*`); e `INEGI_SAKBE_TOKEN` habilita **INEGI Ruteo Sakbé v3.1** (5 herramientas `sakbe_*` sobre la Red Nacional de Caminos).
- 🏛️ **Descubrimiento institucional y auto-resolución:** encuentra dependencias publicadoras con `listar_organizaciones` (con fallback automático a metadatos DCAT `publisher`/`author`) y consulta datasets o recursos usando `portal:id` o resolución automática en paralelo.
- 📊 **Análisis cuantitativo sin salir del chat:** filtra filas, proyecta columnas, ordena, extrae valores únicos (`consultar_datos`) y perfila tipos, nulos, rangos, promedios y top valores (`resumir_recurso`) sobre `DataStore`, `CSV`, `TSV`, `JSON`, `GeoJSON`, `XLSX` y `ZIP` con transcodificación automática `Windows-1252` / `UTF-16` → `UTF-8`.
- ⚡ **Optimizado para LLMs (`TOON`, `JSON` y `Markdown`):** salida **`toon`** por defecto para reducir el consumo de tokens, `json` para integración programática y `markdown` para lectura humana directa, junto con `OutputSchema` y `StructuredContent` tipado (`SEP-2106`).
- 🔌 **Transporte dual, MCP `2026-07-28` y WebMCP:** funciona en modo **`stdio`** local y en **Streamable HTTP stateless** (`/mcp`, `/healthz`, `/readyz` y landing pública responsiva con **WebMCP**, `/llms.txt`, `/robots.txt` y `/sitemap.xml`), exponiendo dinámicamente las APIs especializadas activas, hasta 7 recursos URI (`mexico://...`), 7 prompts guiados y autocompletado nativo.
- 🛡️ **Seguridad y resiliencia de nivel producción:** protección SSRF (`DialContext` + `ControlContext`), recuperación automática y segura de certificados TLS intermedios faltantes vía **RFC 5280 AIA chasing**, redacción estricta de tokens en URLs/headers/formularios, defensa anti-*prompt injection*, caché LRU + TTL aislada por SHA-256, *singleflight* anti-estampida y observabilidad con Sentry sin PII.

<details>
<summary><strong>🔐 Ver detalles técnicos de seguridad, resiliencia y protocolo MCP</strong></summary>

#### Protocolo MCP `2026-07-28` y transporte
- **Modo `stdio` (por defecto):** separación estricta `stdout` (solo tramas JSON-RPC) / `stderr` (logs `log/slog`), drenado de respuestas en vuelo al cerrar `stdin` y `MaxLineLength` acotado.
- **Modo Streamable HTTP stateless:** expone `GET /` (landing responsiva con menú Popover accesible y explorador WebMCP de palabras clave), `POST /mcp`, `GET /healthz` (liveness) y `GET /readyz` (readiness con fallback multi-portal, contexto desacoplado y caché de `5 s`, sin bloquearse por cuotas de APIs opt-in), con drenado limpio durante `SIGTERM`.
- **Listo para MCP `2026-07-28`:** declara `Tool.Title`, `ToolAnnotations` (`readOnlyHint`, `idempotentHint`, `destructiveHint: false`, `openWorldHint`), `OutputSchema` y `StructuredContent` tipado (`SEP-2106`) en las hasta 23 herramientas, restricciones `pattern` en `InputSchema`, notificaciones `notifications/progress` en búsquedas federadas, recursos y plantillas URI (`mexico://...`), hasta 7 prompts guiados, autocompletado multi-proveedor, `ServerCapabilities` explícitas sin `logging` deprecado (SEP-2577), soporte verificado para `server/discover` sessionless y `SetCacheable` (`5m` descubrimiento/estáticos, `1m` conjuntos).

#### Seguridad y defensa en profundidad
- **Protección SSRF en todos los clientes HTTP (incluyendo AIA TLS):** tanto el cliente principal JSON/XML/form como las descargas tabulares y el recuperador de certificados intermedios TLS desactivan proxies (`Proxy: nil`), validan cada IP resuelta en `DialContext` y verifican el socket conectado en `ControlContext`, bloqueando rangos no globales IPv4/IPv6 (`0.0.0.0/8`, privadas, loopback, link-local/metadata, CGNAT, 6to4 relay `192.88.99.0/24`, NAT64, `::/96`, SIIT `::ffff:0:0:0/96`, 6to4, Teredo, ORCHID, site-local `fec0::/10`, documentación y benchmarking), rechazando `userinfo` y restringiendo puertos y tamaños (`256 KiB` texto, `2 MiB` comprimido con límites anti-*zip-bomb* en `XLSX`/`ZIP`).
- **Redacción de credenciales y aislamiento de caché:** `client.RedactURL` y `telemetry` enmascaran automáticamente tokens embebidos en rutas (`/denue/v1/consulta/.../<token>`, `/indicadores/desarrolladores/jsonxml/.../<token>`), query params sensibles (`token`, `key`, `api_key`, `bmx-token`), encabezados (`Bmx-Token`) y secretos `POST` (`key` en Sakbé) en errores, logs `slog`, trazas JSONL y eventos Sentry, aislando las entradas de caché mediante digests SHA-256.
- **Defensa contra Prompt Injection y exfiltración Markdown:** directiva explícita en `Instructions` que trata todo contenido externo como no confiable, sanitización completa de caracteres Unicode `Cf`/invisibles/BiDi, escape de imágenes/enlaces/HTML en `Markdown` (`EscapeMarkdownCell` / `EscapeMarkdownText`) y separadores `U+2028`/`U+2029` en `TOON`, validación SQL-safe de columnas en `DataStore`, validación de URLs (`http`/`https`) y topes estrictos de longitud y columnas (`máx. 50`).
- **Endurecimiento HTTP DoS y CSRF/Origin:** `ReadHeaderTimeout: 10s`, deadline de lectura acotado exclusivamente a la subida del body (`ResponseController.SetReadDeadline`), `IdleTimeout: 60s`, `MaxHeaderBytes: 64 KiB`, `MaxRequestBodyBytes` (`413`), recuperación de panics segura para streams SSE, semáforo de concurrencia (`503`) antes de Sentry, rate limiting por IP con evicción LRU y bucketing IPv6 `/64`, unión segura de `X-Forwarded-For` solo desde `--trusted-proxies`, `http.CrossOriginProtection` + `--public-url` (`403 Forbidden`) y CSP estricta sin `'unsafe-inline'` ni `'unsafe-eval'`.

#### Resiliencia, TLS AIA, caché acotada y observabilidad segura
- **Cliente HTTP resiliente con TLS AIA chasing y circuit breaker por portal:** TLS 1.2+ con recuperación automática de certificados intermedios faltantes vía RFC 5280 `IssuingCertificateURL` (`internal/client/tls_aia.go`, agregados solo a `Intermediates`, nunca a `Roots`, manteniendo verificación fail-closed de SAN/SNI), *health checks* HTTP/2 (`SendPingTimeout: 5s`, `PingTimeout: 3s`), timeouts escalonados por etapa (`ResponseHeaderTimeout: 10s` con hasta 1 reintento ante *stalls* de cabeceras y 0 reintentos en timeouts de dial TCP/TLS), *circuit breaker* por portal con enfriamiento federado de `90s` y auto-recuperación *half-open*, normalización de dominios históricos retirados (`beta.inegi.org.mx` → `https://www.inegi.org.mx`), deduplicación *singleflight* en vuelo, backoff exponencial con jitter, respeto a `Retry-After` y caché LRU + TTL acotada por entradas (`500`) y memoria (`32 MiB`) sin cachear errores lógicos (`success: false`).
- **Observabilidad con Sentry opt-in (sin `/metrics` ni `/debug/pprof/`):** al configurar `SENTRY_DSN`, reporta panics, fallos internos/upstream y *Performance Tracing* sin PII, con atribución de herramienta `mcp_tool`, *fingerprinting* determinista por portal y host (`portal`, `upstream_host`), deduplicación por ventana de caída (`10m`, reactivada al recuperarse el portal), frames `InApp: true` normalizados y protección de cuota ante errores `4xx`, `413`, `429`, fallos parciales federados o enlaces externos rotos de terceros.

</details>

<details>
<summary><strong>🗂️ Ver estructura del proyecto</strong></summary>

```text
.
├── .github/
│   ├── dependabot.yml          # Actualizaciones semanales (gomod, github-actions, docker)
│   └── workflows/
│       └── ci.yml              # CI + CD keyless OIDC hacia Cloud Run (compatible con repos Git SHA-256)
├── cmd/
│   └── mcp-mexico/
│       ├── config.go           # Flags CLI, tokens opt-in (INEGI/Banxico) y validación fail-fast
│       ├── main.go             # Punto de entrada, registro modular de providers, Sentry, señales
│       └── main_test.go        # Pruebas unitarias aisladas de configuración, flags y --healthcheck
├── internal/
│   ├── client/
│   │   ├── cache.go            # Caché LRU + TTL acotada por entradas y presupuesto de bytes
│   │   ├── http.go             # Cliente HTTP GET/POST resiliente (SSRF, singleflight, reintentos, redacción)
│   │   ├── tls_aia.go          # Recuperación SSRF-safe de certificados intermedios TLS (RFC 5280 AIA)
│   │   └── telemetry.go        # Rastreador de cache hits/misses y request_id por contexto
│   ├── format/
│   │   ├── format.go           # Selección y validación de toon | json | markdown
│   │   ├── markdown.go         # Utilidades de renderizado y escape Markdown
│   │   └── toon.go             # Codificador TOON sin dependencias externas
│   ├── server/
│   │   ├── http.go             # Router Streamable HTTP, deadline del body, protección Host/rebinding y drenado
│   │   ├── landing.go          # Página raíz (/), /styles.css, /theme.js, /gtm-init.js, /app.js, /llms.txt, /robots.txt, /sitemap.xml
│   │   ├── middleware.go       # Rate limiter LRU+IPv6/64, TrustedProxies multi-XFF, CORS/Origin, concurrencia
│   │   ├── observability.go    # Spans Sentry de baja cardinalidad, recuperación de panics y trazas JSONL
│   │   ├── readiness.go        # Endpoints /healthz y /readyz con caché/coalescing de 5s
│   │   ├── server.go           # Configuración del servidor MCP, instrucciones dinámicas y hooks multi-proveedor
│   │   ├── stdio.go            # Transporte stdio con drenado EOF y MaxLineLength acotado
│   │   └── web/                # Assets embebidos: landing.gohtml, landing.css, theme.js, gtm-init.js, landing.js, iconos y OG
│   ├── telemetry/
│   │   ├── devlog.go           # Escritor JSONL concurrente-seguro (0600 + rotación de 64 MiB)
│   │   └── sentry.go           # Inicialización Sentry, scrubbing recursivo, fingerprinting por portal e InApp
│   └── tools/
│       ├── adapter.go          # Interfaz unificada catalogAdapter (10 plataformas de portales abiertos)
│       ├── mcp_helpers.go      # Registro genérico registerTool[In,Out], schemas, anotaciones y errores
│       ├── sanitize.go         # Sanitización Unicode Cf/URL/HTML y transcodificación Windows-1252/UTF-16 -> UTF-8
│       ├── portals.go          # Catálogo de las 27 fuentes abiertas sin llave y listar_portales
│       ├── dkan.go             # Adaptadores DKAN 2 (API v1) y DKAN 1 (Drupal 7)
│       ├── geonode.go          # Adaptadores GeoNode v2 (REST v2 + ows_url) y GeoNode v1 (Tastypie)
│       ├── arcgishub.go        # Adaptador ArcGIS Hub (DCAT-US 1.1 + Hub Download API v1 CSV/GeoJSON)
│       ├── wfs.go              # Adaptador OGC Web Feature Service (GetCapabilities XML + GetFeature)
│       ├── tesseract.go        # Adaptador Tesseract OLAP multidimensional (Data México)
│       ├── puebla_api.go       # Adaptadores REST JSON OpenAPI para SEI Puebla y SPED Puebla
│       ├── ckan_*.go           # Búsqueda federada, detalle, preview, consulta tabular, perfilado y recursos
│       ├── denue_*.go          # Proveedor opt-in INEGI DENUE v1 (4 herramientas denue_*)
│       ├── inegi_indicadores_*.go # Proveedor opt-in INEGI Indicadores v2.0 BISE/BIE-BISE (3 herramientas inegi_*)
│       ├── banxico_*.go        # Proveedor opt-in Banco de México SIE v1 (4 herramientas banxico_*)
│       └── sakbe_*.go          # Proveedor opt-in INEGI Ruteo Sakbé v3.1 (5 herramientas sakbe_*)
├── scripts/
│   ├── git-hooks/pre-commit    # Guard automático de higiene, gofmt y plantillas .gohtml
│   └── smoke.py                # Smoke test offline determinista (stdio + HTTP + mock local)
├── Dockerfile                  # Build multi-stage (distroless non-root + go mod verify)
├── Makefile                    # Targets de build, dist, dev, smoke, check, lint, vuln, precommit y Docker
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

### 2. Ejecución local por `stdio` (binarios precompilados o código fuente)

Puedes descargar un binario estático listo para usar desde **[GitHub Releases](https://github.com/open-mexico/mcp/releases)** (`macOS`, `Linux` y `Windows`, sin instalar Go) o compilarlo desde código fuente (**Go 1.27.5+**):

```bash
git clone https://github.com/open-mexico/mcp.git
cd mcp
make build
```

Esto genera el binario en `./bin/mcp-mexico`. Las **27 fuentes abiertas** funcionan sin ninguna variable adicional; si además quieres habilitar en tu entorno local las **4 APIs oficiales especializadas** (hasta **31 fuentes y 23 herramientas**), agrega tus tokens gratuitos oficiales en `env`:

- **Claude Desktop** (`claude_desktop_config.json`) o **Cursor** (`.cursor/mcp.json`):

```json
{
  "mcpServers": {
    "mcp-mexico": {
      "command": "/ruta/absoluta/a/bin/mcp-mexico",
      "args": ["--transport=stdio", "--format=toon"],
      "env": {
        "INEGI_TOKEN": "",
        "BANXICO_SIE_TOKEN": "",
        "INEGI_SAKBE_TOKEN": ""
      }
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
      "args": ["--transport=stdio", "--format=toon"],
      "env": {
        "INEGI_TOKEN": "",
        "BANXICO_SIE_TOKEN": "",
        "INEGI_SAKBE_TOKEN": ""
      }
    }
  }
}
```

*(Deja vacíos o elimina de `env` los tokens que no necesites: un solo `INEGI_TOKEN` activa tanto **INEGI DENUE v1** como **INEGI Indicadores v2.0 BISE/BIE**).*

---

### 3. Autohospedaje HTTP y Docker

Si prefieres operar tu propia instancia remota (con landing pública, explorador **WebMCP**, `/llms.txt` y endpoint MCP stateless), configura `--public-url` / `MCP_PUBLIC_URL` con tu dominio público y, opcionalmente, los tokens gratuitos de INEGI y Banxico:

```bash
./bin/mcp-mexico \
  --transport=http \
  --port=8080 \
  --public-url=https://mcp.open-mexico.com \
  --rate-limit=10 \
  --trusted-proxies=127.0.0.1/32
```

O con **Docker** (imagen multi-stage `distroless/static:nonroot` con `HEALTHCHECK` nativo):

```bash
make docker-build
docker run --rm -p 8080:8080 \
  -e MCP_PUBLIC_URL="https://mcp.open-mexico.com" \
  -e INEGI_TOKEN="" \
  -e BANXICO_SIE_TOKEN="" \
  -e INEGI_SAKBE_TOKEN="" \
  -e SENTRY_DSN="" \
  mcp-mexico:dev
```

*(Para pruebas locales en `http://localhost:8080`, omite `MCP_PUBLIC_URL` y el servidor autodetectará el `Host` de forma segura).*

Verificación local rápida:

```bash
curl http://localhost:8080/healthz   # {"name":"mcp-mexico","status":"ok","version":"..."}
curl http://localhost:8080/readyz    # {"name":"mcp-mexico","status":"ready","version":"..."}
```

> [!NOTE]
> **Rutas HTTP expuestas:** `GET /` (landing + explorador de catálogo + WebMCP + JSON-LD), `GET /styles.css`, `GET /theme.js`, `GET /gtm-init.js`, `GET /app.js`, `/favicon.svg`, `/logo.png`, `/og-image.jpeg`, `GET /llms.txt` (`/llm.txt` → `301`), `/robots.txt`, `/sitemap.xml`, `POST /mcp` (Streamable HTTP stateless), `GET /healthz` y `GET /readyz`.
>
> **Seguridad:** No se incluye autenticación HTTP integrada; en despliegues públicos coloca el servidor detrás de un reverse proxy (Caddy, Nginx, Traefik, Cloud Run o Cloudflare) con TLS y control de acceso.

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

# Instalar hook pre-commit automático de Git
make install-hooks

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
| `--portals` | `""` | Env: `MCP_PORTALS`. IDs de fuentes de datos abiertos a habilitar separados por coma (vacío = las 28 fuentes activas). |
| `--federated-timeout` | `8s` | Timeout máximo para búsquedas y resoluciones federadas en múltiples portales. |
| `--http-timeout` | `15s` | Timeout por petición HTTP hacia APIs públicas (`ResponseHeaderTimeout: 10s` admite hasta 1 reintento; timeouts de dial TCP/TLS no se reintentan). |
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
## 🧰 Herramientas MCP disponibles (hasta 23 herramientas)

Todas las herramientas son de solo lectura (`readOnlyHint: true`, `destructiveHint: false`), devuelven errores en español como `IsError: true` (sin filtrar URLs internas ni secretos), exponen `OutputSchema` + `StructuredContent` (`SEP-2106`) y aceptan el parámetro `formato` (`toon` | `json` | `markdown`).

| Grupo | Herramienta | ¿Para qué sirve? |
| :--- | :--- | :--- |
| **Catálogo federado y análisis tabular** *(siempre activas · 27 fuentes)* | `listar_portales` | Lista las fuentes públicas de datos abiertos habilitadas con su plataforma, ámbito, entidad y URL base. |
| **Catálogo federado y análisis tabular** | `buscar_conjuntos_datos` | Busca datasets en paralelo en las 27 fuentes (o en una sola) con filtros por ámbito, organización, etiqueta, formato, fechas, cursores y facetas. |
| **Catálogo federado y análisis tabular** | `listar_organizaciones` | Descubre secretarías, dependencias y grupos temáticos publicadores con su slug (`organizacion_id`) y conteo de datasets. |
| **Catálogo federado y análisis tabular** | `obtener_conjunto_datos` | Obtiene la ficha completa de un dataset (metadatos, licencia, etiquetas y recursos con `datastore_activo`), con auto-resolución multi-portal. |
| **Catálogo federado y análisis tabular** | `previsualizar_recurso` | Devuelve una muestra tabular acotada (máx. 50 columnas × 50 filas) desde `DataStore` o archivo directo (`CSV`, `TSV`, `JSON`, `GeoJSON`, `XLSX`, `ZIP`). |
| **Catálogo federado y análisis tabular** | `consultar_datos` | Filtra filas por igualdad exacta o texto libre, proyecta columnas, ordena y obtiene valores únicos (`distintos`) sin descargar todo el archivo. |
| **Catálogo federado y análisis tabular** | `resumir_recurso` | Perfila columnas (`numero`, `fecha`, `booleano`, `texto`, `vacio`), nulos, valores únicos, mínimo, máximo, promedio y los 5 valores más frecuentes. |
| **INEGI DENUE v1** *(opt-in · `INEGI_TOKEN` / `INEGI_DENUE_TOKEN`)* | `denue_buscar_cerca` | Busca unidades económicas alrededor de una coordenada (`latitud`, `longitud`) en un radio de hasta `5,000` metros. |
| **INEGI DENUE v1** | `denue_buscar` | Busca establecimientos por palabra clave, entidad (`00`–`32`), municipio, localidad, clave SCIAN y/o estrato de personal con paginación. |
| **INEGI DENUE v1** | `denue_obtener_ficha` | Obtiene el detalle completo de un establecimiento del DENUE por su identificador numérico `id` (`Ficha`). |
| **INEGI DENUE v1** | `denue_cuantificar` | Devuelve el conteo rápido de establecimientos por actividad SCIAN, área geográfica y estrato (`Cuantificar`). |
| **INEGI Indicadores v2.0** *(opt-in · `INEGI_TOKEN` / `INEGI_INDICADORES_TOKEN`)* | `inegi_buscar_catalogo_indicadores` | Busca sin consumir cuota HTTP en el catálogo curado de indicadores oficiales del INEGI (`BISE` y `BIE-BISE`: Población, PIB, IGAE, INPC, Desocupación ENOE, Vivienda, Educación, Seguridad). |
| **INEGI Indicadores v2.0** | `inegi_consultar_indicador` | Consulta el dato más reciente (`recientes=true`) o serie histórica (`recientes=false`) de hasta 10 indicadores del INEGI con auto-resolución entre `BISE` y `BIE-BISE`. |
| **INEGI Indicadores v2.0** | `inegi_metadatos_indicador` | Obtiene nombre (`CL_INDICATOR`), unidad (`CL_UNIT`), frecuencia (`CL_FREQ`), tema (`CL_TOPIC`) y última actualización de un indicador del INEGI. |
| **Banco de México SIE v1** *(opt-in · `BANXICO_SIE_TOKEN`)* | `banxico_buscar_catalogo` | Busca sin consumir cuota `Bmx-Token` en el catálogo curado de series frecuentes del SIE (tipo de cambio FIX, Tasa objetivo, TIIE, CETES, INPC/inflación, UDIS, salarios, remesas y reservas). |
| **Banco de México SIE v1** | `banxico_datos_oportunos` | Obtiene el último dato publicado por Banco de México para hasta 20 series del SIE simultáneamente, con transformación porcentual opcional (`PorcObsAnt`, `PorcAnual`, `PorcAcumAnual`). |
| **Banco de México SIE v1** | `banxico_serie_historica` | Consulta observaciones históricas del SIE de Banco de México entre `fecha_inicio` y `fecha_fin` (`YYYY-MM-DD`). |
| **Banco de México SIE v1** | `banxico_metadatos_series` | Consulta título limpio, periodicidad, tipo de cifra, unidad y vigencia de hasta 20 series del SIE de Banco de México. |
| **INEGI Ruteo Sakbé v3.1** *(opt-in · `INEGI_SAKBE_TOKEN`)* | `sakbe_buscar_destinos` | Busca ciudades, localidades, aeropuertos, puertos, fronteras y sitios turísticos en la Red Nacional de Caminos (`buscadestino`). |
| **INEGI Ruteo Sakbé v3.1** | `sakbe_buscar_tramo_cercano` | Localiza el tramo vial ruteable (`id_red`, `source`, `target`) más cercano a una coordenada `(latitud, longitud)` (`buscalinea`). |
| **INEGI Ruteo Sakbé v3.1** | `sakbe_calcular_ruta` | Calcula distancia, tiempo estimado, peajes de casetas por tipo de vehículo/ejes excedentes y gasto estimado de combustible (`optima`, `cuota` o `libre`, GeoJSON opcional). |
| **INEGI Ruteo Sakbé v3.1** | `sakbe_itinerario_ruta` | Devuelve el itinerario carretero paso a paso con giros y costo individual por caseta (`detalle_o`, `detalle_c`, `detalle_l`). |
| **INEGI Ruteo Sakbé v3.1** | `sakbe_combustibles` | Consulta los precios promedio de referencia por litro (`Magna`, `Premium`, `Diésel`) en INEGI Sakbé (`combustible`). |

<details>
<summary><strong>📖 Ver referencia completa de parámetros de las 23 herramientas, recursos URI y prompts guiados</strong></summary>

### A. Catálogo federado y análisis tabular (7 herramientas base)

#### 1. `listar_portales`
Lista el catálogo local de fuentes abiertas (`ckan`, `dkan2`, `dkan1`, `geonode2`, `geonode1`, `arcgishub`, `wfs`, `tesseract`, `puebla_sei`, `puebla_sped`) habilitadas en el servidor (`openWorldHint: false`).

| Parámetro | Tipo | Requerido | Descripción |
| :--- | :--- | :--- | :--- |
| `formato` | `string` | No | `toon`, `json` o `markdown`. |

#### 2. `buscar_conjuntos_datos`
Busca conjuntos de datos en **todas las fuentes abiertas activas en paralelo** (modo federado *best-effort* con ordenamiento *k-way* o *round-robin*, cursores opacos y facetas opcionales) o en una única fuente si se especifica `portal` (paginación exacta).

| Parámetro | Tipo | Requerido | Descripción |
| :--- | :--- | :--- | :--- |
| `consulta` | `string` | No | Texto libre (máx. 500 caracteres; bloquea `{!`, `*:*`, regex `/.../` y >2 comodines). |
| `portal` | `string` | No | ID opcional de la fuente (ver `listar_portales`). |
| `ambito` | `string` | No | Filtra fuentes por nivel en modo federado: `nacional`, `federal`, `estatal`, `municipal` o `academico`. |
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
Descubre las secretarías, dependencias, instituciones y grupos temáticos publicadores de una fuente junto con su `id` (slug exacto para el filtro `organizacion`) y número de conjuntos publicados.

| Parámetro | Tipo | Requerido | Descripción |
| :--- | :--- | :--- | :--- |
| `portal` | `string` | No | ID de la fuente a consultar (por defecto `datamx` o la primera fuente activa). |
| `busqueda` | `string` | No | Filtro de texto insensible a acentos por nombre, siglas o descripción (ej. `salud`, `movilidad`). |
| `limite` | `int` | No | Organizaciones a devolver (default `25`, entre `1` y `100`). |
| `inicio` | `int` | No | Offset para paginación (default `0`, entre `0` y `10000`). |
| `formato` | `string` | No | `toon`, `json` o `markdown`. |

#### 4. `obtener_conjunto_datos`
Obtiene la ficha completa de un conjunto de datos (`organizacion_id`, licencia, etiquetas y recursos con `datastore_activo`) en el portal indicado o **resuelve automáticamente en paralelo** entre todas las fuentes activas si se omite `portal`.

| Parámetro | Tipo | Requerido | Descripción |
| :--- | :--- | :--- | :--- |
| `id` | `string` | Sí | UUID, slug o identificador global `portal:id` (ej. `cdmx:afluencia-diaria-metro`). |
| `portal` | `string` | No | ID opcional del portal para consulta directa o desambiguación. |
| `max_recursos` | `int` | No | Límite de recursos devueltos (default `25`, entre `1` y `200`). |
| `formato` | `string` | No | `toon`, `json` o `markdown`. |

#### 5. `previsualizar_recurso`
Devuelve una vista previa tabular acotada (máx. `50` columnas y `50` filas) usando `DataStore` (con fallback automático a `/datastore/dump` o archivo directo) o descarga segura (`CSV`, `TSV`, `JSON`, `GeoJSON`, `XLSX` y `ZIP`).

| Parámetro | Tipo | Requerido | Descripción |
| :--- | :--- | :--- | :--- |
| `recurso_id` | `string` | Sí | UUID o identificador global `portal:recurso_id`. |
| `portal` | `string` | No | ID opcional del portal para consulta directa o desambiguación. |
| `limite` | `int` | No | Filas a devolver (default `10`, entre `1` y `50`). |
| `inicio` | `int` | No | Fila inicial para paginación (default `0`, entre `0` y `10000`). |
| `consulta` | `string` | No | Filtro de texto opcional (máx. 200 caracteres). |
| `formato` | `string` | No | `toon`, `json` o `markdown`. |

#### 6. `consultar_datos`
Filtra filas por igualdad exacta de columnas (`filtros`) o texto libre (`consulta`), proyecta un subconjunto de columnas (`campos`), ordena numérica o alfabéticamente (`orden`) y extrae combinaciones únicas (`distintos`) en `DataStore`, adaptadores REST/OLAP y archivos directos (`CSV`, `TSV`, `JSON`, `GeoJSON`, `XLSX`, `ZIP`).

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

---

### B. INEGI DENUE v1 — Unidades Económicas (4 herramientas opt-in)

#### 8. `denue_buscar_cerca`
| Parámetro | Tipo | Requerido | Descripción |
| :--- | :--- | :--- | :--- |
| `latitud` | `number` | Sí | Latitud decimal del punto central (ej. `19.4326`). |
| `longitud` | `number` | Sí | Longitud decimal del punto central (ej. `-99.1332`). |
| `condicion` | `string` | No | Palabras clave separadas por coma o `todos` (default `todos`). |
| `metros` | `int` | No | Radio de búsqueda en metros (`1` a `5000`, default `500`). |
| `limite` | `int` | No | Máximo de establecimientos (`1` a `50`, default `10`). |
| `formato` | `string` | No | `toon`, `json` o `markdown`. |

#### 9. `denue_buscar`
| Parámetro | Tipo | Requerido | Descripción |
| :--- | :--- | :--- | :--- |
| `condicion` | `string` | No | Palabra(s) clave o `todos` (default `todos`). |
| `entidad` | `string` | No | Clave INEGI de 2 dígitos (`00` nacional, `01`–`32` estados; default `00`). |
| `municipio` | `string` | No | Clave municipal de 3 dígitos (ej. `015`) o `0`. |
| `localidad` | `string` | No | Clave de localidad de 4 dígitos (ej. `0001`) o `0`. |
| `actividad` | `string` | No | Clave SCIAN de 2, 3, 4 o 6 dígitos (ej. `722511`) o `0`. |
| `estrato` | `int` | No | Personal ocupado: `0` todos, `1` (`0-5`), `2` (`6-10`), `3` (`11-30`), `4` (`31-50`), `5` (`51-100`), `6` (`101-250`), `7` (`251+`). |
| `solo_nombre` | `bool` | No | Si es `true`, busca coincidencias solo en nombre o razón social. |
| `inicio` | `int` | No | Registro inicial base 1 para paginación (`1` a `100000`, default `1`). |
| `limite` | `int` | No | Establecimientos por página (`1` a `50`, default `10`). |
| `formato` | `string` | No | `toon`, `json` o `markdown`. |

#### 10. `denue_obtener_ficha`
| Parámetro | Tipo | Requerido | Descripción |
| :--- | :--- | :--- | :--- |
| `id` | `string` | Sí | Identificador numérico único del establecimiento en el DENUE. |
| `formato` | `string` | No | `toon`, `json` o `markdown`. |

#### 11. `denue_cuantificar`
| Parámetro | Tipo | Requerido | Descripción |
| :--- | :--- | :--- | :--- |
| `actividad` | `string` | No | Clave SCIAN de 2 a 6 dígitos o `0` para todas (default `0`). |
| `area_geografica` | `string` | No | `0` (nacional), 2 dígitos (entidad), 5 dígitos (municipio) o 9 dígitos (localidad). |
| `estrato` | `int` | No | Estrato de personal ocupado (`0` a `7`, default `0`). |
| `formato` | `string` | No | `toon`, `json` o `markdown`. |

---

### C. INEGI Indicadores v2.0 — Bancos BISE y BIE (3 herramientas opt-in)

#### 12. `inegi_buscar_catalogo_indicadores`
| Parámetro | Tipo | Requerido | Descripción |
| :--- | :--- | :--- | :--- |
| `busqueda` | `string` | No | Palabra clave por nombre, ID o unidad (ej. `pib`, `inflacion`, `poblacion`, `desocupacion`). |
| `tema` | `string` | No | `poblacion_demografia`, `pib_actividad_economica`, `empleo_ocupacion`, `precios_inflacion`, `educacion_salud_vivienda`, `seguridad_gobierno` o `comercio_industria_turismo`. |
| `fuente` | `string` | No | `BISE` o `BIE` (`BIE-BISE`). |
| `limite` | `int` | No | Máximo de indicadores (`1` a `100`, default `25`). |
| `formato` | `string` | No | `toon`, `json` o `markdown`. |

#### 13. `inegi_consultar_indicador`
| Parámetro | Tipo | Requerido | Descripción |
| :--- | :--- | :--- | :--- |
| `indicadores` | `string` | Sí | De 1 a 10 IDs numéricos separados por coma (ej. `1002000001`, `736181`, `910392`, `444612`). |
| `area_geografica` | `string` | No | `00` nacional (default), `01`–`32` entidad federativa o 5 dígitos municipal. |
| `recientes` | `bool` | No | `true` (default, último dato) o `false` (serie histórica). |
| `fuente` | `string` | No | `auto` (default, auto-resuelve `BISE` ↔ `BIE-BISE`), `BISE` o `BIE`. |
| `limite_observaciones` | `int` | No | Máximo de observaciones cuando `recientes=false` (`1` a `500`, default `60`). |
| `idioma` | `string` | No | `es` (default) o `en`. |
| `formato` | `string` | No | `toon`, `json` o `markdown`. |

#### 14. `inegi_metadatos_indicador`
| Parámetro | Tipo | Requerido | Descripción |
| :--- | :--- | :--- | :--- |
| `id_indicador` | `string` | Sí | ID numérico del indicador del INEGI. |
| `fuente` | `string` | No | `auto` (default), `BISE` o `BIE`. |
| `idioma` | `string` | No | `es` (default) o `en`. |
| `formato` | `string` | No | `toon`, `json` o `markdown`. |

---

### D. Banco de México SIE v1 — Series Económicas y Financieras (4 herramientas opt-in)

#### 15. `banxico_buscar_catalogo`
| Parámetro | Tipo | Requerido | Descripción |
| :--- | :--- | :--- | :--- |
| `busqueda` | `string` | No | Palabra clave o `id_serie` (ej. `fix`, `dolar`, `tiie`, `cetes`, `inflacion`, `udi`, `remesas`). |
| `categoria` | `string` | No | `tipo_cambio`, `tasas_politica_monetaria`, `inflacion_inpc`, `udis_salarios`, `sector_externo_remesas_reservas` o `agregados_monetarios`. |
| `limite` | `int` | No | Máximo de series (`1` a `100`, default `25`). |
| `formato` | `string` | No | `toon`, `json` o `markdown`. |

#### 16. `banxico_datos_oportunos`
| Parámetro | Tipo | Requerido | Descripción |
| :--- | :--- | :--- | :--- |
| `series` | `string` | Sí | De 1 a 20 IDs de serie separados por coma (ej. `SF43718,SF61745,SP30578,SP68257`). |
| `incremento` | `string` | No | Variación porcentual opcional: `PorcObsAnt`, `PorcAnual` o `PorcAcumAnual`. |
| `idioma` | `string` | No | `es` (default) o `en`. |
| `formato` | `string` | No | `toon`, `json` o `markdown`. |

#### 17. `banxico_serie_historica`
| Parámetro | Tipo | Requerido | Descripción |
| :--- | :--- | :--- | :--- |
| `series` | `string` | Sí | De 1 a 20 IDs de serie separados por coma. |
| `fecha_inicio` | `string` | Sí | Fecha inicial ISO `YYYY-MM-DD`. |
| `fecha_fin` | `string` | Sí | Fecha final ISO `YYYY-MM-DD`. |
| `incremento` | `string` | No | `PorcObsAnt`, `PorcAnual` o `PorcAcumAnual`. |
| `limite_observaciones` | `int` | No | Máximo de observaciones por serie (`1` a `500`, default `100`). |
| `idioma` | `string` | No | `es` (default) o `en`. |
| `formato` | `string` | No | `toon`, `json` o `markdown`. |

#### 18. `banxico_metadatos_series`
| Parámetro | Tipo | Requerido | Descripción |
| :--- | :--- | :--- | :--- |
| `series` | `string` | Sí | De 1 a 20 IDs de serie separados por coma. |
| `idioma` | `string` | No | `es` (default) o `en`. |
| `formato` | `string` | No | `toon`, `json` o `markdown`. |

---

### E. INEGI Ruteo Sakbé v3.1 — Red Nacional de Caminos (5 herramientas opt-in)

#### 19. `sakbe_buscar_destinos`
| Parámetro | Tipo | Requerido | Descripción |
| :--- | :--- | :--- | :--- |
| `texto` | `string` | Sí | Ciudad, localidad, aeropuerto, puerto, cruce fronterizo o sitio turístico (ej. `Monterrey`). |
| `limite` | `int` | No | Máximo de destinos (`1` a `50`, default `15`). |
| `formato` | `string` | No | `toon`, `json` o `markdown`. |

#### 20. `sakbe_buscar_tramo_cercano`
| Parámetro | Tipo | Requerido | Descripción |
| :--- | :--- | :--- | :--- |
| `latitud` | `number` | Sí | Latitud decimal WGS84 del punto en México. |
| `longitud` | `number` | Sí | Longitud decimal WGS84 del punto en México. |
| `escala` | `int` | No | Radio/escala cartográfica de tolerancia (`100` a `1000000`, default `50000`). |
| `incluir_geometria` | `bool` | No | Incluye GeoJSON del tramo vial (default `false` para ahorrar tokens). |
| `formato` | `string` | No | `toon`, `json` o `markdown`. |

#### 21. `sakbe_calcular_ruta`
| Parámetro | Tipo | Requerido | Descripción |
| :--- | :--- | :--- | :--- |
| `id_destino_origen` / `id_red_origen` | `string` | Sí* | Destino inicial (`sakbe_buscar_destinos`) o tramo (`id_red_origen` + `source_origen` + `target_origen`). |
| `id_destino_final` / `id_red_final` | `string` | Sí* | Destino final (`sakbe_buscar_destinos`) o tramo (`id_red_final` + `source_final` + `target_final`). |
| `preferencia` | `string` | No | `optima` (default), `cuota` (prioriza autopistas) o `libre` (evita peajes). |
| `vehiculo` | `int` | No | Tipo de vehículo (`0` Moto, `1` Auto [default], `4` Pick-up, `5..7` Autobús, `8..15` Camión). |
| `ejes_excedentes` | `int` | No | Ejes adicionales para cálculo de peaje (`0` a `10`, default `0`). |
| `lineas_evitar` | `string` | No | IDs `id_red` a bloquear separados por coma. |
| `rendimiento_km_litro` | `number` | No | Rendimiento del vehículo en km/L para estimar litros y costo de combustible. |
| `precio_litro_mxn` | `number` | No | Precio por litro en MXN (consultable con `sakbe_combustibles`). |
| `incluir_geometria` | `bool` | No | Incluye GeoJSON acotado de la ruta (default `false`). |
| `formato` | `string` | No | `toon`, `json` o `markdown`. |

#### 22. `sakbe_itinerario_ruta`
Acepta los mismos parámetros de origen, destino, `preferencia`, `vehiculo`, `ejes_excedentes`, `lineas_evitar`, `incluir_geometria` y `formato` que `sakbe_calcular_ruta`, más `limite_tramos` (`1` a `300`, default `100`) para devolver indicaciones giro a giro y el desglose individual de casetas.

#### 23. `sakbe_combustibles`
| Parámetro | Tipo | Requerido | Descripción |
| :--- | :--- | :--- | :--- |
| `formato` | `string` | No | `toon`, `json` o `markdown`. |

---

### F. Recursos MCP (`resources/read`) y Prompts guiados (`prompts/get`)

- **Recursos URI:**
  - `mexico://portales`, `mexico://portal/{portal}`, `mexico://conjunto/{portal}/{id}` *(catálogo abierto)*
  - `mexico://inegi/denue/catalogos` *(claves estatales `00`–`32` y estratos de personal DENUE)*
  - `mexico://inegi/indicadores/catalogo` *(indicadores curados BISE y BIE-BISE)*
  - `mexico://banxico/sie/catalogo` *(series curadas del SIE de Banco de México)*
  - `mexico://inegi/sakbe/catalogos` *(tipos de vehículo `0`–`15` y preferencias viales Sakbé)*
- **Prompts guiados en español:**
  - `explorar_tema_datos_abiertos`, `auditar_conjunto_datos`, `consultar_datos_cuantitativos`
  - `explorar_unidades_economicas_denue`, `analizar_indicador_inegi`, `consultar_indicadores_banxico`, `planificar_ruta_carretera_sakbe`

</details>

---

<a id="fuente-de-datos"></a>
## 📊 Fuente de Datos

`mcp-mexico` sigue un **modelo de catálogo incremental**: su propósito es integrar progresivamente los distintos portales, geoportales y APIs de datos públicos de México dentro del mismo servidor MCP para que siempre accedas a más fuentes oficiales sin cambiar de configuración.

### 1. APIs oficiales especializadas integradas (4 fuentes nacionales opt-in con tokens gratuitos)

Estas 4 APIs oficiales operan con tokens gratuitos emitidos por **INEGI** y **Banco de México** (en `https://mcp.open-mexico.com` se exponen dinámicamente cuando están habilitadas en el servidor, y en despliegues locales/propios se activan pasando las variables de entorno correspondientes sin afectar `/readyz`):

| Proveedor | Institución | Cobertura y datos | Variable de activación | Herramientas |
| :--- | :--- | :--- | :--- | :--- |
| **INEGI Indicadores v2.0 (`BISE` y `BIE-BISE`)** | INEGI | Población, PIB, IGAE, IMAI, inflación INPC, empleo/desocupación ENOE, vivienda, educación y seguridad (nacional, estatal y municipal). | `INEGI_TOKEN` *(o `INEGI_INDICADORES_TOKEN`)* | `3` (`inegi_*`) |
| **INEGI DENUE v1** | INEGI | Directorio Estadístico Nacional de Unidades Económicas (5+ millones de negocios y establecimientos por radio en metros, SCIAN, estrato y geografía). | `INEGI_TOKEN` *(o `INEGI_DENUE_TOKEN`)* | `4` (`denue_*`) |
| **Banco de México SIE v1** | Banco de México | Tipo de cambio FIX y divisas, Tasa objetivo, TIIE, CETES, INPC/inflación, UDIS, salario mínimo, remesas, reservas internacionales y base monetaria. | `BANXICO_SIE_TOKEN` | `4` (`banxico_*`) |
| **INEGI Ruteo Sakbé v3.1** | INEGI | Red Nacional de Caminos: búsqueda de destinos y tramos viales, cálculo de rutas (`optima`, `cuota`, `libre`), tarifas de casetas por vehículo/ejes y costo de combustible. | `INEGI_SAKBE_TOKEN` | `5` (`sakbe_*`) |

### 2. Catálogo abierto federado sin API key (28 fuentes: 16 CKAN v3 + 3 DKAN + 3 GeoNode + 1 ArcGIS Hub + 1 ArcGIS REST + 1 OGC WFS + 1 Tesseract + 2 APIs REST)

Consume endpoints públicos de solo lectura de **CKAN v3** (`package_search`, `package_show`, `resource_show`, `datastore_search`, `/datastore/dump/{id}` y `status_show`), **DKAN 2.x**, **DKAN 1.x**, **GeoNode v2** (incluyendo `ows_url` externo), **GeoNode v1**, **ArcGIS Hub** (DCAT-US 1.1 + Hub Download API v1), **ArcGIS REST** (Services Directory + consultas tabulares `/query` con `returnGeometry=false`), **OGC WFS** (`GetCapabilities` XML + `GetFeature` CSV/GeoJSON), **Tesseract OLAP** (`/cubes`, `/data.csv`, `/data.jsonrecords`) y **APIs REST OpenAPI estatales**:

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
| `sgirpc_cdmx` | SGIRPC CDMX — Atlas de Riesgos de la Ciudad de México | `arcgis_rest` | Estatal | Ciudad de México | `https://serviciosatlas.sgirpc.cdmx.gob.mx` |
| `gema` | GEMA — Geoportal Socioambiental (SECIHTI / CONAHCYT) | `wfs` | Federal | Nacional | `https://gema.conahcyt.mx` |
| `datamexico` | Data México — Secretaría de Economía | `tesseract` | Federal | Nacional | `https://www.economia.gob.mx/apidatamexico/tesseract` |
| `sei_puebla` | SEI Puebla — Sistema Estatal de Información (Fichas Municipales) | `puebla_sei` | Estatal | Puebla | `https://sei.puebla.gob.mx/fichas` |
| `sped_puebla` | SPED Puebla — Indicadores de Planeación y Evaluación del Desarrollo | `puebla_sped` | Estatal | Puebla | `https://sped.puebla.gob.mx` |

<details>
<summary><strong>ℹ️ URLs evaluadas y excluidas temporalmente del catálogo abierto (auditoría de 78 sitios nacionales)</strong></summary>

- **Redundantes o ya cubiertas por una fuente activa:**
  - `https://transformaciondigital.sonora.gob.mx/direcciones/analisis-de-datos-y-estadistica`: incrusta o remite a `datos.sonora.gob.mx` (cubierto por `sonora`).
  - `https://datosabiertos.nl.gob.mx/`: portada institucional VÍA vinculada a `catalogodatos.nl.gob.mx` (cubierto por `nl`).
  - `https://repodatos.atdt.gob.mx/`: almacenamiento de archivos de `datos.gob.mx` (`403` Akamai en raíz; sus datos se consultan vía `datastore_search` y `/datastore/dump/{id}` en `datos_gob_mx`).
  - `https://datos.inah.gob.mx/datos-abiertos/`: descargas CSV estáticas sin API (`/data.json` `404`), federadas en `datos_gob_mx`.
  - `https://app.semovi.cdmx.gob.mx/visor_sitp/`: consumidor de `datos.cdmx.gob.mx` (`404 Not Found` en nginx).
- **Integradas como proveedores especializados con token gratuito (fuera de `listar_portales` sin llave):**
  - `https://www.inegi.org.mx/app/descarga/default.html`: el navegador web de descarga masiva no expone catálogo DCAT abierto, pero las APIs oficiales **INEGI Indicadores v2.0 (`BISE`/`BIE-BISE`)**, **INEGI DENUE v1** e **INEGI Ruteo Sakbé v3.1** (así como **Banxico SIE v1**) ya están integradas mediante `INEGI_TOKEN`, `INEGI_SAKBE_TOKEN` y `BANXICO_SIE_TOKEN`.
- **Inaccesibles, TLS sin raíz confiable, suspendidas o dadas de baja:**
  - `https://indicadores.cdmx.gob.mx/`: cadena TLS inválida no recuperable vía AIA.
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
  Sí. La meta de `mcp-mexico` es que puedas consultar **todos los datos abiertos publicados en México desde un solo servidor MCP**. Las **27 fuentes abiertas** y **4 APIs oficiales especializadas** (INEGI Indicadores, INEGI DENUE, Banxico SIE e INEGI Sakbé) forman parte de un catálogo vivo al que se suman progresivamente más instituciones sin cambiar tu configuración de cliente.
- **¿Necesito instalar algo, crear una cuenta o pedir una API key para usar `mcp-mexico`?**
  No. Puedes conectarte directamente al servidor público oficial en `https://mcp.open-mexico.com/mcp` sin instalar nada ni registrarte. Si ejecutas el binario en local (`stdio`) o autohospedas el servidor, las 28 fuentes abiertas funcionan de inmediato sin llaves, y opcionalmente puedes solicitar tokens gratuitos en INEGI (`INEGI_TOKEN`, `INEGI_SAKBE_TOKEN`) y Banco de México (`BANXICO_SIE_TOKEN`) para activar las 16 herramientas especializadas adicionales.
- **¿Qué formato de salida consume menos tokens en Claude, Cursor o ChatGPT?**
  `toon` (activo por defecto) serializa tablas y metadatos de forma más compacta que `json` o `markdown`, reduciendo el consumo de contexto del LLM.
- **¿Puedo limitar el servidor a un subconjunto de portales?**
  Sí. Usa `--portals=datos_gob_mx,cdmx,imss,jalisco` (o la variable `MCP_PORTALS`) para habilitar únicamente las fuentes del catálogo abierto que necesites.
- **¿Es seguro exponer `mcp-mexico` en internet?**
  Incluye protección SSRF (incluyendo AIA TLS), redacción automática de tokens en logs/errores/Sentry, anti-*prompt injection*, rate limiting LRU, `Origin`/CSRF `403` y límites de concurrencia, pero **no incluye autenticación de usuarios integrada**. Para despliegues públicos, colócalo detrás de un reverse proxy o plataforma serverless con TLS y control de tasas.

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

- **Español (Datos Abiertos, Economía y MCP):** todos los datos abiertos de México, un solo servidor MCP, catálogo unificado de datos públicos de México, servidor MCP México, Open México, Model Context Protocol español, datos.gob.mx, Data México, INEGI MCP, INEGI DENUE, INEGI Indicadores BISE BIE, INEGI Sakbé rutas y casetas, Banco de México Banxico SIE MCP, tipo de cambio FIX, TIIE, CETES, inflación INPC, UDIS, remesas, datos abiertos IMSS, datos abiertos CDMX, IDE SEDATU, GEMA SECIHTI CONAHCYT, CIGA UNAM, ADMIDE Monterrey, IIEG Jalisco, Nuevo León, Sonora, San Luis Potosí, Coahuila, Quintana Roo, Puebla, Zapopan, Veracruz, Xalapa, CentroGeo, UNISON, CKAN, DKAN, GeoNode, ArcGIS Hub, OGC WFS, Tesseract OLAP, agentes de IA, Claude, ChatGPT, Cursor, VS Code, formato TOON.
- **English (AI Agents & Engineering):** all Mexico open data single MCP server, unified Mexican public data gateway, Mexico open data MCP server, INEGI MCP server, Banxico MCP server, DENUE API, Sakbe routing API, datos.gob.mx MCP, Data Mexico Tesseract OLAP, Model Context Protocol Go server, CKAN v3 DKAN GeoNode ArcGIS Hub OGC WFS federated search, stateless Streamable HTTP MCP, stdio MCP server, Go 1.27, SSRF protection, TLS AIA chasing, indirect prompt injection defense, civic tech Mexico, TOON format.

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

1. Si es un portal de catálogo abierto, implementa `catalogAdapter` en `internal/tools/` y regístralo en `internal/tools/portals.go`; si es una API especializada, implementa `server.ToolProvider` (`Register(s *mcp.Server) error`).
2. Reutiliza `*client.Client` (`GetJSONConditional`, `GetJSONWithHeadersConditional`, `PostFormJSONConditional`, `GetBytesConditional` o `FetchPrefix`), `internal/format` (`toon`, `json`, `markdown`), `internal/telemetry.CapturePortalUpstreamError` y las anotaciones de solo lectura.
3. Registra el provider en `cmd/mcp-mexico/main.go` (y redacción de secretos en `client.RedactURL` si utiliza tokens).
4. Actualiza `README.md`, `AGENTS.md` y `CHANGELOG.md` en el mismo pull request.

</details>

### 🔒 Reporte de vulnerabilidades

No abras issues públicos para fallos de seguridad. Consulta [SECURITY.md](SECURITY.md) para reportar vulnerabilidades de forma privada vía **GitHub Security Advisories**.

---

<a id="licencias"></a>
## 📄 Licencias

- **Código fuente (`mcp-mexico`):** distribuido bajo la **[Licencia MIT](LICENSE)** (`Copyright (c) 2026 Open Mexico / mcp-mexico contributors`). Puedes usar, copiar, modificar, distribuir y desplegar el software libremente conservando el aviso de copyright y licencia.
- **Datos públicos (fuentes upstream):** los conjuntos de datos, series económicas, directorios, metadatos y recursos consultados pertenecen a sus respectivas instituciones públicas y portales de origen en México (incluyendo INEGI, Banco de México y dependencias federales, estatales, municipales y académicas), y se rigen por los términos de uso y licencias abiertas declarados en cada fuente (habitualmente *Libre Uso MX* o términos oficiales de cada institución). `mcp-mexico` actúa únicamente como intermediario de consulta de solo lectura y no reclama propiedad sobre los datos recuperados.
- **Dependencias de terceros:** las librerías declaradas en [go.mod](go.mod) se distribuyen bajo sus respectivas licencias de código abierto.

---

## 🤗 Expresiones de Gratitud

- Comparte este proyecto con otros desarrolladores, periodistas, economistas, investigadores y entusiastas de los datos abiertos 🗣📢
- Da una estrella ⭐ al repositorio si te ha sido útil
- [Propón nuevos portales o páginas de datos públicos de México en este formulario](https://forms.gle/hAfqmJLd1e8nS1f49) para seguir ampliando el catálogo 🇲🇽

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
