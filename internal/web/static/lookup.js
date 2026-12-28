// Each service fills its own panel, so a slow or failing one holds up none of the others.
(function () {
	for (const panel of document.querySelectorAll("[data-lookup-src]")) load(panel);

	async function load(panel) {
		try {
			const response = await fetch(panel.dataset.lookupSrc, { credentials: "same-origin" });
			// An expired session redirects to the login page, which must not land in a panel.
			if (!response.ok || response.redirected) throw new Error();
			panel.innerHTML = await response.text();
		} catch {
			const note = document.createElement("div");
			note.className = "card-body error-text";
			note.textContent = "The lookup failed. Reload the page to try again.";
			panel.replaceChildren(note);
		}
		panel.setAttribute("aria-busy", "false");
	}
})();
