// Section tabs of a create or edit form. All sections stay on the page and are
// submitted together; a tab only decides which of them is on screen.
//
// An inactive section gets a class instead of the hidden attribute: hidden already
// means "does not apply" to the form scripts (the other editing mode, the other peer
// role), and a tab whose sections are all hidden that way disappears with them.
(function () {
	const bar = document.querySelector("[data-section-tabs]");
	if (!bar) return;
	const page = bar.closest(".page");
	const tabs = [...bar.querySelectorAll("[data-section-tab]")];
	const sections = [...page.querySelectorAll("[data-section]")];
	let active = "";
	let builderTab = "";

	const name = (tab) => tab.dataset.sectionTab;
	const sectionsOf = (tab) => sections.filter((section) => section.dataset.section === name(tab) && !section.closest("[hidden]"));
	const hasError = (tab) => sectionsOf(tab).some((section) => section.querySelector(".field-error"));

	function sync() {
		const usable = tabs.filter((tab) => sectionsOf(tab).length);
		if (!usable.some((tab) => name(tab) === active)) active = usable.length ? name(usable[0]) : "";
		for (const tab of tabs) {
			// Writing an unchanged attribute would wake the observer below forever.
			if (tab.hidden === usable.includes(tab)) tab.hidden = !tab.hidden;
			tab.setAttribute("aria-selected", String(name(tab) === active));
			tab.classList.toggle("has-error", hasError(tab));
		}
		for (const section of sections) section.classList.toggle("is-inactive", section.dataset.section !== active);
	}

	function show(next) {
		active = next;
		sync();
	}

	function reveal(control) {
		const section = control.closest("[data-section]");
		if (section) show(section.dataset.section);
		for (let details = control.closest("details"); details; details = details.parentElement.closest("details")) details.open = true;
	}

	bar.addEventListener("click", (event) => {
		const tab = event.target.closest("[data-section-tab]");
		if (!tab || event.metaKey || event.ctrlKey || event.shiftKey || event.button !== 0) return;
		event.preventDefault();
		show(name(tab));
		// Replaced, not pushed: Back must leave the form, not walk through its tabs.
		history.replaceState(history.state, "", tab.getAttribute("href"));
	});

	// Bubbles up here after the form scripts have swapped the panels of the two modes.
	page.addEventListener("change", (event) => {
		if (!event.target.matches("[data-mode-radio]")) return;
		if (event.target.value === "source") {
			builderTab = active;
			show("source");
		} else {
			show(builderTab);
		}
	});

	let revealed = false;
	page.addEventListener("invalid", (event) => {
		if (revealed || !(event.target instanceof HTMLElement)) return;
		// The browser focuses the first invalid control once every invalid event has
		// fired, so its section has to be the one on screen by then.
		revealed = true;
		reveal(event.target);
		setTimeout(() => { revealed = false; }, 0);
	}, true);

	const start = tabs.find(hasError)
		|| tabs.find((tab) => tab.getAttribute("href") === location.hash)
		|| (page.querySelector('[data-mode-radio][value="source"]:checked') && tabs.find((tab) => name(tab) === "source"))
		|| tabs.find((tab) => tab.hasAttribute("data-section-start"));
	active = start ? name(start) : "";
	sync();
	page.setAttribute("data-sections-ready", "");
	new MutationObserver(sync).observe(page, { subtree: true, childList: true, attributes: true, attributeFilter: ["hidden"] });
})();
