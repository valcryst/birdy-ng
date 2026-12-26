(() => {
	const list = document.querySelector('[data-interface-list]');
	if (!list) return;
	const blank = document.querySelector('template[data-interface-blank]');

	function changed() {
		list.dispatchEvent(new Event('change', { bubbles: true }));
	}

	document.querySelector('[data-interface-add]').addEventListener('click', () => {
		const row = blank.content.firstElementChild.cloneNode(true);
		list.append(row);
		row.querySelector('input').focus();
	});
	list.addEventListener('click', (event) => {
		const button = event.target.closest('[data-interface-remove]');
		if (!button) return;
		button.closest('[data-interface-row]').remove();
		changed();
	});
})();
