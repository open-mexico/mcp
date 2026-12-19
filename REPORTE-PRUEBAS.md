# Reporte de pruebas — mcp-mexico

**Fecha:** 2026-12-19
**Alcance:** revisión + pruebas del servidor MCP en desarrollo. Sin cambios en el código.
**Entorno:** Go 1.27.4 (darwin/arm64) · binario compilado desde source a directorio temporal · mock CKAN propio (`127.0.0.1:8099`) + datamx.io real · `staticcheck` instalado en `GOPATH/bin`.

---

## Resumen ejecutivo

| Fase | Estado |
|---|---|
| 1. Análisis estático | ✅ verde |
| 2. Unitarias y cobertura | ⚠️ 74.6% total, huecos en `cmd` y `server` |
| 3. Contrato MCP | ⚠️ un fallo en stdio (A1) |
| 4. Funcionales (datamx.io real) | ✅ con fricciones de UX |
| 5. Resiliencia | ⚠️ reintentos mal calibrados |
| 6. Concurrencia | ✅ 0 data races |
| 7. Seguridad | ⚠️ inyección en `fq`/`sort`, límites HTTP ausentes |

**Veredicto:** el núcleo (cliente HTTP, caché, formateo, contrato MCP, manejo de nulos) es sólido. Los problemas están en los bordes: ciclo de vida de la sesión stdio, cancelación, validación de parámetros hacia Solr y observabilidad.

---

## 1. Análisis estático

| Check | Resultado |
|---|---|
| `gofmt -l .` | limpio |
| `go vet ./...` | 0 warnings |
| `staticcheck ./...` | 0 hallazgos |
| `go build ./...` | OK |
| `go mod verify` | OK |
| `go mod tidy -diff` | sin diferencias |

## 2. Unitarias y cobertura

`go test -race -covermode=atomic ./...` — todo pasa.

| Paquete | Cobertura |
|---|---|
| `internal/format` | 94.6% |
| `internal/client` | 84.0% |
| `internal/tools` | 80.9% |
| `internal/server` | 46.8% |
| `cmd/mcp-mexico` | 0.0% |
| **Total** | **74.6%** |

Funciones con 0% de cobertura:

- `main`, `parseFlags`, `parseLogLevel` (cmd)
- `RunStdio`, `RunHTTP` (server)
- `Register`, `buildSchemaWithFormatEnum` (tools)
- `formatHTTPError` (tools)
- `HTTPError.Error` (client)
- `ValidValues` (format)

Cobertura parcial relevante: `parseRetryAfter` 54.5%, `truncateText` 50%, `extractCKANError` 33.3%, `readBodyLimited` 66.7%, `computeDelay` 75%, `fetchWithRetry` 75%.

**Consecuencia práctica:** el schema de las tools nunca se valida en tests (`Register` no se ejercita) y `RunHTTP`/shutdown graceful no tienen cobertura.

## 3. Contrato MCP

- `tools/list`: enum `formato` presente (`toon|json|markdown`), `required: ["id"]`, `additionalProperties: false`. Faltan `default`, `minimum` y `maximum` en `limite`/`inicio`.
- HTTP: `/healthz` → 200 · `GET /mcp` y `DELETE /mcp` → 405 · JSON inválido → 400 · sin `Content-Type` → 415 · `Host` inválido → 403 · `ReadHeaderTimeout` corta slow-loris a 10.0 s exactos.
- stdio: stdout contiene únicamente JSON-RPC (0 líneas no-JSON cuando responde).
- ❌ Drop de respuestas en stdio al cerrar stdin (ver A1).

## 4. Funcionales (datamx.io real)

- Paginación consistente: `inicio=0` e `inicio=5` sin solapamiento de IDs.
- Filtros por `etiqueta` y por slug de `organizacion` funcionan.
- `q` + `organizacion` combinados devuelven 0, y upstream devuelve 0 también → comportamiento correcto, no es bug.
- Los 3 formatos de salida son correctos.
- `id` con path traversal (`../../etc/passwd`) o URL absoluta (`http://169.254.169.254/...`) se encodea de forma segura → sin SSRF.
- TOON validado estructuralmente en 5 salidas: número de celdas = encabezados, conteo de filas declarado = filas reales, escaping de `\n` y `\"` correcto, unicode y emoji intactos.

## 5. Resiliencia (mock CKAN)

