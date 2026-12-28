(() => {
	const form = document.querySelector('[data-static-builder]');
	if (!form) return;
	const routes = form.querySelector('[data-static-routes]');
	const routeTemplate = document.querySelector('[data-static-route-template]');
	const hopTemplate = document.querySelector('[data-static-hop-template]');
	const actionTemplate = document.querySelector('[data-static-action-template]');
	const table = form.querySelector('[data-static-table]');
	const source = form.elements.namedItem('block');
	const note = form.querySelector('[data-static-source-note]');
	const save = form.querySelector('[data-static-save]');
	const url = form.dataset.previewUrl;
	let sourceRequest;
	let sourceEdited = false;

	function family() {
		return form.querySelector('input[name="family"]:checked')?.value;
	}

	function syncTable() {
		const afi = family();
		const masters = { ipv4: 'master4', ipv6: 'master6' };
		const fallback = masters[afi] || table.querySelector(`[data-table-family="${afi}"]`)?.value || 'no table declared';
		table.querySelector('[data-static-default]').textContent = `BIRD default (${fallback})`;
		for (const option of table.options) {
			option.hidden = option.disabled = Boolean(option.dataset.tableFamily && option.dataset.tableFamily !== afi);
		}
		if (table.selectedOptions[0]?.disabled) table.value = '';
		// Neither option affects a ROA, but a value that is set has to stay visible.
		const options = form.querySelector('[data-static-options]');
		options.hidden = isROA() && [...options.querySelectorAll('select')].every((select) => !select.value);
	}

	function isROA() {
		return Boolean(family()?.startsWith('roa'));
	}

	function syncRouteType(select) {
		const roa = isROA();
		if (roa !== (select.value === 'max')) {
			if (roa) select.dataset.routeKind = select.value;
			select.value = roa ? 'max' : select.dataset.routeKind || 'via';
		}
		select.hidden = roa;
	}

	function appendHop(list) {
		const hop = hopTemplate.content.firstElementChild.cloneNode(true);
		list.append(hop);
		return hop;
	}

	function setOrder(row) {
		const controls = row.matches('[data-static-hop]') ? ':scope > button' : ':scope > .rule-row-head > button';
		for (const button of row.querySelectorAll(controls)) {
			if (button.dataset.staticCommand === 'up') button.disabled = !row.previousElementSibling;
			if (button.dataset.staticCommand === 'down') button.disabled = !row.nextElementSibling;
		}
	}

	function syncActions(list, at) {
		Array.from(list.children).forEach((action, index) => {
			const kind = action.querySelector('[data-rule-field="kind"]').value;
			for (const operand of action.querySelectorAll('[data-action-kind]')) {
				operand.hidden = operand.dataset.actionKind !== kind;
				for (const field of operand.querySelectorAll('[data-rule-field]')) field.disabled = operand.hidden;
			}
			for (const field of action.querySelectorAll('[data-rule-field]')) {
				field.name = `static_rule_${at}_act_${index}_${field.dataset.ruleField}`;
			}
			action.querySelector('[data-rule-command="up-action"]').disabled = !action.previousElementSibling;
			action.querySelector('[data-rule-command="down-action"]').disabled = !action.nextElementSibling;
		});
	}

	function syncRoute(row, at) {
		const type = row.querySelector('[name="routeKind"]');
		row.querySelector('[data-static-number]').textContent = at + 1;
		setOrder(row);
		if (type.value === 'source') return;
		syncRouteType(type);
		const kind = type.value;
		const hops = row.querySelector('[data-static-hops]');
		const recursive = row.querySelector('[data-static-recursive-target]');
		row.querySelector('[data-static-command="add-hop"]').hidden = kind !== 'via';
		hops.hidden = kind !== 'via';
		row.querySelector('[data-static-recursive]').hidden = kind !== 'recursive';
		row.querySelector('[data-static-actions]').hidden = !['via', 'recursive'].includes(kind);
		row.querySelector('[data-static-roa]').hidden = kind !== 'max';
		row.querySelector('[data-static-command="add-action"]').hidden = kind === 'max';
		syncActions(row.querySelector('[data-action-list]'), at);
		if (save && kind === 'via' && !hops.children.length) appendHop(hops);
		const targets = Array.from(hops.children, (hop) => {
			setOrder(hop);
			return hop.querySelector('[data-static-target]').value.trim();
		});
		row.querySelector('[name="routeValue"]').value =
			kind === 'via' ? targets.join(' via ') : kind === 'recursive' ? recursive.value : kind === 'max' ? roaValue(row) : '';
	}

	function roaValue(row) {
		const maxLength = row.querySelector('[data-static-max-length]').value.trim();
		const originAS = row.querySelector('[data-static-origin-as]').value.trim();
		return maxLength || originAS ? `${maxLength} as ${originAS}` : '';
	}

	function syncRoutes() {
		Array.from(routes.children).forEach(syncRoute);
		routes.closest('.rules').dispatchEvent(new Event('rules:renumber'));
	}

	function modeChanged(mode) {
		form.querySelectorAll('[data-static-panel]').forEach((panel) => {
			panel.hidden = panel.dataset.staticPanel !== mode;
		});
		sourceRequest?.abort();
		if (!save) return;
		save.disabled = false;
		note.textContent = 'Only the selected mode is staged.';
		if (mode !== 'source' || sourceEdited) return;
		const request = new AbortController();
		sourceRequest = request;
		const fields = new URLSearchParams(new FormData(form));
		fields.set('mode', 'fields');
		note.textContent = 'Generating BIRD block…';
		save.disabled = true;
		fetch(url, {
			method: 'POST', credentials: 'same-origin', signal: request.signal,
			body: fields,
		}).then((response) => response.json()).then((data) => {
			if (request.signal.aborted) return;
			if (data.preview) source.value = data.preview;
			note.textContent = data.err || 'Only the selected mode is staged.';
			save.disabled = !data.preview || Boolean(data.err);
			if (data.preview) source.dispatchEvent(new Event('input', { bubbles: true }));
		}).catch(() => {
			if (!request.signal.aborted) note.textContent = 'Could not load generated code. Edit the BIRD block directly or return to Builder.';
		});
	}

	function addRoute(after) {
		const row = routeTemplate.content.firstElementChild.cloneNode(true);
		if (after) after.after(row);
		else routes.append(row);
		row.querySelector('input').focus();
	}

	function runAction(button) {
		const action = button.closest('.rule-act');
		switch (button.dataset.ruleCommand) {
		case 'up-action': action.previousElementSibling?.before(action); break;
		case 'down-action': action.nextElementSibling?.after(action); break;
		case 'remove-action': {
			const route = action.closest('[data-static-route]');
			action.remove();
			route.querySelector('[data-static-command="add-action"]').focus();
		}
		}
		changed();
	}

	function changed() {
		routes.dispatchEvent(new Event('input', { bubbles: true }));
	}

	source.addEventListener('input', (e) => {
		if (!e.isTrusted || !save) return;
		sourceEdited = true;
		sourceRequest?.abort();
		save.disabled = false;
		note.textContent = 'Only the selected mode is staged.';
	});
	form.addEventListener('change', (e) => {
		if (e.target.name === 'family') syncTable();
		syncRoutes();
		if (e.target.name === 'mode') modeChanged(e.target.value);
	});
	form.addEventListener('input', syncRoutes);
	const add = form.querySelector('[data-static-add]');
	if (add) {
		add.addEventListener('click', () => {
			addRoute();
			changed();
		});
		routes.addEventListener('click', (e) => {
			const command = e.target.closest('[data-rule-command]');
			if (command) runAction(command);
			const button = e.target.closest('[data-static-command]');
			if (!button) return;
			const route = button.closest('[data-static-route]');
			const row = button.closest('[data-static-hop]') || route;
			switch (button.dataset.staticCommand) {
			case 'insert-route':
				addRoute(route);
				break;
			case 'add-action': {
				const action = actionTemplate.content.firstElementChild.cloneNode(true);
				route.querySelector('[data-action-list]').append(action);
				action.querySelector('select').focus();
				break;
			}
			case 'add-hop':
				appendHop(route.querySelector('[data-static-hops]')).querySelector('input').focus();
				break;
			case 'up':
				row.previousElementSibling?.before(row);
				row.querySelector('input').focus();
				break;
			case 'down':
				row.nextElementSibling?.after(row);
				row.querySelector('input').focus();
				break;
			case 'remove': {
				const nearby = row.nextElementSibling || row.previousElementSibling;
				row.remove();
				if (nearby) nearby.querySelector('input').focus();
				else (row === route ? add : appendHop(route.querySelector('[data-static-hops]')).querySelector('input')).focus();
				break;
			}
			}
			changed();
		});
	}
	syncTable();
	syncRoutes();
})();
