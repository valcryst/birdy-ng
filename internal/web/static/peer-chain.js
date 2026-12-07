// Use a fieldset because policy-chain.js re-enables individual row controls.
(function () {
	var panels = document.querySelectorAll("[data-chain-panel]");
	if (!panels.length) return;
	var form = panels[0].closest("form");
	if (!form) return;

	function channelOff(family) {
		var toggle = document.getElementById("channel_" + family);
		return !!toggle && toggle.value !== "on";
	}

	function syncPanel(panel) {
		var select = form.elements.namedItem(panel.getAttribute("data-chain-panel"));
		var visible = !!select && select.value === "chain";
		panel.hidden = !visible;
		panel.disabled = !visible || channelOff(panel.getAttribute("data-peer-channel")) || panel.hasAttribute("data-chain-locked");
	}

	function syncEntries(panel) {
		panel.querySelectorAll("[data-entry-choice]").forEach(function (choice) {
			var row = choice.closest(".chain-row");
			var expr = row && row.querySelector("[data-entry-expr]");
			if (expr) expr.hidden = choice.value !== "raw";
		});
	}

	function declare(panel) {
		var box = form.querySelector('input[name="channel"][value="' + panel.getAttribute("data-peer-channel") + '"]');
		if (box && !box.disabled) box.checked = true;
	}

	function syncAll() {
		panels.forEach(function (panel) {
			syncPanel(panel);
			syncEntries(panel);
		});
	}

	panels.forEach(function (panel) {
		var select = form.elements.namedItem(panel.getAttribute("data-chain-panel"));
		if (select) {
			select.addEventListener("change", function () {
				if (select.value === "chain") declare(panel);
				syncPanel(panel);
			});
		}
		panel.addEventListener("change", function (event) {
			if (event.target.matches && event.target.matches("[data-entry-choice]")) syncEntries(panel);
		});
		panel.addEventListener("input", function () {
			declare(panel);
		});
	});

	form.addEventListener("change", function (event) {
		if (event.target.id && event.target.id.indexOf("channel_") === 0) syncAll();
	});

	syncAll();
})();
