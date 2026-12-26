// Live BIRD-code preview. A form with data-preview-url is POSTed (debounced) on
// Generated code stays visible while an opted-in rule editor has unfinished input.
// A response carrying a file names where that code goes, above the code itself.
//
// Only the answer to the newest request renders: an earlier one that arrives late is
// dropped rather than shown and corrected a moment later.
//
// It degrades safely: the page already renders a correct preview server-side, so
// if the fetch fails or JS is off, the last good preview simply stays put.
(function () {
	var form = document.querySelector("form[data-preview-url]");
	if (!form) return;
	var url = form.getAttribute("data-preview-url");
	var body = document.querySelector("[data-preview-body]");
	var warnBox = document.querySelector("[data-preview-warnings]");
	if (!body) return;
	const keepCode = form.hasAttribute('data-preview-keep-code');
	const reportValidity = form.hasAttribute('data-preview-validation');
	function setValidity(valid) {
		if (reportValidity) form.dispatchEvent(new CustomEvent('preview:validity', { detail: valid }));
	}
	const status = document.createElement('div');
	const liveBadge = keepCode ? body.closest('.card').querySelector('.live-badge') : null;
	if (keepCode) {
		status.className = 'card-body text-muted preview-status';
		status.setAttribute('role', 'status');
		status.hidden = true;
		body.before(status);
	}

	function showPreviewStatus(message, retained = false, failed = retained) {
		status.hidden = !message;
		if (liveBadge) liveBadge.hidden = !!message;
		status.classList.toggle('error-text', failed);
		status.classList.toggle('text-muted', !failed);
		const initialHint = body.querySelector('[data-preview-initial-hint]');
		if (initialHint) initialHint.hidden = !!message;
		const codeLabel = retained && body.querySelector('pre.code-block') ? ' Showing the last generated code.' : '';
		const text = message ? message + codeLabel : '';
		if (status.textContent !== text) status.textContent = text;
	}

	function missingRuleValue(field) {
		if (field.closest('[hidden]')) return false;
		const key = field.dataset.ruleField;
		if (key === 'number') return !field.value.trim();
		if (key !== 'text' || field.type === 'checkbox') return false;
		if (field.matches('.rule-act [data-action-kind="prepend"] input') && !field.closest('[data-named-filter]')) return false;
		return !field.value.trim();
	}

	function missingNamedFilterValue(field) {
		const row = field.closest('.rule-row');
		const number = row?.querySelector('[data-rule-number]').textContent;
		const place = row ? 'Rule ' + number : 'Default action';
		const action = field.closest('.rule-act');
		if (action) {
			const index = [...action.parentElement.children].indexOf(action) + 1;
			return place + ', action ' + index + ': ' + field.getAttribute('aria-label') + ' is missing.';
		}
		const condition = field.closest('.rule-cond');
		const index = [...condition.parentElement.children].indexOf(condition) + 1;
		const location = place + ', condition ' + index + ': ';
		const kind = field.closest('[data-condition-kind]')?.dataset.conditionKind;
		if (kind === 'roa' || kind === 'aspa') {
			const type = kind.toUpperCase();
			return location + ([...field.options].some(option => option.value && !option.disabled && !option.hidden)
				? 'Choose a ' + type + ' table.'
				: 'No ' + type + ' table is available here.');
		}
		if (kind === 'source') return location + 'Choose at least one route source.';
		return location + field.getAttribute('aria-label') + ' is missing.';
	}

	function unfinishedRuleHint() {
		const block = form.querySelector('textarea[data-name-placeholder]');
		if (block && !block.closest('[hidden]')) {
			const name = block.dataset.namePlaceholder;
			if (new RegExp('\\b' + name + '\\b').test(block.value)) return 'Replace ' + name + ' with a name to check the block.';
		}
		if (form.querySelector('[data-mode-radio][value="source"]:checked')) return '';
		const sourceGroup = '.rule-source-options:has(input:not(:disabled))';
		const candidates = form.querySelectorAll('.rules [data-rule-field]:not(:disabled), .rules ' + sourceGroup);
		const missing = [...candidates].find(field => field.matches(sourceGroup)
			? !field.closest('[hidden]') && !field.querySelector('input:checked')
			: missingRuleValue(field));
		if (!missing) return '';
		return missing.closest('[data-named-filter]')
			? missingNamedFilterValue(missing)
			: 'Finish the rule or action to update the preview.';
	}

	function esc(s) {
		var d = document.createElement("div");
		d.textContent = s == null ? "" : String(s);
		return d.innerHTML;
	}

	// esc() leaves quotes alone, so it cannot be used inside an attribute value.
	function escAttr(s) {
		return esc(s).replace(/"/g, "&quot;");
	}

	function renderCode(data) {
		const hasFieldErrors = data.fields && Object.keys(data.fields).length;
		if (keepCode) {
			if (hasFieldErrors || (data.err && !data.preview)) {
				showPreviewStatus(hasFieldErrors ? 'Check the marked fields.' : data.err, true);
				return;
			}
			showPreviewStatus(data.note || '');
		}
		if (hasFieldErrors) {
			body.innerHTML = '<div class="card-body text-muted">Not rendered yet. Fix the marked fields.</div>';
			return;
		}
		var error = data.err ? '<div class="card-body error-text">' + esc(data.err) + "</div>" : "";
		if (data.err && !data.preview) {
			body.innerHTML = error;
			return;
		}
		var file = data.file
			? '<div class="card-body"><span class="file-path mono">' + esc(data.file) + "</span></div>"
			: "";
		body.innerHTML = error + file + '<pre class="code-block">' + esc(data.preview) + "</pre>";
	}

	// A refusal that knows its control belongs under that control, not in the code
	// pane. Every answer replaces the set, because the form it described has moved on.
	function renderFields(fields) {
		form.querySelectorAll(".field-error").forEach(function (el) { el.remove(); });
		form.querySelectorAll("[aria-invalid]").forEach(function (el) { el.removeAttribute("aria-invalid"); });
		Object.keys(fields || {}).forEach(function (name) {
			var control = form.querySelector('[name="' + CSS.escape(name) + '"]:not(:disabled)');
			if (!control) return;
			var holder = control.closest(".field") || control.parentElement;
			if (!holder) return;
			control.setAttribute("aria-invalid", "true");
			var message = document.createElement("div");
			message.className = "field-error";
			if (control.matches("[data-rules-prefix]")) message.style.whiteSpace = "pre-line";
			message.textContent = fields[name];
			holder.appendChild(message);
		});
	}

	function renderWarnings(warnings) {
		if (!warnBox) return;
		if (!warnings || !warnings.length) {
			warnBox.hidden = true;
			warnBox.innerHTML = "";
			return;
		}
		var items = warnings.map(function (w) {
			var peer = w.Peer ? '<span class="chip">' + esc(w.Peer) + "</span> " : "";
			return '<li class="lint-' + escAttr(w.Severity) + '">' + peer + esc(w.Message) + "</li>";
		});
		warnBox.innerHTML =
			'<div class="card panel-warning"><div class="panel-head">' +
			"Review before you apply this</div><div class=\"card-body\"><ul class=\"lint-list\">" +
			items.join("") + "</ul></div></div>";
		warnBox.hidden = false;
	}

	var timer = null;
	var inflight = null;
	var asked = 0;

	function run() {
		if (inflight) inflight.abort();
		var ticket = ++asked;
		const hint = form.dataset.previewMissing || (keepCode && !form.hasAttribute('data-preview-partial-rules') ? unfinishedRuleHint() : '');
		if (hint) {
			inflight = null;
			showPreviewStatus(hint, true, false);
			return;
		}
		var ctrl = new AbortController();
		inflight = ctrl;
		fetch(url, {
			method: "POST",
			credentials: "same-origin",
			headers: { "Content-Type": "application/x-www-form-urlencoded" },
			body: new URLSearchParams(new FormData(form)).toString(),
			signal: ctrl.signal,
		})
			.then(function (r) { return r.json(); })
			.then(function (data) {
				if (ticket !== asked) return;
				inflight = null;
				renderFields(data.fields);
				renderCode(data);
				renderWarnings(data.warnings);
				setValidity(!data.err && !Object.keys(data.fields || {}).length);
			})
			.catch(function (e) {
				if (ticket === asked) inflight = null;
				if (e && e.name === "AbortError") return;
				if (reportValidity && ticket === asked) showPreviewStatus('Could not check the preview. Edit a field to retry.', true);
				// Leave the last good preview in place on a transient error.
			});
	}

	function schedule() {
		setValidity(false);
		clearTimeout(timer);
		if (inflight && keepCode) {
			++asked;
			inflight.abort();
			inflight = null;
		}
		timer = setTimeout(run, 350);
	}

	// A family checkbox owns the controls marked data-family: a switched-off family is
	// not part of the config being edited, so its controls are off and unsubmitted.
	function syncFamilies() {
		form.querySelectorAll("[data-family]").forEach(function (el) {
			var box = form.elements.namedItem("family" + el.getAttribute("data-family").toUpperCase());
			if (box) el.disabled = !box.checked;
		});
	}

	function syncPeerChannels() {
		form.querySelectorAll("[data-peer-channel]:not([data-chain-panel])").forEach(function (el) {
			var toggle = document.getElementById("channel_" + el.getAttribute("data-peer-channel"));
			if (toggle) el.disabled = !toggle.checked;
		});
	}

	syncFamilies();
	syncPeerChannels();
	form.addEventListener("change", syncFamilies);
	form.addEventListener("change", syncPeerChannels);
	form.addEventListener("input", schedule);
	form.addEventListener("change", schedule);
	if (form.hasAttribute("data-preview-initial")) run();
})();
