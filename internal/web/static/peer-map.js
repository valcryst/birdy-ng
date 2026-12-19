(function () {
	"use strict";

	const map = document.getElementById("peer-map");
	const table = document.getElementById("proto-table-body");
	const initial = JSON.parse(document.getElementById("peer-map-data").textContent);
	const roles = ["eBGP", "iBGP"];
	const families = ["ipv4", "ipv6"];
	const number = new Intl.NumberFormat("en-US");
	const maxLines = 32;
	const bundleLimit = maxLines / (roles.length * families.length);
	const links = new WeakMap();
	const hint = element("div", "map-hint");
	const title = element("div", "");
	const detail = element("small", "");
	hint.setAttribute("role", "tooltip");
	hint.append(title, detail);
	const totals = element("div", "map-totals");
	const note = element("div", "map-note");
	let previous, lastCounts, pinned, traced, rowPointer, tracingRow;
	let bounds, hintWidth, hintHeight;
	let buttons = new Map();

	function element(tag, cls, text) {
		const el = document.createElement(tag);
		el.className = cls;
		if (text != null) el.textContent = text;
		return el;
	}

	function label(p) {
		if (p.sessionRole === "eBGP" && /^\d+$/.test(p.neighborAS)) return "AS" + p.neighborAS;
		return p.name.replace(/^ibgp_/i, "").split("_")[0] || p.name;
	}

	function describe(target, heading, text) {
		target.dataset.heading = heading;
		target.dataset.detail = text;
		target.setAttribute("aria-label", heading + " · " + text);
		if (target === traced) {
			title.textContent = heading;
			detail.textContent = text;
		}
	}

	function describePeer(button, p) {
		const state = !p.up && p.disabled ? "disabled" : p.info || p.state;
		const af = [p.ipv4 && "IPv4", p.ipv6 && "IPv6"].filter(Boolean).join(" + ");
		const counts = !p.up ? "No active channel" : p.hasCounts
			? number.format(p.imported) + " imported · " + number.format(p.exported) + " exported" : "";
		describe(button, p.name + " · " + state, [p.sessionRole, af, counts].filter(Boolean).join(" · "));
	}

	function peerButton(p) {
		const button = element("button", "map-peer");
		button.type = "button";
		button.dataset.peer = p.name;
		links.set(button, []);
		describePeer(button, p);
		button.setAttribute("aria-pressed", "false");
		if (!p.up) button.classList.add(p.disabled ? "is-off" : "is-down");
		if (p.ipv4 && p.ipv6) button.classList.add("dual");
		else if (p.ipv4) button.classList.add("ipv4");
		else if (p.ipv6) button.classList.add("ipv6");
		button.append(element("span", "", label(p)));
		return button;
	}

	function sessionGroup(role, peers) {
		const row = element("div", "map-group");
		row.dataset.role = role;
		const up = peers.filter(p => p.up).length;
		const off = peers.filter(p => !p.up && p.disabled).length;
		const down = peers.length - up - off;
		const summary = element("button", "map-summary");
		summary.type = "button";
		summary.dataset.role = role;
		summary.setAttribute("aria-pressed", String(map.dataset.role === role));
		describe(summary, role + " · " + up + " of " + peers.length + " established", "Filter sessions");
		const head = element("span", "map-head");
		head.append(element("strong", "", role));
		if (down) head.append(element("span", "map-down", down + " down"));
		else if (off) head.append(element("span", "", off + " off"));
		else if (up) head.append(element("span", "map-ok", "All up"));
		const count = element("span", "map-count", up);
		count.append(element("span", "", "/ " + peers.length));
		summary.append(head, count);
		row.append(summary);

		// A dual-stack session gets one cell but contributes a path to both families.
		const parts = [
			peers.filter(p => p.ipv4 && !p.ipv6),
			peers.filter(p => p.ipv6 && !p.ipv4),
			peers.filter(p => p.ipv4 && p.ipv6)
		].filter(part => part.length);
		const withoutFamily = peers.filter(p => !p.ipv4 && !p.ipv6);
		if (parts.length) {
			// A missing channel should not reserve a lane of its own.
			for (const p of withoutFamily) {
				parts.reduce((shortest, part) => part.length < shortest.length ? part : shortest).push(p);
			}
		} else if (withoutFamily.length) {
			parts.push(withoutFamily);
		}
		const grid = element("div", "map-grid");
		const largest = Math.max(1, ...parts.map(part => part.length));
		const rows = Math.ceil(largest / 48);
		const cols = Math.ceil(largest / rows);
		grid.style.setProperty("--columns", cols);
		grid.style.setProperty("--rows", parts.reduce((n, part) => n + Math.ceil(part.length / cols), 0));
		if (peers.length < 10) grid.classList.add("map-labelled");
		for (const part of parts) {
			const lane = element("div", "map-lane");
			for (const p of part) lane.append(buttons.get(p.name));
			grid.append(lane);
		}
		// Keep the next group one Tab away even on a full route server.
		grid.querySelectorAll(".map-peer").forEach((button, i) => { button.tabIndex = i ? -1 : 0; });
		row.append(grid);
		return row;
	}

	function svgNode(name, attrs) {
		const el = document.createElementNS("http://www.w3.org/2000/svg", name);
		for (const [key, value] of Object.entries(attrs)) el.setAttribute(key, value);
		return el;
	}

	function streams(groups) {
		const chart = element("div", "map-streams");
		const svg = svgNode("svg", {viewBox: "0 0 500 160", preserveAspectRatio: "none"});
		chart.append(svg);
		const defs = svgNode("defs", {});
		for (const af of families) {
			const fade = svgNode("linearGradient", {id: "map-fade-" + af, class: af, gradientUnits: "userSpaceOnUse", x2: 500});
			for (const [offset, opacity] of [[0, 0.6], [0.56, 0.83], [1, 1]]) {
				fade.append(svgNode("stop", {offset, "stop-opacity": opacity}));
			}
			defs.append(fade);
		}
		svg.append(defs);

		function port(af, center, height, side) {
			const bar = element("span", "map-port " + af);
			bar.style[side] = "0";
			bar.style.top = center - height / 2 + "px";
			bar.style.height = height + "px";
			chart.append(bar);
		}

		for (const [i, group] of groups.entries()) {
			const cy = 40 + 80 * i;
			port(families[i], cy, 42, "right");
			for (const [a, af] of families.entries()) {
				const start = cy + (a ? 11 : -11);
				const end = 40 + 80 * a + (i ? 11 : -11);
				port(af, start, 20, "left");
				const active = group.filter(p => p.up && p[af]);
				if (!active.length) continue;
				const count = Math.min(active.length, bundleLimit);
				const id = "map-" + i + "-" + a;
				const bundle = svgNode("g", {
					class: "map-bundle " + af, stroke: "url(#map-fade-" + af + ")", role: "button", tabindex: 0, "aria-pressed": false, "data-bundle": id, "data-role": roles[i], "data-family": af
				});
				describe(bundle, roles[i] + " · " + (a ? "IPv6" : "IPv4") + " · " + active.length + " established",
					"Show these established sessions");
				const lines = svgNode("g", {id});
				for (let k = 0; k < count; k++) {
					// Leave room for the stroke at both ends of each 20px port.
					const t = count === 1 ? 0.5 : k / (count - 1);
					const y = start + (t - 0.5) * 17;
					const to = end + (t - 0.5) * 17;
					const bend = i === a ? (i ? 1 : -1) * (-8 + 20 * t) : 0;
					const d = `M0 ${y} C${150 + 120 * t} ${y + bend} ${220 + 100 * t} ${to + bend + 0.1} 500 ${to}`;
					lines.append(svgNode("path", {d}));
				}
				// Reuse the curves for hit testing without widening the visible strokes.
				const hit = svgNode("use", {
					href: "#" + id, class: "map-hit", "stroke-width": count === 1 ? 21 : 17 / (count - 1) + 2
				});
				const guide = svgNode("path", {class: "map-guide", d: `M0 ${start} C200 ${start} 300 ${end} 500 ${end}`});
				bundle.append(lines, guide, hit);
				svg.append(bundle);
				const members = active.map(p => buttons.get(p.name));
				links.set(bundle, members);
				// Dense bundles share strokes, so even peers beyond the cap can be traced.
				members.forEach((button, k) => links.get(button).push(lines.children[k % count]));
			}
		}
		return chart;
	}

	function routeCount(af, rib) {
		const row = element("button", "map-routes " + af);
		row.type = "button";
		row.dataset.family = af;
		row.setAttribute("aria-pressed", String(map.dataset.family === af));
		const head = element("span", "map-head");
		head.append(element("strong", "", af === "ipv4" ? "IPv4" : "IPv6"), " routes");
		const delta = rib && (af === "ipv4" ? rib.delta4 : rib.delta6);
		if (delta != null) {
			head.append(element("span", "map-delta", (delta > 0 ? "+" : "") + number.format(delta) + " / 6h"));
		}
		const count = rib ? number.format(rib[af]) : "N/A";
		const family = af === "ipv4" ? "IPv4" : "IPv6";
		describe(row, family + (rib ? " · " + count + " routes in RIB" : " · No RIB count available"),
			delta == null ? "Filter sessions" : "Change over 6h · " + (delta > 0 ? "+" : "") + number.format(delta));
		row.append(head, element("span", "map-count", count));
		return row;
	}

	function place(x, y) {
		const left = Math.min(x - bounds.left + 15, bounds.width - hintWidth);
		const top = y + hintHeight + 26 > innerHeight ? y - hintHeight - 12 : y + 18;
		hint.style.left = Math.max(0, left) + "px";
		hint.style.top = top - bounds.top + "px";
	}

	function mark(target, on) {
		if (!links.has(target)) return;
		target.classList.toggle("traced", on);
		for (const link of links.get(target)) link.classList.toggle("traced", on);
	}

	function trace(target, event) {
		if (target !== traced) {
			if (traced) mark(traced, false);
			traced = target;
			if (target) mark(target, true);
		}
		hint.hidden = !target || tracingRow;
		if (hint.hidden) return;
		title.textContent = target.dataset.heading;
		detail.textContent = target.dataset.detail;
		bounds = map.getBoundingClientRect();
		hintWidth = hint.offsetWidth;
		hintHeight = hint.offsetHeight;
		if (event && event.type.startsWith("pointer")) {
			place(event.clientX, event.clientY);
		} else {
			const box = target.getBoundingClientRect();
			place(box.left + box.width / 2, box.bottom);
		}
	}

	function replacement(target) {
		if (!target) return null;
		if (target.matches(".map-summary")) return map.querySelector('.map-summary[data-role="' + target.dataset.role + '"]');
		if (target.matches(".map-routes")) return totals.querySelector('[data-family="' + target.dataset.family + '"]');
		if (target.dataset.bundle) return map.querySelector('[data-bundle="' + target.dataset.bundle + '"]');
		return buttons.get(target.dataset.peer);
	}

	function draw(peers) {
		const focused = map.contains(document.activeElement) ? document.activeElement : null;
		const board = element("div", "map-board");
		const groups = roles.map(role => peers.filter(p => p.sessionRole === role));
		const classified = groups.flat();
		if (classified.length < 20) board.classList.add("map-small");
		buttons = new Map(classified.map(p => [p.name, peerButton(p)]));
		const left = element("div", "map-sessions");
		groups.forEach((group, i) => left.append(sessionGroup(roles[i], group)));
		board.append(left, streams(groups), totals);
		map.replaceChildren(board, hint);
		map.append(note);
		pinned = replacement(pinned);
		pinned?.setAttribute("aria-pressed", "true");
		const focus = replacement(focused);
		focus?.focus({preventScroll: true});
		if (!refreshRowTrace()) trace(focus || pinned);
	}

	function update(sessions, rib, totalRoutes) {
		const peers = sessions || [];
		const counts = JSON.stringify([rib, totalRoutes]);
		if (counts !== lastCounts) {
			const focused = totals.contains(document.activeElement) ? document.activeElement : null;
			const hovered = totals.contains(traced) ? traced : null;
			totals.replaceChildren(...families.map(af => routeCount(af, rib)));
			replacement(focused)?.focus({preventScroll: true});
			if (hovered) trace(replacement(hovered));
			note.hidden = !(rib ? rib.other : totalRoutes);
			if (!note.hidden) note.textContent = rib
				? number.format(rib.other) + " routes in other or unclassified tables"
				: number.format(totalRoutes) + " routes in RIB";
			lastCounts = counts;
		}
		const topology = ["name", "sessionRole", "neighborAS", "up", "disabled", "ipv4", "ipv6"];
		if (!previous || previous.length !== peers.length || peers.some((p, i) => topology.some(key => previous[i][key] !== p[key]))) {
			draw(peers);
		} else {
			peers.forEach((p, i) => {
				const old = previous[i];
				if (p.imported === old.imported && p.exported === old.exported && p.hasCounts === old.hasCounts &&
					p.info === old.info && p.state === old.state) return;
				const button = buttons.get(p.name);
				if (button) describePeer(button, p);
			});
		}
		previous = peers;
	}

	function filter(key, value) {
		if (value) map.dataset[key] = value;
		else delete map.dataset[key];
		for (const control of map.querySelectorAll(".map-summary, .map-routes")) {
			if (control.dataset[key]) control.setAttribute("aria-pressed", String(control.dataset[key] === value));
		}
	}

	function pin(target) {
		pinned?.setAttribute("aria-pressed", "false");
		pinned = pinned === target ? null : target;
		pinned?.setAttribute("aria-pressed", "true");
		trace(pinned);
	}

	const controls = ".map-peer, .map-bundle, .map-summary, .map-routes";
	function choose(target) {
		if (target?.matches(".map-summary, .map-routes")) {
			pin(null);
			const key = target.matches(".map-summary") ? "role" : "family";
			const value = target.dataset[key];
			filter(key, map.dataset[key] === value ? null : value);
			return;
		}
		filter("role", null);
		filter("family", null);
		pin(target);
	}

	map.addEventListener("click", event => {
		const target = event.target.closest(controls);
		if (target) choose(target);
	});
	map.addEventListener("keydown", event => {
		if (event.key === "Escape") choose(null);
		if (event.target.matches(".map-peer") && event.key.startsWith("Arrow")) {
			event.preventDefault();
			const grid = event.target.closest(".map-grid");
			const cells = Array.from(grid.querySelectorAll(".map-peer"));
			const cols = Number(grid.style.getPropertyValue("--columns"));
			const step = {ArrowLeft: -1, ArrowRight: 1, ArrowUp: -cols, ArrowDown: cols};
			cells[cells.indexOf(event.target) + step[event.key]]?.focus();
		}
		if ((event.key === "Enter" || event.key === " ") && event.target.matches(".map-bundle")) {
			event.preventDefault();
			choose(event.target);
		}
	});
	function highlight(event) {
		const target = event.target.closest(controls);
		if (event.type === "focusin" && target?.matches(".map-peer") && target.tabIndex === -1) {
			target.closest(".map-grid").querySelector('[tabindex="0"]').tabIndex = -1;
			target.tabIndex = 0;
		}
		if (target && target !== traced) trace(target, event);
	}
	function unhighlight(event) {
		const target = event.target.closest(controls);
		if (target && !target.contains(event.relatedTarget)) trace(pinned);
	}
	map.addEventListener("pointerover", highlight);
	map.addEventListener("pointermove", event => {
		if (traced && traced.contains(event.target)) place(event.clientX, event.clientY);
	});
	map.addEventListener("focusin", highlight);
	map.addEventListener("pointerout", unhighlight);
	map.addEventListener("focusout", unhighlight);

	function tableRow(node) {
		const row = node?.closest("tr[data-peer]");
		return table.contains(row) ? row : null;
	}

	function refreshRowTrace(focused = document.activeElement) {
		// Polling may replace a row without moving the pointer.
		const hovered = rowPointer && tableRow(document.elementFromPoint(...rowPointer));
		const row = hovered || tableRow(focused?.matches(":focus-visible") ? focused : null);
		const target = row && !row.hidden && row.style.display !== "none" && buttons.get(row.dataset.peer);
		if (target) {
			tracingRow = true;
			trace(target);
		} else if (tracingRow) {
			tracingRow = false;
			trace(pinned);
		}
		return !!target;
	}

	table.addEventListener("pointermove", event => {
		if (event.pointerType !== "touch") rowPointer = [event.clientX, event.clientY];
	});
	table.addEventListener("pointerover", event => {
		if (event.pointerType === "touch") return;
		rowPointer = [event.clientX, event.clientY];
		if (tableRow(event.target) !== tableRow(event.relatedTarget)) refreshRowTrace();
	});
	table.addEventListener("pointerleave", () => {
		rowPointer = null;
		refreshRowTrace();
	});
	table.addEventListener("focusin", () => refreshRowTrace());
	table.addEventListener("focusout", event => refreshRowTrace(event.relatedTarget));
	window.birdyRefreshPeerTrace = refreshRowTrace;
	window.birdyPeerMap = update;
	update(initial.sessions, initial.rib, initial.totalRoutes);
})();
