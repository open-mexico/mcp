(() => {
  'use strict';

  const bodyEl = document.body;
  const mcpEndpoint = bodyEl?.dataset.mcpEndpoint || `${window.location.origin}/mcp`;
  const publicURL = bodyEl?.dataset.publicUrl || window.location.origin;
  const liveStatus = document.getElementById('live-status');

  function announce(message) {
    if (!liveStatus) return;
    liveStatus.textContent = '';
    window.requestAnimationFrame(() => {
      liveStatus.textContent = message;
    });
  }

  // Two-state light/dark color-scheme override synced with <meta name="color-scheme">.
  const schemeMeta = document.querySelector('meta[name="color-scheme"]');
  const themeToggle = document.getElementById('theme-toggle');
  const darkMQ = typeof window.matchMedia === 'function' ? window.matchMedia('(prefers-color-scheme: dark)') : null;

  function systemScheme() {
    return darkMQ && darkMQ.matches ? 'dark' : 'light';
  }

  function currentScheme() {
    const content = schemeMeta ? schemeMeta.getAttribute('content') : 'light dark';
    if (content === 'dark' || content === 'light') return content;
    return systemScheme();
  }

  function applyStoredScheme(value) {
    if (!schemeMeta) return;
    schemeMeta.setAttribute('content', value === 'dark' || value === 'light' ? value : 'light dark');
  }

  if (themeToggle && schemeMeta) {
    themeToggle.addEventListener('click', () => {
      const target = currentScheme() === 'dark' ? 'light' : 'dark';
      const nextMeta = target === systemScheme() ? 'light dark' : target;
      applyStoredScheme(nextMeta);
      try {
        if (nextMeta === 'light dark') {
          localStorage.removeItem('color-scheme');
        } else {
          localStorage.setItem('color-scheme', nextMeta);
        }
      } catch {
        // Ignore storage errors (e.g. restricted privacy mode); theme still applies for this view.
      }
      announce(target === 'dark' ? 'Modo oscuro activado.' : 'Modo claro activado.');
    });

    window.addEventListener('storage', (event) => {
      if (event.key === 'color-scheme') {
        applyStoredScheme(event.newValue);
      }
    });
  }

  // Accessible ARIA tabs with arrow, Home and End keyboard navigation.
  const tabs = Array.from(document.querySelectorAll('[role="tab"]'));
  function activateTab(nextTab, moveFocus) {
    for (const tab of tabs) {
      const selected = tab === nextTab;
      tab.setAttribute('aria-selected', selected ? 'true' : 'false');
      tab.tabIndex = selected ? 0 : -1;
      const panelId = tab.getAttribute('aria-controls');
      const panel = panelId ? document.getElementById(panelId) : null;
      if (panel) panel.hidden = !selected;
    }
    if (moveFocus) nextTab.focus();
  }

  for (let i = 0; i < tabs.length; i++) {
    const tab = tabs[i];
    tab.addEventListener('click', () => activateTab(tab, false));
    tab.addEventListener('keydown', (event) => {
      let targetIdx = -1;
      if (event.key === 'ArrowRight') targetIdx = (i + 1) % tabs.length;
      else if (event.key === 'ArrowLeft') targetIdx = (i - 1 + tabs.length) % tabs.length;
      else if (event.key === 'Home') targetIdx = 0;
      else if (event.key === 'End') targetIdx = tabs.length - 1;
      if (targetIdx >= 0) {
        event.preventDefault();
        activateTab(tabs[targetIdx], true);
      }
    });
  }

  // Copy-to-clipboard buttons with graceful fallback and polite announcements.
  async function copyText(text) {
    if (navigator.clipboard && typeof navigator.clipboard.writeText === 'function') {
      await navigator.clipboard.writeText(text);
      return;
    }
    const ta = document.createElement('textarea');
    ta.value = text;
    ta.setAttribute('readonly', '');
    ta.className = 'copy-fallback';
    document.body.appendChild(ta);
    ta.select();
    try {
      const ok = document.execCommand('copy');
      if (!ok) throw new Error('copy command failed');
    } finally {
      ta.remove();
    }
  }

  const copyButtons = document.querySelectorAll('[data-copy-target], [data-copy-text]');
  for (const btn of copyButtons) {
    const originalLabel = btn.textContent;
    let resetTimer = null;
    btn.addEventListener('click', async () => {
      let value = btn.getAttribute('data-copy-text');
      if (value === null) {
        const targetId = btn.getAttribute('data-copy-target');
        const target = targetId ? document.getElementById(targetId) : null;
        if (!target) return;
        value = target.textContent || '';
      }
      try {
        await copyText(value);
        btn.textContent = 'Copiado';
        announce('Texto copiado al portapapeles.');
      } catch {
        btn.textContent = 'Error al copiar';
        announce('No se pudo copiar automáticamente; selecciona el texto manualmente.');
      }
      if (resetTimer) window.clearTimeout(resetTimer);
      resetTimer = window.setTimeout(() => {
        btn.textContent = originalLabel;
      }, 2200);
    });
  }

  // Same-origin MCP JSON-RPC helper (protocol 2026-07-28, handles JSON and multi-frame SSE).
  function parseMCPPayload(raw, contentType, expectedID) {
    if ((contentType || '').includes('text/event-stream')) {
      let fallback = null;
      for (const line of raw.split(/\r?\n/)) {
        if (!line.startsWith('data:')) continue;
        const payload = line.slice(5).trim();
        if (!payload || payload === '[DONE]') continue;
        let parsed;
        try {
          parsed = JSON.parse(payload);
        } catch {
          continue;
        }
        if (parsed && typeof parsed === 'object') {
          if (parsed.id === expectedID && ('result' in parsed || 'error' in parsed)) {
            return parsed;
          }
          if (!fallback && ('result' in parsed || 'error' in parsed)) {
            fallback = parsed;
          }
        }
      }
      if (fallback) return fallback;
      throw new Error('Respuesta SSE sin resultado JSON-RPC válido.');
    }
    return JSON.parse(raw);
  }

  let rpcSeq = 1;

  async function callMCPTool(name, args) {
    const reqID = rpcSeq++;
    const resp = await fetch('/mcp', {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        'Accept': 'application/json, text/event-stream',
        'MCP-Protocol-Version': '2026-07-28',
        'Mcp-Method': 'tools/call',
        'Mcp-Name': name,
      },
      body: JSON.stringify({
        jsonrpc: '2.0',
        id: reqID,
        method: 'tools/call',
        params: {
          _meta: {
            'io.modelcontextprotocol/protocolVersion': '2026-07-28',
            'io.modelcontextprotocol/clientCapabilities': {},
          },
          name,
          arguments: args,
        },
      }),
    });
    if (!resp.ok) {
      throw new Error(`El servidor respondió HTTP ${resp.status}.`);
    }
    const raw = await resp.text();
    const frame = parseMCPPayload(raw, resp.headers.get('content-type') || '', reqID);
    if (frame.error) {
      throw new Error(frame.error.message || 'Error en la llamada MCP.');
    }
    return frame.result || {};
  }

  function safeExternalHref(rawURL) {
    if (typeof rawURL !== 'string' || !rawURL.trim()) return '';
    try {
      const parsed = new URL(rawURL);
      if (parsed.protocol !== 'https:' && parsed.protocol !== 'http:') return '';
      if (parsed.username || parsed.password) return '';
      return parsed.href;
    } catch {
      return '';
    }
  }

  function renderError(container, message) {
    container.replaceChildren();
    const box = document.createElement('p');
    box.className = 'error-box';
    box.textContent = message;
    container.appendChild(box);
  }

  function extractSearchData(result) {
    if (result.structuredContent && typeof result.structuredContent === 'object') {
      return result.structuredContent;
    }
    const text = result.content?.[0]?.text;
    if (typeof text === 'string' && text.trim().startsWith('{')) {
      try {
        return JSON.parse(text);
      } catch {
        return {};
      }
    }
    return {};
  }

  function renderSearchResults(container, result) {
    container.replaceChildren();
    if (result.isError) {
      const text = result.content?.[0]?.text || 'No se pudo completar la búsqueda.';
      renderError(container, text);
      return;
    }

    const sc = extractSearchData(result);
    const items = Array.isArray(sc.conjuntos) ? sc.conjuntos : [];
    const total = typeof sc.total === 'number' ? sc.total : items.length;

    const summary = document.createElement('p');
    summary.className = 'result-summary';
    summary.textContent = items.length === 0
      ? 'No se encontraron conjuntos de datos para esta consulta.'
      : `Mostrando ${items.length} de ${total.toLocaleString('es-MX')} conjuntos de datos encontrados.`;
    container.appendChild(summary);

    if (sc.aviso) {
      const notice = document.createElement('p');
      notice.className = 'result-notice';
      notice.textContent = String(sc.aviso);
      container.appendChild(notice);
    }

    if (items.length === 0) return;

    const list = document.createElement('ul');
    list.className = 'result-list';

    for (const item of items) {
      const li = document.createElement('li');
      li.className = 'result-item';

      const title = document.createElement('h3');
      title.className = 'result-title';
      const href = safeExternalHref(item.url);
      const label = item.titulo || item.nombre || item.id || 'Conjunto de datos';
      if (href) {
        const a = document.createElement('a');
        a.href = href;
        a.rel = 'noopener noreferrer';
        a.textContent = label;
        title.appendChild(a);
      } else {
        title.textContent = label;
      }
      li.appendChild(title);

      const metaParts = [];
      if (item.portal) metaParts.push(`Portal: ${item.portal}`);
      if (item.organizacion) metaParts.push(`Organización: ${item.organizacion}`);
      if (item.actualizado) metaParts.push(`Actualizado: ${item.actualizado}`);
      if (typeof item.num_recursos === 'number' && item.num_recursos > 0) {
        metaParts.push(`Recursos: ${item.num_recursos}`);
      }
      if (Array.isArray(item.formatos_recursos) && item.formatos_recursos.length > 0) {
        metaParts.push(`Formatos: ${item.formatos_recursos.join(', ')}`);
      }
      if (item.id) metaParts.push(`ID: ${item.id}`);
      if (metaParts.length > 0) {
        const meta = document.createElement('p');
        meta.className = 'result-meta';
        meta.textContent = metaParts.join(' · ');
        li.appendChild(meta);
      }

      if (item.descripcion) {
        const desc = document.createElement('p');
        desc.className = 'result-desc';
        desc.textContent = String(item.descripcion);
        li.appendChild(desc);
      }

      list.appendChild(li);
    }

    container.appendChild(list);
  }

  // Declarative WebMCP + human interactive search form.
  const searchForm = document.getElementById('buscar-datos-form');
  const resultsEl = document.getElementById('buscar-resultados');
  const submitBtn = document.getElementById('buscar-submit');
  const queryInput = document.getElementById('consulta-input');
  const portalSelect = document.getElementById('portal-select');

  const exampleChips = document.querySelectorAll('[data-example-query]');
  for (const chip of exampleChips) {
    chip.addEventListener('click', () => {
      if (!searchForm || !queryInput) return;
      queryInput.value = chip.getAttribute('data-example-query') || '';
      if (portalSelect) {
        const wantedPortal = chip.getAttribute('data-example-portal') || '';
        const hasOption = Array.from(portalSelect.options).some((opt) => opt.value === wantedPortal);
        portalSelect.value = hasOption ? wantedPortal : '';
      }
      if (typeof searchForm.requestSubmit === 'function') {
        searchForm.requestSubmit();
      } else {
        searchForm.dispatchEvent(new Event('submit', { cancelable: true, bubbles: true }));
      }
    });
  }

  if (searchForm && resultsEl) {
    searchForm.addEventListener('submit', (event) => {
      event.preventDefault();
      const formData = new FormData(searchForm);
      const consulta = String(formData.get('consulta') || '').trim();
      const portal = String(formData.get('portal') || '').trim();
      const limiteRaw = Number.parseInt(String(formData.get('limite') || '5'), 10);
      const limite = Number.isFinite(limiteRaw) ? Math.min(20, Math.max(1, limiteRaw)) : 5;

      const args = { consulta, limite, formato: 'json' };
      if (portal) args.portal = portal;

      const run = async () => {
        if (!consulta) {
          renderError(resultsEl, 'Escribe al menos una palabra clave para buscar.');
          return { content: [{ type: 'text', text: 'Falta el parámetro obligatorio consulta.' }], isError: true };
        }
        resultsEl.setAttribute('aria-busy', 'true');
        resultsEl.replaceChildren();
        const loading = document.createElement('p');
        loading.className = 'search-loading';
        loading.textContent = portal
          ? `Buscando en ${portal}…`
          : 'Buscando en los portales de datos abiertos…';
        resultsEl.appendChild(loading);
        if (submitBtn) submitBtn.disabled = true;
        try {
          const result = await callMCPTool('buscar_conjuntos_datos', args);
          renderSearchResults(resultsEl, result);
          announce('Búsqueda completada.');
          return result;
        } catch (err) {
          const msg = err instanceof Error ? err.message : 'Error de red al consultar /mcp.';
          renderError(resultsEl, msg);
          announce('Ocurrió un error al realizar la búsqueda.');
          return { content: [{ type: 'text', text: msg }], isError: true };
        } finally {
          resultsEl.setAttribute('aria-busy', 'false');
          if (submitBtn) submitBtn.disabled = false;
        }
      };

      const promise = run();
      if (event.agentInvoked && typeof event.respondWith === 'function') {
        event.respondWith(promise);
      }
    });
  }

  // Imperative WebMCP registration (feature-detected, non-colliding tool names).
  // buscar_conjuntos_datos is already exposed declaratively via <form toolname="buscar_conjuntos_datos">.
  const modelContext = document.modelContext || navigator.modelContext;
  if (modelContext && typeof modelContext.registerTool === 'function') {
    const controller = new AbortController();
    const signal = controller.signal;
    window.addEventListener('pagehide', () => controller.abort(), { once: true });

    const tools = [
      {
        name: 'listar_portales',
        description: 'Lista los portales mexicanos de datos abiertos activos en mcp-mexico (ID, nombre, plataforma, ámbito, entidad y URL).',
        inputSchema: {
          type: 'object',
          properties: {
            formato: {
              type: 'string',
              enum: ['toon', 'json', 'markdown'],
              description: 'Formato de salida deseado (por defecto json).',
            },
          },
          additionalProperties: false,
        },
        annotations: { readOnlyHint: true },
        execute: async (input = {}) => {
          const formato = typeof input.formato === 'string' ? input.formato : 'json';
          return await callMCPTool('listar_portales', { formato });
        },
      },
      {
        name: 'obtener_conjunto_datos',
        description: 'Obtiene los metadatos completos y la lista de recursos de un conjunto de datos abiertos en México por ID o slug.',
        inputSchema: {
          type: 'object',
          properties: {
            id: {
              type: 'string',
              description: 'UUID o slug válido del conjunto de datos.',
            },
            portal: {
              type: 'string',
              description: 'ID opcional del portal para consulta directa o desambiguación.',
            },
            formato: {
              type: 'string',
              enum: ['toon', 'json', 'markdown'],
              description: 'Formato de salida deseado (por defecto json).',
            },
          },
          required: ['id'],
          additionalProperties: false,
        },
        annotations: { readOnlyHint: true },
        execute: async (input = {}) => {
          const args = { id: String(input.id || ''), formato: typeof input.formato === 'string' ? input.formato : 'json' };
          if (typeof input.portal === 'string' && input.portal.trim()) args.portal = input.portal.trim();
          return await callMCPTool('obtener_conjunto_datos', args);
        },
      },
      {
        name: 'previsualizar_recurso',
        description: 'Devuelve una vista previa tabular acotada (DataStore, CSV, TSV, JSON o GeoJSON) de un recurso por recurso_id.',
        inputSchema: {
          type: 'object',
          properties: {
            recurso_id: {
              type: 'string',
              description: 'UUID o identificador del recurso.',
            },
            portal: {
              type: 'string',
              description: 'ID opcional del portal propietario.',
            },
            limite: {
              type: 'integer',
              minimum: 1,
              maximum: 50,
              description: 'Número de filas a previsualizar (1-50).',
            },
            formato: {
              type: 'string',
              enum: ['toon', 'json', 'markdown'],
              description: 'Formato de salida deseado (por defecto json).',
            },
          },
          required: ['recurso_id'],
          additionalProperties: false,
        },
        annotations: { readOnlyHint: true },
        execute: async (input = {}) => {
          const args = {
            recurso_id: String(input.recurso_id || ''),
            formato: typeof input.formato === 'string' ? input.formato : 'json',
          };
          if (typeof input.portal === 'string' && input.portal.trim()) args.portal = input.portal.trim();
          if (Number.isInteger(input.limite)) args.limite = input.limite;
          return await callMCPTool('previsualizar_recurso', args);
        },
      },
      {
        name: 'obtener_configuracion_instalacion',
        description: 'Genera el snippet de configuración listo para conectar un cliente LLM (claude, cursor, vscode, claude-cli, gemini-cli o http) a este servidor mcp-mexico.',
        inputSchema: {
          type: 'object',
          properties: {
            cliente: {
              type: 'string',
              enum: ['claude', 'cursor', 'vscode', 'claude-cli', 'gemini-cli', 'http'],
              description: 'Cliente MCP para el cual generar la configuración.',
            },
          },
          required: ['cliente'],
          additionalProperties: false,
        },
        annotations: { readOnlyHint: true },
        execute: async (input = {}) => {
          const cliente = String(input.cliente || 'claude');
          const snippets = {
            claude: JSON.stringify({ mcpServers: { 'mcp-mexico': { command: 'npx', args: ['-y', 'mcp-remote', mcpEndpoint] } } }, null, 2),
            cursor: JSON.stringify({ mcpServers: { 'mcp-mexico': { url: mcpEndpoint } } }, null, 2),
            vscode: JSON.stringify({ servers: { 'mcp-mexico': { type: 'http', url: mcpEndpoint } } }, null, 2),
            'claude-cli': `claude mcp add --transport http mcp-mexico ${mcpEndpoint}`,
            'gemini-cli': JSON.stringify({ mcpServers: { 'mcp-mexico': { httpUrl: mcpEndpoint } } }, null, 2),
            http: `${mcpEndpoint} (POST JSON-RPC, MCP-Protocol-Version: 2026-07-28; documentación en ${publicURL}/llms.txt)`,
          };
          const text = snippets[cliente] || snippets.http;
          return { content: [{ type: 'text', text }] };
        },
      },
    ];

    for (const tool of tools) {
      try {
        Promise.resolve(modelContext.registerTool(tool, { signal })).catch(() => {
          // Progressive enhancement: ignore unsupported/aborted registrations silently.
        });
      } catch {
        // Older experimental implementations may throw synchronously.
      }
    }
  }
})();
