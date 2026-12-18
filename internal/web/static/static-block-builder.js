(() => {
	const form = document.querySelector('[data-static-builder]');
	if (!form) return;
	const routes = form.querySelector('[data-static-routes]');
	const routeTemplate = document.querySelector('[data-static-route-template]');
	const hopTemplate = document.querySelector('[data-static-hop-template]');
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
		table.querySelector('[data-static-default]').textContent = `BIRD default (${afi === 'ipv6' ? 'master6' : 'master4'})`;
		for (const option of table.options) {
			option.hidden = option.disabled = Boolean(option.dataset.tableFamily && option.dataset.tableFamily !== afi);
		}
		if (table.selectedOptions[0]?.disabled) table.value = '';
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

	function syncHop(hop, example) {
		const input = hop.querySelector('[data-static-target]');
		const isInterface = hop.querySelector('select').value === 'interface';
		input.placeholder = isInterface ? 'eth0' : example;
		input.setAttribute('aria-label', isInterface ? 'Outgoing interface' : 'Next hop');
		setOrder(hop);
		const target = input.value.trim();
		return isInterface && target && !target.startsWith('"') ? '"' + target + '"' : target;
	}

	function syncRoute(row, at) {
		const afi = family();
		const example = afi === 'ipv6' ? '2001:db8::1' : '192.0.2.1';
		const kind = row.querySelector('[name="routeKind"]').value;
		const hops = row.querySelector('[data-static-hops]');
		const recursive = row.querySelector('[data-static-recursive-target]');
		const raw = row.querySelector('[data-static-clause]');
		row.querySelector('input[name="prefix"]').placeholder = afi === 'ipv6' ? '2001:db8::/32' : '192.0.2.0/24';
		row.querySelector('[data-static-number]').textContent = at + 1;
		row.querySelector('[data-static-command="add-hop"]').hidden = kind !== 'via';
		hops.hidden = kind !== 'via';
		row.querySelector('[data-static-recursive]').hidden = kind !== 'recursive';
		row.querySelector('[data-static-custom]').hidden = kind !== 'custom';
		row.querySelector('[data-static-actions]').hidden = !['via', 'recursive', 'custom'].includes(kind);
		recursive.placeholder = example;
		setOrder(row);
		if (save && kind === 'via' && !hops.children.length) appendHop(hops);
		const targets = Array.from(hops.children, (hop) => syncHop(hop, example));
		row.querySelector('[name="routeValue"]').value =
			kind === 'via' ? targets.join(' via ') : kind === 'recursive' ? recursive.value : kind === 'custom' ? raw.value : '';
	}

	function syncRoutes() {
		Array.from(routes.children).forEach(syncRoute);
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
			if (!request.signal.aborted) note.textContent = 'Could not load generated code. Edit the BIRD block directly or return to Form fields.';
		});
	}

	function addRoute(after) {
		const row = routeTemplate.content.firstElementChild.cloneNode(true);
		if (after) after.after(row);
		else routes.append(row);
		row.querySelector('input').focus();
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
			const button = e.target.closest('[data-static-command]');
			if (!button) return;
			const route = button.closest('[data-static-route]');
			const row = button.closest('[data-static-hop]') || route;
			switch (button.dataset.staticCommand) {
			case 'insert-route':
				addRoute(route);
				break;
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
