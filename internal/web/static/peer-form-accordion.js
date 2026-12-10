// Native validation cannot report or focus a control inside a closed details
// section, so the section has to be open before the browser looks for the field.
(function () {
	function reveal(section) {
		if (section instanceof HTMLDetailsElement) section.open = true;
	}

	document.querySelectorAll("form").forEach(function (form) {
		if (!form.querySelector('details[name="peer-setup"]')) return;
		const sections = 'details[name="peer-setup"], details[name="peer-block"]';
		const invalid = form.querySelector('.field-error');
		const linked = document.getElementById(location.hash.slice(1));
		reveal(invalid?.closest(sections) || (linked?.matches(sections) ? linked : null));
		var revealed = false;
		form.addEventListener("invalid", function (event) {
			if (revealed || !(event.target instanceof HTMLElement)) return;
			// Only the first invalid control decides: the sections share one name and
			// stay exclusive, so opening a later one would collapse the first.
			revealed = true;
			reveal(event.target.closest(sections));
			// Native validation focuses the first invalid field after dispatching every invalid event.
			setTimeout(function () { revealed = false; }, 0);
		}, true);
	});
})();
