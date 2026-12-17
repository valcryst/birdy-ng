(() => {
  const form = document.querySelector('.lg-routes-form');
  if (!form) return;

  const target = document.getElementById('target');
  const label = document.getElementById('target-label');
  const picker = document.getElementById('lg-peer-picker');
  const options = document.getElementById('lg-peer-options');
  const status = picker.querySelector('[role="status"]');
  const supportsPicker = typeof picker.showPopover === 'function';
  let peerQuery;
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

  function syncQuery() {
    const next = form.elements.type.value !== 'for';
    if (peerQuery === next) return;
    if (peerQuery !== undefined) {
      values.set(peerQuery, target.value);
      target.value = values.get(next) || '';
    }
    peerQuery = next;
    label.textContent = next ? 'Peer name' : 'Prefix or IP';
    target.placeholder = next ? 'Select or type a peer' : 'e.g. 192.0.2.0/24 or 8.8.8.8';
    if (!supportsPicker) return;
    if (next) {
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
    if (!peerQuery || !supportsPicker) return;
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
    if (!peerQuery || event.isComposing) return;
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
    count.textContent = `${shown} of ${routes.length} on this page`;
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
