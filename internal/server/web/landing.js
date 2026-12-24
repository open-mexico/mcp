(() => {
  'use strict';

  const bodyEl = document.body;
  const mcpEndpoint = bodyEl?.dataset.mcpEndpoint || `${window.location.origin}/mcp`;
  const publicURL = bodyEl?.dataset.publicUrl || window.location.origin;
  const liveStatus = document.getElementById('live-status');
  const SVG_NS = 'http://www.w3.org/2000/svg';

  function announce(message) {
    if (!liveStatus) return;
    liveStatus.textContent = '';
    window.requestAnimationFrame(() => {
      liveStatus.textContent = message;
    });
  }

  function readStorage(key) {
    try {
      return localStorage.getItem(key);
    } catch {
      return null;
    }
  }

  function writeStorage(key, value) {
    try {
      if (value === null) localStorage.removeItem(key);
      else localStorage.setItem(key, value);
    } catch {
      // Ignore storage errors (e.g. restricted privacy mode); the UI still works for this view.
    }
  }

  function createIcon(symbolID, className) {
    const svg = document.createElementNS(SVG_NS, 'svg');
    svg.setAttribute('class', `icon ${className || ''}`.trim());
    svg.setAttribute('aria-hidden', 'true');
    const use = document.createElementNS(SVG_NS, 'use');
    use.setAttribute('href', `#${symbolID}`);
    svg.appendChild(use);
    return svg;
  }

  function createSROnly(text) {
    const span = document.createElement('span');
    span.className = 'sr-only';
    span.textContent = text;
    return span;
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
      writeStorage('color-scheme', nextMeta === 'light dark' ? null : nextMeta);
      announce(target === 'dark' ? 'Modo oscuro activado.' : 'Modo claro activado.');
    });

    window.addEventListener('storage', (event) => {
      if (event.key === 'color-scheme') {
        applyStoredScheme(event.newValue);
      }
    });
  }

  // Accessible ARIA tabs with arrow, Home and End keyboard navigation,
  // deep links (#conectar-<tab>) and a remembered last choice.
  const TAB_STORAGE_KEY = 'mcp-mexico-tab';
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
    writeStorage(TAB_STORAGE_KEY, nextTab.dataset.tabKey || null);
  }

  function tabByKey(key) {
    return tabs.find((tab) => tab.dataset.tabKey === key) || null;
  }

  function applyTabFromHash() {
    const match = /^#conectar-([a-z]+)$/.exec(window.location.hash);
    const tab = match ? tabByKey(match[1]) : null;
    if (!tab) return false;
    activateTab(tab, false);
    document.getElementById('instalar')?.scrollIntoView();
    return true;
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

  if (tabs.length > 0 && !applyTabFromHash()) {
    const remembered = tabByKey(readStorage(TAB_STORAGE_KEY) || '');
    if (remembered && remembered.getAttribute('aria-selected') !== 'true') {
      activateTab(remembered, false);
    }
  }
  window.addEventListener('hashchange', applyTabFromHash);

  // Copy-to-clipboard buttons (event delegation so dynamically rendered results work too).
  // Feedback: icon swap + role="status" bubble next to the button; the label never changes width.
  function legacyCopy(text) {
    const previousFocus = document.activeElement;
    const ta = document.createElement('textarea');
    ta.value = text;
    ta.setAttribute('readonly', '');
    ta.className = 'copy-fallback';
    document.body.appendChild(ta);
    ta.select();
    try {
      return document.execCommand('copy');
    } finally {
      ta.remove();
      if (previousFocus instanceof HTMLElement) previousFocus.focus({ preventScroll: true });
    }
  }

  async function copyText(text) {
    try {
      if (!navigator.clipboard || typeof navigator.clipboard.writeText !== 'function') {
        throw new Error('clipboard API unavailable');
      }
      await navigator.clipboard.writeText(text);
    } catch {
      // Plain-HTTP local deployments lack the async Clipboard API; fall back to the legacy path.
      if (!legacyCopy(text)) throw new Error('copy command failed');
    }
  }

  const copyTimers = new WeakMap();
  let lastCopyMessage = '';

  function reportCopy(btn, ok) {
    const wrapper = btn.parentElement;
    const tip = wrapper && wrapper.classList.contains('copy') ? wrapper.querySelector('.copy-tip') : null;
    window.clearTimeout(copyTimers.get(btn));
    btn.removeAttribute('data-copied');
    btn.removeAttribute('data-failed');
    let message = ok ? 'Copiado' : 'No se pudo copiar; selecciona el texto manualmente';
    // VoiceOver skips a message identical to the previous one from the same region.
    if (message === lastCopyMessage) message += '\u00A0';
    lastCopyMessage = message;
    btn.setAttribute(ok ? 'data-copied' : 'data-failed', '');
    if (tip) {
      tip.textContent = '';
      window.requestAnimationFrame(() => {
        tip.textContent = message;
      });
    } else {
      announce(message);
    }
    copyTimers.set(btn, window.setTimeout(() => {
      btn.removeAttribute('data-copied');
      btn.removeAttribute('data-failed');
      if (tip) tip.textContent = '';
    }, 2000));
  }

  document.addEventListener('click', async (event) => {
    const btn = event.target instanceof Element ? event.target.closest('[data-copy-target], [data-copy-text]') : null;
    if (!btn) return;
    let value = btn.getAttribute('data-copy-text');
    if (value === null) {
      const targetId = btn.getAttribute('data-copy-target');
      const target = targetId ? document.getElementById(targetId) : null;
      if (!target) return;
      // innerText keeps rendered line breaks; textContent is the fallback for unrendered nodes.
      value = (target.innerText || target.textContent || '').trim();
    }
    if (!value) return;
    try {
      await copyText(value);
      reportCopy(btn, true);
    } catch {
      reportCopy(btn, false);
    }
  });

  function createCopyButton(label, hiddenContext, text, variant) {
    const wrapper = document.createElement('span');
    wrapper.className = 'copy';
    const btn = document.createElement('button');
    btn.type = 'button';
    btn.className = `btn ${variant || 'btn-secondary'} btn-sm btn-copy`;
    btn.setAttribute('data-copy-text', text);
    btn.appendChild(createIcon('i-copy', 'icon-copy'));
    btn.appendChild(createIcon('i-check', 'icon-check'));
    const labelEl = document.createElement('span');
    labelEl.textContent = label;
    if (hiddenContext) labelEl.appendChild(createSROnly(hiddenContext));
    btn.appendChild(labelEl);
    const tip = document.createElement('span');
    tip.className = 'copy-tip';
    tip.setAttribute('role', 'status');
    wrapper.append(btn, tip);
    return wrapper;
  }

  // Responsive navigation popover sync: native top-layer popover below 42rem, inline nav at >= 42rem.
  const navToggle = document.getElementById('nav-toggle');
  const siteMenu = document.getElementById('site-menu');
  const wideNavMQ = typeof window.matchMedia === 'function' ? window.matchMedia('(min-width: 42rem)') : null;
  const supportsPopover = typeof HTMLElement !== 'undefined' && Object.hasOwn(HTMLElement.prototype, 'popover');

  function closeMobileMenu() {
    if (!siteMenu || !navToggle) return;
    if (supportsPopover && siteMenu.hasAttribute('popover')) {
      try {
        if (siteMenu.matches(':popover-open')) siteMenu.hidePopover();
      } catch {
        // Ignore invalid state if already hidden.
      }
    }
    siteMenu.removeAttribute('data-open');
    navToggle.removeAttribute('data-open');
    if (!supportsPopover && !(wideNavMQ && wideNavMQ.matches)) {
      navToggle.setAttribute('aria-expanded', 'false');
    }
  }

  function syncNavLayout() {
    if (!siteMenu || !navToggle) return;
    const isWide = Boolean(wideNavMQ && wideNavMQ.matches);
    if (isWide) {
      closeMobileMenu();
      siteMenu.removeAttribute('popover');
      navToggle.removeAttribute('aria-expanded');
    } else if (supportsPopover) {
      siteMenu.setAttribute('popover', 'auto');
      navToggle.removeAttribute('aria-expanded');
    } else {
      siteMenu.removeAttribute('popover');
      navToggle.setAttribute('aria-expanded', siteMenu.hasAttribute('data-open') ? 'true' : 'false');
    }
  }

  if (siteMenu && navToggle) {
    syncNavLayout();
    if (wideNavMQ) {
      if (typeof wideNavMQ.addEventListener === 'function') {
        wideNavMQ.addEventListener('change', syncNavLayout);
      } else if (typeof wideNavMQ.addListener === 'function') {
        wideNavMQ.addListener(syncNavLayout);
      }
    }

    siteMenu.addEventListener('toggle', (event) => {
      navToggle.toggleAttribute('data-open', event.newState === 'open');
    });

    siteMenu.addEventListener('click', (event) => {
      if (event.target instanceof Element && event.target.closest('a')) {
        closeMobileMenu();
      }
    });

    if (!supportsPopover) {
      navToggle.addEventListener('click', () => {
        if (wideNavMQ && wideNavMQ.matches) return;
        const nextOpen = !siteMenu.hasAttribute('data-open');
        siteMenu.toggleAttribute('data-open', nextOpen);
        navToggle.toggleAttribute('data-open', nextOpen);
        navToggle.setAttribute('aria-expanded', nextOpen ? 'true' : 'false');
      });
      document.addEventListener('keydown', (event) => {
        if (event.key === 'Escape' && siteMenu.hasAttribute('data-open')) {
          closeMobileMenu();
          navToggle.focus();
        }
      });
      document.addEventListener('click', (event) => {
        if (!siteMenu.hasAttribute('data-open')) return;
        if (event.target instanceof Node && !siteMenu.contains(event.target) && !navToggle.contains(event.target)) {
          closeMobileMenu();
        }
      });
    }
  }

  // Highlight the navigation link of the section currently in view.
  const navLinks = Array.from(document.querySelectorAll('.site-nav a[href^="#"]'));
  if (navLinks.length > 0 && 'IntersectionObserver' in window) {
    const linkFor = new Map(navLinks.map((link) => [link.getAttribute('href').slice(1), link]));
    const sectionObserver = new IntersectionObserver((entries) => {
      for (const entry of entries) {
        if (!entry.isIntersecting) continue;
        const active = linkFor.get(entry.target.id) || null;
        for (const link of navLinks) {
          if (link === active) link.setAttribute('aria-current', 'true');
          else link.removeAttribute('aria-current');
        }
      }
    }, { rootMargin: '-35% 0px -60% 0px' });
    for (const section of document.querySelectorAll('main > section')) {
      sectionObserver.observe(section);
    }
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

  class MCPHTTPError extends Error {
    constructor(status) {
      super(`El servidor respondió HTTP ${status}.`);
      this.name = 'MCPHTTPError';
      this.status = status;
    }
  }

  let rpcSeq = 1;

  async function callMCPTool(name, args, signal) {
    const reqID = rpcSeq++;
    const resp = await fetch('/mcp', {
      method: 'POST',
      signal,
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
      throw new MCPHTTPError(resp.status);
    }
    const raw = await resp.text();
    const frame = parseMCPPayload(raw, resp.headers.get('content-type') || '', reqID);
    if (frame.error) {
      throw new Error(frame.error.message || 'Error en la llamada MCP.');
    }
    return frame.result || {};
  }

  function friendlyError(err) {
    if (err instanceof MCPHTTPError) {
      if (err.status === 429) return 'Hiciste muchas búsquedas seguidas. Espera unos segundos e inténtalo de nuevo.';
      if (err.status === 403) return 'El servidor rechazó la solicitud desde esta página.';
      if (err.status >= 500) return 'El servidor tuvo un problema al consultar los portales. Inténtalo de nuevo en un momento.';
      return `El servidor respondió con un error (HTTP ${err.status}).`;
    }
    if (err instanceof TypeError) {
      return 'No pudimos conectar con el servidor. Revisa tu conexión e inténtalo de nuevo.';
    }
    return err instanceof Error && err.message ? err.message : 'Ocurrió un error inesperado al buscar.';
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

  // Declarative WebMCP + human interactive search form.
  const searchForm = document.getElementById('buscar-datos-form');
  const resultsEl = document.getElementById('buscar-resultados');
  const queryInput = document.getElementById('consulta-input');
  const portalSelect = document.getElementById('portal-select');

  const portalOptions = Array.from(portalSelect ? portalSelect.options : []).filter((opt) => opt.value);
  const portalNames = new Map(
    portalOptions.map((opt) => [opt.value, (opt.textContent || '').trim()]),
  );
  const officialAPIIDs = portalOptions
    .filter((opt) => opt.dataset.apiKind === 'official')
    .map((opt) => opt.value);
  const portalCount = Number.parseInt(bodyEl?.dataset.portalCount || '', 10) || (portalNames.size - officialAPIIDs.length);
  const totalSourceCount = Number.parseInt(bodyEl?.dataset.totalSourceCount || '', 10) || portalNames.size;

  const OFFICIAL_API_SPECS = {
    banxico_sie: {
      toolName: 'banxico_buscar_catalogo',
      groupTitle: 'Banxico SIE — Series económicas',
      badge: 'Banxico SIE',
      unitSingular: 'serie',
      unitPlural: 'series',
      buildArgs: (consulta, limite) => ({ busqueda: consulta, limite, formato: 'json' }),
      extract: (sc) => {
        const list = Array.isArray(sc.series) ? sc.series : [];
        const total = typeof sc.total === 'number' ? sc.total : list.length;
        const items = list.map((s) => {
          const id = String(s.id_serie || '').trim();
          const title = String(s.titulo || id || 'Serie Banxico SIE');
          const chips = [];
          if (id) chips.push(id);
          if (s.periodicidad) chips.push(String(s.periodicidad));
          const metaParts = [];
          if (s.unidad) metaParts.push(String(s.unidad));
          if (s.categoria) metaParts.push(String(s.categoria).replace(/_/g, ' '));
          return {
            id,
            title,
            badge: 'Banxico SIE',
            metaParts,
            chips,
            prompt: `Usa mcp-mexico para consultar en Banco de México (SIE) el dato más reciente y la tendencia reciente de la serie "${title}"${id ? ` (id_serie: ${id})` : ''}.`,
          };
        });
        return { items, total };
      },
    },
    inegi_indicadores: {
      toolName: 'inegi_buscar_catalogo_indicadores',
      groupTitle: 'INEGI Indicadores — BISE / BIE',
      badge: 'INEGI Indicadores',
      unitSingular: 'indicador',
      unitPlural: 'indicadores',
      buildArgs: (consulta, limite) => ({ busqueda: consulta, limite, formato: 'json' }),
      extract: (sc) => {
        const list = Array.isArray(sc.indicadores) ? sc.indicadores : [];
        const total = typeof sc.total === 'number' ? sc.total : list.length;
        const items = list.map((ind) => {
          const id = String(ind.id || '').trim();
          const title = String(ind.nombre || id || 'Indicador INEGI');
          const banco = String(ind.fuente || '').trim();
          const chips = [];
          if (id) chips.push(`ID ${id}`);
          if (banco) chips.push(banco);
          if (ind.periodicidad) chips.push(String(ind.periodicidad));
          const metaParts = [];
          if (ind.unidad) metaParts.push(String(ind.unidad));
          if (ind.cobertura) metaParts.push(String(ind.cobertura));
          return {
            id,
            title,
            badge: 'INEGI Indicadores',
            metaParts,
            chips,
            prompt: `Usa mcp-mexico para consultar en el INEGI el indicador "${title}"${id ? ` (id: ${id}${banco ? `, banco: ${banco}` : ''})` : ''} y explica su evolución reciente.`,
          };
        });
        return { items, total };
      },
    },
    inegi_denue: {
      toolName: 'denue_buscar',
      groupTitle: 'INEGI DENUE — Establecimientos',
      badge: 'INEGI DENUE',
      unitSingular: 'establecimiento',
      unitPlural: 'establecimientos',
      buildArgs: (consulta, limite) => ({ condicion: consulta, limite, formato: 'json' }),
      extract: (sc) => {
        const list = Array.isArray(sc.establecimientos) ? sc.establecimientos : [];
        const total = typeof sc.total_devueltos_api === 'number' && sc.total_devueltos_api > 0
          ? sc.total_devueltos_api
          : list.length;
        const items = list.map((est) => {
          const id = String(est.id || '').trim();
          const title = String(est.nombre || est.razon_social || id || 'Establecimiento DENUE');
          const chips = [];
          if (est.estrato) chips.push(String(est.estrato));
          if (est.tipo) chips.push(String(est.tipo));
          const metaParts = [];
          if (est.clase_actividad) metaParts.push(String(est.clase_actividad));
          if (est.ubicacion) metaParts.push(String(est.ubicacion));
          const descParts = [];
          if (est.direccion) descParts.push(String(est.direccion));
          if (est.colonia) descParts.push(`Col. ${est.colonia}`);
          if (est.codigo_postal) descParts.push(`C.P. ${est.codigo_postal}`);
          return {
            id,
            title,
            url: est.sitio_web || '',
            badge: 'INEGI DENUE',
            metaParts,
            chips,
            description: descParts.join(', '),
            prompt: `Usa mcp-mexico para obtener la ficha completa del establecimiento "${title}"${id ? ` (id DENUE: ${id})` : ''} y resumir su actividad y ubicación.`,
          };
        });
        return { items, total, notice: sc.aviso ? String(sc.aviso) : '' };
      },
    },
    inegi_sakbe: {
      toolName: 'sakbe_buscar_destinos',
      groupTitle: 'INEGI Sakbé — Destinos en la Red Nacional de Caminos',
      badge: 'INEGI Sakbé',
      unitSingular: 'destino',
      unitPlural: 'destinos',
      buildArgs: (consulta, limite) => ({ texto: consulta, limite, formato: 'json' }),
      extract: (sc) => {
        const list = Array.isArray(sc.destinos) ? sc.destinos : [];
        const total = typeof sc.mostrados === 'number' && sc.mostrados > 0 ? sc.mostrados : list.length;
        const items = list.map((dest) => {
          const id = String(dest.id_destino || '').trim();
          const title = String(dest.nombre || id || 'Destino Sakbé');
          const chips = [];
          if (id) chips.push(`ID ${id}`);
          if (dest.tipo) chips.push(String(dest.tipo));
          const metaParts = [];
          if (dest.municipio) metaParts.push(String(dest.municipio));
          if (dest.entidad) metaParts.push(String(dest.entidad));
          return {
            id,
            title,
            badge: 'INEGI Sakbé',
            metaParts,
            chips,
            prompt: `Usa mcp-mexico con INEGI Sakbé para calcular rutas carreteras hacia "${title}"${id ? ` (id_destino: ${id})` : ''}, comparando cuota vs. libre, casetas y combustible.`,
          };
        });
        return { items, total };
      },
    },
  };

  const numberFmt = new Intl.NumberFormat('es-MX');
  const dateFmt = new Intl.DateTimeFormat('es-MX', { dateStyle: 'medium', timeZone: 'UTC' });
  const relFmt = new Intl.RelativeTimeFormat('es-MX', { numeric: 'auto' });

  function createUpdatedTime(raw) {
    const text = String(raw || '').trim();
    const time = document.createElement('time');
    const match = /^(\d{4})-(\d{2})-(\d{2})$/.exec(text);
    const date = match ? new Date(Date.UTC(Number(match[1]), Number(match[2]) - 1, Number(match[3]))) : null;
    if (!date || Number.isNaN(date.getTime())) {
      time.textContent = `Actualizado: ${text}`;
      return time;
    }
    time.dateTime = text;
    const days = Math.round((date.getTime() - Date.now()) / 86400000);
    const absDays = Math.abs(days);
    let relative;
    if (absDays < 31) relative = relFmt.format(days, 'day');
    else if (absDays < 365) relative = relFmt.format(Math.round(days / 30), 'month');
    else relative = relFmt.format(Math.round(days / 365), 'year');
    time.textContent = `Actualizado ${relative}`;
    time.title = dateFmt.format(date);
    return time;
  }

  function submitSearchForm() {
    if (!searchForm) return;
    if (typeof searchForm.requestSubmit === 'function') {
      searchForm.requestSubmit();
    } else {
      searchForm.dispatchEvent(new Event('submit', { cancelable: true, bubbles: true }));
    }
  }

  function renderError(container, message, onRetry) {
    container.replaceChildren();
    const box = document.createElement('div');
    box.className = 'error-box';
    const text = document.createElement('p');
    text.textContent = message;
    box.appendChild(text);
    if (onRetry) {
      const retry = document.createElement('button');
      retry.type = 'button';
      retry.className = 'btn btn-secondary btn-sm';
      retry.textContent = 'Reintentar';
      retry.addEventListener('click', onRetry);
      box.appendChild(retry);
    }
    container.appendChild(box);
  }

  function renderLoading(container, portal) {
    container.replaceChildren();
    const status = document.createElement('p');
    status.className = 'search-status';
    const spinner = document.createElement('span');
    spinner.className = 'spinner';
    spinner.setAttribute('aria-hidden', 'true');
    const label = document.createElement('span');
    label.textContent = portal
      ? `Buscando en ${portalNames.get(portal) || portal}…`
      : officialAPIIDs.length > 0
        ? `Consultando ${totalSourceCount} fuentes en paralelo…`
        : `Consultando ${portalCount} portales en paralelo…`;
    status.append(spinner, label);
    container.appendChild(status);

    const list = document.createElement('ul');
    list.className = 'result-list';
    list.setAttribute('aria-hidden', 'true');
    for (let i = 0; i < 3; i++) {
      const li = document.createElement('li');
      li.className = 'result-item skeleton';
      for (const kind of ['is-title', 'is-meta', 'is-text']) {
        const line = document.createElement('span');
        line.className = `skeleton-line ${kind}`;
        li.appendChild(line);
      }
      list.appendChild(li);
    }
    container.appendChild(list);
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

  function renderEmpty(container, portal) {
    const box = document.createElement('div');
    box.className = 'empty-state';
    const title = document.createElement('p');
    title.textContent = 'No se encontraron conjuntos de datos para esta consulta.';
    const hint = document.createElement('p');
    hint.textContent = portal
      ? 'Prueba quitando el filtro de fuente o usando palabras más generales.'
      : 'Prueba con palabras más generales o con uno de los ejemplos de arriba.';
    box.append(title, hint);
    if (portal && portalSelect) {
      const widen = document.createElement('button');
      widen.type = 'button';
      widen.className = 'btn btn-secondary btn-sm';
      widen.textContent = 'Buscar en todas las fuentes';
      widen.addEventListener('click', () => {
        portalSelect.value = '';
        submitSearchForm();
      });
      box.appendChild(widen);
    }
    container.appendChild(box);
  }

  function renderResultItem(item) {
    const li = document.createElement('li');
    li.className = 'result-item';
    const label = String(item.titulo || item.nombre || item.id || 'Conjunto de datos');

    const title = document.createElement('h3');
    title.className = 'result-title';
    const href = safeExternalHref(item.url);
    if (href) {
      const a = document.createElement('a');
      a.href = href;
      a.rel = 'noopener noreferrer';
      a.textContent = label;
      a.appendChild(createIcon('i-ext', 'icon-ext'));
      a.appendChild(createSROnly(' (abre sitio externo)'));
      title.appendChild(a);
    } else {
      title.textContent = label;
    }
    li.appendChild(title);

    const meta = document.createElement('p');
    meta.className = 'result-meta';
    if (item.portal) {
      const badge = document.createElement('span');
      badge.className = 'badge';
      badge.textContent = portalNames.get(item.portal) || String(item.portal);
      meta.appendChild(badge);
    }
    if (item.organizacion) {
      const org = document.createElement('span');
      org.textContent = String(item.organizacion);
      meta.appendChild(org);
    }
    if (item.actualizado) {
      meta.appendChild(createUpdatedTime(item.actualizado));
    }
    if (meta.childElementCount > 0) li.appendChild(meta);

    const formats = Array.isArray(item.formatos_recursos) ? item.formatos_recursos.filter(Boolean) : [];
    const numResources = typeof item.num_recursos === 'number' ? item.num_recursos : 0;
    if (formats.length > 0 || numResources > 0) {
      const formatList = document.createElement('ul');
      formatList.className = 'format-list';
      formatList.setAttribute('aria-label', 'Formatos disponibles');
      for (const format of formats.slice(0, 8)) {
        const chip = document.createElement('li');
        chip.className = 'format-chip';
        chip.textContent = String(format);
        formatList.appendChild(chip);
      }
      if (numResources > 0) {
        const count = document.createElement('li');
        count.textContent = numResources === 1 ? '1 recurso' : `${numberFmt.format(numResources)} recursos`;
        formatList.appendChild(count);
      }
      li.appendChild(formatList);
    }

    if (item.descripcion) {
      const desc = document.createElement('p');
      desc.className = 'result-desc';
      desc.textContent = String(item.descripcion);
      li.appendChild(desc);
    }

    const actions = document.createElement('div');
    actions.className = 'result-actions';
    const portalPart = item.portal ? ` del portal ${item.portal}` : '';
    const idPart = item.id ? ` (id: ${item.id})` : '';
    const prompt = `Usa mcp-mexico para revisar el conjunto de datos "${label}"${portalPart}${idPart} y resúmelo en español sencillo: qué contiene, quién lo publica y qué preguntas puedo responder con él.`;
    actions.appendChild(createCopyButton('Copiar pregunta para tu IA', ` sobre ${label}`, prompt, 'btn-primary'));
    if (item.id) {
      actions.appendChild(createCopyButton('Copiar ID', ` de ${label}`, String(item.id)));
    }
    li.appendChild(actions);
    return li;
  }

  function renderOfficialItem(item) {
    const li = document.createElement('li');
    li.className = 'result-item';

    const title = document.createElement('h3');
    title.className = 'result-title';
    const href = safeExternalHref(item.url);
    if (href) {
      const a = document.createElement('a');
      a.href = href;
      a.rel = 'noopener noreferrer';
      a.textContent = item.title;
      a.appendChild(createIcon('i-ext', 'icon-ext'));
      a.appendChild(createSROnly(' (abre sitio externo)'));
      title.appendChild(a);
    } else {
      title.textContent = item.title;
    }
    li.appendChild(title);

    const meta = document.createElement('p');
    meta.className = 'result-meta';
    if (item.badge) {
      const badge = document.createElement('span');
      badge.className = 'badge';
      badge.textContent = item.badge;
      meta.appendChild(badge);
    }
    for (const part of item.metaParts || []) {
      const span = document.createElement('span');
      span.textContent = part;
      meta.appendChild(span);
    }
    if (meta.childElementCount > 0) li.appendChild(meta);

    const chips = Array.isArray(item.chips) ? item.chips.filter(Boolean) : [];
    if (chips.length > 0) {
      const chipList = document.createElement('ul');
      chipList.className = 'format-list';
      chipList.setAttribute('aria-label', 'Metadatos');
      for (const chipText of chips.slice(0, 8)) {
        const chip = document.createElement('li');
        chip.className = 'format-chip';
        chip.textContent = chipText;
        chipList.appendChild(chip);
      }
      li.appendChild(chipList);
    }

    if (item.description) {
      const desc = document.createElement('p');
      desc.className = 'result-desc';
      desc.textContent = item.description;
      li.appendChild(desc);
    }

    const actions = document.createElement('div');
    actions.className = 'result-actions';
    actions.appendChild(createCopyButton('Copiar pregunta para tu IA', ` sobre ${item.title}`, item.prompt, 'btn-primary'));
    if (item.id) {
      actions.appendChild(createCopyButton('Copiar ID', ` de ${item.title}`, item.id));
    }
    li.appendChild(actions);
    return li;
  }

  function renderOfficialAPIResults(container, apiID, result, onRetry) {
    container.replaceChildren();
    const spec = OFFICIAL_API_SPECS[apiID];
    if (!spec) {
      renderError(container, 'Fuente oficial no soportada.', onRetry);
      return 'Fuente oficial no soportada.';
    }
    if (result.isError) {
      const text = result.content?.[0]?.text || 'No se pudo completar la búsqueda.';
      renderError(container, text, onRetry);
      return 'No se pudo completar la búsqueda.';
    }

    const sc = extractSearchData(result);
    const { items, total, notice } = spec.extract(sc);
    if (items.length === 0) {
      renderEmpty(container, apiID);
      return `No se encontraron resultados en ${spec.badge}.`;
    }

    const unit = total === 1 ? spec.unitSingular : spec.unitPlural;
    const summary = document.createElement('p');
    summary.className = 'result-summary';
    summary.textContent = items.length < total
      ? `Mostrando ${items.length} de ${numberFmt.format(total)} ${unit} en ${spec.badge}.`
      : `Mostrando ${items.length} ${items.length === 1 ? spec.unitSingular : spec.unitPlural} en ${spec.badge}.`;
    container.appendChild(summary);

    if (notice) {
      const noticeEl = document.createElement('p');
      noticeEl.className = 'result-notice';
      noticeEl.textContent = notice;
      container.appendChild(noticeEl);
    }

    const list = document.createElement('ul');
    list.className = 'result-list';
    for (const item of items) {
      list.appendChild(renderOfficialItem(item));
    }
    container.appendChild(list);
    return `Se encontraron ${numberFmt.format(total)} ${unit} en ${spec.badge}; mostrando ${items.length}.`;
  }

  function createResultGroup(titleText, countText) {
    const group = document.createElement('section');
    group.className = 'result-group';
    const head = document.createElement('h3');
    head.className = 'result-group-head';
    head.appendChild(document.createTextNode(titleText));
    if (countText) {
      const badge = document.createElement('span');
      badge.className = 'count-badge';
      badge.textContent = countText;
      head.appendChild(badge);
    }
    group.appendChild(head);
    return group;
  }

  function renderFederatedAllResults(container, datasetOutcome, officialOutcomes, onRetry) {
    container.replaceChildren();

    let datasetItems = [];
    let datasetTotal = 0;
    let datasetSC = {};
    let datasetError = '';
    if (datasetOutcome.status === 'fulfilled') {
      const res = datasetOutcome.value;
      if (res.isError) {
        datasetError = res.content?.[0]?.text || 'Los portales abiertos no respondieron.';
      } else {
        datasetSC = extractSearchData(res);
        datasetItems = Array.isArray(datasetSC.conjuntos) ? datasetSC.conjuntos : [];
        datasetTotal = typeof datasetSC.total === 'number' ? datasetSC.total : datasetItems.length;
      }
    } else {
      datasetError = friendlyError(datasetOutcome.reason);
    }

    const officialBlocks = [];
    const failedOfficialNames = [];
    for (const entry of officialOutcomes) {
      const spec = OFFICIAL_API_SPECS[entry.apiID];
      if (!spec) continue;
      if (entry.outcome.status !== 'fulfilled' || entry.outcome.value?.isError) {
        failedOfficialNames.push(spec.badge);
        continue;
      }
      const sc = extractSearchData(entry.outcome.value);
      const extracted = spec.extract(sc);
      if (extracted.items.length > 0) {
        officialBlocks.push({ spec, ...extracted });
      }
    }

    const totalOfficialShown = officialBlocks.reduce((acc, b) => acc + b.items.length, 0);
    if (datasetItems.length === 0 && totalOfficialShown === 0) {
      if (datasetError && failedOfficialNames.length === officialOutcomes.length) {
        renderError(container, datasetError, onRetry);
        return datasetError;
      }
      renderEmpty(container, '');
      return 'No se encontraron resultados en las fuentes consultadas.';
    }

    const summaryParts = [];
    if (datasetItems.length > 0) {
      summaryParts.push(`${datasetItems.length} de ${numberFmt.format(datasetTotal)} conjuntos de datos`);
    }
    if (totalOfficialShown > 0) {
      const apiLabel = officialBlocks.length === 1 ? '1 API oficial' : `${officialBlocks.length} APIs oficiales`;
      summaryParts.push(`${totalOfficialShown} coincidencias en ${apiLabel}`);
    }
    const summary = document.createElement('p');
    summary.className = 'result-summary';
    summary.textContent = `Mostrando ${summaryParts.join(' y ')}.`;
    container.appendChild(summary);

    const failedPortals = Array.isArray(datasetSC.errores_portales) ? datasetSC.errores_portales.length : 0;
    if (datasetError) {
      const notice = document.createElement('p');
      notice.className = 'result-notice';
      notice.textContent = `Portales abiertos: ${datasetError}`;
      container.appendChild(notice);
    } else if (datasetSC.aviso || failedPortals > 0) {
      const notice = document.createElement('p');
      notice.className = 'result-notice';
      notice.textContent = datasetSC.aviso
        ? String(datasetSC.aviso)
        : `${failedPortals === 1 ? 'Un portal abierto no respondió' : `${failedPortals} portales abiertos no respondieron`} a tiempo; los resultados pueden estar incompletos.`;
      container.appendChild(notice);
    }
    if (failedOfficialNames.length > 0) {
      const notice = document.createElement('p');
      notice.className = 'result-notice';
      notice.textContent = `No respondieron a tiempo: ${failedOfficialNames.join(', ')}.`;
      container.appendChild(notice);
    }

    if (datasetItems.length > 0) {
      const group = createResultGroup('Conjuntos de datos (portales abiertos)', numberFmt.format(datasetTotal));
      const list = document.createElement('ul');
      list.className = 'result-list';
      for (const item of datasetItems) {
        list.appendChild(renderResultItem(item));
      }
      group.appendChild(list);
      container.appendChild(group);
    }

    for (const block of officialBlocks) {
      const group = createResultGroup(block.spec.groupTitle, numberFmt.format(block.total));
      if (block.notice) {
        const notice = document.createElement('p');
        notice.className = 'result-notice';
        notice.textContent = block.notice;
        group.appendChild(notice);
      }
      const list = document.createElement('ul');
      list.className = 'result-list';
      for (const item of block.items) {
        list.appendChild(renderOfficialItem(item));
      }
      group.appendChild(list);
      container.appendChild(group);
    }

    return summary.textContent;
  }

  function renderSearchResults(container, result, portal, onRetry) {
    container.replaceChildren();
    if (result.isError) {
      const text = result.content?.[0]?.text || 'No se pudo completar la búsqueda.';
      renderError(container, text, onRetry);
      return 'No se pudo completar la búsqueda.';
    }

    const sc = extractSearchData(result);
    const items = Array.isArray(sc.conjuntos) ? sc.conjuntos : [];
    const total = typeof sc.total === 'number' ? sc.total : items.length;

    if (items.length === 0) {
      renderEmpty(container, portal);
      return 'No se encontraron conjuntos de datos.';
    }

    const summary = document.createElement('p');
    summary.className = 'result-summary';
    let summaryText = `Mostrando ${items.length} de ${numberFmt.format(total)} conjuntos de datos encontrados`;
    if (typeof sc.portales_consultados === 'number' && sc.portales_consultados > 1) {
      const ok = typeof sc.portales_exitosos === 'number' ? sc.portales_exitosos : sc.portales_consultados;
      summaryText += ` en ${ok} de ${sc.portales_consultados} portales`;
    }
    summary.textContent = `${summaryText}.`;
    container.appendChild(summary);

    const failed = Array.isArray(sc.errores_portales) ? sc.errores_portales.length : 0;
    if (sc.aviso || failed > 0) {
      const notice = document.createElement('p');
      notice.className = 'result-notice';
      notice.textContent = sc.aviso
        ? String(sc.aviso)
        : `${failed === 1 ? 'Un portal no respondió' : `${failed} portales no respondieron`} a tiempo; los resultados pueden estar incompletos.`;
      container.appendChild(notice);
    }

    const list = document.createElement('ul');
    list.className = 'result-list';
    for (const item of items) {
      list.appendChild(renderResultItem(item));
    }
    container.appendChild(list);
    return `Se encontraron ${numberFmt.format(total)} conjuntos; mostrando ${items.length}.`;
  }

  const exampleChips = document.querySelectorAll('[data-example-query]');
  for (const chip of exampleChips) {
    chip.addEventListener('click', () => {
      if (!searchForm || !queryInput) return;
      queryInput.removeAttribute('aria-invalid');
      queryInput.value = chip.getAttribute('data-example-query') || '';
      if (portalSelect) {
        const wantedPortal = chip.getAttribute('data-example-portal') || '';
        const hasOption = Array.from(portalSelect.options).some((opt) => opt.value === wantedPortal);
        portalSelect.value = hasOption ? wantedPortal : '';
      }
      submitSearchForm();
    });
  }

  queryInput?.addEventListener('input', () => {
    queryInput.removeAttribute('aria-invalid');
  });

  // Detect natural-language / conversational LLM prompts so users never mistake the keyword catalog search for an AI chat.
  const QUESTION_AND_CHAT_TOKENS = new Set([
    'que', 'como', 'cual', 'cuales', 'cuanto', 'cuanta', 'cuantos', 'cuantas',
    'cuando', 'donde', 'adonde', 'quien', 'quienes', 'porque',
    'dime', 'dame', 'muestrame', 'mostrarme', 'explicame', 'explica',
    'resumeme', 'resumir', 'resume', 'analiza', 'analizar', 'compara', 'comparar',
    'buscame', 'encuentrame', 'ayudame', 'puedes', 'podrias', 'quiero', 'quisiera',
    'necesito', 'sabes', 'conoces', 'hola', 'porfa',
  ]);

  const CONVERSATIONAL_PREFIXES = [
    ['hay', 'datos'],
    ['tienes', 'datos'],
    ['existen', 'datos'],
    ['existe', 'algun'],
    ['me', 'puedes'],
    ['me', 'das'],
    ['por', 'favor'],
  ];

  const QUERY_STOPWORDS = new Set([
    ...QUESTION_AND_CHAT_TOKENS,
    'el', 'la', 'los', 'las', 'un', 'una', 'unos', 'unas', 'de', 'del', 'al', 'a',
    'en', 'con', 'por', 'para', 'sin', 'sobre', 'acerca', 'entre', 'hasta', 'desde',
    'hay', 'tiene', 'tienen', 'esta', 'estan', 'estas', 'estoy', 'son', 'es', 'fue', 'fueron', 'ser',
    'datos', 'dato', 'informacion', 'conjunto', 'conjuntos', 'catalogo', 'archivos', 'archivo',
    'abiertos', 'abierto', 'oficiales', 'oficial', 'publicos', 'publico', 'publica', 'publican',
    'mexico', 'favor', 'me', 'te', 'se', 'lo', 'le', 'les', 'nos', 'mi', 'tu', 'su', 'sus',
    'y', 'e', 'o', 'u', 'si', 'no', 'mas', 'muy', 'todo', 'toda', 'todos', 'todas',
    'algun', 'alguna', 'algunos', 'algunas', 'este', 'esta', 'estos', 'estas', 'ese', 'esa',
  ]);

  function normalizeWordToken(word) {
    return word
      .normalize('NFD')
      .replace(/[\u0300-\u036f]/g, '')
      .toLowerCase();
  }

  function detectConversationalQuery(rawQuery) {
    const text = String(rawQuery || '').trim();
    if (!text) return null;

    const rawWords = text.match(/[\p{L}\p{N}]+/gu) || [];
    const normalized = rawWords.map(normalizeWordToken);
    const matched = [];

    if (text.includes('?') || text.includes('¿')) {
      matched.push('signos de pregunta (¿?)');
    }

    for (let i = 0; i < normalized.length; i++) {
      if (QUESTION_AND_CHAT_TOKENS.has(normalized[i])) {
        const displayWord = `«${rawWords[i].toLowerCase()}»`;
        if (!matched.includes(displayWord)) matched.push(displayWord);
      }
    }

    if (matched.length === 0 && normalized.length >= 2) {
      for (const [first, second] of CONVERSATIONAL_PREFIXES) {
        if (normalized[0] === first && normalized[1] === second) {
          matched.push(`«${rawWords[0]} ${rawWords[1]}»`);
          break;
        }
      }
    }

    if (matched.length === 0) return null;

    const kept = [];
    const seen = new Set();
    for (let i = 0; i < rawWords.length; i++) {
      const norm = normalized[i];
      if (norm.length < 2 || QUERY_STOPWORDS.has(norm) || seen.has(norm)) continue;
      seen.add(norm);
      kept.push(rawWords[i]);
      if (kept.length >= 5) break;
    }

    return {
      triggers: matched.slice(0, 3),
      suggestedKeywords: kept.join(' ').slice(0, 60).trim(),
    };
  }

  function renderConversationalNotice(container, rawQuery, detection, baseArgs) {
    container.replaceChildren();
    const box = document.createElement('div');
    box.className = 'ai-notice-box';
    box.setAttribute('role', 'status');

    const head = document.createElement('p');
    head.className = 'ai-notice-head';
    head.appendChild(createIcon('i-info'));
    const headText = document.createElement('span');
    headText.textContent = 'Este buscador no es una IA: solo muestra conjuntos de datos por palabras clave.';
    head.appendChild(headText);
    box.appendChild(head);

    const body = document.createElement('p');
    body.className = 'ai-notice-body';
    const reason = detection.triggers.length > 0 ? ` (${detection.triggers.join(', ')})` : '';
    body.textContent = `Detectamos una pregunta o instrucción conversacional${reason}. Aquí no hay un modelo de lenguaje conectado que responda preguntas: este cuadro solo filtra títulos y descripciones en los portales oficiales.`;
    box.appendChild(body);

    const actions = document.createElement('div');
    actions.className = 'result-actions';

    if (detection.suggestedKeywords) {
      const searchKeywordsBtn = document.createElement('button');
      searchKeywordsBtn.type = 'button';
      searchKeywordsBtn.className = 'btn btn-primary btn-sm';
      searchKeywordsBtn.textContent = `Buscar palabras clave: «${detection.suggestedKeywords}»`;
      searchKeywordsBtn.addEventListener('click', () => {
        if (queryInput) {
          queryInput.value = detection.suggestedKeywords;
          queryInput.removeAttribute('aria-invalid');
        }
        void performSearch({ ...baseArgs, consulta: detection.suggestedKeywords });
      });
      actions.appendChild(searchKeywordsBtn);
    }

    actions.appendChild(
      createCopyButton(
        'Copiar pregunta para tu IA',
        '',
        rawQuery,
        detection.suggestedKeywords ? 'btn-secondary' : 'btn-primary',
      ),
    );

    const connectLink = document.createElement('a');
    connectLink.href = '#instalar';
    connectLink.className = 'btn btn-secondary btn-sm';
    connectLink.textContent = 'Conectar en Claude o ChatGPT';
    actions.appendChild(connectLink);

    box.appendChild(actions);
    container.appendChild(box);
  }

  let searchController = null;

  async function performSearch(args, options = {}) {
    // A newer search supersedes any in-flight one so results never arrive out of order.
    if (searchController) searchController.abort();
    const controller = new AbortController();
    searchController = controller;
    const retry = () => performSearch(args, options);
    const selectedPortal = args.portal || '';
    const officialSpec = selectedPortal ? OFFICIAL_API_SPECS[selectedPortal] : null;

    resultsEl.setAttribute('aria-busy', 'true');
    renderLoading(resultsEl, selectedPortal);
    try {
      if (officialSpec) {
        const toolArgs = officialSpec.buildArgs(args.consulta, args.limite);
        const result = await callMCPTool(officialSpec.toolName, toolArgs, controller.signal);
        if (controller.signal.aborted) return result;
        announce(renderOfficialAPIResults(resultsEl, selectedPortal, result, retry));
        return result;
      }

      if (!selectedPortal && officialAPIIDs.length > 0 && !options.agentInvoked) {
        const officialLimit = Math.min(args.limite, 5);
        const datasetPromise = callMCPTool('buscar_conjuntos_datos', args, controller.signal);
        const officialPromises = officialAPIIDs
          .filter((apiID) => Boolean(OFFICIAL_API_SPECS[apiID]))
          .map((apiID) => {
            const spec = OFFICIAL_API_SPECS[apiID];
            return callMCPTool(spec.toolName, spec.buildArgs(args.consulta, officialLimit), controller.signal)
              .then(
                (value) => ({ apiID, outcome: { status: 'fulfilled', value } }),
                (reason) => ({ apiID, outcome: { status: 'rejected', reason } }),
              );
          });
        const [datasetOutcome, officialOutcomes] = await Promise.all([
          datasetPromise.then(
            (value) => ({ status: 'fulfilled', value }),
            (reason) => ({ status: 'rejected', reason }),
          ),
          Promise.all(officialPromises),
        ]);
        if (controller.signal.aborted) {
          return { content: [{ type: 'text', text: 'Búsqueda reemplazada por una consulta más reciente.' }], isError: true };
        }
        announce(renderFederatedAllResults(resultsEl, datasetOutcome, officialOutcomes, retry));
        return datasetOutcome.status === 'fulfilled'
          ? datasetOutcome.value
          : { content: [{ type: 'text', text: friendlyError(datasetOutcome.reason) }], isError: true };
      }

      const result = await callMCPTool('buscar_conjuntos_datos', args, controller.signal);
      if (controller.signal.aborted) return result;
      announce(renderSearchResults(resultsEl, result, selectedPortal, retry));
      return result;
    } catch (err) {
      if (controller.signal.aborted || (err instanceof DOMException && err.name === 'AbortError')) {
        return { content: [{ type: 'text', text: 'Búsqueda reemplazada por una consulta más reciente.' }], isError: true };
      }
      const msg = friendlyError(err);
      renderError(resultsEl, msg, retry);
      announce(msg);
      return { content: [{ type: 'text', text: msg }], isError: true };
    } finally {
      if (searchController === controller) {
        searchController = null;
        resultsEl.setAttribute('aria-busy', 'false');
      }
    }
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

      let promise;
      if (!consulta) {
        renderError(resultsEl, 'Escribe al menos una palabra clave para buscar.');
        queryInput?.focus();
        promise = Promise.resolve({ content: [{ type: 'text', text: 'Falta el parámetro obligatorio consulta.' }], isError: true });
      } else if (!event.agentInvoked) {
        const conversational = detectConversationalQuery(consulta);
        if (conversational) {
          if (searchController) searchController.abort();
          queryInput?.setAttribute('aria-invalid', 'true');
          renderConversationalNotice(resultsEl, consulta, conversational, args);
          promise = Promise.resolve({ content: [{ type: 'text', text: 'Consulta conversacional detectada en el buscador por palabras clave.' }], isError: false });
        } else {
          queryInput?.removeAttribute('aria-invalid');
          promise = performSearch(args);
        }
      } else {
        promise = performSearch(args, { agentInvoked: true });
      }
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
        name: 'listar_organizaciones',
        description: 'Lista las instituciones publicadoras de un portal con su id (slug exacto) y conteo de conjuntos de datos.',
        inputSchema: {
          type: 'object',
          properties: {
            portal: { type: 'string', description: 'ID del portal a consultar (por defecto datamx).' },
            busqueda: { type: 'string', description: 'Texto opcional para filtrar organizaciones.' },
            limite: { type: 'integer', minimum: 1, maximum: 100, description: 'Máximo de organizaciones a devolver.' },
            formato: { type: 'string', enum: ['toon', 'json', 'markdown'], description: 'Formato de salida (por defecto json).' },
          },
          additionalProperties: false,
        },
        annotations: { readOnlyHint: true },
        execute: async (input = {}) => {
          const args = { formato: typeof input.formato === 'string' ? input.formato : 'json' };
          if (typeof input.portal === 'string' && input.portal.trim()) args.portal = input.portal.trim();
          if (typeof input.busqueda === 'string' && input.busqueda.trim()) args.busqueda = input.busqueda.trim();
          if (Number.isInteger(input.limite)) args.limite = input.limite;
          return await callMCPTool('listar_organizaciones', args);
        },
      },
      {
        name: 'consultar_datos',
        description: 'Consulta y filtra filas de un recurso tabular (DataStore, CSV, TSV, JSON, GeoJSON, XLSX o ZIP) con proyección de columnas y ordenamiento.',
        inputSchema: {
          type: 'object',
          properties: {
            recurso_id: { type: 'string', description: 'UUID o identificador portal:recurso_id del recurso.' },
            portal: { type: 'string', description: 'ID opcional del portal propietario.' },
            consulta: { type: 'string', description: 'Filtro de texto libre opcional.' },
            limite: { type: 'integer', minimum: 1, maximum: 100, description: 'Filas a devolver (1-100).' },
            formato: { type: 'string', enum: ['toon', 'json', 'markdown'], description: 'Formato de salida (por defecto json).' },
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
          if (typeof input.consulta === 'string' && input.consulta.trim()) args.consulta = input.consulta.trim();
          if (Number.isInteger(input.limite)) args.limite = input.limite;
          return await callMCPTool('consultar_datos', args);
        },
      },
      {
        name: 'resumir_recurso',
        description: 'Perfila las columnas de un recurso tabular (tipos inferidos, nulos, rangos numéricos y valores más frecuentes).',
        inputSchema: {
          type: 'object',
          properties: {
            recurso_id: { type: 'string', description: 'UUID o identificador portal:recurso_id del recurso.' },
            portal: { type: 'string', description: 'ID opcional del portal propietario.' },
            formato: { type: 'string', enum: ['toon', 'json', 'markdown'], description: 'Formato de salida (por defecto json).' },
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
          return await callMCPTool('resumir_recurso', args);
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
