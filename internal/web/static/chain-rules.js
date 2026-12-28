(() => {
  const ownerSelector = '.rule-row, [data-default-rule]';
  const fieldSelector = '[data-rule-field]';

  function setNames(container, prefix) {
    container.querySelectorAll(fieldSelector).forEach((field) => {
      const name = `${prefix}_${field.dataset.ruleField}`;
      field.name = name;
      if (field.id) field.id = name;
    });
    const label = container.querySelector('label[for]');
    if (label) label.htmlFor = `${prefix}_action`;
  }

  function syncKind(row, kindAttribute) {
    const select = row.querySelector('[data-rule-field="kind"]');
    const kind = select.value;
    select.title = select.selectedOptions[0].textContent;
    row.querySelectorAll(`[data-${kindAttribute}]`).forEach((wrapper) => {
      wrapper.hidden = wrapper.getAttribute(`data-${kindAttribute}`) !== kind;
      wrapper.querySelectorAll(fieldSelector).forEach((field) => {
        field.disabled = wrapper.hidden || !matchesASMode(wrapper, field);
      });
    });
  }

  function matchesASMode(wrapper, field) {
    if (!field.dataset.asMode) return true;
    const mode = wrapper.querySelector('[data-rule-field="mode"]').value;
    field.hidden = field.dataset.asMode !== mode;
    return !field.hidden;
  }

  function peerAS(root) {
    const form = root.closest('form[data-peer-create]');
    const value = (form ? form.elements.namedItem('remoteAS').value : root.dataset.peerAs).trim();
    return /^[0-9]+$/.test(value) && Number(value) >= 1 && Number(value) <= 4294967295 ? value : '';
  }

  function seedPeerAS(root, control) {
    if (root.dataset.direction !== 'import') return;
    const condition = control.closest('.rule-cond');
    if (!condition || condition.querySelector('[data-rule-field="kind"]').value !== 'as-position') return;
    const asn = condition.querySelector('[data-as-mode="asn"]');
    if (asn.disabled || asn.value.trim()) return;
    asn.value = root.peerAS();
  }

  function syncRouteSourcePicker(condition, name) {
    if (!HTMLElement.prototype.showPopover || !CSS.supports('position-area: bottom span-right')) return;
    const trigger = condition.querySelector('[data-route-source-trigger]');
    const menu = condition.querySelector('.rule-source-menu');
    const values = [...menu.querySelectorAll('input:checked')].map((input) => input.value);
    const summary = values.slice(0, 2).join(', ');
    trigger.querySelector('[data-route-source-values]').textContent = summary || 'Choose route sources';
    trigger.querySelector('.rule-source-more').hidden = values.length < 3;
    trigger.setAttribute('aria-label', values.length ? `Route sources: ${summary}${values.length > 2 ? ' ..' : ''}` : 'Choose route sources');
    trigger.hidden = false;
    trigger.disabled = condition.querySelector('[data-rule-field="kind"]').value !== 'source';
    if (trigger.disabled && menu.matches(':popover-open')) menu.hidePopover();
    menu.id = `${name}_sources`;
    menu.setAttribute('popover', 'auto');
    trigger.setAttribute('popovertarget', menu.id);
  }

  function syncRows(list, prefix, kindAttribute) {
    [...list.children].forEach((row, index) => {
      const name = `${prefix}_${index}`;
      setNames(row, name);
      syncKind(row, kindAttribute);
      if (kindAttribute === 'condition-kind') syncRouteSourcePicker(row, name);
    });
  }

  function syncActions(owner, prefix) {
    const list = owner.querySelector('[data-action-list]');
    const decision = owner.querySelector('[data-rule-field="action"]');
    const reject = decision.value === 'reject';
    const named = owner.closest('[data-named-filter]');
    decision.dataset.decision = decision.value;
    const actions = owner.querySelector('[data-rule-actions]');
    actions.hidden = reject && !named;
    actions.disabled = actions.hidden;
    const addAction = owner.querySelector('[data-rule-command="add-action"]');
    addAction.hidden = reject;
    addAction.disabled = reject;
    const log = actions.querySelector('.filter-log');
    if (log) {
      const field = log.querySelector('input');
      field.id = field.name = `${prefix}_${field.dataset.ruleField}`;
      log.querySelector('label').htmlFor = field.id;
      const continues = decision.value === 'continue';
      if (continues) log.hidden = true;
      field.disabled = log.hidden;
      owner.querySelector('[data-rule-command="add-log"]').hidden = continues || !log.hidden;
    }
    syncRows(list, `${prefix}_act`, 'action-kind');
    [...list.children].forEach((row) => {
      if (named) row.querySelectorAll('select, [data-action-kind]').forEach((field) => {
        field.inert = reject;
      });
      row.querySelector('[data-rule-command="up-action"]').disabled = reject || !row.previousElementSibling;
      row.querySelector('[data-rule-command="down-action"]').disabled = reject || !row.nextElementSibling;
    });
  }

  function syncRule(row, prefix, index, length) {
    const head = row.querySelector('.rule-row-head');
    setNames(head, prefix);
    row.querySelector('[data-rule-number]').textContent = index + 1;
    head.querySelector('[data-rule-command="up"]').disabled = index === 0;
    head.querySelector('[data-rule-command="down"]').disabled = index === length - 1;

    const list = row.querySelector('[data-condition-list]');
    const match = row.querySelector('[data-rule-match]');
    match.hidden = list.children.length < 2;
    match.querySelector(fieldSelector).disabled = match.hidden;
    setNames(match, prefix);
    syncRows(list, `${prefix}_cond`, 'condition-kind');
    row.querySelector('[data-rule-always]').hidden = list.children.length > 0;
    // Without a condition, accept or reject would end the filter for every route.
    const canRunAlways = row.closest('[data-named-filter]') && head.querySelector('[data-rule-field="action"]').value === 'continue';
    list.querySelectorAll('[data-rule-command="remove-condition"]').forEach((button, index) => {
      button.disabled = index === 0 && !canRunAlways;
    });
    syncActions(row, prefix);
  }

  function syncPeerChainSymbols(root) {
    const template = root.closest('form[data-peer-create]')?.elements.namedItem('template');
    if (!template || template.selectedIndex < 0) return;
    const position = `,${template.selectedIndex},`;
    root.querySelectorAll('option[data-visible-in]')
      .forEach((option) => {
        option.hidden = !option.dataset.visibleIn.includes(position) && !option.selected;
        option.disabled = option.hidden;
      });
  }

  function watchFilterScope(root) {
    const form = root.closest('form[data-filter-scope]');
    if (!form) return;
    const { files, symbols } = JSON.parse(form.dataset.filterScope);
    const file = form.elements.namedItem('file');
    const sync = () => {
      const knownFile = Object.hasOwn(files, file.value);
      function outsideScope(name) {
        return knownFile && !(Object.hasOwn(symbols, name) && symbols[name] < files[file.value]);
      }
      root.querySelectorAll('select[data-rule-field="text"] option[value]:not([value=""]), datalist option')
        .forEach((option) => {
          const outside = outsideScope(option.value);
          // Keep the draft intact when moving it to a file where a selected symbol is unavailable.
          option.hidden = outside && !option.selected;
          option.disabled = option.hidden;
          option.toggleAttribute('data-out-of-scope', outside);
        });
    };
    file.addEventListener('change', sync);
    root.addEventListener('rules:renumber', sync);
    root.addEventListener('change', (event) => {
      if (event.target.dataset.ruleField === 'text') sync();
    });
  }

  function renumber(root) {
    const prefix = root.dataset.rulesPrefix;
    const rows = root.querySelector('[data-rule-list]').children;
    [...rows].forEach((row, index) => syncRule(row, `${prefix}_rule_${index}`, index, rows.length));
    const fallback = root.querySelector('[data-default-rule]');
    setNames(fallback.querySelector('.rule-row-head'), `${prefix}_default`);
    syncActions(fallback, `${prefix}_default`);
    syncPeerChainSymbols(root);
    root.dispatchEvent(new Event('rules:renumber'));
  }

  function clone(root, name) {
    return root.querySelector(`template[data-rule-template="${name}"]`)
      .content.firstElementChild.cloneNode(true);
  }

  function addRule(root) {
    const row = clone(root, 'rule');
    const conditions = row.querySelector('[data-condition-list]');
    if (!conditions.children.length) conditions.append(clone(root, 'condition'));
    root.querySelector('[data-rule-list]').append(row);
    return conditions.firstElementChild;
  }

  function addAlwaysRule(root) {
    const row = clone(root, 'rule');
    row.querySelector('[data-condition-list]').replaceChildren();
    row.querySelector('[data-rule-field="action"]').value = 'continue';
    root.querySelector('[data-rule-list]').append(row);
    return appendRuleRow(root, row.querySelector('[data-action-list]'), 'action');
  }

  function appendRuleRow(root, list, name) {
    const row = clone(root, name);
    list.append(row);
    return row;
  }

  function moveChainRow(row, command) {
    if (command === 'up' && row.previousElementSibling) {
      row.previousElementSibling.before(row);
    } else if (command === 'down' && row.nextElementSibling) {
      row.nextElementSibling.after(row);
    }
  }

  function runCommand(root, button) {
    const row = button.closest(ownerSelector);
    const command = button.dataset.ruleCommand;
    let added;
    switch (command) {
      case 'add-rule': added = addRule(root); break;
      case 'add-always-rule': added = addAlwaysRule(root); break;
      case 'up':
      case 'down': moveChainRow(row, command); break;
      case 'up-action':
      case 'down-action':
        moveChainRow(button.closest('.rule-act'), command === 'up-action' ? 'up' : 'down');
        break;
      case 'remove-rule': row.remove(); break;
      case 'add-condition':
        added = appendRuleRow(root, row.querySelector('[data-condition-list]'), 'condition');
        break;
      case 'remove-condition': button.closest('.rule-cond').remove(); break;
      case 'add-action':
        added = appendRuleRow(root, row.querySelector('[data-action-list]'), 'action');
        break;
      case 'remove-action': button.closest('.rule-act').remove(); break;
      case 'add-log':
      case 'remove-log': {
        const log = row.querySelector('.filter-log');
        log.hidden = command === 'remove-log';
        const field = log.querySelector('input');
        if (log.hidden) {
          field.value = '';
          field.dataset.ruleField = 'log';
          field.setAttribute('aria-label', 'Log message');
          field.placeholder = 'Optional log text';
          field.classList.remove('mono');
          added = row.querySelector('[data-rule-command="add-log"]');
        } else {
          added = field;
        }
        break;
      }
      default: return;
    }
    renumber(root);
    if (added) {
      const field = added.matches('input, button') ? added : added.querySelector('[data-condition-search]:not([hidden]) input') ||
        added.querySelector('span:not([hidden]) > input:not(:disabled)') ||
        added.querySelector('[data-rule-field="kind"]');
      field.focus();
    }
    root.dispatchEvent(new Event('change', { bubbles: true }));
  }

  function clearRules(root) {
    root.querySelector('[data-rule-list]').replaceChildren();
    const fallback = root.querySelector('[data-default-rule]');
    const decision = fallback.querySelector('[data-rule-field="action"]');
    decision.value = 'reject';
    const message = fallback.querySelector('.filter-log input');
    if (message) {
      message.value = '';
      message.closest('.filter-log').hidden = true;
    }
    fallback.querySelector('[data-action-list]').replaceChildren();
    renumber(root);
  }

  document.querySelectorAll('.rules[data-rules-prefix]').forEach((root) => {
    if (root.hasAttribute('data-chain-locked')) return;
    root.peerAS = () => peerAS(root);
    root.addEventListener('click', (event) => {
      const button = event.target.closest('[data-rule-command]');
      if (button && !button.matches(':disabled')) runCommand(root, button);
    });
    root.addEventListener('toggle', (event) => {
      if (!event.target.matches('.rule-source-menu')) return;
      event.target.previousElementSibling.setAttribute('aria-expanded', String(event.newState === 'open'));
    }, true);
    root.addEventListener('change', (event) => {
      const field = event.target.dataset.ruleField;
      if (field === 'action' || field === 'kind' || field === 'mode' ||
          event.target.closest('.rule-source-menu')) renumber(root);
      if (field === 'kind' || field === 'mode') seedPeerAS(root, event.target);
      if (field === 'text') syncPeerChainSymbols(root);
    });
    root.closest('form[data-peer-create]')?.elements.namedItem('template')
      ?.addEventListener('change', () => syncPeerChainSymbols(root));
    root.addEventListener('rules:clear', () => clearRules(root));
    watchFilterScope(root);
    renumber(root);
  });
})();
