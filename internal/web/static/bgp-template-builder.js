// The new-template builder. The server decides what is valid and writes the code.
//
// A hidden mode panel is a disabled fieldset so its controls are not posted;
// policy-chain.js re-enables chain-row selects itself, which a per-control flag
// would not survive.
//
// A channel option only exists inside its channel: typing one declares the family,
// and unticking "Declare" clears the family's fields.
(function () {
	var form = document.querySelector("form[data-bgp-template-builder]");
	if (!form) return;

	function dispatch(el) {
		el.dispatchEvent(new Event("change", { bubbles: true }));
	}

	function showPanel(panel, visible) {
		panel.hidden = !visible;
		panel.disabled = !visible;
	}

	function syncDirection(card) {
		var mode = card.querySelector("[data-direction-mode]").value;
		card.querySelectorAll("[data-mode-panel]").forEach(function (panel) {
			showPanel(panel, panel.getAttribute("data-mode-panel") === mode);
		});
	}

	function syncEntries() {
		form.querySelectorAll(".chain-row").forEach(function (row) {
			var choice = row.querySelector("[data-entry-choice]");
			var expr = row.querySelector("[data-entry-expr]");
			if (choice && expr) expr.hidden = choice.value !== "raw";
		});
	}

	function syncLimits() {
		form.querySelectorAll("[data-limit-value]").forEach(function (value) {
			var action = form.elements.namedItem(value.name + "_action");
			var limit = value.value.trim();
			if (action) action.disabled = limit === "" || limit === "off";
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
		syncEntries();
		syncLimits();
		syncVisibility();
	}

	function controlHasValue(control) {
		if (control.type === "checkbox") return false;
		return !!String(control.value || "").trim();
	}

	function declare(card) {
		var box = card.querySelector("[data-channel-declare]");
		if (box && !box.disabled) box.checked = true;
	}

	function clearCard(card) {
		card.querySelectorAll("input, select, textarea").forEach(function (control) {
			if (control.matches("[data-channel-declare]")) return;
			if (control.type === "checkbox") control.checked = false;
			else control.value = "";
		});
		card.querySelectorAll(".chain-row").forEach(function (row) { row.remove(); });
		var empty = card.querySelectorAll(".chain-empty");
		empty.forEach(function (note) { note.classList.remove("is-hidden"); });
		syncAll();
	}

	form.addEventListener("change", function (event) {
		var target = event.target;
		var card = target.closest ? target.closest("[data-channel-card]") : null;
		if (target.matches && target.matches("[data-direction-mode]")) syncDirection(target.closest("[data-direction-card]"));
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
		syncLimits();
	});

	var nameInput = form.elements.namedItem("name");
	var nameLabel = form.querySelector("[data-source-name]");
	if (nameInput && nameLabel) {
		nameInput.addEventListener("input", function () {
			nameLabel.textContent = nameInput.value.trim() || "NAME";
		});
	}

	var panels = form.querySelectorAll("[data-builder-panel]");
	var source = form.elements.namedItem("body");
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

	var profileSelect = form.querySelector("[data-profile-select]");
	var profileButton = form.querySelector("[data-profile-apply]");
	var profileData = document.getElementById("bgp-template-profiles");
	if (profileSelect && profileButton && profileData) {
		var profiles = [];
		try { profiles = JSON.parse(profileData.textContent) || []; } catch (e) { profiles = []; }
		profileButton.addEventListener("click", function () {
			var chosen = profiles.filter(function (profile) { return profile.key === profileSelect.value; })[0];
			if (!chosen) return;
			profiles.forEach(function (profile) {
				Object.keys(profile.fields).forEach(function (input) {
					var control = form.elements.namedItem(input);
					if (control) control.value = "";
				});
			});
			Object.keys(chosen.fields).forEach(function (input) {
				var control = form.elements.namedItem(input);
				if (control) control.value = chosen.fields[input];
			});
			dispatch(profileSelect);
			profileButton.textContent = "Profile applied";
			window.setTimeout(function () { profileButton.textContent = "Apply profile"; }, 1600);
		});
	}

	syncAll();
	if (activeMode === "source") loadGeneratedCode();
})();
