(function () {
	var POLL_MS = 5000;
	var sessionFilters = { state: "all", family: "all", model: "all", search: "", sort: "name" };
	var lastProtocols = [], lastHistory = {};

	function esc(s) {
		var d = document.createElement("div");
		d.textContent = s == null ? "" : String(s);
		return d.innerHTML;
	}

	// esc() escapes for element text (& < >) but not the double quote, so it is
	// unsafe for a "-delimited attribute value — a JSON payload's first quote would
	// close the attribute early. escAttr() closes that gap for attribute context.
	function escAttr(s) {
		return esc(s).replace(/"/g, "&quot;");
	}

	function fmtTime(iso) {
		var d = new Date(iso);
		if (isNaN(d.getTime())) return "-";
		return d.toLocaleString();
	}

	function pad2(n) {
		return n < 10 ? "0" + n : String(n);
	}

	function eventTime(iso) {
		var d = new Date(iso);
		if (isNaN(d.getTime())) return "-";
		return d.getUTCFullYear() + "-" + pad2(d.getUTCMonth() + 1) + "-" + pad2(d.getUTCDate()) +
			" " + pad2(d.getUTCHours()) + ":" + pad2(d.getUTCMinutes()) + ":" + pad2(d.getUTCSeconds());
	}

	function progressClass(pct) {
		if (pct >= 90) return "p-danger";
		if (pct >= 70) return "p-warning";
		return "";
	}

	// Twin of the comma template func in templates.go.
	function comma(n) {
		return String(n).replace(/\B(?=(\d{3})+(?!\d))/g, ",");
	}

	function ratio(part, total) {
		if (!total || total <= 0) return 0;
		return Math.min((part / total) * 100, 100);
	}

	function setText(id, text) {
		var el = document.getElementById(id);
		if (el) el.textContent = text;
	}

	function setWidth(id, pct) {
		var el = document.getElementById(id);
		if (el) el.style.width = Math.round(pct) + "%";
	}

	function countCells(p) {
		if (!p.hasCounts) {
			return '<td class="num text-muted">—</td><td class="num text-muted" data-col="rejected">—</td>' +
				'<td class="num text-muted">—</td><td class="text-muted">—</td>';
		}
		var limit;
		if (p.limitPct >= 0) {
			var w = Math.round(p.limitPct);
			limit =
				'<div class="progress-track"><div class="progress-fill ' + progressClass(p.limitPct) + '" style="width:' + w + '%"></div></div>' +
				'<div class="progress-label">' + esc(p.limitText) + "</div>";
		} else {
			limit = '<span class="text-muted">no limit</span>';
		}
		var filtered = p.filtered
			? esc(comma(p.filtered))
			: '<span class="text-muted">0</span>';
		return (
			'<td class="num mono">' + esc(comma(p.imported)) + "</td>" +
			'<td class="num mono" data-col="rejected">' + filtered + "</td>" +
			'<td class="num mono">' + esc(comma(p.exported)) + "</td>" +
			"<td>" + limit + "</td>"
		);
	}

	// Keep this in sync with sparklineHTML so hover works after a live update.
	function sparkline(series, w, h) {
		if (!series || series.length < 2) return '<span class="spark-empty text-muted">—</span>';
		var values = series.map(function (p) { return p.v; });
		var lo = Math.min.apply(null, values), hi = Math.max.apply(null, values);
		var pad = 2, start = series[0].t;
		var duration = Math.max(1, series[series.length - 1].t - start);
		var steps = series.slice(1).map(function (p, i) { return p.t - series[i].t; });
		var limit = steps.slice().sort(function (a, b) { return a - b; })[Math.floor(steps.length / 2)] * 2.5;

		var line = "", area = "";
		series.forEach(function (p, i) {
			var x = (pad + (p.t - start) / duration * (w - 2 * pad)).toFixed(1);
			var y = (hi === lo ? h / 2 : h - pad - (p.v - lo) / (hi - lo) * (h - 2 * pad)).toFixed(1);
			if (i === 0 || steps[i - 1] > limit) {
				line += "M" + x + "," + y + "h0";
				area += "M" + x + "," + h;
			}
			line += "L" + x + "," + y;
			area += "L" + x + "," + y;
			if (i === series.length - 1 || steps[i] > limit) area += "L" + x + "," + h + "Z";
		});
		return '<svg class="sparkline" viewBox="0 0 ' + w + " " + h + '" preserveAspectRatio="none" role="img" aria-label="route-count history"' +
			' data-spark="' + escAttr(JSON.stringify(series)) + '" data-spark-w="' + w + '" data-spark-h="' + h + '" data-spark-pad="' + pad + '">' +
			'<path class="spark-area" d="' + area + '"/><path class="spark-line" d="' + line + '"/></svg>';
	}

	function seriesRange(series) {
		if (!series || series.length < 2) return "";
		var values = series.map(function (p) { return p.v; });
		var lo = Math.min.apply(null, values), hi = Math.max.apply(null, values);
		return lo === hi ? "steady at " + comma(lo) : comma(lo) + " to " + comma(hi);
	}

	function renderMatrix(sessions) {
		var el = document.getElementById("session-matrix");
		if (!el) return;
		el.innerHTML = sessions.map(function (p) {
			var off = p.disabled && !p.up;
			return "<i" + (off ? ' class="is-off"' : p.up ? "" : ' class="is-down"') +
				' title="' + escAttr(p.name + ": " + (off ? "disabled" : p.info || p.state)) + '"></i>';
		}).join("");
	}

	// Only BGP belongs in the sessions table. Device/kernel/static are rendered
	// once, server-side, in the collapsed infrastructure card.
	function isBGP(p) {
		return String(p.proto).toUpperCase() === "BGP";
	}

	function familyOf(p) {
		var name = String(p.name || "").toLowerCase();
		if (name.indexOf("_v4") !== -1 || name.indexOf("ipv4") !== -1) return "v4";
		if (name.indexOf("_v6") !== -1 || name.indexOf("ipv6") !== -1) return "v6";
		return "all";
	}

	function applySessionFilters() {
		var body = document.getElementById("proto-table-body");
		if (!body) return;
		Array.prototype.forEach.call(body.querySelectorAll("tr[data-state]"), function (row) {
			var stateOK = sessionFilters.state === "all" || row.dataset.state === sessionFilters.state;
			var familyOK = sessionFilters.family === "all" || row.dataset.family === sessionFilters.family;
			var modelOK = sessionFilters.model === "all" || row.dataset.model === sessionFilters.model;
			var searchOK = !sessionFilters.search || row.dataset.name.indexOf(sessionFilters.search) >= 0;
			row.hidden = !(stateOK && familyOK && modelOK && searchOK);
		});
	}

	function renderRows(protocols, history) {
		var body = document.getElementById("proto-table-body");
		if (!body) return;
		var sessions = (protocols || []).filter(isBGP);
		lastProtocols = protocols || [];
		lastHistory = history || {};
		sessions.sort(function (a, b) {
			if (sessionFilters.sort === "imported" || sessionFilters.sort === "exported") return (Number(b[sessionFilters.sort]) || 0) - (Number(a[sessionFilters.sort]) || 0);
			if (sessionFilters.sort === "state") return String(b.info || b.state).localeCompare(String(a.info || a.state));
			return String(a.name).localeCompare(String(b.name));
		});
		var remote = document.body.getAttribute("data-remote") === "true";
		if (sessions.length === 0) {
			var actions = "";
			if (!remote) {
				var canImport = document.body.getAttribute("data-peer-import") === "true";
				var hint = canImport ? '<p>Add a peer directly, or import sessions already present in BIRD.</p>' : "";
				var importLink = canImport ? '<a class="btn" href="/peers/seed">Import from BIRD</a>' : "";
				actions = hint + '<div><a class="btn btn-primary" href="/peers/new">Add peer</a>' + importLink + "</div>";
			}
			body.innerHTML = '<tr><td colspan="10"><div class="empty-state"><strong>No BGP sessions are running</strong>' + actions + '</div></td></tr>';
			return;
		}
		var hist = history || {};
		body.innerHTML = sessions.map(function (p) {
			var badgeClass = p.up ? "badge-success" : "badge-danger";
			// BIRD's own vocabulary: Established, Active, Connect, Idle.
			var state = p.info || p.state;
			// A peer switched off in birdy is down on purpose. BIRD reports it as
			// plain "down", same as a session that failed — only the model knows
			// which is which, so it rides along in the JSON.
			if (p.disabled && !p.up) {
				badgeClass = "badge";
				state = "disabled";
			}
			var model = p.configUnavailable ? "unknown" : p.configured ? "managed" : "unmanaged";
			var managed;
			if (p.configUnavailable) {
				managed = '<span class="badge" title="Peer configuration unavailable">unknown</span>';
			} else if (p.configured) {
				managed = '<span class="badge badge-success">configured</span>';
			} else {
				managed = '<span class="badge badge-warning">unmanaged</span>';
			}
			// filterState drives the up/down/all dropdown (data-state); the badge
			// keeps the richer display text computed above (BIRD vocabulary, or
			// "disabled" for a peer switched off on purpose).
			var filterState = p.up ? "up" : "down";
			// A target-supplied name belongs in markup only escaped (escAttr) or
			// encoded with encodeURIComponent: hence no data-href on a remote row,
			// and the link below builds a /peer/ path, which no literal /peers route
			// can shadow.
			var rowStart = remote ? '<tr data-name="' + escAttr(String(p.name).toLowerCase()) + '" data-state="' + filterState + '" data-family="' + familyOf(p) + '" data-model="' + model + '">' : '<tr data-name="' + escAttr(String(p.name).toLowerCase()) + '" data-state="' + filterState + '" data-family="' + familyOf(p) + '" data-model="' + model + '" class="row-link" data-href="/peers/' + encodeURIComponent(p.name) + '">';
			// A real link makes the session reachable by keyboard, screen readers,
			// and with JS off; the row-level data-href stays for mouse convenience.
			var nameCell = '<a class="cell-link" href="' + (remote ? "/peer/" : "/peers/") + encodeURIComponent(p.name) + '">' + esc(p.name) + "</a>";
			return (
				rowStart +
				'<td class="mono">' + nameCell + "</td>" +
				'<td class="mono" data-col="table">' + esc(p.defaultTables ? "default" : p.table) + "</td>" +
				'<td><span class="badge ' + badgeClass + '"><span class="dot"></span>' + esc(state) + "</span></td>" +
				'<td class="mono" data-col="since">' + esc(p.since) + "</td>" +
				countCells(p) +
				'<td class="spark-cell" data-col="trend">' + sparkline(hist[p.name], 108, 26) + "</td>" +
				'<td data-col="model">' + managed + "</td>" +
				"</tr>"
			);
		}).join("");
		applyColumnVisibility();
		applySessionFilters();
	}

	var hiddenColumns = {};
	try { hiddenColumns = JSON.parse(localStorage.getItem("birdy-session-columns") || "{}"); } catch (_) { hiddenColumns = {}; }
	function applyColumnVisibility() {
		Object.keys(hiddenColumns).forEach(function (name) {
			document.querySelectorAll('#session-table [data-col="' + name + '"]').forEach(function (cell) {
				cell.hidden = !!hiddenColumns[name];
			});
		});
		document.querySelectorAll("[data-session-column]").forEach(function (box) {
			box.checked = !hiddenColumns[box.getAttribute("data-session-column")];
		});
	}
	document.querySelectorAll("[data-session-column]").forEach(function (box) {
		box.addEventListener("change", function () {
			hiddenColumns[box.getAttribute("data-session-column")] = !box.checked;
			try { localStorage.setItem("birdy-session-columns", JSON.stringify(hiddenColumns)); } catch (_) {}
			applyColumnVisibility();
		});
	});
	applyColumnVisibility();

	var lastEventMarkup;
	function renderEvents(events) {
		var el = document.getElementById("recent-events");
		if (!el) return;
		var markup = (events || []).map(function (e) {
			var who = e.actor ? " by " + e.actor : "";
			return (
				'<tr class="event-row" data-event-id="' + escAttr(e.id) + '">' +
				'<td class="event-time mono">' + esc(eventTime(e.ts)) + "</td>" +
				'<td class="event-kind"><span class="event-new-dot" aria-hidden="true"></span><span class="badge ' + escAttr(e.badgeClass) + '">' + esc(e.badgeLabel) + "</span></td>" +
				'<td class="event-peer mono" title="' + escAttr(e.protocol) + '">' + esc(e.protocol) + "</td>" +
				'<td class="event-message" title="' + escAttr(e.message + who) + '">' + esc(e.message) +
					(e.actor ? ' <span class="text-muted">by ' + esc(e.actor) + "</span>" : "") + "</td>" +
				"</tr>"
			);
		}).join("") || '<tr><td colspan="4" class="text-muted">No events yet.</td></tr>';
		if (markup === lastEventMarkup) return;

		var selection = window.getSelection();
		var touchesFeed = selection && !selection.isCollapsed && selection.getRangeAt(0).intersectsNode(el);
		if (touchesFeed) {
			if (selection.toString()) return;
			// A textless range at the end of the tbody can expand over the replacement rows.
			selection.collapseToEnd();
		}

		el.innerHTML = markup;
		lastEventMarkup = markup;
	}

	var pollInflight = null;
	function poll() {
		// Cancel any still-running poll so a slow earlier response can't resolve
		// after a newer one and repaint the table with stale data.
		if (pollInflight) pollInflight.abort();
		var ctrl = new AbortController();
		pollInflight = ctrl;
		fetch("/api/dashboard", { credentials: "same-origin", signal: ctrl.signal })
			.then(function (r) {
				if (r.status === 401 || r.redirected) { window.location.reload(); return null; }
				return r.json();
			})
			.then(function (data) {
				if (!data) return;
				document.body.setAttribute("data-remote", data.instanceRemote ? "true" : "false");
				renderRows(data.protocols, data.history);
				renderEvents(data.recentEvents);

				// Session stats count BGP only; infrastructure protocols
				// (device/kernel/static/RPKI) are not sessions.
				var bgp = (data.protocols || []).filter(isBGP);
				var sessions = bgp.length;
				renderMatrix(bgp);
				var trend = document.getElementById("import-trend");
				if (trend) trend.innerHTML = sparkline(data.importTrend, 320, 36);
				setText("import-range", seriesRange(data.importTrend));
				var down = document.getElementById("stat-down-figure");
				if (down) down.classList.toggle("has-down", data.sessionDown > 0);
				setText("stat-up", data.sessionUp);
				setText("stat-up-total", sessions);
				setText("stat-down", data.sessionDown);
				setText("stat-routes", comma(data.totalRoutes));
				setText("stat-managed", data.sessionManaged);
				setText("stat-model-total", sessions);
				var modelCount = document.getElementById("model-count");
				if (modelCount) modelCount.hidden = !!data.configUnavailable;
				setText("model-note", data.configUnavailable ? "Peer configuration unavailable" :
					data.sessionUnmanaged ? data.sessionUnmanaged + " unmanaged" : "all live sessions represented");
				setWidth("bar-managed", ratio(data.sessionManaged, sessions));

				var hero = document.getElementById("hero-status");
				if (hero) {
					hero.classList.toggle("ok", !!data.statusOK);
					hero.classList.toggle("bad", !data.statusOK);
				}
				setText("hero-status-text", data.statusText);

				var updated = document.getElementById("updated-at");
				if (updated) {
					updated.setAttribute("data-ts", data.updatedAt);
					updated.setAttribute("title", fmtTime(data.updatedAt));
				}
				if (window.birdyRefreshTimes) window.birdyRefreshTimes();
				if (window.birdyApplyFilter) window.birdyApplyFilter();
			})
			.catch(function (e) {
				if (e && e.name === "AbortError") return; // superseded by a newer poll
				/* transient network hiccup, next poll will retry */
			});
	}
	var search = document.getElementById("session-search");
	if (search) search.addEventListener("input", function () { sessionFilters.search = search.value.trim().toLowerCase(); applySessionFilters(); });
	var sort = document.getElementById("session-sort");
	if (sort) sort.addEventListener("change", function () { sessionFilters.sort = sort.value; if (lastProtocols.length) renderRows(lastProtocols, lastHistory); });

	["session-state-filter", "session-family-filter", "session-model-filter"].forEach(function (id) {
		var select = document.getElementById(id);
		if (!select) return;
		select.addEventListener("change", function () {
			if (id === "session-state-filter") sessionFilters.state = select.value;
			if (id === "session-family-filter") sessionFilters.family = select.value;
			if (id === "session-model-filter") sessionFilters.model = select.value;
			applySessionFilters();
		});
	});

	// Fetch immediately so the JS-built rows (which carry the sort/filter data
	// attributes) replace the server render before the operator can sort or filter;
	// otherwise the first ~5s of interaction acts on rows that have no attributes.
	poll();
	setInterval(poll, POLL_MS);
	if (window.birdyRefreshTimes) window.birdyRefreshTimes();
})();
