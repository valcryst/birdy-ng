// The session options of a peer. BIRD refuses some of them depending on whether the
// session is internal, so an option that cannot apply is hidden until it can. An option
// that already carries a value stays visible: hiding it would hide the reason BIRD
// refuses the block. The server checks the same rules on save.
(function () {
	const form = document.querySelector("form[data-peer-raw-body], form[data-bgp-template-builder]");
	const data = document.getElementById("peer-session-context");
	if (!form || !data) return;
	const context = JSON.parse(data.textContent);
	const rows = [...form.querySelectorAll("[data-option-row]")];

	const field = (name) => form.elements.namedItem(name);
	const text = (name) => (field(name)?.value || "").trim();
	const template = () => context.templates[text("template")];

	function asNumber(value) {
		return /^\d+$/.test(value) ? Number(value) : context.asn?.[value];
	}

	function sessionKind() {
		const local = text("localAS") || template()?.localAS || "";
		const remote = text("remoteAS") || form.dataset.remoteAs || "";
		if (!local || !remote) return "";
		if (local === remote) return "ibgp";
		const left = asNumber(local);
		const right = asNumber(remote);
		if (left === undefined || right === undefined) return "";
		return left === right ? "ibgp" : "ebgp";
	}

	// The AS on the page has to be the one of the selected template, not of the saved one.
	function followLocalAS() {
		const { localAS = "", localASFrom = "" } = template() || {};
		const number = context.asn?.[localAS];
		const label = number === undefined ? localAS : `${localAS} (${number})`;
		const input = field("localAS");
		// A disabled field has a note that says why.
		if (!input || input.disabled) return;
		input.placeholder = label;
		const own = context.asn?.[input.value.trim()];
		document.querySelector("#config-details-peer-localAS p").textContent =
			(own === undefined ? "" : `${input.value.trim()} is ${own}. `) +
			(label ? `Leave it empty to use ${label} from template ${localASFrom}.` : "AS number of this router for the session. Required unless a template sets one.");
	}

	// A channel the template brings cannot be turned off here; without it the peer decides.
	function followChannels() {
		const channels = template()?.channels || [];
		form.querySelectorAll("[data-follow-name]").forEach((toggle) => {
			const panel = toggle.closest("[data-channel-panel]");
			const inherited = channels.includes(panel.dataset.channelPanel);
			if (inherited === panel.hasAttribute("data-inherited")) return;
			panel.toggleAttribute("data-inherited", inherited);
			toggle.disabled = inherited;
			toggle.checked = inherited || toggle.hasAttribute("data-own");
			if (inherited) {
				toggle.removeAttribute("name");
				panel.querySelector(`input[type=hidden][name="${toggle.dataset.followName}"]`)?.remove();
				return;
			}
			toggle.name = toggle.dataset.followName;
			const off = document.createElement("input");
			off.type = "hidden";
			off.name = toggle.name;
			off.value = "off";
			toggle.closest("label").after(off);
		});
	}

	const stated = (row) => text(row.dataset.optionRow) || row.dataset.base;

	const inForce = (name, control = name) => form.querySelector(`input[name="${control}"]:checked`)?.value ||
		rows.find((row) => row.dataset.optionRow === name)?.dataset.base || "";

	function sync() {
		const kind = sessionKind();
		// BIRD counts 64 hops for iBGP unless told otherwise, which leaves TTL security little to check.
		form.querySelectorAll("[data-multihop-ttl]").forEach((note) => {
			note.hidden = kind !== "ibgp" || inForce("ttlSecurity") !== "on" || inForce("multihop", "multihopMode") !== "";
		});
		for (const row of rows) {
			const { applies, needs } = row.dataset;
			const other = applies && kind && applies !== kind;
			const missing = needs && !stated(rows.find((candidate) => candidate.dataset.optionRow === needs));
			const hide = !!(other || missing) && !stated(row) && !row.querySelector(".field-error");
			if (row.hidden !== hide) row.hidden = hide;
		}
	}

	function followTemplate() {
		const values = template()?.values || {};
		for (const row of rows) {
			const note = row.querySelector("[data-option-note]");
			if (!note) continue;
			if (note.hasAttribute("data-note-fixed")) continue;
			const value = values[row.dataset.optionRow] || "";
			row.dataset.base = value;
			if ("baseFrom" in row.dataset) row.dataset.baseFrom = values[`${row.dataset.optionRow}_from`] || "";
			note.hidden = !value;
			const action = values[`${row.dataset.optionRow}_action`];
			note.textContent = value ? `Template ${text("template")} sets ${value}${action ? `, action ${action}` : ""}.` : "";
			const input = row.querySelector(".option-control input.mono:not([name=multihop])");
			if (input) input.placeholder = value || input.dataset.empty || "Default";
		}
	}

	form.addEventListener("change", (event) => {
		if (event.target.name === "template") {
			followTemplate();
			followLocalAS();
			followChannels();
		}
		if (event.target.name === "localAS") followLocalAS();
		if (event.target.name === "multihopMode" && event.target.value === "on") field("multihop").focus();
		sync();
	});
	form.addEventListener("input", sync);
	if (field("template") && field("localAS")) followLocalAS();
	sync();
})();
