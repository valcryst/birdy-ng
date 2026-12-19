(() => {
  const form = document.querySelector('.lg-routes-form');
  if (!form) return;

  const target = document.getElementById('target');
  const label = document.getElementById('target-label');
  const picker = document.getElementById('lg-peer-picker');
  const options = document.getElementById('lg-peer-options');
  const status = picker.querySelector('[role="status"]');
  const supportsPicker = typeof picker.showPopover === 'function';
  const queryKinds = {
    for: { group: 'for', label: 'Prefix or IP', placeholder: 'e.g. 192.0.2.0/24 or 8.8.8.8' },
    origin: { group: 'origin', label: 'Origin ASN', placeholder: 'e.g. 64496' },
    transit: { group: 'transit', label: 'Intermediate ASN', placeholder: 'e.g. 64496' },
    protocol: { group: 'peer', label: 'Peer name', placeholder: 'Select or type a peer' },
    export: { group: 'peer', label: 'Peer name', placeholder: 'Select or type a peer' },
    noexport: { group: 'peer', label: 'Peer name', placeholder: 'Select or type a peer' },
  };
  const excludeField = form.querySelector('.lg-query-exclude');
  const exclude = form.elements.exclude_transit;
  let current;
  // Targets are kept per group so a peer name does not leak into an ASN query.
  const values = new Map();
  let peers;
  let loading = false;
  let loadFailed = false;
  let filter = '';
  let matches = [];
  let active = -1;

  function isOpen() {
    return supportsPicker && picker.matches(':popover-open');
  }

  function closePicker() {
    if (!isOpen()) return;
    picker.hidePopover();
    target.setAttribute('aria-expanded', 'false');
    target.removeAttribute('aria-activedescendant');
  }

  function isPeerQuery() {
    return current?.group === 'peer';
  }

  function syncQuery() {
    const next = queryKinds[form.elements.type.value] ?? queryKinds.for;
    if (current?.group === next.group) return;
    if (current) {
      values.set(current.group, target.value);
      target.value = values.get(next.group) || '';
    }
    current = next;
    label.textContent = next.label;
    target.placeholder = next.placeholder;
    // A disabled input is not submitted, so a stale exclusion cannot filter an ASN or peer query.
    const prefixQuery = next.group === 'for';
    if (excludeField) excludeField.hidden = !prefixQuery;
    if (exclude) exclude.disabled = !prefixQuery;
    if (!supportsPicker) return;
    if (isPeerQuery()) {
      target.setAttribute('role', 'combobox');
      target.setAttribute('aria-autocomplete', 'list');
      target.setAttribute('aria-controls', options.id);
      target.setAttribute('aria-expanded', 'false');
    } else {
      closePicker();
      ['role', 'aria-autocomplete', 'aria-controls', 'aria-expanded'].forEach((attr) => target.removeAttribute(attr));
    }
  }

  function renderPicker() {
    const names = peers ?? [];
    matches = names.filter((name) => name.toLowerCase().includes(filter));
    active = -1;
    target.removeAttribute('aria-activedescendant');
    options.replaceChildren(...matches.map((name, index) => {
      const option = document.createElement('div');
      option.id = `${options.id}-${index}`;
      option.dataset.index = index;
      option.setAttribute('role', 'option');
      option.setAttribute('aria-selected', 'false');
      option.textContent = name;
      return option;
    }));
    status.textContent = loading ? 'Loading peers…' : loadFailed ? 'Could not load peers. You can still type a peer name.' :
      !names.length ? 'No BGP peers reported by this router.' : !matches.length ? 'No matching peers.' : '';
    picker.scrollTop = 0;

    const rect = target.getBoundingClientRect();
    const below = window.innerHeight - rect.bottom - 6;
    const above = rect.top - 6;
    picker.style.width = `${rect.width}px`;
    picker.style.left = `${rect.left}px`;
    picker.style.top = `${rect.bottom + 2}px`;
    picker.style.maxHeight = 'min(18rem, 42vh)';
    const flip = picker.offsetHeight > below && above > below;
    picker.style.maxHeight = `min(18rem, 42vh, ${Math.max(0, flip ? above : below)}px)`;
    if (flip) picker.style.top = `${rect.top - picker.offsetHeight - 2}px`;
  }

  async function loadPeers() {
    loading = true;
    loadFailed = false;
    try {
      // The dashboard endpoint follows the selected instance, including remote routers.
      const response = await fetch('/api/dashboard');
      if (!response.ok) throw new Error('Dashboard unavailable');
      const dashboard = await response.json();
      if (dashboard.pollErr && !dashboard.protocols?.length) throw new Error('Peer inventory unavailable');
      const names = (dashboard.protocols || [])
        .filter((row) => row?.proto?.toUpperCase() === 'BGP' && typeof row.name === 'string' && row.name && row.name !== 'all')
        .map((row) => row.name);
      peers = [...new Set(names)].sort((a, b) => a.localeCompare(b));
    } catch (_) {
      loadFailed = true;
    } finally {
      loading = false;
      if (isOpen()) renderPicker();
    }
  }

  function openPicker(query) {
    if (!isPeerQuery() || !supportsPicker) return;
    filter = query.trim().toLowerCase();
    if (!isOpen()) {
      if (!peers && !loading) loadPeers();
      picker.showPopover();
      target.setAttribute('aria-expanded', 'true');
    }
    renderPicker();
  }

  function selectPeer(index) {
    target.value = matches[index];
    closePicker();
  }

  form.addEventListener('change', (event) => {
    if (event.target.name === 'type') syncQuery();
    if (event.target.name === 'family') {
      if (typeof form.requestSubmit === 'function') form.requestSubmit();
      else form.submit();
    }
  });
  window.addEventListener('pageshow', syncQuery);
  syncQuery();
  if (!supportsPicker) return;

  target.addEventListener('focus', () => openPicker(''));
  target.addEventListener('click', () => {
    if (!isOpen()) openPicker('');
  });
  target.addEventListener('input', () => openPicker(target.value));
  target.addEventListener('blur', closePicker);
  target.addEventListener('keydown', (event) => {
    if (!isPeerQuery() || event.isComposing) return;
    if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
      if (!isOpen()) openPicker('');
      if (!matches.length) return;
      event.preventDefault();
      const down = event.key === 'ArrowDown';
      options.children[active]?.setAttribute('aria-selected', 'false');
      active = active < 0 ? (down ? 0 : matches.length - 1) :
        Math.max(0, Math.min(matches.length - 1, active + (down ? 1 : -1)));
      const option = options.children[active];
      option.setAttribute('aria-selected', 'true');
      target.setAttribute('aria-activedescendant', option.id);
      option.scrollIntoView({ block: 'nearest' });
    } else if (isOpen() && event.key === 'Enter' && active >= 0) {
      event.preventDefault();
      selectPeer(active);
    } else if (isOpen() && event.key === 'Escape') {
      event.preventDefault();
      closePicker();
    }
  });
  picker.addEventListener('mousedown', (event) => {
    if (event.target.closest('[role="option"]')) event.preventDefault();
  });
  picker.addEventListener('click', (event) => {
    const option = event.target.closest('[role="option"]');
    if (option) selectPeer(Number(option.dataset.index));
  });
  document.querySelector('[data-tabs]')?.addEventListener('click', closePicker);
  window.addEventListener('popstate', closePicker);
  window.addEventListener('resize', closePicker);
  document.addEventListener('scroll', (event) => {
    if (event.target !== picker) closePicker();
  }, true);
})();

