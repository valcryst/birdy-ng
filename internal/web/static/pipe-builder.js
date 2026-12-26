(() => {
	const form = document.querySelector('[data-pipe-builder]');
	if (!form) return;

	function showMode(mode) {
		for (const panel of form.querySelectorAll('[data-pipe-panel]')) {
			panel.hidden = panel.dataset.pipePanel !== mode;
		}
	}

	function syncFilter(group) {
		const mode = group.querySelector('[data-pipe-filter-mode]');
		for (const panel of group.querySelectorAll('[data-pipe-policy-mode]')) {
			panel.hidden = panel.dataset.pipePolicyMode !== mode.value;
			if (panel instanceof HTMLFieldSetElement) panel.disabled = panel.hidden;
		}
	}

	for (const radio of form.querySelectorAll('[data-mode-radio]')) {
		radio.addEventListener('change', () => radio.checked && showMode(radio.value));
	}
	for (const group of form.querySelectorAll('[data-pipe-filter]')) {
		group.querySelector('[data-pipe-filter-mode]').addEventListener('change', () => syncFilter(group));
		syncFilter(group);
	}
	if (form.hasAttribute('data-pipe-create')) {
		const family = form.elements.family;
		const tables = [family, form.elements.table, form.elements.peerTable].filter(Boolean);
		function syncSymbols(root) {
			const nettype = tables.map((table) => table.selectedOptions[0]?.dataset.nettype).find(Boolean);
			for (const option of root.querySelectorAll('option[data-nettype]')) {
				const incompatible = option.dataset.nettype !== nettype;
				option.hidden = option.disabled = incompatible && !option.selected;
			}
		}
		if (family) {
			const syncTables = () => {
				const table = form.elements.table;
				if (table.selectedOptions[0]?.dataset.nettype !== family.value) table.value = '';
				syncSymbols(table);
			};
			family.addEventListener('change', syncTables);
			syncTables();
		}
		for (const root of form.querySelectorAll('[data-rules-prefix]')) {
			for (const table of tables) table.addEventListener('change', () => syncSymbols(root));
			root.addEventListener('rules:renumber', () => syncSymbols(root));
			root.addEventListener('change', () => syncSymbols(root));
		}
	}
	showMode(form.querySelector('[data-mode-radio]:checked')?.value ?? 'fields');
})();
