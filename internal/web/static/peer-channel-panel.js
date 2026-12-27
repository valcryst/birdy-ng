// The policy card of a channel. Both directions stay in the form; the tiles name what each
// one does and decide which editor is on screen, so a long rule chain never buries the
// other direction.
(function () {
	const counted = (count, noun) => `${count} ${noun}${count === 1 ? "" : "s"}`;

	function rulesText(panel) {
		const rules = panel.querySelectorAll("[data-rule-list] > .rule-row").length;
		// A default of reject hides its actions, they do not run then.
		const actions = panel.querySelectorAll("[data-default-rule] > [data-rule-actions]:not([hidden]) .rule-act").length;
		return counted(rules, "rule") + (actions ? `, ${counted(actions, "action")}` : "");
	}

	// What a folded card still says about itself: the options in force, set here or by the
	// template.
	function optionsInForce(card) {
		return [...card.querySelectorAll("[data-option-row]")].flatMap((row) => {
			const name = row.dataset.optionRow;
			const control = row.querySelector(`input[type=radio][name="${name}"]:checked`) || row.querySelector(`:is(input[type=text], select)[name="${name}"]`);
			const value = control.value.trim() || row.dataset.base;
			return value ? [`${row.querySelector(".option-label, label").textContent} ${value}`] : [];
		}).join(", ") || "All default";
	}

	// The rule builder needs the room, so the cards above it fold while it is open. A card
	// the operator folded or opened by hand stays that way.
	function foldable(panel) {
		const cards = [...panel.querySelectorAll("[data-fold-card]")];
		const byHand = new Set();

		function setFolded(card, folded) {
			card.classList.toggle("is-folded", folded);
			card.querySelector("[data-fold-toggle]").setAttribute("aria-expanded", String(!folded));
		}

		for (const card of cards) {
			card.querySelector("[data-fold-toggle]").addEventListener("click", () => {
				byHand.add(card);
				setFolded(card, !card.classList.contains("is-folded"));
			});
		}

		return (building) => {
			for (const card of cards) {
				const summary = card.querySelector("[data-fold-summary]");
				const text = optionsInForce(card);
				if (summary.textContent !== text) summary.textContent = text;
				if (card.querySelector(".field-error")) setFolded(card, false);
				else if (!byHand.has(card)) setFolded(card, building);
			}
		};
	}

	document.querySelectorAll("[data-policy-card]").forEach((card) => {
		const channel = card.closest("[data-channel-panel]");
		const fold = foldable(channel);
		const tabs = [...card.querySelectorAll("[data-policy-tab]")];
		const panelOf = (tab) => card.querySelector(`[data-policy-panel="${tab.dataset.policyTab}"]`);

		// A class, not the hidden attribute: hidden means "does not apply" to the scripts
		// that look for unfinished rules.
		function show(active) {
			for (const tab of tabs) {
				tab.setAttribute("aria-selected", String(tab === active));
				tab.tabIndex = tab === active ? 0 : -1;
				panelOf(tab).classList.toggle("is-inactive", tab !== active);
			}
			sync();
		}

		const controlOf = (panel) => panel.querySelector(`[data-policy-control], [name="${panel.dataset.policyPanel}"]`);
		const isBuilding = (panel) => controlOf(panel)?.value === "chain";

		function summary(panel) {
			const control = controlOf(panel);
			if (!control) return "Edit in the BIRD block";
			if (isBuilding(panel)) return rulesText(panel);
			return control.value || panel.dataset.base || "Not set";
		}

		function origin(panel) {
			const control = controlOf(panel);
			return control && !control.value && panel.dataset.baseFrom ? `from ${panel.dataset.baseFrom}` : "";
		}

		function sync() {
			const top = card.getBoundingClientRect().top;
			fold(tabs.some((tab) => tab.getAttribute("aria-selected") === "true" && isBuilding(panelOf(tab))));
			// Folding moves the tile the operator just used; scroll along with it.
			const moved = card.getBoundingClientRect().top - top;
			if (moved && window.scrollY) window.scrollBy({ top: moved, behavior: "instant" });
			for (const tab of tabs) {
				const panel = panelOf(tab);
				const text = summary(panel);
				const shown = tab.querySelector("[data-policy-summary]");
				if (shown.textContent !== text) shown.textContent = text;
				const from = tab.querySelector("[data-policy-origin]");
				if (from.textContent !== origin(panel)) from.textContent = origin(panel);
				tab.classList.toggle("has-error", !!panel.querySelector(".field-error"));
			}
		}

		tabs.forEach((tab, at) => {
			tab.addEventListener("click", () => show(tab));
			tab.addEventListener("keydown", (event) => {
				if (event.key !== "ArrowLeft" && event.key !== "ArrowRight") return;
				event.preventDefault();
				const next = tabs[(at + 1) % tabs.length];
				show(next);
				next.focus();
			});
			// The browser can only focus an invalid control that is on screen.
			panelOf(tab).addEventListener("invalid", () => show(tab), true);
		});

		card.closest("form").addEventListener("change", sync);
		new MutationObserver(sync).observe(channel, { subtree: true, childList: true, attributes: true, attributeFilter: ["data-base", "data-base-from"] });
		show(tabs.find((tab) => panelOf(tab).querySelector(".field-error")) || tabs[0]);
	});
})();