| Escenario | Resultado |
|---|---|
| 500 ×2 luego 200 | ✅ reintenta y recupera (3 intentos, 974 ms) |
| 429 con `Retry-After: 1` | ✅ 3 intentos con delays de 1 s |
| 429 con `Retry-After` HTTP-date | ⚠️ se respeta pero sin piso mínimo (413 ms / 769 ms) |
| 400 | ✅ sin reintento (2 ms) |
| JSON inválido | ✅ sin reintento |
| body > 10 MiB | ⚠️ rechaza correctamente pero reintenta 3 veces |
| timeout de upstream | ⚠️ 3 intentos = 9.9 s con `--http-timeout=3s` |
| `success: false` | ✅ mensaje en español |
| campos nulos/mixtos | ✅ sin panic (`organization: null`, `size` null/int/float/string, tags vacías, 0 recursos) |
| caché | ✅ hit (1 hit upstream para 3 llamadas), errores HTTP no se cachean, `--cache-ttl=0` desactiva · ⚠️ `success:false` sí se cachea |

## 6. Concurrencia

- Binario `-race`, 120 requests concurrentes contra mock: **0 data races**, p50 3 ms, p95 26 ms, 0 fallos.
- Contra datamx.io real, 20 concurrentes: p50 1.14 s, p95 1.32 s, 0 fallos.

## 7. Seguridad

- Inyección en `fq`: se quitan comillas y newlines, pero `*` y `:` pasan. Llegó al upstream `tags:salud-OR-*:*`.
- Valores con espacios se transforman **silenciosamente**: `inegi AND tags:salud` → `organization:inegi-AND-tags:salud`.
- `sort` se reenvía crudo: `sort=function(query(){return 1})` llegó al upstream.
- `q` sin límite de longitud: 5000 caracteres y `*:*` reenviados.
- Sin auth, sin CORS (preflight → 405), sin rate limit, sin límite de body (20 MB → reset de conexión, sin 413 ni log), sin `WriteTimeout`/`IdleTimeout`/`MaxHeaderBytes`.

---

## Hallazgos priorizados

### Alta

| ID | Hallazgo | Evidencia | Fix propuesto |
|---|---|---|---|
| A1 | **stdio pierde respuestas si el cliente cierra stdin tras enviar**: 0 respuestas, exit 0, sin error | Reproducible 4/4 con `batch+close inmediato` → `respuestas=0`; con espera ≥2 s responde | Drenar requests en vuelo antes de cerrar la sesión; si es del SDK v1.9.1, reportar upstream y/o envolver `RunStdio` |
| A2 | **Cancelación del cliente no se propaga**: tras desconectar, completa 3 intentos upstream (~10 s) | delta de hits = 3 tras cancelar a 1 s | Cancelar el ctx del handler al cerrar la conexión y abortar reintentos |
| A3 | `sort` sin validar → inyección de function query en Solr | `sort=function(query(){return 1})` llegó al upstream | Whitelist de campo + dirección (`asc`/`desc`) |
| A4 | Sanitización de `fq` incompleta (`*`, `:`) y mangle silencioso de valores con espacios | `tags:salud-OR-*:*` en el log del mock | Validar `^[a-zA-Z0-9._-]+$` y rechazar con error en español |

### Media

| ID | Hallazgo | Evidencia | Fix propuesto |
|---|---|---|---|
| M1 | Reintenta errores deterministas (body > 10 MiB) | 3 hits para `scbig` | Marcar `readBodyLimited` como no reintentable |
| M2 | Reintenta timeouts: peor caso 3× timeout | 9.9 s con timeout de 3 s | No reintentar `context.DeadlineExceeded` o imponer presupuesto total por llamada |
| M3 | Cachea respuestas CKAN `success:false` durante el TTL | 2 llamadas → 1 hit nuevo | No cachear si `!success` |
| M4 | Errores filtran URL interna y texto de Go en inglés | `decode json from http://...: invalid character 'n'` | Mensajes en español sin URL completa; detalle solo en logs |
| M5 | Validación de schema en inglés y como error de protocolo, no `IsError` | `formato: "xml"` → `Invalid arguments for tool ...` | Pre-validar `formato` en el handler y devolver `IsError` en español |
| M6 | `limite: 0` se convierte a 5 sin aviso; el mensaje dice "entre 1 y 50"; schema sin min/max/default | `limite: 0` → `limite: 5` | Usar `*int` o rechazar 0 explícito; declarar `minimum`/`maximum`/`default` |
| M7 | Sin paginación explícita | `inicio: 999999` → vacío sin aviso | Añadir `hay_mas` y `siguiente_inicio` |
| M8 | Detalle sin tope de recursos: 300 recursos → 75 KB TOON / 118 KB JSON (~19–30k tokens) | medido con mock | `max_recursos` + truncado con aviso |
| M9 | No hay forma de leer el recurso (CSV/JSON/GeoJSON); solo metadata | — | `datastore_search` o `vista_previa_recurso` con cap de bytes/filas |
| M12 | Sin logs por request ni métricas/pprof | `srv.log` sin entradas por llamada | Log con tool, duración y cache hit/miss; `/metrics` o pprof opcional |
| M13 | HTTP sin `WriteTimeout`/`IdleTimeout`/`MaxHeaderBytes`, sin CORS, sin rate limit, sin límite de body | 20 MB → broken pipe | Límites + `http.MaxBytesReader` + respuesta 413 |