(() => {
  const controls = document.getElementById('lg-results-controls');
  if (!controls) return;

  const tables = [...document.querySelectorAll('[data-lg-table]')].map((card) => ({
    card,
    routes: [...card.querySelectorAll('[data-lg-route]')].map((row) => ({ row, text: row.textContent.toLowerCase() })),
  }));
  const routes = tables.flatMap(({ routes }) => routes);
  const filters = [...controls.querySelectorAll('[data-route-filter]')];
  const search = document.getElementById('topbar-search-input');
  const count = document.getElementById('lg-route-count');
  const empty = document.getElementById('lg-no-filter-matches');
  const total = count.dataset.total === '' ? null : Number(count.dataset.total);
  const family = count.dataset.family || 'ipv4+ipv6';
  const number = new Intl.NumberFormat('en');

  for (const select of filters) {
    const values = new Set(routes.map(({ row }) => row.dataset[select.dataset.routeFilter]).filter(Boolean));
    for (const value of [...values].sort((a, b) => a.localeCompare(b))) select.add(new Option(value, value));
    select.disabled = values.size === 0;
  }

  function applyFilters() {
    const query = search?.value.trim().toLowerCase() ?? '';
    const selected = filters.filter((select) => select.value).map((select) => [select.dataset.routeFilter, select.value]);
    let shown = 0;
    for (const { card, routes } of tables) {
      let visible = 0;
      for (const { row, text } of routes) {
        const match = text.includes(query) && selected.every(([key, value]) => row.dataset[key] === value);
        row.hidden = !match;
        if (match) visible++;
      }
      card.hidden = visible === 0;
      shown += visible;
    }
    // The server total only describes the whole query; a browser-side filter narrows this page alone, so it is reported separately.
    const filtered = shown !== routes.length;
    if (!filtered) {
      count.textContent = total === null ? `${number.format(routes.length)} routes on this page (${family})` :
        `${number.format(routes.length)} of ${number.format(total)} (${family})`;
    } else {
      count.textContent = `${number.format(shown)} of ${number.format(routes.length)} shown on this page` +
        (total === null ? ` (${family})` : ` · ${number.format(total)} total (${family})`);
    }
    empty.hidden = shown !== 0;
  }

  controls.addEventListener('change', applyFilters);
  search?.addEventListener('input', applyFilters);
  search?.addEventListener('keydown', (event) => {
    if (event.key === 'Escape') applyFilters();
  });
  window.addEventListener('pageshow', applyFilters);
  applyFilters();
  controls.hidden = false;
})();

(() => {
  const form = document.querySelector('.trace-form');
  if (!form) return;

  const target = document.getElementById('trace-target');
  const label = document.getElementById('trace-target-label');
  const transitField = form.querySelector('.trace-transit-field');
  const transit = form.elements.transit;
  const values = new Map();
  let asnQuery;

  function syncTraceQuery() {
    const next = form.elements.type.value === 'origin';
    if (asnQuery === next) return;
    if (asnQuery !== undefined) {
      values.set(asnQuery, target.value);
      target.value = values.get(next) || '';
    }
    asnQuery = next;
    label.textContent = next ? 'ASN' : 'Prefix or IP address';
    target.placeholder = next ? 'an AS number, e.g. 64496' : 'a prefix or an IP address';
    // A disabled input is not submitted, so a hidden transit ASN cannot narrow a prefix trace.
    transitField.hidden = !next;
    transit.disabled = !next;
  }

  form.addEventListener('change', (event) => {
    if (event.target.name === 'type') syncTraceQuery();
  });
  window.addEventListener('pageshow', syncTraceQuery);
  syncTraceQuery();
})();
