(function () {
	var changesIndicator = document.getElementById("changes-nav-indicator");
	// A remote page shows another router's state and /api/changes/status is refused
	// while an instance is selected, so asking would only produce a 403.
	var remoteView = document.body.getAttribute("data-remote") === "true";
	if (changesIndicator && !remoteView) {
		fetch("/api/changes/status", { headers: { "Accept": "application/json" } })
			.then(function (response) { if (!response.ok) throw new Error("status"); return response.json(); })
			.then(function (status) {
				if (!status.changed && !status.pending) return;
				var label = status.pending ? "Configuration awaiting confirmation" :
					(status.blocked ? "Configuration changes need attention" : "Configuration changes ready to apply");
				changesIndicator.hidden = false;
				changesIndicator.classList.toggle("is-pending", !!status.pending);
				changesIndicator.classList.toggle("is-blocked", !!status.blocked);
				changesIndicator.setAttribute("aria-label", label);
				changesIndicator.title = label;
			});
	}

	var sidebarCollapse = document.getElementById("sidebar-collapse");
	if (sidebarCollapse) {
		var collapsed = false;
		try { collapsed = localStorage.getItem("birdy-sidebar-collapsed") === "1"; } catch (_) {}
		function setSidebarCollapsed(value) {
			collapsed = value;
			document.body.classList.toggle("sidebar-collapsed", value);
			sidebarCollapse.setAttribute("aria-pressed", value ? "true" : "false");
			sidebarCollapse.setAttribute("aria-label", value ? "Expand navigation" : "Collapse navigation");
			sidebarCollapse.title = value ? "Expand navigation" : "Collapse navigation";
			try { localStorage.setItem("birdy-sidebar-collapsed", value ? "1" : "0"); } catch (_) {}
		}
		setSidebarCollapsed(collapsed);
		sidebarCollapse.addEventListener("click", function () { setSidebarCollapsed(!collapsed); });
	}

	var compact = document.getElementById("compact-toggle");
	if (compact) {
		var root = document.documentElement;
		function syncCompact() {
			var on = root.classList.contains("compact");
			compact.setAttribute("aria-pressed", on ? "true" : "false");
			compact.setAttribute("aria-label", on ? "Use comfortable layout" : "Use compact layout");
			compact.title = on ? "Use comfortable layout" : "Use compact layout";
		}
		syncCompact();
		// Stored on a click only, so a browser without a choice follows the default.
		compact.addEventListener("click", function () {
			var on = root.classList.toggle("compact");
			try { localStorage.setItem("birdy-density", on ? "compact" : "comfortable"); } catch (_) {}
			syncCompact();
		});
	}

	document.addEventListener("submit", function (event) {
		var form = event.target.closest("form[data-confirm]");
		if (!form) return;
		if (!window.confirm(form.getAttribute("data-confirm"))) {
			event.preventDefault();
		}
	});

	document.addEventListener("click", function (event) {
		// A danger link posts to data-post after an inline confirm; its href is
		// the no-JS confirmation page, which we skip when JS can confirm here.
		var postLink = event.target.closest("a[data-post]");
		if (postLink) {
			event.preventDefault();
			if (!window.confirm(postLink.getAttribute("data-confirm") || "Are you sure?")) return;
			var form = document.createElement("form");
			form.method = "post";
			form.action = postLink.getAttribute("data-post");
			document.body.appendChild(form);
			form.submit();
			return;
		}
		var confirmTarget = event.target.closest("[data-confirm]:not(form)");
		if (confirmTarget && !window.confirm(confirmTarget.getAttribute("data-confirm"))) {
			event.preventDefault();
			return;
		}
		var row = event.target.closest("[data-href]");
		if (!row || event.target.closest("a, button, input, select, textarea, label")) return;
		window.location.assign(row.getAttribute("data-href"));
	});

	document.addEventListener("keydown", function (event) {
		if (event.key !== "Enter" && event.key !== " ") return;
		var row = event.target.closest("[data-href]");
		if (!row) return;
		event.preventDefault();
		window.location.assign(row.getAttribute("data-href"));
	});

	document.querySelectorAll("form[data-editor]").forEach(function (form) {
		var dirty = false;
		var bar = document.createElement("div");
		bar.hidden = true;
		if (form.dataset.editor === "header") {
			const header = form.closest(".page")?.querySelector(".page-header");
			const submit = form.querySelector('button[type="submit"]');
			if (!header || !submit) return;
			bar.className = "unsaved-header";
			bar.innerHTML = '<strong role="status">Unsaved changes</strong><button class="btn btn-sm btn-primary" type="button">Save changes</button>';
			const save = bar.querySelector("button");
			const sync = () => { save.disabled = submit.disabled; };
			new MutationObserver(sync).observe(submit, { attributes: true, attributeFilter: ["disabled"] });
			sync();
			// Use the original submitter so validation and its name/value still apply.
			save.addEventListener("click", () => submit.click());
			(header.querySelector(".page-header-actions") || header).appendChild(bar);
		} else {
			bar.className = "unsaved-bar";
			bar.innerHTML = '<span><strong>Unsaved changes</strong><small>Review your edits before leaving this page.</small></span><button class="btn btn-primary" type="submit">Save changes</button>';
			form.appendChild(bar);
		}
		function markDirty() {
			dirty = true;
			bar.hidden = false;
		}
		form.addEventListener("input", markDirty);
		form.addEventListener("change", markDirty);
		document.addEventListener("submit", function (event) {
			if (event.target !== form || event.defaultPrevented) return;
			dirty = false;
			bar.hidden = true;
		});
		window.addEventListener("beforeunload", function (event) {
			if (!dirty) return;
			event.preventDefault();
			event.returnValue = "";
		});
	});
})();
