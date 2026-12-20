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
		const name = group.querySelector('[data-pipe-filter-name]');
		name.hidden = mode.value !== 'filter';
	}

	for (const radio of form.querySelectorAll('[data-mode-radio]')) {
		radio.addEventListener('change', () => radio.checked && showMode(radio.value));
	}
	for (const group of form.querySelectorAll('[data-pipe-filter]')) {
		group.querySelector('[data-pipe-filter-mode]').addEventListener('change', () => syncFilter(group));
		syncFilter(group);
	}
	showMode(form.querySelector('[data-mode-radio]:checked')?.value ?? 'fields');
})();
