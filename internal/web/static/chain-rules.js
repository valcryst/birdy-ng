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
    const kind = row.querySelector('[data-rule-field="kind"]').value;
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

  function seedPeerAS(root, control) {
    if (root.dataset.direction !== 'import') return;
    const condition = control.closest('.rule-cond');
    if (!condition || condition.querySelector('[data-rule-field="kind"]').value !== 'as-position') return;
    const asn = condition.querySelector('[data-as-mode="asn"]');
    if (asn.disabled || asn.value.trim()) return;
    const form = root.closest('form[data-peer-create]');
    const peerAS = (form ? form.elements.namedItem('remoteAS').value : root.dataset.peerAs).trim();
    if (/^[0-9]+$/.test(peerAS) && Number(peerAS) >= 1 && Number(peerAS) <= 4294967295) {
      asn.value = peerAS;
    }
  }

  function syncRows(list, prefix, kindAttribute) {
    [...list.children].forEach((row, index) => {
      setNames(row, `${prefix}_${index}`);
      syncKind(row, kindAttribute);
    });
  }

  function syncActions(owner, prefix) {
    const list = owner.querySelector('[data-action-list]');
    const reject = owner.querySelector('[data-rule-field="action"]').value === 'reject';
    const actions = owner.querySelector('[data-rule-actions]');
    actions.hidden = reject;
    actions.disabled = reject;
    syncRows(list, `${prefix}_act`, 'action-kind');
  }

  function syncRule(row, prefix, index, length) {
    const head = row.querySelector('.rule-row-head');
    setNames(head, prefix);
    head.querySelector('.rule-number').textContent = `Rule ${index + 1}`;
    head.querySelector('[data-rule-command="up"]').disabled = index === 0;
    head.querySelector('[data-rule-command="down"]').disabled = index === length - 1;

    const list = row.querySelector('[data-condition-list]');
    const match = row.querySelector('[data-rule-match]');
    match.hidden = list.children.length < 2;
    match.querySelector(fieldSelector).disabled = match.hidden;
    syncRows(list, `${prefix}_cond`, 'condition-kind');
    list.querySelectorAll('[data-rule-command="remove-condition"]').forEach((button) => {
      button.disabled = list.children.length < 2;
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

  function renumber(root) {
    const prefix = root.dataset.rulesPrefix;
    const rows = root.querySelector('[data-rule-list]').children;
    [...rows].forEach((row, index) => syncRule(row, `${prefix}_rule_${index}`, index, rows.length));
    const fallback = root.querySelector('[data-default-rule]');
    setNames(fallback.querySelector('.rule-row-head'), `${prefix}_default`);
    syncActions(fallback, `${prefix}_default`);
    syncPeerChainSymbols(root);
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
  }

  function moveRule(row, command) {
    if (command === 'up' && row.previousElementSibling) {
      row.previousElementSibling.before(row);
    } else if (command === 'down' && row.nextElementSibling) {
      row.nextElementSibling.after(row);
    }
  }

  function runCommand(root, button) {
    const row = button.closest(ownerSelector);
    const command = button.dataset.ruleCommand;
    switch (command) {
      case 'add-rule': addRule(root); break;
      case 'up':
      case 'down': moveRule(row, command); break;
      case 'remove-rule': row.remove(); break;
      case 'add-condition':
        row.querySelector('[data-condition-list]').append(clone(root, 'condition'));
        break;
      case 'remove-condition': button.closest('.rule-cond').remove(); break;
      case 'add-action': row.querySelector('[data-action-list]').append(clone(root, 'action')); break;
      case 'remove-action': button.closest('.rule-act').remove(); break;
      default: return;
    }
    renumber(root);
    root.dispatchEvent(new Event('change', { bubbles: true }));
  }

  function clearRules(root) {
    root.querySelector('[data-rule-list]').replaceChildren();
    const fallback = root.querySelector('[data-default-rule]');
    const decision = fallback.querySelector('[data-rule-field="action"]');
    decision.value = 'reject';
    fallback.querySelector('[data-action-list]').replaceChildren();
    renumber(root);
  }

  document.querySelectorAll('.rules[data-rules-prefix]').forEach((root) => {
    if (root.hasAttribute('data-chain-locked')) return;
    root.addEventListener('click', (event) => {
      const button = event.target.closest('[data-rule-command]');
      if (button && !button.matches(':disabled')) runCommand(root, button);
    });
    root.addEventListener('change', (event) => {
      const field = event.target.dataset.ruleField;
      if (field === 'action' && event.target.value === 'reject') {
        event.target.closest(ownerSelector).querySelector('[data-action-list]').replaceChildren();
      }
      if (field === 'action' || field === 'kind' || field === 'mode') renumber(root);
      if (field === 'kind' || field === 'mode') seedPeerAS(root, event.target);
      if (field === 'text') syncPeerChainSymbols(root);
    });
    root.closest('form[data-peer-create]')?.elements.namedItem('template')
      ?.addEventListener('change', () => syncPeerChainSymbols(root));
    root.addEventListener('rules:clear', () => clearRules(root));
    renumber(root);
  });
})();
