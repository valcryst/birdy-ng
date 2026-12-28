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
    unset: 'Remove attribute', prepend: 'Prepend the AS path', 'path-delete': 'Delete from the AS path',
    print: 'Print', printn: 'Print without newline', call: 'Call function',
    accept: 'Accept', reject: 'Reject', error: 'Stop with error',
    'local-pref': 'Local preference', preference: 'Preference', med: 'MED', 'igp-metric': 'IGP metric',
    'next-hop': 'BGP next hop', origin: 'BGP origin', blackhole: 'Blackhole',
    'add-standard': 'Add community', 'delete-standard': 'Delete community',
    'filter-standard': 'Keep only communities', 'empty-standard': 'Clear all communities',
    'add-extended': 'Add extended community', 'delete-extended': 'Delete extended community',
    'filter-extended': 'Keep only extended communities', 'empty-extended': 'Clear all extended communities',
    'add-large': 'Add large community', 'delete-large': 'Delete large community',
    'filter-large': 'Keep only large communities', 'empty-large': 'Clear all large communities',
  };
  const flowStatements = ['Conditions and loops', ['if', 'case', 'for', 'block']];
  const communityMethods = ['add', 'delete', 'filter', 'empty'];
  const actionStatements = [
    ['Result', ['return', 'accept', 'reject', 'error']],
    ['Communities', communityMethods.map(method => method + '-standard')],
    ['Extended communities', communityMethods.map(method => method + '-extended')],
    ['Large communities', communityMethods.map(method => method + '-large')],
    ['Route attributes', ['local-pref', 'preference', 'med', 'igp-metric', 'next-hop', 'origin', 'unset', 'blackhole']],
    ['AS path', ['prepend', 'path-delete']],
    ['Function', ['call']],
    ['Variables', ['declare', 'assign']],
    ['Log and custom', ['print', 'printn', 'custom']],
  ];
  const statementOptions = groups => groups.map(([name, kinds]) => [name, kinds.map(kind => [kind, labels[kind]])]);
  const attributeTargets = { 'local-pref': 'bgp_local_pref', preference: 'preference', med: 'bgp_med',
    'igp-metric': 'igp_metric', 'next-hop': 'bgp_next_hop', origin: 'bgp_origin' };
  const communityAttributes = { standard: 'bgp_community', extended: 'bgp_ext_community', large: 'bgp_large_community' };
  const roaResults = ['ROA_VALID', 'ROA_INVALID', 'ROA_UNKNOWN'];
  const aspaResults = ['ASPA_VALID', 'ASPA_INVALID', 'ASPA_UNKNOWN'];
  const netTypes = ['NET_IP4', 'NET_IP6', 'NET_VPN4', 'NET_VPN6', 'NET_ROA4', 'NET_ROA6', 'NET_FLOW4', 'NET_FLOW6',
    'NET_IP6_SADR', 'NET_ETH', 'NET_MPLS', 'NET_ASPA', 'NET_EVPN', 'NET_NEIGHBOR'];
  const caseResults = { roa: roaResults, aspa: aspaResults, source: model.RouteSources, 'net-type': netTypes };
  const conditionKinds = [
    ['Prefix', [['prefix', 'Exact prefix'], ['prefix-set', 'Prefix set'], ['prefix-length', 'Prefix length'], ['net-type', 'Address family']]],
    ['AS path', [['path-pattern', 'AS path mask'], ['path-set', 'AS set anywhere in path'], ['as-position', 'AS at path position'],
      ['path-length', 'AS path length']]],
    ['Communities', [['community', 'Community match'], ['community-set', 'Community in set']]],
    ['Validation', [['roa', 'RPKI origin validation'], ['aspa', 'ASPA path validation']]],
    ['Route', [['source', 'Route source']]],
    ['Other', [['function', 'Function'], ['expression', 'BIRD expression']]],
  ];
  const conditionCaptions = { Prefix: 'Route prefix', Communities: 'Community', Route: 'Route source', Other: 'Condition' };
  function conditionCaption(terms) {
    const names = new Set(terms.map(f => conditionKinds.find(([, kinds]) => kinds.some(([kind]) => kind === f.Kind))[0]));
    const [name] = names;
    return names.size > 1 ? 'Condition' : conditionCaptions[name] || name;
  }
  // Fixed parts and starting operands of a condition the editor writes itself.
  const blankConditions = {
    prefix: [['net ', ' ', ''], ['=', '']],
    'prefix-set': [['net ~ ', ''], ['']],
    'prefix-length': [['net.len ', ' ', ''], ['>', '']],
    'net-type': [['net.type ', ' ', ''], ['=', 'NET_IP4']],
    'path-pattern': [['bgp_path ~ [= ', ' =]'], ['']],
    'path-set': [['bgp_path ~ ', ''], ['']],
    'as-position': [['', ' ', ' ', ''], ['bgp_path.last', '=', '']],
    'path-length': [['bgp_path.len ', ' ', ''], ['>', '']],
    community: [['', ' ~ ', ''], ['', 'bgp_community']],
    'community-set': [['', ' ~ ', ''], ['bgp_community', '']],
    roa: [['roa_check(', ') ', ' ', ''], ['', '=', 'ROA_INVALID']],
    aspa: [['', '(', ') ', ' ', ''], ['aspa_check_downstream', '', '=', 'ASPA_INVALID']],
    source: [['source ', ' ', ''], ['=', 'RTS_STATIC']],
    function: [['', ''], ['']],
    expression: [['', ''], ['']],
  };
  function blankCondition(kind) {
    const [parts, values] = blankConditions[kind];
    return fields(kind, parts, [...values]);
  }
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
  function emitTerm(f) {
    const inner = f.Kind === 'community' ? emitFields(f, [communityLiteral(f.Values[0]), f.Values[1]]) : emitFields(f);
    // A bare ! binds tighter than what an edit may put behind it.
    const kept = f.initialText !== undefined && Boolean(f.Not) === f.initialNot &&
      (inner === f.initialText || !/!\s*$/.test(f.Open || ''));
    if (kept) return (f.Open || '') + inner + (f.Close || '');
    return f.Not ? `!(${inner})` : inner;
  }
  const termsKey = terms => JSON.stringify(terms.map(f => [f.Kind, Boolean(f.Not), f.Parts, f.Values]));
  function conditionText(row) {
    // Keep grouping and exact trivia until the condition itself changes.
    if (termsKey(row.Terms) === row.initialTerms && (row.Terms.length === 1 || row.Join === row.initialJoin)) return row.initialCondition;
    if (row.Terms.length === 1) return emitTerm(row.Terms[0]);
    return row.Terms.map(f => {
      const text = emitTerm(f);
      return f.Open?.startsWith('(') && text.startsWith(f.Open) ? text : `(${text})`;
    }).join(` ${row.Join} `);
  }
  const emitCondition = row => emitFields(row.Fields, [conditionText(row)]);
  function syncReturns(list) {
    for (const row of list?.Rows || []) {
      if (row.condition) row.Fields.Values[0] = conditionText(row);
      syncReturns(row.Body);
      syncReturns(row.Else);
    }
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
  // Accept the notation operators know from looking glasses; anything else is a BIRD expression.
  function communityLiteral(text) {
    const parts = text.trim().match(/^\(?\s*((?:rt|ro)\s*:\s*[0-9.]+\s*:\s*[0-9]+|[0-9]+(?:\s*:\s*[0-9]+){1,2})\s*\)?$/);
    return parts ? `(${parts[1].split(':').map(part => part.trim()).join(', ')})` : text;
  }
  function emitCommand(f) {
    if (!/^(add|delete|filter)-/.test(f.Kind)) return emitFields(f);
    const text = f.Values[0].trim();
    const literal = communityLiteral(/^[0-9]+\s*,\s*[0-9]+$/.test(text) ? text.replace(',', ':') : f.Values[0]);
    return emitFields(f, [f.Kind.startsWith('filter-') && literal !== f.Values[0] ? `[${literal}]` : literal]);
  }
  function emitRow(row, depth) {
    const head = row.Kind === 'if' ? emitCondition(row) : row.Fields ? emitCommand(row.Fields) : '';
    if (!row.Body) return head;
    return head + emitBranch(row.Body, depth, row.newElse) +
      (row.Else ? row.ElsePrefix + emitBranch(row.Else, depth) : '');
  }
  const indent = depth => '  '.repeat(depth);
  const listAt = (depth, Open = ' {') => ({ Rows: [], Open, Tail: '\n' + indent(depth), Close: '}', Braced: true });
  const term = () => blankCondition('expression');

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
    } else if (attributeTargets[Kind]) {
      row.Fields = fields(Kind, [attributeTargets[Kind] + ' = ', ';'], ['']);
    } else if (Kind === 'blackhole') {
      row.Fields = fields(Kind, ['dest = RTD_BLACKHOLE;']);
    } else if (Kind === 'call') {
      row.Fields = fields(Kind, ['', ';'], ['']);
    } else if (['prepend', 'path-delete', 'unset'].includes(Kind)) {
      const command = { prepend: 'bgp_path.prepend', 'path-delete': 'bgp_path.delete', unset: 'unset' }[Kind];
      row.Fields = fields(Kind, [command + '(', ');'], ['']);
    } else if (['print', 'printn', 'error', 'accept', 'reject'].includes(Kind)) {
      row.Fields = fields(Kind, [Kind + ' ', ';'], ['']);
    } else if (Kind === 'custom') {
      row.Fields = fields(Kind, ['', ''], ['']);
    } else {
      const [method, size] = Kind.split('-');
      const target = `${communityAttributes[size]}.${method}`;
      row.Fields = method === 'empty' ? fields(Kind, [target + ';']) : fields(Kind, [target + '(', ');'], ['']);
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
    // The body is stored without its first line break, so a comment there would end up behind the new row.
    const next = list.Rows[at];
    if (at === 0 && hasComment(next?.Before) && !/^[ \t]*[\r\n]/.test(next.Before)) next.Before = '\n' + next.Before;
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
    const add = (parent, entries) => {
      for (const [val, caption] of entries) {
        if (Array.isArray(caption)) {
          const group = element('optgroup', { label: val });
          add(group, caption);
          parent.append(group);
        } else parent.append(new Option(caption, val));
      }
    };
    add(el, options);
    el.value = value;
    el.addEventListener('change', () => handler(el.value));
    return el;
  }
  function choice(text, options, value, handler, attrs) {
    return select(text, [['', text], ...options], value, handler, attrs);
  }
  const file = form.elements.file;
  const signature = form.elements.signature;
  // Until a file is chosen, every name some file could use is worth offering.
  function anyScope() {
    const merged = {};
    for (const names of Object.values(model.Scope || {})) {
      for (const [list, entries] of Object.entries(names)) (merged[list] ||= []).push(...entries || []);
    }
    for (const [list, entries] of Object.entries(merged)) merged[list] = [...new Map(entries.map(entry => [entry.Name || entry, entry])).values()];
    return merged;
  }
  const scope = () => file ? model.Scope?.[file.value] || (file.value ? {} : anyScope()) : model;
  // chain-condition-search.js reads these lists and shows them below the field.
  const suggestionLists = new Map();
  function fillSuggestions(name) {
    const { list, values } = suggestionLists.get(name);
    list.replaceChildren(...(values() || []).map(([value, detail]) =>
      element('option', { value, label: detail || undefined, 'data-operand': name })));
  }
  function suggestions(name, values) {
    if (!suggestionLists.has(name)) {
      const list = element('datalist', { 'data-rule-operands': '' });
      root.append(list);
      suggestionLists.set(name, { list, values });
      fillSuggestions(name);
    }
    return name;
  }
  file?.addEventListener('change', () => [...suggestionLists.keys()].forEach(fillSuggestions));
  const noted = (names, note) => (names || []).map(name => [name, note]);
  const detailed = names => (names || []).map(({ Name, Detail }) => [Name, Detail]);
  const symbolList = suggestions('symbols', () => (scope().Symbols || []).map(name => [name, name.startsWith('net ~ ') ? 'Prefix set' : 'Function']));
  const numberList = suggestions('numbers', () => detailed(scope().Numbers));
  const addressList = suggestions('addresses', () => detailed(scope().Addresses));
  const communityList = suggestions('communities', () => detailed(scope().Communities));
  const prefixSetList = suggestions('prefix-sets', () => noted(scope().PrefixSets, 'Prefix set'));
  const asSetList = suggestions('as-sets', () => noted(scope().ASSets, 'AS set'));
  const conditionCalls = suggestions('condition-calls', () => detailed(scope().Conditions));
  const actionCalls = suggestions('action-calls', () => detailed(scope().Calls));
  const ofAttribute = (names, attribute) => (names || []).filter(name => name.Attribute === attribute);
  const communitySets = attribute => suggestions('sets-' + attribute, () => detailed(ofAttribute(scope().CommunitySets, attribute)));
  function communityOperands(method, size) {
    const attribute = communityAttributes[size];
    return suggestions(`${method}-${size}`, () => detailed([
      ...(method === 'filter' ? [] : ofAttribute(scope().Communities, attribute)),
      ...(method === 'add' ? [] : ofAttribute(scope().CommunitySets, attribute))]));
  }
  const plain = names => (names || []).map(name => [name, name]);
  const routePrefix = [['net', 'Route prefix']];
  const pathOrigins = [['bgp_path.last', 'Last ASN'], ['bgp_path.last_nonaggregated', 'Last non-aggregated ASN']];
  const types = suggestions('types', () => noted(['int', 'bool', 'ip', 'prefix', 'pair', 'quad', 'ec', 'lc', 'rd', 'string', 'bytestring',
    'bgppath', 'bgpmask', 'clist', 'eclist', 'lclist', 'int set', 'prefix set', 'pair set', 'ec set', 'lc set', 'ip set'], 'Type'));
  const collections = suggestions('collections', () => noted(['bgp_path', ...Object.values(communityAttributes)], 'Attribute'));
  const attributes = suggestions('attributes', () => noted(['gw', 'ifname', 'weight', 'krt_metric', 'krt_prefsrc', 'krt_realm',
    'ospf_metric1', 'ospf_metric2', 'ospf_tag', 'rip_metric', 'rip_tag'], 'Attribute'));
  const origins = ['ORIGIN_IGP', 'ORIGIN_EGP', 'ORIGIN_INCOMPLETE'];
  const optionalAttributes = ['bgp_med', 'bgp_local_pref', 'bgp_atomic_aggr', 'bgp_otc', 'igp_metric'];

  // Indentation belongs to the file, not to the value: wrapped lines would look ragged with it.
  function indentation(value) {
    const lines = value.split('\n').slice(1).filter(line => line.trim());
    const padOf = line => line.match(/^[ \t]*/)[0];
    const closing = lines.at(-1)?.trim().startsWith(']') ? padOf(lines.pop()) : undefined;
    const pads = lines.map(padOf);
    const entries = pads[0] || '';
    // Uneven lines keep their shape, an edit could not restore it.
    if (pads.some(pad => pad !== entries)) return { entries: '', closing: '' };
    return { entries, closing: closing ?? entries };
  }
  function mapLines(value, change) {
    const lines = value.split('\n');
    return lines.map((line, i) => i && line.trim() ? change(line, i === lines.length - 1 && line.trim().startsWith(']')) : line).join('\n');
  }
  function valueInput(f, i, name, placeholder, list) {
    const value = f.Values[i];
    const multiline = /[\r\n]/.test(value);
    const control = element(multiline ? 'textarea' : 'input', { class: 'mono', 'aria-label': name,
      placeholder, type: multiline ? undefined : 'text', 'data-operand-search': multiline ? undefined : list,
      spellcheck: 'false', autocomplete: 'off', required: '',
      rows: multiline ? Math.min(value.split('\n').length, 5) : undefined, 'data-focus': `${key(f)}-${i}` });
    const pad = indentation(value);
    control.value = mapLines(value, (line, last) => line.slice((last ? pad.closing : pad.entries).length));
    const typed = () => mapLines(control.value, (line, last) => (last ? pad.closing : pad.entries) + line);
    // A chosen suggestion only fires change.
    for (const type of ['input', 'change']) control.addEventListener(type, () => { f.Values[i] = typed(); });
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
  function callInput(f, name, list) {
    const input = valueInput(f, 0, name, 'my_function(100)', list);
    input.dataset.operandCall = '';
    if (suggestionLists.get(list).list.childElementCount) return input;
    return div('fn-call', input, element('p', { class: 'hint' }, 'No matching function is declared above this one. BIRD can only call those.'));
  }
  // Offers known names, and a text field for everything else BIRD takes there.
  function picker(f, i, name, options, placeholder) {
    const value = f.Values[i];
    const custom = f.custom?.[i] ?? Boolean(value && !options.some(([val]) => val === value));
    const menu = choice('Choose…', [...options, ['custom', 'Other…']], custom ? 'custom' : value, val => {
      f.custom = { ...f.custom, [i]: val === 'custom' };
      if (val !== 'custom') f.Values[i] = val;
      redraw(val === 'custom' ? `${key(f)}-${i}` : `${key(f)}-pick-${i}`);
    }, { 'aria-label': name, required: '', 'data-focus': `${key(f)}-pick-${i}` });
    return custom ? div('fn-fields', menu, valueInput(f, i, name + ' value', placeholder)) : menu;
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
  const isLiteral = value => value === 'true' || value === 'false';
  function returnInput(row, depth) {
    const f = row.Fields;
    if (!f.Values?.length) return label('Return');
    const value = f.Values[0];
    const bool = (signature ? /\)\s*->\s*bool\b/.test(signature.value) : model.Bool) ||
      isLiteral(value) || row.Terms?.length > 1 || (row.Terms && row.Terms[0].Kind !== 'expression');
    if (!bool) return valueInput(f, 0, 'Return expression', 'Return expression');
    if (value && !isLiteral(value)) row.condition = true;
    if (row.condition && !row.Terms) row.Terms = [fields('expression', ['', ''], [value])];
    const menu = choice('Choose value', [['true', 'True'], ['false', 'False'], ['condition', 'Condition']],
      row.condition ? 'condition' : value, val => {
        row.condition = val === 'condition';
        if (row.condition) row.Terms = [term()];
        else delete row.Terms;
        f.Values[0] = row.condition ? '' : val;
        redraw(row.condition ? `${key(row.Terms[0])}-kind` : `${key(f)}-return`);
      }, { 'aria-label': 'Return value', required: '', 'data-focus': `${key(f)}-return` });
    return row.condition ? div('fn-return-condition', menu, conditions(row, depth, false, 'True if')) : menu;
  }
  function commandFields(row, depth) {
    const f = row.Fields;
    switch (row.Kind) {
      case 'return': return returnInput(row, depth);
      case 'assign': return div('fn-fields', valueInput(f, 0, 'Target', 'Attribute or variable', attributes), valueInput(f, 1, 'Value', 'Value'));
      case 'declare': return div('fn-fields', valueInput(f, 0, 'Type', 'Type', types), valueInput(f, 1, 'Variable', 'Name'),
        ...(f.Values.length === 3 ? [valueInput(f, 2, 'Initial value', 'Initial value')] : []));
      case 'local-pref': case 'preference': case 'med': case 'igp-metric':
        return valueInput(f, 0, labels[row.Kind], `100 or ${attributeTargets[row.Kind]} + 10`, numberList);
      case 'next-hop': return valueInput(f, 0, 'Next hop', 'IP address or define', addressList);
      case 'origin': return valueChoice(f, 0, 'BGP origin', plain(origins), 'Choose origin');
      case 'prepend': return valueInput(f, 0, 'ASN to prepend', 'AS number or define', numberList);
      case 'path-delete': return valueInput(f, 0, 'AS to delete', 'AS, define or [64512..65534]', numberList);
      case 'unset': return picker(f, 0, 'Attribute to remove', plain(optionalAttributes), 'Attribute');
      case 'call': return callInput(f, 'Function call', actionCalls);
      case 'blackhole': case 'empty-standard': case 'empty-extended': case 'empty-large': return '';
      case 'accept': case 'reject': case 'error': case 'print': case 'printn': {
        if (!f.Values?.length) return '';
        const input = valueInput(f, 0, 'Log expression', 'Optional log expression');
        input.required = false;
        return input;
      }
      case 'custom': return valueInput(f, 0, 'Custom action', 'BIRD command including ;');
      default: {
        const [method, size] = row.Kind.split('-');
        const example = method === 'filter' ? { standard: '[(64500, *)]', extended: '[(rt, 64500, *)]', large: '[(64500, *, *)]' } :
          { standard: '64500:100', extended: 'rt:64500:100', large: '64500:100:200' };
        return valueInput(f, 0, 'Community', 'Name or ' + example[size], communityOperands(method, size));
      }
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
    return choice('Add action…', statementOptions([...actionStatements, flowStatements]), '', kind => {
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
  const equality = [['=', '='], ['!=', '!=']];
  const comparisons = ['>', '>=', '<', '<=', '=', '!='].map(op => [op, op]);
  function operator(f, i, ops, change) {
    return select('Comparison', ops, f.Values[i], op => {
      const before = f.Values[i];
      f.Values[i] = op;
      if (change?.(before, op)) redraw(`${key(f)}-${i}`);
    }, { class: 'fn-op', 'data-focus': `${key(f)}-${i}` });
  }
  function verdict(f, i, results) {
    const options = equality.flatMap(([op]) => results.map(result => [`${op} ${result}`, `${op} ${result}`]));
    return select('Validation result', options, `${f.Values[i]} ${f.Values[i + 1]}`, val => {
      f.Values.splice(i, 2, ...val.split(' '));
    }, { 'data-focus': `${key(f)}-${i}` });
  }
  function sourceSet(f) {
    const chosen = new Set(f.Values[1].match(/\w+/g));
    const boxes = model.RouteSources.map(name => {
      const box = element('input', { type: 'checkbox', value: name });
      box.checked = chosen.has(name);
      return box;
    });
    const validate = () => boxes[0].setCustomValidity(boxes.some(box => box.checked) ? '' : 'Choose at least one route source.');
    boxes.forEach(box => box.addEventListener('change', () => {
      f.Values[1] = `[ ${boxes.filter(peer => peer.checked).map(peer => peer.value).join(', ')} ]`;
      validate();
    }));
    validate();
    return element('div', { class: 'fn-sources', role: 'group', 'aria-label': 'Route sources' },
      ...boxes.map(box => element('label', { class: 'check mono' }, box, box.value)));
  }
  function communityMatch(f) {
    const input = valueInput(f, 0, 'Community', 'Name or 65000:666', communityList);
    const attribute = select('Community type', Object.values(communityAttributes).map(name => [name, name]), f.Values[1],
      val => { f.Values[1] = val; }, { 'data-focus': `${key(f)}-1` });
    const detectType = () => {
      const text = input.value.trim();
      const literal = communityLiteral(text);
      const known = scope().Communities?.find(({ Name }) => Name === text)?.Attribute ||
        (literal !== text && communityAttributes[/^\(r[to]/.test(literal) ? 'extended' : literal.split(',').length === 3 ? 'large' : 'standard']);
      if (known) attribute.value = f.Values[1] = known;
    };
    for (const type of ['input', 'change']) input.addEventListener(type, detectType);
    return [input, attribute];
  }
  function roaCondition(f) {
    const explicit = f.Values.length === 5;
    const last = f.Values.length - 2;
    const args = select('RPKI operands', [['route', 'Current route'], ['explicit', 'Prefix and ASN']], explicit ? 'explicit' : 'route', val => {
      const [table, op, result] = [f.Values[0], ...f.Values.slice(-2)];
      f.Parts = val === 'explicit' ? ['roa_check(', ', ', ', ', ') ', ' ', ''] : blankConditions.roa[0];
      f.Values = val === 'explicit' ? [table, 'net', 'bgp_path.last', op, result] : [table, op, result];
      redraw(`${key(f)}-operands`);
    }, { class: 'fn-wide', 'data-focus': `${key(f)}-operands` });
    return [valueChoice(f, 0, 'ROA table', plain(scope().Tables), 'Choose ROA table'), verdict(f, last, roaResults), args,
      ...(explicit ? [operand(f, 1, 'Prefix', routePrefix), operand(f, 2, 'Origin ASN', pathOrigins)] : [])];
  }
  function conditionOperands(f) {
    switch (f.Kind) {
      case 'prefix': return [operator(f, 0, equality), valueInput(f, 1, 'Prefix', 'Prefix or define')];
      case 'prefix-set': return [valueInput(f, 0, 'Prefix set', 'Name or [ 192.0.2.0/24+ ]', prefixSetList)];
      case 'prefix-length': case 'path-length': return [operator(f, 0, comparisons), valueInput(f, 1, 'Length', 'Length', numberList)];
      case 'net-type': return [operator(f, 0, equality), valueChoice(f, 1, 'Address family', plain(netTypes), 'Choose family')];
      case 'path-pattern': return [valueInput(f, 0, 'AS path mask', '* 65000 *')];
      case 'path-set': return [valueInput(f, 0, 'AS set', 'Name or [ 64512..65534 ]', asSetList)];
      case 'as-position': return [
        valueChoice(f, 0, 'AS path position', [['bgp_path.first', 'First AS'], ['bgp_path.last', 'Origin AS'],
          ['bgp_path.last_nonaggregated', 'Last non-aggregated AS']], 'Choose position'),
        operator(f, 1, [...equality, ['~', 'in set']], (before, op) => {
          if ((before === '~') === (op === '~')) return false;
          f.Values[2] = '';
          return true;
        }),
        f.Values[1] === '~' ? valueInput(f, 2, 'AS set', 'Name or [ 64512..65534 ]', asSetList) :
          valueInput(f, 2, 'AS number', 'AS number or define', numberList)];
      case 'community': return communityMatch(f);
      case 'community-set': {
        const attribute = select('Community type', Object.values(communityAttributes).map(name => [name, name]), f.Values[0], val => {
          f.Values[0] = val;
          redraw(`${key(f)}-0`);
        }, { 'data-focus': `${key(f)}-0` });
        const example = { bgp_community: '[ (64500, *) ]', bgp_ext_community: '[ (rt, 64500, *) ]', bgp_large_community: '[ (64500, *, *) ]' };
        return [attribute, valueInput(f, 1, 'Community set', 'Name or ' + example[f.Values[0]], communitySets(f.Values[0]))];
      }
      case 'roa': return roaCondition(f);
      case 'aspa': return [
        valueChoice(f, 1, 'ASPA table', plain(scope().ASPATables), 'Choose ASPA table'),
        valueChoice(f, 0, 'ASPA check direction', [['aspa_check_downstream', 'Downstream'], ['aspa_check_upstream', 'Upstream']], 'Choose direction'),
        verdict(f, 2, aspaResults)];
      case 'source': return [
        operator(f, 0, [...equality, ['~', 'any of']], (before, op) => {
          if ((before === '~') === (op === '~')) return false;
          f.Values[1] = op === '~' ? `[ ${f.Values[1]} ]` : f.Values[1].match(/\w+/)?.[0] || 'RTS_STATIC';
          return true;
        }),
        f.Values[0] === '~' ? sourceSet(f) : valueChoice(f, 1, 'Route source', plain(model.RouteSources), 'Choose source')];
      case 'function': return [callInput(f, 'Function', conditionCalls)];
      default: return [valueInput(f, 0, 'Condition', 'Find a symbol or type BIRD code', symbolList)];
    }
  }
  function conditions(row, depth, withElse = true, lead = 'If') {
    const list = div('fn-conditions');
    row.Terms.forEach((f, index) => {
      const k = key(f);
      const join = index === 1 ? select('Combine conditions', [['||', 'Or'], ['&&', 'And']], row.Join, val => {
        row.Join = val;
        redraw(`${key(row)}-join`);
      }, { class: 'fn-join', 'data-focus': `${key(row)}-join` }) : label(index ? row.Join === '&&' ? 'And' : 'Or' : lead);
      const not = element('input', { type: 'checkbox', 'aria-label': 'Negate condition', 'data-focus': `${k}-not` });
      not.checked = Boolean(f.Not);
      not.addEventListener('change', () => { f.Not = not.checked; });
      const negate = element('label', { class: 'rule-negate', title: 'Negate condition' }, not, '!');
      const kind = select('Condition type', conditionKinds, f.Kind, val => {
        const replacement = val === 'expression' ? fields(val, ['', ''], [emitFields(f)]) : blankCondition(val);
        replacement.Not = f.Not;
        row.Terms[index] = replacement;
        redraw(`${key(replacement)}-kind`);
      }, { 'data-focus': `${k}-kind` });
      list.append(div('fn-condition', join, negate, kind, div('fn-operands', ...conditionOperands(f)),
        button('Remove condition', 'remove', () => {
          row.Terms.splice(index, 1);
          redraw(`${key(row.Terms[Math.min(index, row.Terms.length - 1)])}-kind`);
        }, { disabled: row.Terms.length < 2, focus: `${k}-remove` })));
    });
    const footer = div('fn-inline-add', button('Add condition', 'add', () => {
      const added = term();
      if (!row.Join) row.Join = '||';
      row.Terms.push(added);
      redraw(`${key(added)}-kind`);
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
    const kindMenu = select('Case selector', [['roa', 'RPKI origin'], ['aspa', 'ASPA path'], ['source', 'Route source'],
      ['net-type', 'Address family'], ['expression', 'Expression']], f.Kind, kind => {
      const prefix = row.CasePrefix || 'case ';
      row.Fields = {
        roa: () => fields('roa', [prefix + 'roa_check(', ', ', ', ', ')'], ['', 'net', 'bgp_path.last']),
        aspa: () => fields('aspa', [prefix, '(', ')'], ['aspa_check_downstream', '']),
        source: () => fields('source', [prefix + 'source']),
        'net-type': () => fields('net-type', [prefix + 'net.type']),
        expression: () => fields('expression', [prefix, ''], ['']),
      }[kind]();
      redraw(`${k}-selector`);
    }, { 'data-focus': `${k}-selector` });
    if (f.Kind === 'aspa') return div('fn-fields fn-case-fields', kindMenu,
      valueChoice(f, 1, 'ASPA table', plain(scope().ASPATables), 'Choose ASPA table'),
      valueChoice(f, 0, 'ASPA check direction', [['aspa_check_downstream', 'Downstream'], ['aspa_check_upstream', 'Upstream']], 'Choose direction'));
    if (f.Kind === 'source' || f.Kind === 'net-type') return div('fn-fields fn-case-fields', kindMenu);
    if (f.Kind !== 'roa') return div('fn-fields fn-case-fields', kindMenu, valueInput(f, 0, 'Selector expression', 'Value to match'));
    const table = valueChoice(f, 0, 'ROA table', plain(scope().Tables), 'Choose ROA table');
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
    const toolbar = div('fn-roa-controls', kindMenu, element('label', {}, 'ROA table', table), args);
    const selector = div('fn-roa', toolbar);
    if (explicit) selector.append(div('fn-roa-operands',
      operand(f, 1, 'Prefix', routePrefix), operand(f, 2, 'Origin ASN', pathOrigins)));
    return selector;
  }
  function addCase(row, depth, kind) {
    const rows = row.Body.Rows;
    const used = new Set(rows.filter(r => r.Kind === 'match')
      .flatMap(r => r.Fields.Values[0].split(',').map(val => val.trim())));
    const match = caseResults[row.Fields.Kind]?.find(val => !used.has(val));
    const arm = makeRow(kind, depth + 1, { match });
    const fallback = kind === 'match' ? rows.findIndex(r => r.Kind === 'else') : -1;
    insertRow(row.Body, arm, fallback === -1 ? rows.length : fallback);
    return arm;
  }
  function matchInput(row, arm) {
    const f = arm.Fields;
    const current = f.Values[0];
    const results = caseResults[row.Fields.Kind];
    if (results && !f.expression && (!current || results.includes(current))) {
      return choice('Choose result', [...plain(results), ['expr', 'Expression…']], current, val => {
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
      valueInput(f, typed ? 1 : 0, 'Iterator', 'Variable'), label('In'), valueInput(f, typed ? 2 : 1, 'Collection', 'Collection', collections));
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
      const action = div(row.Kind === 'return' ? 'fn-command fn-return' : 'fn-command', label(labels[row.Kind]), commandFields(row, depth));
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
    if (event.key === 'Enter' && event.target.matches('input')) event.preventDefault();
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
    syncReturns(draft);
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
      case 'if': return conditionCaption(row.Terms);
      case 'case': return { roa: () => 'RPKI origin: ' + (f.Values[0] || 'ROA table'), aspa: () => 'ASPA path: ' + (f.Values[1] || 'ASPA table'),
        source: () => 'Route source', 'net-type': () => 'Address family' }[f.Kind]?.() ?? f.Values[0];
      case 'for': return f.Values.at(-1);
      case 'assign': return f.Values[0];
      case 'declare': return f.Values[1];
      case 'call': case 'custom': return commentOnly(row) ? 'Comment' : callTitle(row) === callText(row) ? '' : f.Values[0];
      default: return f?.Values?.[0];
    }
  }
  const hasComment = (text = '') => Boolean(text.trim()) && /^(?:\s|\/\*(?:[^*]|\*(?!\/))*\*\/|#[^\r\n]*)+$/.test(text);
  const commentOnly = row => row.Kind === 'custom' && hasComment(row.Fields.Values[0]);
  const glyph = kind => kind === 'if' ? 'if' : ['return', 'accept', 'reject', 'error'].includes(kind) ? 'return' : 'layers';
  function callText(row) {
    if (row.Kind === 'call') return row.Fields.Values[0].trim();
    const text = row.Kind === 'custom' && row.Fields.Values[0].trim();
    return text && /^\w+\s*\([^;{}\r\n]*\)\s*;$/.test(text) ? text.replace(/\s*;$/, '') : undefined;
  }
  function callTitle(row) {
    const call = callText(row);
    return call?.length > 24 ? call.replace(/\s*\(.*$/, '(…)') : call;
  }
  const shortLabels = { 'add-extended': 'Add EC', 'delete-extended': 'Delete EC', 'filter-extended': 'Keep only EC', 'empty-extended': 'Clear EC',
    'add-large': 'Add LC', 'delete-large': 'Delete LC', 'filter-large': 'Keep only LC', 'empty-large': 'Clear LC',
    'filter-standard': 'Keep only', 'empty-standard': 'Clear all', prepend: 'Prepend', 'path-delete': 'Delete from path' };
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
        const picker = choice('Choose rule type', statementOptions([flowStatements, ...actionStatements]), tx.row?.Kind || '', kind => {
          if (tx.row) tx.draft.Rows.splice(at, 1);
          tx.row = kind ? makeRow(kind, 1) : null;
          if (tx.row) insertRow(tx.draft, tx.row, at);
          redraw('rule-type');
        }, { 'aria-label': 'Rule type', 'data-focus': 'rule-type' });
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
      return () => decides ? div('fn-fields', decisionInput(action), commandFields(action, 1)) : commandFields(action, 1) || element('p', { class: 'hint' }, 'This statement takes no value.');
    });
  }
  function nextRule() {
    return model.Body.Rows[model.Body.Rows.indexOf(selected) + 1];
  }
  function continueTo(rows) {
    const next = nextRule();
    const uncertain = rows.some(r => r.Body || r.Kind === 'call' || (r.Kind === 'custom' && !commentOnly(r)));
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
    const values = row.Terms.map(emitTerm);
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
    const { Kind: kind, Values: operands } = row.Fields;
    const selector = node({ roa: 'RPKI origin', aspa: 'ASPA path' }[kind] || 'Selector',
      kind === 'roa' ? operands[0] : kind === 'aspa' ? operands[1] : blockCaption(row), 'layers',
      editCaseSelector, { class: 'fn-node fn-predicate' });
    const branches = row.Body.Rows.map(arm => {
      const caption = arm.Kind === 'else' ? 'Else' : arm.Fields.Values[0];
      const tone = ({ VALID: 'then', UNKNOWN: 'unknown', INVALID: 'invalid' })[caption.match(/^(?:ROA|ASPA)_(\w+)$/)?.[1]] || 'else';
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
        for (const f of row.Terms) {
          f.initialText = emitFields(f);
          f.initialNot = Boolean(f.Not);
        }
        row.initialTerms = termsKey(row.Terms);
        row.initialCondition = row.Fields.Values[0];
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
