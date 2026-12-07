//
// A new peer has no block on disk yet, so its textarea starts from the block the
// fields generate. Only a keystroke of the operator marks the text as typed; the
// generated block then never replaces it.
(function () {
	var form = document.querySelector("form[data-peer-raw-body]");
	if (!form) return;

	var panels = form.querySelectorAll("[data-peer-panel]");
	var source = form.elements.namedItem("body");
	if (!source) return;
	var nameInput = form.elements.namedItem("name");
	var nameLabel = form.querySelector("[data-source-name]");
	var templateSelect = form.elements.namedItem("template");
	var templateLabel = form.querySelector("[data-source-template]");
	var seedURL = form.hasAttribute("data-peer-raw-seed") ? form.getAttribute("data-preview-url") : "";

	var requiredControls = form.querySelectorAll("[data-peer-panel] [required]");
	function showPanel(panel, visible) {
		panel.hidden = !visible;
		// Hidden field values still feed the source preview but must not block submission.
		requiredControls.forEach(function (control) {
			if (panel.contains(control)) control.required = visible;
		});
	}

	function showMode(mode) {
		panels.forEach(function (panel) {
			showPanel(panel, panel.getAttribute("data-peer-panel") === mode);
		});
	}

	function activeMode() {
		var checked = form.querySelector("[data-mode-radio]:checked");
		return checked ? checked.value : "fields";
	}

	function status(message) {
		var note = form.querySelector("[data-source-status]");
		if (note) note.textContent = message || "";
	}

	function showBlockName() {
		if (nameInput && nameLabel) nameLabel.textContent = nameInput.value.trim() || "NAME";
		if (templateSelect && templateLabel) {
			templateLabel.textContent = templateSelect.value ? " from " + templateSelect.value : "";
		}
	}

	var loadTicket = 0;
	var loadRequest = null;

	function loadGeneratedBlock() {
		if (!seedURL || activeMode() !== "source" || isRawEdited()) return;
		status("Loading generated block…");
		if (loadRequest) loadRequest.abort();
		var request = new AbortController();
		loadRequest = request;
		var ticket = ++loadTicket;
		var params = new URLSearchParams(new FormData(form));
		params.set("mode", "fields");
		// A secret never travels back into a page, and a masked line could not be
		// restored for a block no file holds yet.
		params.delete("password");
		fetch(seedURL, {
			method: "POST",
			credentials: "same-origin",
			headers: { "Content-Type": "application/x-www-form-urlencoded" },
			body: params.toString(),
			signal: request.signal,
		}).then(function (r) { return r.json(); }).then(function (data) {
			if (ticket !== loadTicket || activeMode() !== "source" || isRawEdited()) return;
			if (typeof data.body === "string" && data.body !== "") {
				source.value = data.body;
				status("");
				source.dispatchEvent(new Event("input", { bubbles: true }));
				return;
			}
			status(data.err || "Fill in the fields above to generate the block, or write it here.");
		}).catch(function (e) {
			if (e && e.name === "AbortError") return;
			if (ticket !== loadTicket || activeMode() !== "source" || isRawEdited()) return;
			status("Could not load the generated block. Write it here or return to Form fields.");
		});
	}

	function isRawEdited() {
		var edited = form.elements.namedItem("rawEdited");
		return !!edited && edited.value === "1";
	}

	// Synthetic input refreshes the preview without marking generated code as a manual edit.
	source.addEventListener("input", function (event) {
		var edited = form.elements.namedItem("rawEdited");
		if (!event.isTrusted || !edited) return;
		edited.value = "1";
	});

	form.querySelectorAll("[data-mode-radio]").forEach(function (radio) {
		radio.addEventListener("change", function () {
			if (!radio.checked) return;
			showMode(radio.value);
			loadTicket++;
			status("");
			loadGeneratedBlock();
		});
	});

	if (nameInput) nameInput.addEventListener("input", showBlockName);
	if (templateSelect) {
		templateSelect.addEventListener("change", function () {
			showBlockName();
			loadGeneratedBlock();
		});
	}

	showMode(activeMode());
	showBlockName();
	loadGeneratedBlock();
})();