### Baja

| ID | Hallazgo | Evidencia | Fix propuesto |
|---|---|---|---|
| M10 | Formatos sucios (`CSV"`, `VND.MS-EXCEL`) y `tamano` crudo sin unidad | `formatos_recursos: ["CSV\""]` | Normalizar formato + `tamano_legible` |
| M11 | TOON de búsqueda omite `etiquetas`; markdown de búsqueda omite descripción; detalle TOON emite campos vacíos | `organizacion: ""` | Incluir/omitir según corresponda |
| M14 | `/healthz` no verifica upstream | — | Separar liveness de readiness |
| M15 | `snippet()` corta por bytes → puede partir UTF-8 | `internal/client/http.go:274` | Cortar por runes |
| B1 | Gaps de tests (cmd 0%, server 46.8%, `Register`/schema 0%) | `go tool cover -func` | Tests de `parseFlags`, `RunHTTP` + shutdown, schema de `tools/list` |
| B2 | Sin `.git` (VERSION siempre `dev`) y sin `.dockerignore` (`COPY . .` incluye `bin/`) | `git status` → fatal | Inicializar repo + `.dockerignore` |
| B3 | Sin `instructions` de servidor, prompts ni resources | `resources/list` → `[]` | Añadir `Instructions` en `mcp.NewServer` |

---

## Lo que funciona bien

- `gofmt`, `go vet`, `staticcheck` y `go mod tidy` limpios; tests con `-race` en verde.
- Separación estricta stdout/stderr en stdio.
- Contrato HTTP correcto: 405 en `GET`/`DELETE /mcp`, 400/415/403 appropriate, `ReadHeaderTimeout` efectivo.
- Reintentos correctos para 5xx y 429 (incluye `Retry-After` en segundos y HTTP-date), sin reintentar 4xx ni JSON inválido.
- Cap de 10 MiB respetado.
- Parseo defensivo de campos nulos y tipos flexibles (`flexSize`) sin panic.
- Salida TOON estructuralmente válida, con escaping y unicode correctos.
- Caché LRU+TTL: hits correctos, errores HTTP no se cachean, desactivación por flags.
- 0 data races bajo 120 requests concurrentes.
- `id` con traversal o URL absoluta se encodea seguro (sin SSRF).
- Dockerfile multi-stage, distroless, `nonroot`, sin shell.

---

## Plan sugerido (top 8)

1. **A1** — drop de respuestas en stdio (rompe clientes one-shot).
2. **A2** — propagación de cancelación (desperdicio y amplificación).
3. **A3 + A4** — validar `sort` y endurecer `fq`.
4. **M1 + M2** — no reintentar lo determinista y acotar el presupuesto de tiempo.
5. **M3** — no cachear `success:false`.
6. **M4 + M5** — errores en español, sin URL interna, como `IsError`.
7. **M8 + M9** — tope de recursos y herramienta para leer datos.
8. **M12 + M13** — logging por request y límites HTTP.

---

## Reproducción

Artefactos usados (fuera del repo):

```
/private/var/folders/tl/v4sdzhbd39x4clvm5v5vgcb00000gn/T/opencode/mcptest/
├── mock_ckan.py         # mock CKAN con escenarios de fallo
├── mock_hits.log        # queries recibidas por el upstream
├── validate_toon.py     # validador estructural de salida TOON
├── call.py              # cliente JSON-RPC mínimo
├── mcp-mexico           # binario temporal
├── mcp-mexico-race      # binario con -race
└── srv*.log             # logs de cada instancia
```

Comandos base:

```bash
go vet ./... && staticcheck ./... && go test -race -covermode=atomic ./...
go tool cover -func=<coverprofile>
curl -sS http://localhost:8080/healthz
curl -sS -X POST http://localhost:8080/mcp -H 'Content-Type: application/json' \
  -H 'Accept: application/json, text/event-stream' \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/list"}'
```
