(() => {
  const roots = document.querySelectorAll('.rules:not([data-chain-locked])');
  if (!roots.length || !HTMLElement.prototype.showPopover) return;

  const search = '[data-condition-search] input';
  const communitySearch = '[data-community-search]';
  const operandSearch = '[data-operand-search]';
  const searchFields = `${search}, ${communitySearch}, ${operandSearch}`;
  const symbolKinds = ['function', 'prefix-set'];
  const searchKinds = [...symbolKinds, 'expression'];
  const popup = document.createElement('div');
  popup.id = 'chain-condition-options';
  popup.className = 'chain-condition-options';
  popup.setAttribute('role', 'listbox');
  popup.setAttribute('aria-label', 'Symbols');
  popup.setAttribute('popover', 'manual');
  document.body.append(popup);

  let activeInput = null;
  let matches = [];
  let highlighted = -1;

  function conditionField(row, kind) {
    return row.querySelector(`[data-condition-kind="${kind}"] [data-rule-field="text"]`);
  }

  function symbolExpression(kind, option) {
    return kind === 'function' ? `${option.value}()` : `net ~ ${option.value}`;
  }

  function describeSearch(input) {
    input.setAttribute('role', 'combobox');
    input.setAttribute('aria-controls', popup.id);
    input.setAttribute('aria-autocomplete', 'list');
    input.setAttribute('aria-expanded', String(activeInput === input));
  }

  function syncConditionSearch(root) {
    if (activeInput && !activeInput.isConnected) closeConditionOptions();
    root.querySelectorAll(`${communitySearch}, ${operandSearch}`).forEach((input) => {
      // The browser's own list would open on top of this one.
      input.removeAttribute('list');
      describeSearch(input);
    });
    root.querySelectorAll(search).forEach((input) => {
      const row = input.closest('.rule-cond');
      const kind = row.querySelector('[data-rule-field="kind"]').value;
      const shown = searchKinds.includes(kind);
      input.parentElement.hidden = !shown;
      if (!shown && activeInput === input) closeConditionOptions();
      describeSearch(input);
      row.classList.toggle('has-condition-search', shown);
      if (!shown) return;
      const field = conditionField(row, kind);
      input.value = field.value && kind !== 'expression' ? symbolExpression(kind, field) : field.value;
    });
  }

  function visibleConditionOption(option) {
    if (!option.value || option.hidden || option.disabled || option.hasAttribute('data-out-of-scope')) return false;
    if (!option.dataset.visibleIn) return true;
    const form = option.closest('form');
    const target = form.matches('[data-peer-create]') ? form.elements.namedItem('template') :
      form.elements.namedItem('file');
    return !target || option.dataset.visibleIn.includes(`,${target.selectedIndex},`);
  }

  // The name of a call that is the whole condition so far, with or without its ")".
  function typedCall(text) {
    return /^\s*(\w+)\s*\([^()]*\)?\s*$/.exec(text)?.[1];
  }

  function findCalls(row, text, query) {
    const typed = typedCall(text);
    return [...row.closest('.rules').querySelectorAll('[data-rule-calls] option')]
      .filter(visibleConditionOption)
      .filter((option) => typed ? option.value === typed : query.every((term) => option.label.toLowerCase().includes(term)))
      .map((option) => ({ kind: 'expression', value: option.value, expression: option.label, call: true }));
  }

  function findConditionSymbols(row, text) {
    const query = text.toLowerCase().trim().split(/\s+/);
    const symbols = symbolKinds.flatMap((kind) => [...conditionField(row, kind).options]
      .filter(visibleConditionOption)
      .map((option) => ({ kind, value: option.value, expression: symbolExpression(kind, option) })))
      .filter(({ expression }) => query.every((term) => expression.toLowerCase().includes(term)));
    return [...findCalls(row, text, query), ...symbols].slice(0, 12);
  }

  function fitsAction(kind, option) {
    const type = /-(standard|extended|large)-community$/.exec(kind)?.[1];
    const attributes = { standard: 'bgp_community', extended: 'bgp_ext_community', large: 'bgp_large_community' };
    return !type || option.dataset.attribute === attributes[type];
  }

  const names = (input, list) => [...input.closest('.rules').querySelectorAll(`[${list}] option`)].filter(visibleConditionOption);

  function matching(text, options) {
    const query = text.toLowerCase().trim().split(/\s+/);
    return options.filter((option) => query.every((term) => `${option.value} ${option.label}`.toLowerCase().includes(term)))
      .map((option) => ({ plain: true, value: option.value, expression: option.value, note: option.label }));
  }

  function findCommunities(input) {
    const kind = input.closest('.rule-act')?.querySelector('[data-rule-field="kind"]').value || '';
    const sets = /^(delete|filter)-/.test(kind) ? names(input, 'data-rule-operands')
      .filter((option) => option.dataset.operand === 'community-set') : [];
    return matching(input.value, [...names(input, 'data-rule-communities').filter(() => !kind.startsWith('filter-')), ...sets]
      .filter((option) => fitsAction(kind, option)));
  }

  function findOperands(input) {
    const kinds = input.dataset.operandSearch.split(' ');
    const options = names(input, 'data-rule-operands').filter((option) => kinds.includes(option.dataset.operand));
    if (!kinds.includes('function') && !input.hasAttribute('data-operand-call')) return matching(input.value, options);
    const typed = typedCall(input.value);
    return matching(typed || input.value, options).filter((match) => !typed || match.value === typed)
      .map((match) => ({ ...match, call: true, expression: `${match.value}(${match.note})`, note: 'Function' }));
  }

  function closeConditionOptions() {
    if (!activeInput) return;
    popup.hidePopover();
    activeInput.setAttribute('aria-expanded', 'false');
    activeInput.removeAttribute('aria-activedescendant');
    activeInput = null;
  }

  function renderConditionOption(match, index) {
    const option = document.createElement('div');
    option.id = `${popup.id}-${index}`;
    option.className = 'chain-condition-option';
    option.setAttribute('role', 'option');
    option.setAttribute('aria-selected', 'false');
    const expression = document.createElement('code');
    expression.textContent = match.expression;
    const kind = document.createElement('span');
    kind.textContent = match.note || (match.kind === 'prefix-set' ? 'Prefix set' : 'Function');
    option.append(expression, kind);
    return option;
  }

  function showConditionOptions(input) {
    matches = input.matches(communitySearch) ? findCommunities(input) :
      input.matches(operandSearch) ? findOperands(input) :
        findConditionSymbols(input.closest('.rule-cond'), input.value);
    if (!matches.length) {
      closeConditionOptions();
      return;
    }
    highlighted = -1;
    activeInput = input;
    input.removeAttribute('aria-activedescendant');
    input.setAttribute('aria-expanded', 'true');
    popup.replaceChildren(...matches.map(renderConditionOption));
    // Everything outside an open modal dialog is inert.
    const host = input.closest('dialog') || document.body;
    if (popup.parentElement !== host) host.append(popup);
    describeSearch(input);
    popup.showPopover();
    const rect = input.getBoundingClientRect();
    const left = Math.min(rect.left, document.documentElement.clientWidth - popup.offsetWidth - 8);
    popup.style.left = `${Math.max(8, left)}px`;
    const top = rect.bottom + popup.offsetHeight < window.innerHeight ? rect.bottom + 2 :
      Math.max(0, rect.top - popup.offsetHeight - 2);
    popup.style.top = `${top}px`;
  }

  function setConditionValue(input, kind, value) {
    const row = input.closest('.rule-cond');
    const kindControl = row.querySelector('[data-rule-field="kind"]');
    const field = conditionField(row, kind);
    field.value = value;
    if (kindControl.value !== kind) {
      kindControl.value = kind;
      kindControl.dispatchEvent(new Event('change', { bubbles: true }));
    }
    field.dispatchEvent(new Event('change', { bubbles: true }));
  }

  function setPlainValue(input, value) {
    input.value = value;
    input.dispatchEvent(new Event('change', { bubbles: true }));
  }

  function insertCall(input, match) {
    // The option also shows the signature while arguments are typed; keep those.
    if (typedCall(input.value) === match.value) return;
    const args = /\(int \w+\)$/.test(match.expression) ? input.closest('.rules').peerAS?.() || '' : '';
    const text = `${match.value}(${args})`;
    if (match.plain) setPlainValue(input, text);
    else setConditionValue(input, 'expression', text);
    input.value = text;
    input.setSelectionRange(match.value.length + 1, text.length - 1);
    if (!args && !match.expression.endsWith('()')) showConditionOptions(input);
  }

  function chooseConditionSymbol(index) {
    const input = activeInput;
    const match = matches[index];
    closeConditionOptions();
    if (match.call) {
      insertCall(input, match);
      return;
    }
    if (match.plain) {
      setPlainValue(input, match.value);
      return;
    }
    setConditionValue(input, match.kind, match.value);
    input.value = match.expression;
  }

  function highlightConditionOption(step) {
    highlighted = highlighted < 0 && step < 0 ? matches.length - 1 :
      (highlighted + step + matches.length) % matches.length;
    [...popup.children].forEach((option, index) => {
      option.setAttribute('aria-selected', String(index === highlighted));
    });
    const option = popup.children[highlighted];
    activeInput.setAttribute('aria-activedescendant', option.id);
    option.scrollIntoView({ block: 'nearest' });
  }

  function conditionSearchKey(event) {
    if (!event.target.matches(searchFields) || event.isComposing) return;
    if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
      if (!activeInput) showConditionOptions(event.target);
      if (!activeInput) return;
      event.preventDefault();
      highlightConditionOption(event.key === 'ArrowDown' ? 1 : -1);
    } else if (activeInput && event.key === 'Escape') {
      event.preventDefault();
      closeConditionOptions();
    } else if (event.key === 'Enter') {
      event.preventDefault();
      if (activeInput && highlighted >= 0) chooseConditionSymbol(highlighted);
    }
  }

  popup.addEventListener('mousedown', (event) => event.preventDefault());
  popup.addEventListener('click', (event) => {
    const option = event.target.closest('[role="option"]');
    if (activeInput && option) chooseConditionSymbol([...popup.children].indexOf(option));
  });
  window.addEventListener('resize', closeConditionOptions);
  document.addEventListener('scroll', (event) => {
    // Text wider than the input scrolls the input itself.
    if (event.target !== popup && event.target !== activeInput) closeConditionOptions();
  }, true);

  roots.forEach((rules) => {
    // The function editor keeps the events of its fields inside its dialog.
    const root = rules.querySelector('dialog') || rules;
    root.addEventListener('rules:renumber', () => syncConditionSearch(root));
    root.addEventListener('focusin', (event) => {
      if (event.target.matches(searchFields)) showConditionOptions(event.target);
    });
    root.addEventListener('focusout', (event) => {
      if (event.target === activeInput) closeConditionOptions();
    });
    root.addEventListener('input', (event) => {
      const input = event.target;
      if (!input.matches(searchFields)) return;
      if (input.matches(search)) setConditionValue(input, 'expression', input.value);
      showConditionOptions(input);
    });
    root.addEventListener('keydown', conditionSearchKey);
  });
})();
