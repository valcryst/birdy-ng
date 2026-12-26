// The channels of a new peer. A policy the template states in a form birdy cannot rewrite
// stays locked, and turning a channel off clears its options, so the server never writes
// values into the channel the operator just removed.
(function () {
	var form = document.querySelector("form[data-peer-create]");
	if (!form) return;

	var template = form.elements.namedItem("template");
	var readOnly = !!(template && template.disabled);
	var states = {};
	var data = document.getElementById("peer-create-template-states");
	if (data) {
		try { states = JSON.parse(data.textContent) || {}; } catch (e) { states = {}; }
	}

	function apply(input) {
		var select = form.elements.namedItem(input);
		if (!select) return;
		var chosen = template ? states[template.value] : null;
		var locked = !!chosen && (chosen.locked || []).indexOf(input) >= 0;
		select.disabled = readOnly || locked;
		if (locked) select.value = "";
	}

	// A channel the template brings needs no declaration of its own.
	function followChannels() {
		const context = JSON.parse(document.getElementById("peer-session-context").textContent);
		const channels = context.templates[template.value]?.channels || [];
		form.querySelectorAll("[data-channel-panel]").forEach((panel) => {
			panel.toggleAttribute("data-inherited", channels.includes(panel.dataset.channelPanel));
		});
	}

	function applyAll() {
		form.querySelectorAll("select[data-channel-filter]").forEach(function (select) {
			apply(select.name);
		});
	}

	function clearFamily(family) {
		[family + "_keep_filtered", family + "_next_hop_self"].forEach(function (input) {
			var select = form.elements.namedItem(input);
			if (select) select.value = "";
		});
		["import", "receive", "export"].forEach(function (direction) {
			var limit = form.elements.namedItem(family + "_" + direction + "_limit");
			if (limit) limit.value = "";
			var action = form.elements.namedItem(family + "_" + direction + "_limit_action");
			if (action) action.value = "";
		});
		["import", "export"].forEach(function (direction) {
			var input = family + "_" + direction;
			var select = form.elements.namedItem(input);
			if (!select) return;
			select.value = "";
			apply(input);
			const rules = form.querySelector(`[data-rules-prefix="${input}"]`);
			if (rules) rules.dispatchEvent(new Event("rules:clear"));
		});
	}

	["ipv4", "ipv6"].forEach(function (family) {
		var box = form.querySelector('input[name="channel"][value="' + family + '"]');
		if (!box) return;
		box.addEventListener("change", function () {
			if (!box.checked) clearFamily(family);
		});
	});

	if (template) {
		template.addEventListener("change", function () {
			applyAll();
			followChannels();
		});
	}
	applyAll();
})();
