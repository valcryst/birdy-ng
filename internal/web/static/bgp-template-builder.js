// A channel option only exists inside its channel: typing one declares the family,
// and unticking "Declare" clears the family's fields.
(function () {
	var form = document.querySelector("form[data-bgp-template-builder]");
	if (!form) return;

	function showPanel(panel, visible) {
		panel.hidden = !visible;
		panel.disabled = !visible;
	}

	function syncDirection(card) {
		var control = card.querySelector("[data-direction-mode]");
		card.querySelectorAll("[data-mode-panel]").forEach(function (panel) {
			showPanel(panel, panel.getAttribute("data-mode-panel") === control.value);
			if (control.disabled) panel.disabled = true;
		});
	}

	// BIRD reads a symbol only below its declaration, so an object declared below the
	// chosen file's template position is hidden. The current selection stays, so the
	// refusal can name it.
	function syncVisibility() {
		var file = form.elements.namedItem("file");
		if (!file || file.selectedIndex < 0) return;
		var token = "," + file.selectedIndex + ",";
		form.querySelectorAll("[data-visible-in]").forEach(function (el) {
			var visible = el.getAttribute("data-visible-in").indexOf(token) >= 0;
			var keep = visible || (el.tagName === "OPTION" && el.selected);
			el.hidden = !keep;
			if (el.tagName === "OPTION") el.disabled = !keep;
		});
	}

	function syncAll() {
		form.querySelectorAll("[data-direction-card]").forEach(syncDirection);
		syncVisibility();
	}

	function controlHasValue(control) {
		if (control.closest(".rules")) return true;
		if (control.type === "checkbox") return false;
		return !!String(control.value || "").trim();
	}

	function declare(card) {
		var box = card.querySelector("[data-channel-declare]");
		if (box && !box.disabled) box.checked = true;
	}

	function clearCard(card) {
		card.querySelectorAll("input, select, textarea").forEach(function (control) {
			if (control.disabled && !control.closest("[data-mode-panel]")) return;
			if (control.matches("[data-channel-declare]") || control.closest(".rules")) return;
			if (control.type === "checkbox") control.checked = false;
			else control.value = "";
		});
		card.querySelectorAll(".rules").forEach((rules) => rules.dispatchEvent(new Event("rules:clear")));
		syncAll();
	}

	form.addEventListener("change", function (event) {
		var target = event.target;
		var card = target.closest ? target.closest("[data-channel-card]") : null;
		if (target.matches && target.matches("[data-direction-mode]")) syncDirection(target.closest("[data-direction-card]"));
		if (card && target.matches("[data-channel-remove]")) {
			if (target.checked && !window.confirm("Remove this channel and its settings from the template?")) target.checked = false;
			showPanel(card.querySelector("[data-channel-settings]"), !target.checked);
			return;
		}
		if (card && target.matches("[data-channel-declare]") && !target.checked) {
			clearCard(card);
			return;
		}
		if (card && !target.matches("[data-channel-declare]") && controlHasValue(target)) declare(card);
		syncAll();
	});

	form.addEventListener("input", function (event) {
		var target = event.target;
		var card = target.closest ? target.closest("[data-channel-card]") : null;
		if (card && controlHasValue(target)) declare(card);
	});

	var nameInput = form.elements.namedItem("name");
	var nameLabel = form.querySelector("[data-source-name]");
	if (nameInput && nameLabel) {
		nameInput.addEventListener("input", function () {
			nameLabel.textContent = nameInput.value.trim() || "NAME";
		});
	}

	form.querySelectorAll("[data-session-switch]").forEach(function (field) {
		var select = field.querySelector("select");
		var checkbox = field.querySelector('input[type="checkbox"]');
		var label = checkbox.closest("label");
		field.querySelector("label[for]").hidden = true;
		select.hidden = true;
		label.hidden = false;

		function showState() {
			checkbox.checked = select.value === "on";
			checkbox.indeterminate = select.value === "";
		}

		// An unset statement can inherit; it must not be submitted as an explicit off.
		checkbox.addEventListener("change", function () {
			select.value = select.value === "" ? "on" : select.value === "on" ? "off" : "";
			showState();
		});
		showState();
	});
	form.querySelectorAll("[data-switch-hint]").forEach(function (hint) { hint.hidden = false; });

	var panels = form.querySelectorAll("[data-builder-panel]");
	var source = form.querySelector("[data-template-source]");
	var rawEdited = form.elements.namedItem("rawEdited");
	var activeMode = "builder";
	var loadTicket = 0;
	var loadRequest = null;
	var sourceStage = form.querySelector("[data-stage-template]");
	var sourceStatus = form.querySelector("[data-source-status]");
	var sourceReady = false;

	function updateSourceStatus(message) {
		if (sourceStage) sourceStage.disabled = activeMode === "source" && !sourceReady && !isRawEdited();
		if (sourceStatus) sourceStatus.textContent = message || "";
	}

	form.addEventListener("submit", function (event) {
		if (activeMode === "source" && !sourceReady && !isRawEdited()) event.preventDefault();
	});

	form.querySelectorAll("[data-mode-radio]").forEach(function (radio) {
		if (radio.checked) activeMode = radio.value;
	});

	function isRawEdited() {
		return !!rawEdited && rawEdited.value === "1";
	}

	// Only a keystroke of the operator counts: the script's own synthetic input
	// events refresh the preview and must not mark generated code as typed.
	if (source && rawEdited) {
		source.addEventListener("input", function (event) {
			if (!event.isTrusted) return;
			rawEdited.value = "1";
			updateSourceStatus();
		});
	}

	function showMode(mode) {
		activeMode = mode;
		panels.forEach(function (panel) {
			panel.hidden = panel.getAttribute("data-builder-panel") !== mode;
		});
	}

	// An answer applies only while it is the newest request, the operator is still in
	// the BIRD block and has not typed there; any other answer is stale.
	function loadGeneratedCode() {
		sourceReady = false;
		if (!source || isRawEdited()) {
			updateSourceStatus();
			return;
		}
		updateSourceStatus("Loading generated block…");
		if (loadRequest) loadRequest.abort();
		var request = new AbortController();
		loadRequest = request;
		var ticket = ++loadTicket;
		var params = new URLSearchParams(new FormData(form));
		params.set("mode", "builder");
		fetch(form.getAttribute("data-preview-url"), {
			method: "POST",
			credentials: "same-origin",
			headers: { "Content-Type": "application/x-www-form-urlencoded" },
			body: params.toString(),
			signal: request.signal,
		}).then(function (r) { return r.json(); }).then(function (data) {
			if (ticket !== loadTicket || activeMode !== "source" || isRawEdited()) return;
			if (typeof data.body === "string") {
				source.value = data.body;
				sourceReady = true;
				updateSourceStatus();
				source.dispatchEvent(new Event("input", { bubbles: true }));
			} else {
				throw new Error(data.err || "No generated block");
			}
		}).catch(function () {
			if (ticket !== loadTicket || activeMode !== "source" || isRawEdited()) return;
			updateSourceStatus("Could not load generated code. Edit the block or return to Builder.");
		});
	}

	form.querySelectorAll("[data-mode-radio]").forEach(function (radio) {
		radio.addEventListener("change", function () {
			if (!radio.checked) return;
			showMode(radio.value);
			loadTicket++;
			if (radio.value === "source") loadGeneratedCode();
			else updateSourceStatus();
		});
	});

	for (var section = form.querySelector("[data-builder-panel]:not([hidden]) .field-error")?.closest("details"); section; section = section.parentElement.closest("details")) {
		section.open = true;
	}
	syncAll();
	if (activeMode === "source") {
		if (source?.value) sourceReady = true;
		updateSourceStatus();
	}
})();
