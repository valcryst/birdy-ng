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
  function emitCommand(f) {
    if (f.Kind === 'add-standard' || f.Kind === 'delete-standard') {
      const pair = f.Values[0].match(/^\s*([0-9]+)\s*[:,]\s*([0-9]+)\s*$/);
      if (pair) return emitFields(f, [`(${pair[1]}, ${pair[2]})`]);
    }
    return emitFields(f);
  }
  function emitRow(row, depth) {
    const head = row.Kind === 'if' ? emitCondition(row) : row.Fields ? emitCommand(row.Fields) : '';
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
    const id = 'fn-' + name;
    if (!document.getElementById(id)) {
      root.append(element('datalist', { id }, ...values.map(value => element('option', { value }))));
    }
    return id;
  }
  const file = form.elements.file;
  const signature = form.elements.signature;
  const scope = () => file ? model.Scope?.[file.value] || {} : model;
  const symbolList = suggestions('symbols', scope().Symbols || []);
  file?.addEventListener('change', () => {
    const list = document.getElementById('fn-symbols');
    if (list) list.replaceChildren(...(scope().Symbols || []).map(value => element('option', { value })));
  });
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
    control.addEventListener('input', () => { f.Values[i] = control.value; });
    return control;
  }
  function valueChoice(f, i, name, choices, placeholder) {
    const current = f.Values[i];
    const other = current && !choices.some(([val]) => val === current);
    const menu = choice(placeholder, other ? [...choices, [current, current]] : choices, current, val => {
      f.Values[i] = val;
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
    const bool = signature ? /\)\s*->\s*bool\b/.test(signature.value) : model.Bool;
    if (!bool && !f.expression && value !== 'true' && value !== 'false') return valueInput(f, 0, 'Return expression', 'Return expression');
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
      case 'add-standard': case 'delete-standard': return valueInput(f, 0, 'Community', '64500:250 or BIRD expression');
      default: return valueInput(f, 0, 'Community', 'Community or symbol');
    }
  }
  function controls(list, row, noun, group, { boundary = false, update = redraw } = {}) {
    const rows = list.Rows;
    const i = rows.indexOf(row);
    const rowKey = key(row);
    const lockMove = boundary || row.Kind === 'declare' || row.Kind === 'custom';
    const canMove = peer => peer && !['else', 'declare', 'custom'].includes(peer.Kind);
    function move(step, focus) {
      [rows[i], rows[i + step]] = [rows[i + step], rows[i]];
      update(`${rowKey}-${focus}`, rowKey);
    }
    return div('fn-controls',
      button(`Move ${noun} up`, 'up', () => move(-1, 'up'), { disabled: lockMove || !canMove(rows[i - 1]), focus: `${rowKey}-up` }),
      button(`Move ${noun} down`, 'down', () => move(1, 'down'), { disabled: lockMove || !canMove(rows[i + 1]), focus: `${rowKey}-down` }),
      button(`Remove ${noun}`, 'remove', () => {
        rows.splice(i, 1);
        update(undefined, rows[i] ? key(rows[i]) : rows[i - 1] ? key(rows[i - 1]) : group);
      }, { focus: `${rowKey}-remove` }));
  }
  const decisions = ['accept', 'reject', 'error'];
  const isDecision = row => decisions.includes(row.Kind);
  const isExit = row => row.Kind === 'return' || isDecision(row);
  function addAction(list, depth, group) {
    return choice('Add action…', statements.map(kind => [kind, labels[kind]]), '', kind => {
      if (!kind) return;
      const row = makeRow(kind, depth);
      const exit = list.Rows.findIndex(isExit);
      insertRow(list, row, exit < 0 || isExit(row) ? list.Rows.length : exit);
      redraw(undefined, key(row));
    }, { class: 'fn-add-action', 'data-group-focus': group });
  }
  function commentField(owner, property) {
    const trivia = owner[property] || '';
    if (!hasComment(trivia)) return [];
    const comment = trivia.trim();
    const start = trivia.indexOf(comment);
    const input = element('textarea', { class: 'mono', rows: Math.min(comment.split('\n').length, 5), 'aria-label': 'Comment', spellcheck: 'false' });
    input.value = comment;
    input.addEventListener('input', () => {
      const valid = !input.value.trim() || hasComment(input.value);
      input.setCustomValidity(valid ? '' : 'Use a BIRD comment starting with # or enclosed in /* */.');
      if (!valid) return;
      const suffix = trivia.slice(start + comment.length);
      const lineBreak = /#[^\r\n]*$/.test(input.value) && !/^[ \t]*[\r\n]/.test(suffix) ? '\n' : '';
      owner[property] = trivia.slice(0, start) + input.value + lineBreak + suffix;
    });
    return [element('label', { class: 'fn-comment-field' }, 'Comment', input)];
  }
  function actionList(list, depth, group) {
    const exit = list.Rows.findIndex(isExit);
    return div('fn-actions', ...list.Rows.flatMap((row, i) => [
      ...(exit >= 0 && i === exit + 1 ? [element('p', { class: 'hint fn-unreachable-note' },
        `Actions below ${labels[list.Rows[exit].Kind]} never run. Move them above it to run them.`)] : []),
      ...commentField(row, 'Before'), renderRow(list, row, depth, group)]),
      ...commentField(list, 'Tail'), addAction(list, depth, group));
  }
  function conditions(row, depth, withElse = true) {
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
    if (withElse && !row.Else) footer.append(button('Add else', 'add', () => {
      addIfElse(row, depth);
      redraw(`${key(row)}-else-action`);
    }, { compact: false, focus: `${key(row)}-add-else` }));
    list.append(footer);
    return list;
  }
  function caseSelector(row) {
    const f = row.Fields;
    const k = key(row);
    const picker = select('Case selector', [['roa', 'RPKI origin'], ['expression', 'Expression']], f.Kind, kind => {
      const prefix = row.CasePrefix || 'case ';
      row.Fields = kind === 'roa' ? fields('roa', [prefix + 'roa_check(', ', ', ', ', ')'], ['', 'net', 'bgp_path.last']) :
        fields('expression', [prefix, ''], ['']);
      redraw(`${k}-selector`);
    }, { 'data-focus': `${k}-selector` });
    if (f.Kind !== 'roa') return div('fn-fields fn-case-fields', picker, valueInput(f, 0, 'Selector expression', 'Value to match'));
    const tables = (scope().Tables || []).map(name => [name, name]);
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
  function addCase(row, depth, kind) {
    const rows = row.Body.Rows;
    const used = new Set(rows.filter(r => r.Kind === 'match')
      .flatMap(r => r.Fields.Values[0].split(',').map(val => val.trim())));
    const match = row.Fields.Kind === 'roa' && roaResults.find(val => !used.has(val));
    const arm = makeRow(kind, depth + 1, { match });
    const fallback = kind === 'match' ? rows.findIndex(r => r.Kind === 'else') : -1;
    insertRow(row.Body, arm, fallback === -1 ? rows.length : fallback);
    return arm;
  }
  function matchInput(row, arm) {
    const f = arm.Fields;
    const current = f.Values[0];
    if (row.Fields.Kind === 'roa' && !f.expression && (!current || roaResults.includes(current))) {
      return choice('Choose result', [...roaResults.map(val => [val, val]), ['expr', 'Expression…']], current, val => {
        f.expression = val === 'expr';
        f.Values[0] = f.expression ? '' : val;
        if (f.expression) redraw(`${key(f)}-0`);
      }, { 'aria-label': 'Match', required: '', 'data-focus': `${key(f)}-match` });
    }
    return valueInput(f, 0, 'Match', 'Value, range or list');
  }
  function renderCase(row, depth) {
    const k = key(row);
    const list = row.Body;
    const rows = list.Rows;
    const footer = div('fn-footer', ...['match', 'else'].filter(kind => kind === 'match' || !rows.some(r => r.Kind === kind))
      .map(kind => button(kind === 'match' ? 'Add case' : 'Add else', 'add', () => {
        const arm = addCase(row, depth, kind);
        redraw(undefined, key(arm));
      }, { compact: false })));
    let number = 0;
    return div('fn-case-list', ...rows.map(arm => {
      const match = arm.Kind === 'match';
      const left = div('fn-match', label(labels[arm.Kind]));
      if (match) left.append(matchInput(row, arm));
      return element('div', { class: 'fn-row', 'data-row': key(arm), 'data-kind': arm.Kind },
        element('span', { class: 'rule-number' }, match ? String(++number) : ''), left, actionList(arm.Body, depth + 2, key(arm)),
        controls(list, arm, match ? 'case' : 'else', k, { boundary: !match }));
    }), footer);
  }
  function loopFields(row) {
    const f = row.Fields;
    const typed = f.Values.length === 3;
    return div('fn-loop', ...(typed ? [valueInput(f, 0, 'Iterator type', 'Type', types)] : []),
      valueInput(f, typed ? 1 : 0, 'Iterator', 'Variable'), label('In'), valueInput(f, typed ? 2 : 1, 'Collection', 'Collection'));
  }
  function addIfElse(row, depth) {
    row.ElsePrefix = ' else';
    row.Else = listAt(depth);
    const pad = rowIndent(row) ?? indent(depth);
    row.Else.Tail = '\n' + pad;
    row.Else.childIndent = row.Body.Braced ? listIndent(row.Body) ?? pad + '  ' : pad + '  ';
    row.newElse = true;
  }
  function renderRow(list, row, depth, group, manageable = true) {
    const k = key(row);
    const rule = element('div', { class: row.Body ? 'fn-row' : 'fn-action', 'data-row': k, 'data-kind': row.Kind });
    if (row.Body) rule.append(element('span', { class: 'rule-number' }));
    const tools = () => manageable ? controls(list, row, 'action', group) : '';
    if (!row.Body) {
      const action = div(row.Kind === 'return' ? 'fn-command fn-return' : 'fn-command', label(labels[row.Kind]), commandFields(row));
      rule.append(action, tools());
    } else if (row.Kind === 'case') {
      rule.append(div('fn-selector', label('Case'), caseSelector(row)), tools(), renderCase(row, depth));
    } else {
      let left;
      if (row.Kind === 'if') left = conditions(row, depth);
      else if (row.Kind === 'for') left = loopFields(row);
      else left = label('Block');
      rule.append(left, actionList(row.Body, depth + 1, k), tools());
      if (row.Else) {
        const actions = actionList(row.Else, depth + 1, k);
        actions.lastElementChild.dataset.focus = `${k}-else-action`;
        rule.append(div('fn-else', label('Else'), actions,
          button('Remove else', 'remove', () => { row.Else = null; row.newElse = false; redraw(`${k}-add-else`); })));
      }
    }
    return rule;
  }
  const dialog = root.querySelector('dialog');
  const dialogFields = dialog.querySelector('[data-fn-fields]');
  const apply = dialog.querySelector('[data-fn-apply]');
  let selected = model.Body.Rows?.[0];
  let editor;

  function placeEditor() {
    if (!dialog.open || !editor) return;
    const gap = 8;
    const { clientWidth: width, clientHeight: height } = document.documentElement;
    const anchor = editor.trigger.getBoundingClientRect();
    const { width: panelWidth, height: panelHeight } = dialog.getBoundingClientRect();
    const below = height - anchor.bottom - 2 * gap;
    const above = anchor.top - 2 * gap;
    const y = panelHeight <= below || below >= above ? anchor.bottom + gap : anchor.top - gap - panelHeight;
    dialog.style.left = Math.max(gap, Math.min(anchor.left, width - gap - panelWidth)) + 'px';
    dialog.style.top = Math.max(gap, Math.min(y, height - gap - panelHeight)) + 'px';
  }
  new ResizeObserver(placeEditor).observe(dialog);
  window.addEventListener('resize', placeEditor);
  window.addEventListener('scroll', placeEditor, true);

  function openEditor(trigger, title, prepare) {
    // Unbraced lists compare row identities to tell whether their original layout still applies.
    const draft = structuredClone(model.Body);
    const index = model.Body.Rows.indexOf(selected);
    editor = { draft, row: draft.Rows[index], index, trigger };
    editor.render = prepare(editor);
    dialog.querySelector('h2').textContent = title;
    trigger.classList.add('is-editing');
    drawEditor();
    trigger.focus({ preventScroll: true });
    dialog.showModal();
    placeEditor();
    focusField();
    dialog.addEventListener('close', () => {
      if (!dialog.open || editor?.trigger !== trigger) trigger.classList.remove('is-editing');
    }, { once: true });
  }
  function focusField(focus, rowKey) {
    const target = focus && dialogFields.querySelector('[data-focus="' + focus + '"]:not(:disabled)');
    const row = rowKey && dialogFields.querySelector('[data-row="' + rowKey + '"]');
    const group = rowKey && dialogFields.querySelector('[data-group-focus="' + rowKey + '"]');
    (target || row?.querySelector('input, select, textarea, button:not(:disabled)') || group ||
      dialogFields.querySelector('input, select, textarea, button:not(:disabled)') || apply).focus();
  }
  function drawEditor() {
    dialogFields.replaceChildren(editor.render());
    apply.disabled = Boolean(editor.inserting && !editor.row);
  }
  function redraw(focus, rowKey) {
    drawEditor();
    focusField(focus, rowKey);
  }
  dialog.addEventListener('input', event => event.stopPropagation());
  dialog.addEventListener('change', event => event.stopPropagation());
  dialog.addEventListener('keydown', event => {
    if (event.key === 'Enter' && event.target.matches('input:not([list])')) event.preventDefault();
  });
  if (!('closedBy' in dialog)) {
    let startedOutside = false;
    function outside(event) {
      const { left, right, top, bottom } = dialog.getBoundingClientRect();
      return event.target === dialog && (event.clientX < left || event.clientX >= right ||
        event.clientY < top || event.clientY >= bottom);
    }
    dialog.addEventListener('pointerdown', event => { startedOutside = outside(event); });
    dialog.addEventListener('click', event => {
      if (startedOutside && outside(event)) dialog.close();
      startedOutside = false;
    });
  }
  dialog.addEventListener('close', () => { if (!dialog.open) editor = undefined; });
  dialog.querySelectorAll('[data-fn-close], [data-fn-cancel]').forEach(btn => btn.addEventListener('click', () => dialog.close()));
  apply.addEventListener('click', () => {
    const missing = dialogFields.querySelector(':invalid');
    if (missing) {
      missing.reportValidity();
      return;
    }
    const { draft, row, index } = editor;
    dialog.close();
    model.Body = draft;
    selected = draft.Rows.includes(row) ? row : draft.Rows[Math.min(index, draft.Rows.length - 1)];
    drawFlow(true);
    commitBody();
  });
  function commitBody(notify = true) {
    output.value = emitList(model.Body, 1);
    if (notify) output.dispatchEvent(new Event('input', { bubbles: true }));
  }
  function blockCaption(row) {
    const f = row.Fields;
    switch (row.Kind) {
      case 'if': return row.Terms.every(term => term.Kind === 'prefix') ? 'Route prefix' :
        row.Terms.some(term => /^bgp_path\s*~/.test(term.Values[0].trim())) ? 'AS path' : 'Condition';
      case 'case': return f.Kind === 'roa' ? 'RPKI origin: ' + (f.Values[0] || 'ROA table') : f.Values[0];
      case 'for': return f.Values.at(-1);
      case 'assign': return f.Values[0];
      case 'declare': return f.Values[1];
      case 'custom': return commentOnly(row) ? 'Comment' : callTitle(row) === callText(row) ? '' : f.Values[0];
      default: return f?.Values?.[0];
    }
  }
  const hasComment = (text = '') => Boolean(text.trim()) && /^(?:\s|\/\*(?:[^*]|\*(?!\/))*\*\/|#[^\r\n]*)+$/.test(text);
  const commentOnly = row => row.Kind === 'custom' && hasComment(row.Fields.Values[0]);
  const glyph = kind => kind === 'if' ? 'if' : ['return', 'accept', 'reject', 'error'].includes(kind) ? 'return' : 'layers';
  const callText = row => row.Kind === 'custom' && /^\w+\s*\([^;{}\r\n]*\)\s*;$/.test(row.Fields.Values[0].trim()) ?
    row.Fields.Values[0].trim().replace(/\s*;$/, '') : undefined;
  function callTitle(row) {
    const call = callText(row);
    return call?.length > 24 ? call.replace(/\s*\(.*$/, '(…)') : call;
  }
  const shortLabels = { 'add-extended': 'Add EC', 'delete-extended': 'Delete EC', 'add-large': 'Add LC', 'delete-large': 'Delete LC' };
  const displayName = row => row.Kind === 'custom' && commentOnly(row) ? 'Comment' : callTitle(row) || labels[row.Kind];
  const clip = value => value?.length > 78 ? value.slice(0, 77) + '…' : value;
  function node(title, subtitle, shape, handler, attrs = {}, more = 0) {
    const tag = handler ? 'button' : 'span';
    const item = element(tag, { type: handler ? 'button' : undefined, class: 'fn-node', ...attrs }, icon(shape),
      div('fn-node-text', div('fn-node-heading', element('span', { class: 'fn-node-title', title }, title),
        ...(more ? [element('span', { class: 'fn-more' }, more)] : [])),
        ...(subtitle ? [element('span', { class: 'fn-node-value', title: subtitle }, clip(subtitle))] : [])));
    if (handler) item.addEventListener('click', () => handler(item));
    return item;
  }
  function ruleTitle(row) {
    if (row.Kind === 'return' && /^(true|false)$/.test(row.Fields.Values[0])) return 'Return ' + row.Fields.Values[0];
    return displayName(row);
  }
  function addRule(at, trigger) {
    openEditor(trigger, 'Add rule', tx => {
      tx.inserting = true;
      tx.index = at;
      tx.row = null;
      return () => {
        const picker = select('Rule type', [['', 'Choose rule type'], ...['if', ...statements.filter(kind => kind !== 'if')]
          .map(kind => [kind, labels[kind]])], tx.row?.Kind || '', kind => {
          if (tx.row) tx.draft.Rows.splice(at, 1);
          tx.row = kind ? makeRow(kind, 1) : null;
          if (tx.row) insertRow(tx.draft, tx.row, at);
          redraw('rule-type');
        }, { 'data-focus': 'rule-type' });
        return div('fn-insert-fields', picker, ...(tx.row ? [renderRow(tx.draft, tx.row, 1, 'rule-type', false)] : []));
      };
    });
  }
  function chain() {
    const ordered = element('ol', { class: 'fn-sequence', 'aria-label': 'Function sequence' });
    const name = signature ? form.elements.name.value.trim() : root.dataset.functionName;
    const entry = node(name ? name + '()' : 'New function', '', 'function', null, { class: 'fn-node fn-entry' });
    ordered.append(element('li', {}, entry));
    model.Body.Rows.forEach((row, i) => {
      const title = ruleTitle(row);
      const arrow = div('fn-chain-link', button('Insert rule before ' + title, 'add', event => addRule(i, event.currentTarget)));
      const caption = blockCaption(row);
      const fullLabel = title === displayName(row) && caption ? `${title}: ${caption}` : title;
      const item = node(shortLabels[row.Kind] || displayName(row), caption, glyph(row.Kind), trigger => {
        if (row !== selected) {
          selected = row;
          drawFlow(true);
          trigger = content.querySelector('[data-fn-rule][aria-pressed="true"]');
        }
        if (row.Kind === 'case') editCaseSelector(trigger);
      }, { title: fullLabel, 'aria-label': fullLabel, 'aria-pressed': String(row === selected), 'aria-controls': 'fn-flow-detail',
        'aria-haspopup': row.Kind === 'case' ? 'dialog' : undefined, 'data-fn-rule': row.Kind });
      ordered.append(element('li', {}, arrow, item));
    });
    const add = button('Add rule', 'add', event => addRule(model.Body.Rows.length, event.currentTarget));
    add.dataset.fnAddRule = '';
    ordered.append(element('li', { class: 'fn-sequence-end' }, add));
    const page = (step, text, shape) => {
      const turn = button(text, shape, () => ordered.scrollBy({ left: step * ordered.clientWidth * 0.7, behavior: scrollBehavior() }));
      turn.dataset.fnPage = step;
      return turn;
    };
    return band('Function', div('fn-sequence-track', page(-1, 'Show previous steps', 'previous'), ordered, page(1, 'Show next steps', 'next')));
  }
  function band(title, ...children) {
    const outline = svgElement('svg', { class: 'fn-band-outline', 'aria-hidden': 'true' });
    outline.append(svgElement('rect'));
    return div('fn-band', outline, element('h3', { class: 'fn-band-label' }, title), ...children);
  }
  function editIf(trigger, branch, add = false, focusActions = false) {
    const name = branch === 'Else' ? 'Else' : 'Body';
    openEditor(trigger, branch === 'Then' ? 'Edit actions' : 'Edit else', ({ row }) => {
      if (add) addIfElse(row, 1);
      return () => {
        if (!row[name]) return element('p', { class: 'hint' }, 'The Else branch will be removed.');
        const actions = actionList(row[name], 2, key(row));
        if (name === 'Else') actions.append(button('Remove else', 'remove', () => {
          row.Else = null;
          row.newElse = false;
          redraw();
        }, { compact: false }));
        return actions;
      };
    });
    if (focusActions) dialogFields.querySelector('.fn-add-action')?.focus();
  }
  function editArm(trigger, arm, kind, focus) {
    const index = selected.Body.Rows.indexOf(arm);
    openEditor(trigger, arm ? (arm.Kind === 'else' ? 'Edit else' : 'Edit case') : (kind === 'else' ? 'Add else' : 'Add case'), ({ row }) => {
      arm = arm ? row.Body.Rows[index] : addCase(row, 1, kind);
      return () => {
        if (!row.Body.Rows.includes(arm)) return element('p', { class: 'hint' }, 'This branch will be removed.');
        const match = arm.Kind === 'match';
        const header = div('fn-branch-editor-head', match ? element('label', {}, 'Match', matchInput(row, arm)) : label('Else'),
          controls(row.Body, arm, match ? 'case' : 'else', key(row), { boundary: !match }));
        return div('fn-branch-editor', header, element('h3', {}, 'Actions'), actionList(arm.Body, 3, key(arm)));
      };
    });
    if (focus === 'actions') {
      dialogFields.querySelector('.fn-add-action')?.focus();
    } else if (focus === 'return') {
      const commands = dialogFields.querySelectorAll('[data-kind="return"], [data-kind="accept"], [data-kind="reject"], [data-kind="error"]');
      commands[commands.length - 1]?.querySelector('select, input, textarea, button:not(:disabled)')?.focus();
    }
  }
  function decisionInput(row) {
    return select('Decision', decisions.map(kind => [kind, labels[kind]]), row.Kind, kind => {
      row.Fields.Parts[0] = row.Fields.Parts[0].replace(row.Kind, kind);
      row.Kind = row.Fields.Kind = kind;
    });
  }
  function editCommand(trigger, index) {
    const target = index === undefined ? selected : selected.Body.Rows[index];
    const decides = isDecision(target);
    openEditor(trigger, decides ? 'Edit decision' : 'Edit ' + labels[target.Kind].toLowerCase(), ({ row }) => {
      const action = index === undefined ? row : row.Body.Rows[index];
      return () => decides ? div('fn-fields', decisionInput(action), commandFields(action)) : commandFields(action) || element('p', { class: 'hint' }, 'This statement takes no value.');
    });
  }
  function nextRule() {
    return model.Body.Rows[model.Body.Rows.indexOf(selected) + 1];
  }
  function continueTo(rows) {
    const next = nextRule();
    const uncertain = rows.some(r => r.Body || (r.Kind === 'custom' && !commentOnly(r)));
    return node((uncertain ? 'If no exit: ' : 'Continue: ') + (next ? ruleTitle(next) : 'End of body'), '', 'arrow', null,
      { class: 'fn-node fn-continuation' });
  }
  function pathSummary(rows) {
    const index = rows.findIndex(isExit);
    return index < 0 ? { actions: rows, after: [] } : { end: rows[index], actions: rows.slice(0, index), after: rows.slice(index + 1) };
  }
  function branchPath(caption, list, { tone, match, actions, outcome }) {
    const rows = list?.Rows || [];
    const { end, actions: commands, after } = pathSummary(rows);
    const unreachable = after.length > 0 && !commands.some(row => !commentOnly(row));
    const first = (unreachable ? after : commands).find(row => !commentOnly(row));
    const comments = rows.filter(row => hasComment(row.Before)).length + Number(hasComment(list?.Tail));
    const count = commands.length + after.length + comments;
    const badge = unreachable ? 'Unreachable' : count > 1 ? `${count - 1} more` : '';
    const add = actions && button('Add action to ' + caption, 'add', event => actions(event.currentTarget, true));
    const value = first && blockCaption(first);
    const summary = count ? node(first ? shortLabels[first.Kind] || displayName(first) : 'Comment', value?.length <= 23 ? value : '',
      first ? glyph(first.Kind) : 'layers', actions, { class: 'fn-node fn-action-node' + (unreachable ? ' fn-unreachable' : '') }, badge) :
      add || element('span', { class: 'fn-pass-through' });
    const result = end ? node(end.Kind === 'return' ? end.Fields.Values[0] : displayName(end), '', 'return', outcome,
      { class: 'fn-node fn-outcome', 'aria-label': 'Edit ' + caption + ' ' + ruleTitle(end) }) : continueTo(rows);
    const start = node(caption, '', 'match', match, { class: 'fn-node fn-branch-node' });
    return { tone, start, summary, result, afterExit: after.filter(row => !commentOnly(row)).length, add: summary === add ? null : add };
  }
  function paths(heading, branches) {
    const grid = div('fn-path-grid');
    grid.style.setProperty('--fn-branches', branches.length);
    ['Match', 'Actions', 'Return'].forEach((name, i) => {
      const background = band(i === 0 ? heading : name);
      background.classList.add('fn-grid-band');
      background.style.gridRow = String(i + 1);
      grid.append(background);
    });
    branches.forEach(({ tone, start, summary, result, add }, i) => {
      [start, summary, result].forEach((item, row) => {
        const cell = div('fn-path-cell fn-path-' + (row + 1), item);
        cell.dataset.tone = tone;
        cell.style.gridArea = (row + 1) + ' / ' + (i + 2);
        if (row === 1 && add) cell.append(div('fn-path-add', add));
        grid.append(cell);
      });
    });
    const viewport = element('div', { class: 'fn-path-scroll', 'aria-label': heading + ', actions and returns' }, grid);
    viewport.tabIndex = 0;
    const unreachable = branches.reduce((sum, branch) => sum + branch.afterExit, 0);
    if (!unreachable) return viewport;
    return div('fn-paths', viewport, element('p', { class: 'hint fn-unreachable-note' }, unreachable === 1 ?
      '1 action is unreachable. Open its branch and move it above the exit to run it.' :
      `${unreachable} actions are unreachable. Open their branches and move them above the exit to run them.`));
  }
  function ifFlow(row) {
    const values = row.Terms.map(f => emitFields(f));
    const asPath = values.length === 1 && values[0].match(/^bgp_path\s*~\s*(\[=[\s\S]*=\])$/);
    const predicate = node(asPath ? 'AS path matches' : values.length > 1 && row.Join === '&&' ? 'All conditions' :
      values.length > 1 ? 'Any condition' : 'Condition', asPath ? asPath[1] : values.join(row.Join === '&&' ? ' && ' : ' || '), 'match',
      trigger => openEditor(trigger, 'Edit conditions', ({ row }) => () => conditions(row, 1, false)), { class: 'fn-node fn-predicate' });
    const then = branchPath('Then', row.Body, { tone: 'then', actions: (trigger, add) => editIf(trigger, 'Then', false, add),
      outcome: trigger => editCommand(trigger, row.Body.Rows.indexOf(pathSummary(row.Body.Rows).end)) });
    const otherwise = branchPath('Else', row.Else, { tone: 'else',
      match: trigger => editIf(trigger, 'Else', !row.Else), actions: row.Else ? (trigger, add) => editIf(trigger, 'Else', false, add) : undefined,
      outcome: trigger => openEditor(trigger, 'Edit else', ({ row }) => () => actionList(row.Else, 2, key(row))) });
    return div('fn-branches', band('Conditions', predicate), paths('Branch', [then, otherwise]));
  }
  function editCaseSelector(trigger) {
    openEditor(trigger, 'Edit case selector', ({ row }) => () => caseSelector(row));
  }
  function caseFlow(row) {
    const roa = row.Fields.Kind === 'roa';
    const selector = node(roa ? 'RPKI origin' : 'Selector', roa ? row.Fields.Values[0] : blockCaption(row), 'layers',
      editCaseSelector, { class: 'fn-node fn-predicate' });
    const branches = row.Body.Rows.map(arm => {
      const caption = arm.Kind === 'else' ? 'Else' : arm.Fields.Values[0];
      const tone = ({ ROA_VALID: 'then', ROA_UNKNOWN: 'unknown', ROA_INVALID: 'invalid' })[caption] || 'else';
      return branchPath(caption, arm.Body, { tone, match: trigger => editArm(trigger, arm),
        actions: (trigger, add) => editArm(trigger, arm, undefined, add ? 'actions' : undefined),
        outcome: trigger => editArm(trigger, arm, undefined, 'return') });
    });
    const footer = div('fn-case-tools', button('Add case', 'add', event => editArm(event.currentTarget, null, 'match'), { compact: false }));
    const next = nextRule();
    if (!row.Body.Rows.some(arm => arm.Kind === 'else')) footer.append(
      button('Add else', 'add', event => editArm(event.currentTarget, null, 'else'), { compact: false }),
      div('hint', next ? 'Unmatched values continue to ' + ruleTitle(next) + '.' : 'Unmatched values reach the end of the body.'));
    return div('fn-branches', band('Selector', selector), ...(branches.length ? [paths('Match', branches)] : []), footer);
  }
  function statementFlow(row) {
    if (!row.Body) return band(glyph(row.Kind) === 'return' ? 'Return' : 'Action',
      node(ruleTitle(row), ruleTitle(row) === displayName(row) ? blockCaption(row) : '', glyph(row.Kind), trigger => editCommand(trigger)));
    const parts = [];
    if (row.Kind === 'for') parts.push(band('Loop', node('For each', blockCaption(row), 'if',
      trigger => openEditor(trigger, 'Edit loop', ({ row }) => () => loopFields(row)))));
    parts.push(band('Actions', node(row.Body.Rows.length ? 'Actions' : 'Add action',
      row.Body.Rows.map(displayName).join(', '), 'layers',
      trigger => openEditor(trigger, 'Edit actions', ({ row }) => () => actionList(row.Body, 2, key(row))))));
    return div('fn-branches', ...parts);
  }
  function svgElement(tag, attrs = {}) {
    const node = document.createElementNS('http://www.w3.org/2000/svg', tag);
    for (const [name, value] of Object.entries(attrs)) node.setAttribute(name, value);
    return node;
  }
  const wires = svgElement('svg', { class: 'fn-wires', 'aria-hidden': 'true' });
  let wireFrame = 0;
  function scheduleWires() {
    cancelAnimationFrame(wireFrame);
    wireFrame = requestAnimationFrame(drawWires);
  }
  function centerX(node) {
    const { left, right } = node.getBoundingClientRect();
    return (left + right) / 2;
  }
  const scrollBehavior = () => matchMedia('(prefers-reduced-motion: reduce)').matches ? 'auto' : 'smooth';
  const fittedWidths = new WeakMap();
  let sequenceScroll = 0;
  function fitSequence(sequence) {
    const track = sequence.parentElement;
    // The page buttons take width from the sequence, so only the track says whether anything changed.
    const width = track.clientWidth;
    if (fittedWidths.get(sequence) === width) return;
    fittedWidths.set(sequence, width);
    track.classList.remove('fn-sequence-compact', 'fn-sequence-paged');
    sequence.querySelector('[aria-pressed="true"]')?.previousElementSibling.style.removeProperty('--fn-case-lead');
    const captions = [...sequence.querySelectorAll('.fn-node-value')];
    captions.forEach(caption => { caption.hidden = false; });
    for (const caption of captions.reverse()) {
      if (sequence.scrollWidth <= width) break;
      caption.hidden = true;
    }
    if (sequence.scrollWidth > width) track.classList.add('fn-sequence-compact');
    if (sequence.scrollWidth > width) track.classList.add('fn-sequence-paged');
    revealStep(sequence);
  }
  function revealStep(sequence) {
    sequence.scrollLeft = sequenceScroll;
    const step = sequence.querySelector('[aria-pressed="true"]')?.getBoundingClientRect();
    if (!step) return;
    const view = sequence.getBoundingClientRect();
    const margin = 32;
    if (step.left >= view.left + margin && step.right <= view.right - margin) return;
    sequence.scrollBy({ left: (step.left + step.right - view.left - view.right) / 2, behavior: scrollBehavior() });
  }
  function syncPages(sequence) {
    const end = sequence.scrollWidth - sequence.clientWidth;
    const before = sequence.scrollLeft > 1;
    const after = sequence.scrollLeft < end - 1;
    sequence.classList.toggle('has-previous', before);
    sequence.classList.toggle('has-next', after);
    sequence.parentElement.querySelector('[data-fn-page="-1"]').disabled = !before;
    sequence.parentElement.querySelector('[data-fn-page="1"]').disabled = !after;
  }
  function alignCase(active, selector, sequence) {
    const connector = active.previousElementSibling;
    const band = selector.closest('.fn-band');
    const currentLead = parseFloat(connector.style.getPropertyValue('--fn-case-lead')) || 0;
    const offset = parseFloat(selector.style.getPropertyValue('--fn-selector-offset')) || 0;
    const center = centerX(selector) - offset;
    const available = sequence.getBoundingClientRect().right - sequence.lastElementChild.getBoundingClientRect().right + currentLead - 4;
    const needed = center - centerX(active) + currentLead;
    const lead = sequence.parentElement.classList.contains('fn-sequence-paged') ? 0 : Math.max(0, Math.min(available, needed));
    if (Math.abs(currentLead - lead) > 0.25) connector.style.setProperty('--fn-case-lead', `${lead}px`);
    const half = selector.getBoundingClientRect().width / 2;
    const left = band.querySelector('.fn-band-label').getBoundingClientRect().right + half;
    const right = band.querySelector('.fn-rule-tools').getBoundingClientRect().left - half;
    const aligned = Math.max(left, Math.min(right, centerX(active)));
    if (left <= right) selector.style.setProperty('--fn-selector-offset', `${aligned - center}px`);
  }
  function drawWires() {
    const sequence = content.querySelector('.fn-sequence');
    fitSequence(sequence);
    syncPages(sequence);
    sequenceScroll = sequence.scrollLeft;
    const active = sequence.querySelector('[data-fn-rule][aria-pressed="true"]');
    const first = content.querySelector('#fn-flow-detail .fn-band > .fn-node');
    if (active?.dataset.fnRule === 'case' && first) alignCase(active, first, sequence);
    const origin = content.getBoundingClientRect();
    const point = (node, edge) => {
      if (!node) return null;
      const rect = node.getBoundingClientRect();
      const x = (rect.left + rect.right) / 2;
      const clip = node.closest('.fn-path-scroll')?.getBoundingClientRect();
      if (clip && (x < clip.left || x > clip.right)) return null;
      return { x: x - origin.left, y: rect[edge] - origin.top };
    };
    const stroke = (d, dashed = false) => wires.append(svgElement('path', { d, class: dashed ? 'fn-wire-muted' : 'fn-wire' }));
    function arrow(from, to, { bend, dashed = false } = {}) {
      if (!from || !to) return;
      bend ??= (from.y + to.y) / 2;
      const shift = to.x - from.x;
      const radius = Math.max(0, Math.min(5, Math.abs(shift) / 2, bend - from.y, to.y - bend));
      const dx = Math.sign(shift) * radius;
      const route = shift ? `V${bend - radius} Q${from.x} ${bend} ${from.x + dx} ${bend} H${to.x - dx} Q${to.x} ${bend} ${to.x} ${bend + radius}` : '';
      stroke(`M${from.x} ${from.y} ${route} V${to.y - 2}`, dashed);
      wires.append(svgElement('polygon', { points: `${to.x - 4},${to.y - 6} ${to.x + 4},${to.y - 6} ${to.x},${to.y}`,
        class: dashed ? 'fn-wire-head fn-wire-head-muted' : 'fn-wire-head' }));
    }
    wires.replaceChildren();
    if (active && first) {
      const fromBand = point(active.closest('.fn-band'), 'bottom');
      const toBand = point(first.closest('.fn-band'), 'top');
      const from = point(active, 'bottom');
      const to = point(first, 'top');
      const view = sequence.getBoundingClientRect();
      const x = Math.max(view.left - origin.left + 6, Math.min(view.right - origin.left - 6, from.x));
      // A step paged out of view keeps its line, which then starts at the edge it left through.
      arrow({ x, y: from.y }, to, { bend: (fromBand.y + toBand.y) / 2, dashed: x !== from.x });
    }
    const starts = [...content.querySelectorAll('.fn-path-1 > .fn-node')];
    const destinations = starts.map(node => point(node, 'top')).filter(Boolean);
    const branchFrom = point(first, 'bottom');
    if (branchFrom && destinations.length) {
      const startBand = first.closest('.fn-band').getBoundingClientRect();
      const matchBand = content.querySelector('.fn-grid-band').getBoundingClientRect();
      const railY = (startBand.bottom + matchBand.top) / 2 - origin.top;
      const xs = [branchFrom.x, ...destinations.map(p => p.x)];
      stroke('M' + branchFrom.x + ' ' + branchFrom.y + ' V' + railY);
      stroke('M' + Math.min(...xs) + ' ' + railY + ' H' + Math.max(...xs));
      destinations.forEach(to => arrow({ x: to.x, y: railY }, to));
    }
    const cells = n => [...content.querySelectorAll('.fn-path-' + n)];
    const actions = cells(2);
    const results = cells(3);
    starts.forEach((start, i) => {
      const action = actions[i].querySelector(':scope > .fn-node, :scope > .icon-action');
      const add = actions[i].querySelector('.fn-path-add .icon-action');
      const result = results[i].querySelector('.fn-node');
      const begin = point(start, 'bottom');
      if (action?.classList.contains('fn-unreachable')) {
        const to = point(result, 'top');
        if (begin && to) {
          const box = action.getBoundingClientRect();
          const side = box.left - origin.left - 4;
          const above = box.top - origin.top - 8;
          const below = box.bottom - origin.top + 8;
          stroke(`M${begin.x} ${begin.y} V${above} H${side} V${below} H${to.x}`);
          arrow({ x: to.x, y: below }, to);
        }
      } else {
        if (action) arrow(begin, point(action, 'top'));
        if (add) arrow(point(action, 'bottom'), point(add, 'top'));
        arrow(point(add || action, 'bottom') || begin, point(result, 'top'),
          { dashed: result.classList.contains('fn-continuation') });
      }
      const end = point(result, 'bottom');
      if (end && result.classList.contains('fn-outcome')) {
        stroke('M' + end.x + ' ' + end.y + ' v8');
        wires.append(svgElement('circle', { cx: end.x, cy: end.y + 8, r: 2.5 }));
      }
    });
  }
  new ResizeObserver(scheduleWires).observe(content);
  content.addEventListener('scroll', scheduleWires, true);
  document.fonts.ready.then(() => {
    fittedWidths.delete(content.querySelector('.fn-sequence'));
    scheduleWires();
  });

  function drawFlow(focus = false) {
    content.replaceChildren(chain(), wires);
    if (selected) {
      const toolbar = controls(model.Body, selected, 'rule', 'root', { update: () => {
        if (!model.Body.Rows.includes(selected)) {
          const index = [...content.querySelectorAll('[data-fn-rule]')].findIndex(btn => btn.getAttribute('aria-pressed') === 'true');
          selected = model.Body.Rows[Math.min(index, model.Body.Rows.length - 1)];
        }
        drawFlow(true);
        commitBody();
      } });
      const details = selected.Kind === 'if' ? ifFlow(selected) : selected.Kind === 'case' ? caseFlow(selected) : statementFlow(selected);
      toolbar.classList.add('fn-rule-tools');
      (details.matches('.fn-band') ? details : details.querySelector('.fn-band')).append(toolbar);
      content.append(element('section', { class: 'fn-flow-detail', id: 'fn-flow-detail', 'aria-label': labels[selected.Kind] }, details));
    } else {
      content.append(element('p', { class: 'hint fn-empty' }, 'Add a rule to build the function.'));
    }
    if (focus) content.querySelector('[aria-pressed="true"], [data-fn-add-rule]')?.focus();
    scheduleWires();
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
  const layout = form.querySelector('.function-flow-columns');
  const layoutControls = layout.querySelector('[data-function-layout]');
  const preview = layout.querySelector('#function-preview');
  const previewBody = preview.querySelector('[data-preview-body]');
  const expandedStatus = layout.querySelector('[data-function-preview-status]');
  layoutControls.querySelectorAll('[data-fn-layout]').forEach(button => {
    button.addEventListener('click', () => {
      const expand = button.dataset.fnLayout === 'expand';
      if (preview.hidden === expand) return;
      const status = layout.querySelector('.preview-status');
      if (status) {
        if (expand) expandedStatus.append(status);
        else previewBody.before(status);
      }
      preview.hidden = expand;
      layout.classList.toggle('is-expanded', expand);
      layoutControls.querySelectorAll('[data-fn-layout]').forEach(control => {
        control.setAttribute('aria-pressed', String(control === button));
      });
    });
  });
  layoutControls.hidden = false;

  remember(model.Body);
  drawFlow();
  commitBody(false);
  output.disabled = false;
  stage.disabled = Boolean(signature);
  if (signature) form.elements.name.addEventListener('input', () => {
    const entry = content.querySelector('.fn-entry .fn-node-title');
    const name = form.elements.name.value.trim();
    entry.title = entry.textContent = name ? name + '()' : 'New function';
    fittedWidths.delete(content.querySelector('.fn-sequence'));
    scheduleWires();
  });
  form.addEventListener('preview:validity', event => {
    form.querySelectorAll('button[type="submit"]').forEach(button => { button.disabled = !event.detail; });
  });
  form.addEventListener('submit', event => {
    if (!stage.disabled && !dialog.open) return;
    event.preventDefault();
    event.stopImmediatePropagation();
  }, true);
})();
