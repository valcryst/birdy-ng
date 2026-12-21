(() => {
  const root = document.querySelector('[data-function-rules]');
  if (!root) return;
  const form = root.closest('form');
  const output = form.elements.functionBody;
  const stage = form.querySelector('[data-function-stage]');
  const content = root.querySelector('[data-function-content]');
  const model = JSON.parse(root.dataset.functionRules);
  const labels = {
    if: 'If', case: 'Case', for: 'For each', block: 'Block', match: 'Match', else: 'Else',
    return: 'Return', assign: 'Set value', declare: 'Declare variable', custom: 'Custom action',
    unset: 'Unset attribute', prepend: 'Prepend ASN', print: 'Print', printn: 'Print without newline',
    accept: 'Accept', reject: 'Reject', error: 'Stop with error',
    'add-standard': 'Add community', 'add-extended': 'Add extended community', 'add-large': 'Add large community',
    'delete-standard': 'Delete community', 'delete-extended': 'Delete extended community', 'delete-large': 'Delete large community',
  };
  const statements = ['return', 'assign', 'add-standard', 'add-extended', 'add-large',
    'delete-standard', 'delete-extended', 'delete-large', 'prepend', 'unset', 'print', 'printn',
    'accept', 'reject', 'error', 'declare', 'if', 'case', 'for', 'block', 'custom'];
  const roaResults = ['ROA_VALID', 'ROA_INVALID', 'ROA_UNKNOWN'];
  const keys = new WeakMap();
  let nextKey = 0;
  function key(item) {
    if (!keys.has(item)) keys.set(item, String(++nextKey));
    return keys.get(item);
  }

  function fields(Kind, Parts, Values = []) { return { Kind, Parts, Values }; }
  function emitFields(f, values = f.Values || []) {
    return f.Parts.map((part, i) => part + (values[i] ?? '')).join('');
  }
  function emitCondition(row) {
    // Keep grouping and exact trivia until the condition itself changes.
    if (JSON.stringify(row.Terms) === row.initialTerms && (row.Terms.length === 1 || row.Join === row.initialJoin)) return emitFields(row.Fields);
    const terms = row.Terms.map(term => emitFields(term));
    const expr = terms.length === 1 ? terms[0] : terms.map(term => `(${term})`).join(` ${row.Join} `);
    return emitFields(row.Fields, [expr]);
  }
  function emitList(list, depth, expand = false) {
    return list.Rows.map((row, i) => {
      const needsLine = list.Rows[i - 1]?.Trailing && !/^[ \t]*[\r\n]/.test(row.Before);
      const before = needsLine || (expand && !row.Before.trim() && !row.Before.includes('\n')) ?
        '\n' + indent(depth) + (row.Before.trim() ? row.Before : '') : row.Before;
      return before + emitRow(row, depth) + (row.Trailing || '');
    }).join('') + (list.Braced && list.Rows.at(-1)?.Trailing && !/^[ \t]*[\r\n]/.test(list.Tail) ?
      '\n' + indent(depth - 1) : '') + list.Tail;
  }
  function emitBranch(list, depth, force = false) {
    const rows = list.Rows || [];
    if (list.Braced) return list.Open + emitList(list, depth + 1) + list.Close;
    if (!force && (rows.length === 1 || (list.initialRows && rows.every((row, i) => row === list.initialRows[i]) &&
      rows.length === list.initialRows.length))) return list.Open + emitList(list, depth);
    // More than one action requires braces, and a new Else must bind to its own If.
    return list.Open + '{' + emitList(list, depth + 1, true) + '\n' + indent(depth) + '}';
  }
  function emitRow(row, depth) {
    const head = row.Kind === 'if' ? emitCondition(row) : row.Fields ? emitFields(row.Fields) : '';
    if (!row.Body) return head;
    return head + emitBranch(row.Body, depth, row.newElse) +
      (row.Else ? row.ElsePrefix + emitBranch(row.Else, depth) : '');
  }
  const indent = depth => '  '.repeat(depth);
  const listAt = (depth, Open = ' {') => ({ Rows: [], Open, Tail: '\n' + indent(depth), Close: '}', Braced: true });
  const term = () => fields('expression', ['', ''], ['']);

  function makeRow(Kind, depth, context = {}) {
    const row = { Kind, Before: '\n' + indent(depth) };
    if (Kind === 'if') {
      row.Fields = fields('expression', ['if ', ' then'], ['']);
      row.Terms = [term()];
      row.Join = '||';
      row.Body = listAt(depth);
      row.Body.Rows.push(makeRow('return', depth + 1));
    } else if (Kind === 'case') {
      row.Fields = fields('expression', ['case ', ''], ['']);
      row.Body = listAt(depth);
      row.Body.Rows.push(makeRow('match', depth + 1));
    } else if (Kind === 'for') {
      row.Fields = fields('for', ['for ', ' ', ' in ', ' do'], ['', '', '']);
      row.Body = listAt(depth);
    } else if (Kind === 'block') {
      row.Body = listAt(depth, '{');
    } else if (Kind === 'match' || Kind === 'else') {
      row.Fields = Kind === 'else' ? fields('else', ['else:']) : fields('match', ['', ':'], [context.match || '']);
      row.Body = listAt(depth);
    } else if (Kind === 'return') {
      row.Fields = fields('return', ['return ', ';'], ['']);
    } else if (Kind === 'assign' || Kind === 'declare') {
      row.Fields = Kind === 'assign' ? fields(Kind, ['', ' = ', ';'], ['', '']) :
        fields(Kind, ['', ' ', ' = ', ';'], ['', '', '']);
    } else if (Kind === 'prepend' || Kind === 'unset') {
      row.Fields = fields(Kind, [Kind === 'prepend' ? 'bgp_path.prepend(' : 'unset(', ');'], ['']);
    } else if (['print', 'printn', 'error', 'accept', 'reject'].includes(Kind)) {
      row.Fields = fields(Kind, [Kind + ' ', ';'], ['']);
    } else if (Kind === 'custom') {
      row.Fields = fields(Kind, ['', ''], ['']);
    } else {
      const [method, size] = Kind.split('-');
      const attr = { standard: 'bgp_community', extended: 'bgp_ext_community', large: 'bgp_large_community' }[size];
      row.Fields = fields(Kind, [`${attr}.${method}(`, ');'], ['']);
    }
    return row;
  }

  function rowIndent(row) { return row.Before.match(/\n([ \t]*)$/)?.[1]; }
  function listIndent(list) { return list.Rows.map(rowIndent).find(pad => pad !== undefined) ?? list.childIndent; }
  function indentNewRow(row, pad, step) {
    row.Before = '\n' + pad;
    if (!row.Body) return;
    row.Body.Tail = '\n' + pad;
    row.Body.childIndent = pad + step;
    row.Body.Rows.forEach(child => indentNewRow(child, pad + step, step));
  }
  function insertRow(list, row, at = list.Rows.length) {
    const pad = listIndent(list);
    if (pad !== undefined) {
      const nested = list.Rows.filter(peer => peer.Body).map(peer => listIndent(peer.Body))
        .find(child => child?.startsWith(pad) && child.length > pad.length);
      indentNewRow(row, pad, nested ? nested.slice(pad.length) : '  ');
    }
    list.Rows.splice(at, 0, row);
  }

  function element(tag, attrs = {}, ...children) {
    const node = document.createElement(tag);
    for (const [k, v] of Object.entries(attrs)) {
      if (v !== undefined) node.setAttribute(k, v);
    }
    node.append(...children);
    return node;
  }
  const div = (cls, ...children) => element('div', { class: cls }, ...children);
  const label = text => element('span', { class: 'fn-label' }, text);
  const icon = name => root.querySelector(`template[data-icon="${name}"]`).content.cloneNode(true);
  function button(text, shape, handler, { compact = true, disabled = false, focus } = {}) {
    const btn = element('button', { type: 'button', class: compact ? 'icon-action' : 'btn btn-sm',
      'aria-label': text, title: compact ? text : undefined, 'data-focus': focus }, icon(shape));
    if (!compact) btn.append(text);
    btn.disabled = disabled;
    btn.addEventListener('click', handler);
    return btn;
  }
  function select(text, options, value, handler, attrs = {}) {
    const el = element('select', { 'aria-label': text, ...attrs });
    for (const [val, caption] of options) el.add(new Option(caption, val));
    el.value = value;
    el.addEventListener('change', () => handler(el.value));
    return el;
  }
  function choice(text, options, value, handler, attrs) {
    return select(text, [['', text], ...options], value, handler, attrs);
  }
  function suggestions(name, values) {
    if (!values.length) return undefined;
    const id = 'fn-' + name;
    if (!document.getElementById(id)) {
      root.append(element('datalist', { id }, ...values.map(value => element('option', { value }))));
    }
    return id;
  }
  const symbolList = suggestions('symbols', model.Symbols || []);
  const routePrefix = [['net', 'Route prefix']];
  const pathOrigins = [['bgp_path.last', 'Last ASN'], ['bgp_path.last_nonaggregated', 'Last non-aggregated ASN']];
  const types = suggestions('types', ['int', 'bool', 'ip', 'prefix', 'pair', 'ec', 'lc', 'string', 'bgppath', 'clist', 'eclist', 'lclist']);

  function valueInput(f, i, name, placeholder, list) {
    const value = f.Values[i];
    const multiline = /[\r\n]/.test(value);
    const control = element(multiline ? 'textarea' : 'input', { class: 'mono', 'aria-label': name,
      placeholder, type: multiline ? undefined : 'text', list: multiline ? undefined : list,
      spellcheck: 'false', autocomplete: 'off', required: '',
      rows: multiline ? Math.min(value.split('\n').length, 5) : undefined, 'data-focus': `${key(f)}-${i}` });
    control.value = value;
    control.addEventListener('input', () => { f.Values[i] = control.value; sync(); });
    return control;
  }
  function valueChoice(f, i, name, choices, placeholder) {
    const current = f.Values[i];
    const other = current && !choices.some(([val]) => val === current);
    const menu = choice(placeholder, other ? [...choices, [current, current]] : choices, current, val => {
      f.Values[i] = val;
      sync();
    }, { required: '', 'aria-label': name, 'data-focus': `${key(f)}-${i}` });
    return menu;
  }
  function operand(f, i, name, options) {
    const value = f.Values[i];
    const expression = f.expressions?.[i] || !options.some(([val]) => val === value);
    const menu = select(name, [...options, ['expr', 'Expression…']], expression ? 'expr' : value, val => {
      f.expressions ||= {};
      f.expressions[i] = val === 'expr';
      if (val !== 'expr') f.Values[i] = val;
      redraw(`${key(f)}-${val === 'expr' ? i : 'operand-' + i}`);
    }, { 'data-focus': `${key(f)}-operand-${i}` });
    return div('fn-operand', element('label', {}, name, menu),
      ...(expression ? [valueInput(f, i, `${name} expression`, name)] : []));
  }
  function returnInput(f) {
    if (!f.Values?.length) return label('Return');
    const value = f.Values[0];
    if (!model.Bool && !f.expression && value !== 'true' && value !== 'false') return valueInput(f, 0, 'Return expression', 'Return expression');
    const literal = value === 'true' || value === 'false';
    const expression = f.expression || (value && !literal);
    const menu = choice('Choose value', [['true', 'True'], ['false', 'False'], ['expr', 'Expression…']],
      expression ? 'expr' : value, val => {
        f.expression = val === 'expr';
        f.Values[0] = val === 'expr' ? '' : val;
        redraw(val === 'expr' ? `${key(f)}-0` : `${key(f)}-return`);
      }, { 'aria-label': 'Return value', required: '', 'data-focus': `${key(f)}-return` });
    return expression ? div('fn-fields', menu, valueInput(f, 0, 'Return expression', 'Boolean expression')) : menu;
  }
  function commandFields(row) {
    const f = row.Fields;
    switch (row.Kind) {
      case 'return': return returnInput(f);
      case 'assign': return div('fn-fields', valueInput(f, 0, 'Target', 'Attribute or variable'), valueInput(f, 1, 'Value', 'Value'));
      case 'declare': return div('fn-fields', valueInput(f, 0, 'Type', 'Type', types), valueInput(f, 1, 'Variable', 'Name'),
        ...(f.Values.length === 3 ? [valueInput(f, 2, 'Initial value', 'Initial value')] : []));
      case 'prepend': return valueInput(f, 0, 'ASN to prepend', 'ASN or symbol');
      case 'unset': return valueInput(f, 0, 'Attribute to unset', 'Attribute');
      case 'accept': case 'reject': case 'error': case 'print': case 'printn': {
        if (!f.Values?.length) return '';
        const input = valueInput(f, 0, 'Log expression', 'Optional log expression');
        input.required = false;
        return input;
      }
      case 'custom': return valueInput(f, 0, 'Custom action', 'BIRD command including ;');
      default: return valueInput(f, 0, 'Community', 'Community or symbol');
    }
  }
  function controls(list, row, noun, group, { add, boundary = false } = {}) {
    const rows = list.Rows;
    const i = rows.indexOf(row);
    const rowKey = key(row);
    const lockMove = boundary || row.Kind === 'declare' || row.Kind === 'custom';
    const canMove = peer => peer && !['else', 'declare', 'custom'].includes(peer.Kind);
    function move(step, focus) {
      [rows[i], rows[i + step]] = [rows[i + step], rows[i]];
      redraw(`${rowKey}-${focus}`, rowKey);
    }
    return div('fn-controls', ...(add ? [add] : []),
      button(`Move ${noun} up`, 'up', () => move(-1, 'up'), { disabled: lockMove || !canMove(rows[i - 1]), focus: `${rowKey}-up` }),
      button(`Move ${noun} down`, 'down', () => move(1, 'down'), { disabled: lockMove || !canMove(rows[i + 1]), focus: `${rowKey}-down` }),
      button(`Remove ${noun}`, 'remove', () => {
        rows.splice(i, 1);
        redraw(undefined, rows[i] ? key(rows[i]) : rows[i - 1] ? key(rows[i - 1]) : group);
      }, { focus: `${rowKey}-remove` }));
  }
  function addAction(list, depth, group, topLevel = false) {
    const options = topLevel ? statements.filter(kind => kind !== 'if') : statements;
    return choice(topLevel ? 'Add other…' : 'Add action…', options.map(kind => [kind, labels[kind]]), '', kind => {
      if (!kind) return;
      const row = makeRow(kind, depth);
      insertRow(list, row);
      redraw(undefined, key(row));
    }, { class: 'fn-add-action', 'data-group-focus': group });
  }
  function actionList(list, depth, group) {
    return div('fn-actions', ...(list.Rows || []).map(row => renderRow(list, row, depth, false, group)), addAction(list, depth, group));
  }
  function conditions(row, depth) {
    const list = div('fn-conditions');
    row.Terms.forEach((f, index) => {
      const k = key(f);
      const join = index === 1 ? select('Combine conditions', [['||', 'Or'], ['&&', 'And']], row.Join, val => {
        row.Join = val;
        redraw(`${key(row)}-join`);
      }, { class: 'fn-join', 'data-focus': `${key(row)}-join` }) : label(index ? row.Join === '&&' ? 'And' : 'Or' : 'If');
      const kind = select('Condition type', [['expression', 'Expression'], ['prefix', 'Prefix is']], f.Kind, val => {
        const replacement = val === 'prefix' ? fields('prefix', ['net = ', ''], ['']) : fields('expression', ['', ''], [emitFields(f)]);
        row.Terms[index] = replacement;
        redraw(`${key(replacement)}-0`);
      }, { 'data-focus': `${k}-kind` });
      const input = valueInput(f, 0, f.Kind === 'prefix' ? 'Prefix' : 'Condition',
        f.Kind === 'prefix' ? 'Prefix' : 'Find a symbol or type BIRD code', f.Kind === 'expression' ? symbolList : undefined);
      list.append(div('fn-condition', join, kind, input,
        button('Remove condition', 'remove', () => {
          row.Terms.splice(index, 1);
          redraw(`${key(row.Terms[Math.min(index, row.Terms.length - 1)])}-0`);
        }, { disabled: row.Terms.length < 2, focus: `${k}-remove` })));
    });
    const footer = div('fn-inline-add', button('Add condition', 'add', () => {
      const added = term();
      if (!row.Join) row.Join = '||';
      row.Terms.push(added);
      redraw(`${key(added)}-0`);
    }, { compact: false, focus: `${key(row)}-add-condition` }));
    if (!row.Else) footer.append(button('Add else', 'add', () => {
      row.ElsePrefix = ' else';
      row.Else = listAt(depth);
      const pad = rowIndent(row) ?? indent(depth);
      row.Else.Tail = '\n' + pad;
      row.Else.childIndent = row.Body.Braced ? listIndent(row.Body) ?? pad + '  ' : pad + '  ';
      row.newElse = true;
      redraw(`${key(row)}-else-action`);
    }, { compact: false, focus: `${key(row)}-add-else` }));
    list.append(footer);
    return list;
  }
  function caseSelector(row) {
    const f = row.Fields;
    const k = key(row);
    const picker = select('Case selector', [['roa', 'RPKI origin'], ['expression', 'Expression']], f.Kind, kind => {
      row.Fields = kind === 'roa' ? fields('roa', ['case roa_check(', ', ', ', ', ')'], ['', 'net', 'bgp_path.last']) :
        fields('expression', ['case ', ''], ['']);
      redraw(`${k}-selector`);
    }, { 'data-focus': `${k}-selector` });
    if (f.Kind !== 'roa') return div('fn-fields fn-case-fields', picker, valueInput(f, 0, 'Selector expression', 'Value to match'));
    const tables = (model.Tables || []).map(name => [name, name]);
    const table = valueChoice(f, 0, 'ROA table', tables, 'Choose ROA table');
    const explicit = f.Values.length === 3;
    const args = select('RPKI operands', [['route', 'Current route'], ['explicit', 'Prefix and ASN']], explicit ? 'explicit' : 'route', val => {
      if (f.Values.length === 3) f.explicitOperands = f.Values.slice(1);
      f.Values = val === 'explicit' ? [f.Values[0], ...(f.explicitOperands || ['net', 'bgp_path.last'])] : f.Values.slice(0, 1);
      if (!f.originalParts) f.originalParts = f.Parts;
      if (!f.originalValuesCount) f.originalValuesCount = explicit ? 3 : 1;
      f.Parts = f.originalValuesCount === f.Values.length ? f.originalParts :
        f.Values.length === 3 ? [f.originalParts[0], ', ', ', ', f.originalParts.at(-1)] : [f.originalParts[0], f.originalParts.at(-1)];
      redraw(`${k}-operands`);
    }, { 'data-focus': `${k}-operands` });
    const toolbar = div('fn-roa-controls', picker, element('label', {}, 'ROA table', table), args);
    const selector = div('fn-roa', toolbar);
    if (explicit) selector.append(div('fn-roa-operands',
      operand(f, 1, 'Prefix', routePrefix), operand(f, 2, 'Origin ASN', pathOrigins)));
    return selector;
  }
  function renderCase(row, depth) {
    const list = row.Body;
    const k = key(row);
    const rows = list.Rows || (list.Rows = []);
    const cases = rows.filter(r => r.Kind === 'match');
    const roa = row.Fields.Kind === 'roa';
    const footer = div('fn-footer', button('Add case', 'add', () => {
      const used = new Set(cases.flatMap(r => r.Fields.Values[0].split(',').map(val => val.trim())));
      const match = roa && roaResults.find(val => !used.has(val));
      const added = makeRow('match', depth + 1, { match });
      const fallback = rows.findIndex(r => r.Kind === 'else');
      insertRow(list, added, fallback === -1 ? rows.length : fallback);
      redraw(undefined, key(added));
    }, { compact: false, focus: `${k}-add-case` }));
    if (!rows.some(r => r.Kind === 'else')) footer.append(button('Add else', 'add', () => {
      const added = makeRow('else', depth + 1);
      insertRow(list, added);
      redraw(undefined, key(added));
    }, { compact: false, focus: `${k}-add-else` }));
    return div('fn-case-list', ...rows.map(arm => {
      const f = arm.Fields;
      const left = div('fn-match', label(arm.Kind === 'else' ? 'Else' : 'Match'));
      if (arm.Kind !== 'else') {
        const current = f.Values[0];
        if (roa && !f.expression && (!current || roaResults.includes(current))) {
          left.append(choice('Choose result', [...roaResults.map(val => [val, val]), ['expr', 'Expression…']], current, val => {
            f.expression = val === 'expr';
            f.Values[0] = val === 'expr' ? '' : val;
            if (f.expression) redraw(`${key(f)}-0`); else sync();
          }, { 'aria-label': 'Match', required: '', 'data-focus': `${key(f)}-match` }));
        } else left.append(valueInput(f, 0, 'Match', 'Value, range or list'));
      }
      return element('div', { class: 'fn-row', 'data-row': key(arm), 'data-kind': arm.Kind },
        element('span', { class: 'rule-number' }, arm.Kind === 'else' ? '' : String(cases.indexOf(arm) + 1)), left,
        actionList(arm.Body, depth + 2, key(arm)),
        controls(list, arm, arm.Kind === 'else' ? 'else' : 'case', k, { boundary: arm.Kind === 'else' }));
    }), footer);
  }
  function renderRow(list, row, depth, top, group) {
    const k = key(row);
    const f = row.Fields;
    const rule = element('div', { class: top || row.Body ? 'fn-row' : 'fn-action', 'data-row': k, 'data-kind': row.Kind });
    if (top || row.Body) rule.append(element('span', { class: 'rule-number' }, top ? String(list.Rows.indexOf(row) + 1) : ''));
    const noun = top ? 'rule' : 'action';
    if (!row.Body) {
      const action = div(row.Kind === 'return' ? 'fn-command fn-return' : 'fn-command', label(labels[row.Kind]), commandFields(row));
      if (top) rule.append(label('Always'));
      rule.append(action, controls(list, row, noun, group));
    } else if (row.Kind === 'case') {
      rule.append(div('fn-selector', label('Case'), caseSelector(row)), controls(list, row, noun, group), renderCase(row, depth));
    } else {
      let left;
      if (row.Kind === 'if') left = conditions(row, depth);
      else if (row.Kind === 'for') {
        const typed = f.Values.length === 3;
        left = div('fn-loop', label('For each'), ...(typed ? [valueInput(f, 0, 'Iterator type', 'Type', types)] : []),
          valueInput(f, typed ? 1 : 0, 'Iterator', 'Variable'), label('In'), valueInput(f, typed ? 2 : 1, 'Collection', 'Collection'));
      } else left = label('Block');
      rule.append(left, actionList(row.Body, depth + 1, k), controls(list, row, noun, group));
      if (row.Else) {
        const actions = actionList(row.Else, depth + 1, k);
        actions.lastElementChild.dataset.focus = `${k}-else-action`;
        rule.append(div('fn-else', label('Else'), actions,
          button('Remove else', 'remove', () => { row.Else = null; row.newElse = false; redraw(`${k}-add-else`); })));
      }
    }
    return rule;
  }
  function sync() {
    output.value = emitList(model.Body, 1);
    const missing = content.querySelector(':invalid');
    form.dataset.previewMissing = missing ? `Complete ${missing.getAttribute('aria-label').toLowerCase()} to update the preview.` : '';
  }
  function redraw(focus, rowKey, notify = true) {
    const list = model.Body;
    const footer = div('fn-footer', button('Add rule', 'add', () => {
      const added = makeRow('if', 1);
      insertRow(list, added);
      redraw(undefined, key(added));
    }, { compact: false, focus: 'add-rule' }), addAction(list, 1, 'root', true));
    content.replaceChildren(...list.Rows.map(row => renderRow(list, row, 1, true, 'root')), footer);
    const target = focus && content.querySelector(`[data-focus="${focus}"]:not(:disabled)`);
    const row = rowKey && content.querySelector(`[data-row="${rowKey}"]`);
    const group = rowKey && content.querySelector(`[data-group-focus="${rowKey}"]`);
    if (focus || rowKey) (target || row?.querySelector('input, select, textarea, button:not(:disabled)') || group || footer.firstChild).focus();
    sync();
    if (notify) output.dispatchEvent(new Event('input', { bubbles: true }));
  }
  function remember(list) {
    list.Rows ||= [];
    if (!list.Braced) list.initialRows = [...list.Rows];
    for (const row of list.Rows) {
      if (row.Terms) {
        row.initialTerms = JSON.stringify(row.Terms);
        row.initialJoin = row.Join;
      }
      if (row.Body) remember(row.Body);
      if (row.Else) remember(row.Else);
    }
  }
  remember(model.Body);
  redraw(undefined, undefined, false);
  output.disabled = false;
  stage.disabled = false;
  form.addEventListener('preview:validity', event => {
    form.querySelectorAll('button[type="submit"]').forEach(button => { button.disabled = !event.detail; });
  });
  form.addEventListener('submit', event => {
    if (!stage.disabled) return;
    event.preventDefault();
    event.stopImmediatePropagation();
  }, true);
})();
