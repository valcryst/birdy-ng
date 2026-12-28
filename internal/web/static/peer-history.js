(function () {
	var REFRESH_MS = 60000;
	var SVG = "http://www.w3.org/2000/svg";
	var MINUTE = 60000, HOUR = 60 * MINUTE, DAY = 24 * HOUR;
	var PREFS = "birdy.peer-history";

	// ---------- live state ----------

	var lastRefresh = Date.now();

	// The server renders every state of these blocks, so take its markup instead of
	// building the same tables here a second time.
	function refreshPage() {
		return fetch(location.href, { credentials: "same-origin", headers: { "X-Birdy-Refresh": "1" } })
			.then(function (r) { return r.ok ? r.text() : Promise.reject(new Error("HTTP " + r.status)); })
			.then(function (html) {
				var next = new DOMParser().parseFromString(html, "text/html");
				var regions = document.querySelectorAll("[data-live]");
				// Logged out, or BIRD no longer runs this peer: a different page.
				if (next.querySelectorAll("[data-live]").length !== regions.length) {
					location.reload();
					return;
				}
				regions.forEach(function (region) {
					var fresh = next.querySelector('[data-live="' + region.getAttribute("data-live") + '"]');
					// Untouched when equal, so a text selection survives.
					if (fresh && fresh.innerHTML !== region.innerHTML) region.replaceChildren.apply(region, fresh.childNodes);
				});
			})
			.catch(function () { /* the next round tries again */ });
	}

	function refresh() {
		if (document.hidden) return;
		lastRefresh = Date.now();
		refreshPage();
		if (card) load();
	}

	setInterval(refresh, REFRESH_MS);
	document.addEventListener("visibilitychange", function () {
		if (!document.hidden && Date.now() - lastRefresh >= REFRESH_MS) refresh();
	});

	// ---------- history card ----------

	var card = document.getElementById("peer-history");
	if (!card) return;

	var COUNTERS = [
		{ key: "imported", label: "Imported" },
		{ key: "filtered", label: "Filtered" },
		{ key: "exported", label: "Exported" },
		{ key: "preferred", label: "Preferred" }
	];
	var FAMILIES = { ipv4: "IPv4", ipv6: "IPv6" };

	var peer = card.getAttribute("data-peer");
	var body = card.querySelector("[data-history-body]");
	var controls = card.querySelector("[data-history-controls]");
	var prefs = { counters: "basic", family: "both", display: "graph", range: "6h" };
	var hidden = {};
	var data = null;
	var chart = null;
	var tip = null;
	var request = 0;
	var hoverAt = null;

	try { Object.assign(prefs, JSON.parse(localStorage.getItem(PREFS))); } catch (_) { /* storage blocked or damaged */ }
	controls.hidden = false;

	function el(tag, className, text) {
		var node = document.createElement(tag);
		if (className) node.className = className;
		if (text !== undefined) node.textContent = text;
		return node;
	}

	function svgEl(tag, attrs, text) {
		var node = document.createElementNS(SVG, tag);
		Object.keys(attrs).forEach(function (k) { node.setAttribute(k, attrs[k]); });
		if (text !== undefined) node.textContent = text;
		return node;
	}

	function fmtCount(n) { return String(n).replace(/\B(?=(\d{3})+(?!\d))/g, ","); }
	function fmtTime(ms) { return new Date(ms).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" }); }
	function fmtDay(ms) { return new Date(ms).toLocaleDateString([], { month: "short", day: "numeric" }); }
	function fmtWhen(ms) {
		return new Date(ms).toDateString() === new Date().toDateString() ? fmtTime(ms) : fmtDay(ms) + " " + fmtTime(ms);
	}
	function familyName(f) { return FAMILIES[f] || f; }

	function counters() {
		return COUNTERS.filter(function (c) { return prefs.counters === "all" || c.key === "imported" || c.key === "exported"; });
	}

	// The choice is remembered across peers, and the next one may lack that family.
	function shownSeries() {
		var only = data.series.filter(function (s) { return s.family === prefs.family; });
		return only.length ? only : data.series;
	}

	// BIRD counts filtered routes only with "import keep filtered"; without it the
	// metric would stay empty forever.
	function reports(s, counter) {
		return counter.key !== "filtered" || !!s.now && s.now.filtered !== null || s.points.some(function (p) { return p.filtered; });
	}

	function key(line) {
		var node = el("span", "history-key" + (line.dashed ? " is-dashed" : ""));
		node.style.setProperty("--chart", line.color);
		return node;
	}

	function colorOf(counter) { return "var(--chart-" + counter.key + ")"; }

	// Every counter of every family is one line: colour names the counter, the dash
	// the family, so eight lines need only four colours.
	function buildLines() {
		var lines = [], series = shownSeries();
		counters().forEach(function (counter) {
			series.forEach(function (s) {
				if (!reports(s, counter)) return;
				var line = { id: counter.key + "/" + s.family, counter: counter, series: s, color: colorOf(counter), dashed: s.family !== "ipv4" && series.length > 1, lo: Infinity, hi: -Infinity };
				s.points.forEach(function (p) {
					var v = p[counter.key];
					if (v) { line.lo = Math.min(line.lo, v[0]); line.hi = Math.max(line.hi, v[1]); }
				});
				lines.push(line);
			});
		});
		return lines;
	}

	function shownLines() { return chart.lines.filter(function (l) { return !hidden[l.id]; }); }

	// ---------- scales ----------

	function niceStep(raw) {
		var pow = Math.pow(10, Math.floor(Math.log10(raw)));
		var unit = [1, 2, 5, 10].find(function (m) { return m * pow >= raw; });
		return Math.max(1, unit * pow);
	}

	// A line zoomed onto its own noise makes three routes out of a million look like
	// an outage, so the scale never covers less than a fiftieth of the value.
	function valueScale(lo, hi) {
		if (lo <= hi / 2 || hi <= 20) lo = 0;
		var least = Math.max(4, hi / 50);
		if (hi - lo < least) {
			var mid = (hi + lo) / 2;
			lo = Math.max(0, mid - least / 2);
			hi = lo + least;
		}
		var step = niceStep((hi - lo) / 4);
		var ticks = [];
		for (var v = Math.floor(lo / step) * step; ; v += step) {
			ticks.push(v);
			if (v >= hi) break;
		}
		return ticks;
	}

	var TIME_STEPS = [5 * MINUTE, 10 * MINUTE, 15 * MINUTE, 30 * MINUTE, HOUR, 2 * HOUR, 3 * HOUR, 6 * HOUR, 12 * HOUR, DAY];

	function timeTicks(from, to, width) {
		var fits = Math.max(1, Math.floor(width / 80));
		var step = TIME_STEPS.find(function (s) { return (to - from) / s <= fits; }) || DAY;
		// Counting local minutes from local midnight lands on round hours in every
		// zone, also across a clock change.
		var at = new Date(from);
		at.setHours(0, 0, 0, 0);
		var ticks = [];
		for (; at.getTime() <= to; at.setMinutes(at.getMinutes() + step / MINUTE)) {
			if (at.getTime() >= from) ticks.push({ t: at.getTime(), day: at.getHours() === 0 && at.getMinutes() === 0 });
		}
		return ticks;
	}

	// ---------- graph ----------

	// A line through every lowest and highest reading turns ordinary churn into a
	// solid block on long ranges. Only a spread far beyond the usual one goes into
	// the line, the rest is a pale band behind it.
	function usualSpread(points, counter) {
		var spreads = points.filter(function (p) { return p[counter]; }).map(function (p) { return p[counter][1] - p[counter][0]; });
		spreads.sort(function (a, b) { return a - b; });
		return spreads[Math.floor(spreads.length / 2)] || 0;
	}

	function runsOf(points, counter, x, y) {
		var runs = [], run = null, usual = usualSpread(points, counter);
		points.forEach(function (p) {
			var v = p[counter];
			if (!v) { run = null; return; }
			if (!run || p.gap) runs.push(run = { line: [], low: [], high: [] });
			var at = x(p.t).toFixed(1) + ",";
			(v[1] - v[0] > 3 * usual ? v : [v[2]]).forEach(function (n) { run.line.push(at + y(n).toFixed(1)); });
			run.low.unshift(at + y(v[0]).toFixed(1));
			run.high.push(at + y(v[1]).toFixed(1));
		});
		return runs;
	}

	function draw() {
		var svg = chart.svg, width = svg.clientWidth, height = 280;
		if (!width) return;
		var lines = shownLines();
		var lo = Math.min.apply(null, lines.map(function (l) { return l.lo; }));
		var hi = Math.max.apply(null, lines.map(function (l) { return l.hi; }));
		var empty = !lines.length || hi < lo;
		var ticks = empty ? [0] : valueScale(lo, hi);
		var min = ticks[0], max = empty ? 1 : ticks[ticks.length - 1];
		var left = Math.max(44, 12 + 6.6 * fmtCount(max).length), right = 8, top = 24, bottom = 24;
		var x = function (t) { return left + (t - data.from) / (data.to - data.from) * (width - left - right); };
		var y = function (v) { return height - bottom - (v - min) / (max - min) * (height - top - bottom); };

		svg.setAttribute("viewBox", "0 0 " + width + " " + height);
		svg.style.height = height + "px";
		var nodes = [svgEl("text", { x: left - 8, y: 11, "text-anchor": "end" }, "routes")];
		ticks.forEach(function (v) {
			nodes.push(svgEl("line", { "class": v === min ? "history-base" : "history-grid", x1: left, x2: width - right, y1: y(v), y2: y(v) }));
			if (!empty) nodes.push(svgEl("text", { x: left - 8, y: y(v) + 4, "text-anchor": "end" }, fmtCount(v)));
		});
		timeTicks(data.from, data.to, width - left - right).forEach(function (tick) {
			nodes.push(svgEl("line", { "class": "history-grid", x1: x(tick.t), x2: x(tick.t), y1: top, y2: height - bottom }));
			var at = Math.max(left + 14, Math.min(x(tick.t), width - 20));
			nodes.push(svgEl("text", { "class": tick.day ? "is-day" : "", x: at, y: height - 6, "text-anchor": "middle" }, tick.day ? fmtDay(tick.t) : fmtTime(tick.t)));
		});
		if (empty) {
			nodes.push(svgEl("text", { x: (left + width) / 2, y: (height - bottom + top) / 2, "text-anchor": "middle" }, "No data in this time range"));
		}
		lines.forEach(function (line) {
			var group = svgEl("g", { "class": line.dashed ? "is-dashed" : "", style: "--chart:" + line.color });
			runsOf(line.series.points, line.counter.key, x, y).forEach(function (run) {
				if (run.high.length === 1) {
					var at = run.high[0].split(",");
					group.append(svgEl("circle", { "class": "history-single", cx: at[0], cy: at[1], r: 3 }));
					return;
				}
				var first = run.line[0].split(",")[0], last = run.line[run.line.length - 1].split(",")[0];
				// More than two fills on top of each other turn into mud.
				if (lines.length <= 2) group.append(svgEl("path", { "class": "history-area", d: "M" + first + "," + y(min) + "L" + run.line.join("L") + "L" + last + "," + y(min) + "Z" }));
				group.append(
					svgEl("path", { "class": "history-band", d: "M" + run.high.concat(run.low).join("L") + "Z" }),
					svgEl("path", { "class": "history-line", d: "M" + run.line.join("L") }));
			});
			nodes.push(group);
		});
		chart.marker = svgEl("g", {});
		nodes.push(chart.marker);
		svg.replaceChildren.apply(svg, nodes);
		chart.scale = { x: x, y: y, left: left, right: width - right, top: top, bottom: height - bottom };
	}

	// As in Grafana: a click shows one line alone, the next click all of them again,
	// and with Ctrl or Shift it adds or removes one. Alone, a small counter gets a
	// scale of its own instead of lying flat below a full table.
	function pick(line, toggle) {
		var shown = shownLines();
		var alone = shown.length === 1 && shown[0] === line;
		if (toggle && !alone) hidden[line.id] = !hidden[line.id];
		else chart.lines.forEach(function (l) { hidden[l.id] = !alone && l !== line; });
		unhover();
		draw();
		paintLegend();
	}

	function paintLegend() {
		chart.lines.forEach(function (l) {
			l.row.classList.toggle("is-off", !!hidden[l.id]);
			l.button.setAttribute("aria-pressed", String(!hidden[l.id]));
		});
	}

	function legend() {
		var table = el("table", "history-legend");
		var head = el("tr"), thead = el("thead"), tbody = el("tbody");
		["", "Now", "Min", "Max"].forEach(function (h) { head.append(el("th", "", h)); });
		thead.append(head);
		chart.lines.forEach(function (line) {
			var name = el("td"), none = line.hi < line.lo;
			line.row = el("tr");
			line.button = el("button", "history-series");
			line.button.type = "button";
			line.button.title = "Click: only this line, again: all lines. Ctrl or Shift: show or hide it.";
			line.button.append(key(line), line.counter.label, el("small", "", familyName(line.series.family)));
			line.button.addEventListener("click", function (e) { pick(line, e.ctrlKey || e.metaKey || e.shiftKey); });
			name.append(line.button);
			line.row.append(name, nowCell(line.series, line.counter.key), el("td", "", none ? "–" : fmtCount(line.lo)), el("td", "", none ? "–" : fmtCount(line.hi)));
			tbody.append(line.row);
		});
		table.append(thead, tbody);
		return table;
	}

	function nowCell(s, counter) {
		var v = s.now ? s.now[counter] : null;
		var cell = el("td", "", v === null || v === undefined ? "–" : fmtCount(v));
		if (!s.now) cell.title = "Session is down";
		return cell;
	}

	function renderGraph() {
		var svg = svgEl("svg", { "class": "history-plot", role: "img", tabindex: "0", "aria-label": "Routes over time. Arrow keys move through the readings." });
		chart = { lines: buildLines(), svg: svg };
		// Lines hidden in the other counter view must not leave this one empty.
		if (!shownLines().length) hidden = {};
		var panel = el("div", "history-panel");
		panel.append(svg, legend());
		body.append(panel);
		svg.addEventListener("pointermove", function (e) { hover(timeAt(e.clientX), e); });
		svg.addEventListener("pointerdown", function (e) { hover(timeAt(e.clientX), e); });
		svg.addEventListener("pointerleave", unhover);
		svg.addEventListener("blur", unhover);
		svg.addEventListener("keydown", moveByKey);
		paintLegend();
		draw();
	}

	// ---------- hover ----------

	function timeAt(clientX) {
		var s = chart.scale, px = clientX - chart.svg.getBoundingClientRect().left;
		var share = Math.max(0, Math.min(1, (px - s.left) / (s.right - s.left)));
		return data.from + share * (data.to - data.from);
	}

	// How far a point speaks for the time around it.
	function reach() {
		return Math.max(data.intervalS * 1000, (data.to - data.from) / 360) * 1.5;
	}

	function nearest(points, t) {
		var best = null;
		points.forEach(function (p) { if (!best || Math.abs(p.t - t) < Math.abs(best.t - t)) best = p; });
		if (!best || Math.abs(best.t - t) > gapReach(points, best, t)) return null;
		return best;
	}

	// Between two connected points the line is drawn, so the closer one answers
	// however far away it is. Across a gap only its own surroundings count.
	function gapReach(points, best, t) {
		var i = points.indexOf(best);
		var next = points[i + 1];
		if (t < best.t) return i > 0 && !best.gap ? Infinity : reach();
		return next && !next.gap ? Infinity : reach();
	}

	function hover(t, e) {
		if (!chart.scale) return;
		var lines = shownLines();
		var hits = lines.map(function (l) { return nearest(l.series.points, t); });
		var snapped = hits.filter(Boolean)[0];
		if (snapped) t = snapped.t;
		hoverAt = t;

		var s = chart.scale;
		var nodes = [svgEl("line", { "class": "history-guide", x1: s.x(t), x2: s.x(t), y1: s.top, y2: s.bottom })];
		hits.forEach(function (p, i) {
			var v = p && p[lines[i].counter.key];
			if (v) nodes.push(svgEl("circle", { "class": "history-dot", style: "--chart:" + lines[i].color, cx: s.x(p.t), cy: s.y(v[2]), r: 4 }));
		});
		chart.marker.replaceChildren.apply(chart.marker, nodes);

		if (!tip) {
			tip = el("div", "history-tip");
			document.body.append(tip);
		}
		tip.replaceChildren(snapped ? tipTable(t, lines, hits) : el("span", "history-tip-when", fmtWhen(t) + ", no data"));
		tip.hidden = false;

		var box = chart.svg.getBoundingClientRect();
		var px = box.left + s.x(t), py = e && e.clientY ? e.clientY : box.top + box.height / 2;
		var left = px + 12 + tip.offsetWidth > document.documentElement.clientWidth - 8 ? px - 12 - tip.offsetWidth : px + 12;
		var top = Math.max(8, Math.min(py - tip.offsetHeight / 2, window.innerHeight - tip.offsetHeight - 8));
		tip.style.transform = "translate(" + Math.round(Math.max(8, left)) + "px," + Math.round(top) + "px)";
	}

	function fmtReading(v) {
		if (!v) return "–";
		// Below a percent the range is churn and only makes the tooltip wide.
		return v[1] - v[0] > v[1] / 100 ? fmtCount(v[0]) + "–" + fmtCount(v[1]) : fmtCount(v[2]);
	}

	function tipTable(t, lines, hits) {
		var table = el("table", "history-tip-rows"), thead = el("thead"), tbody = el("tbody"), head = el("tr");
		var families = data.series.filter(function (s) { return lines.some(function (l) { return l.series === s; }); });
		head.append(el("th", "", fmtWhen(t)));
		families.forEach(function (s) { head.append(el("th", "", familyName(s.family))); });
		thead.append(head);
		counters().forEach(function (counter) {
			var cells = families.map(function (s) {
				var i = lines.findIndex(function (l) { return l.series === s && l.counter === counter; });
				return i < 0 || !hits[i] ? null : hits[i][counter.key];
			});
			if (!cells.some(Boolean)) return;
			var row = el("tr"), name = el("td");
			name.append(key({ color: colorOf(counter) }), counter.label);
			row.append(name);
			cells.forEach(function (v) { row.append(el("td", "", fmtReading(v))); });
			tbody.append(row);
		});
		table.append(thead, tbody);
		return table;
	}

	function unhover() {
		hoverAt = null;
		if (tip) tip.hidden = true;
		if (chart && chart.marker) chart.marker.replaceChildren();
	}

	function moveByKey(e) {
		var dir = { ArrowLeft: -1, ArrowRight: 1 }[e.key];
		if (e.key === "Escape") return unhover();
		if (!dir) return;
		var first = shownLines().filter(function (l) { return l.series.points.length; })[0];
		if (!first) return;
		e.preventDefault();
		var points = first.series.points, i = points.length - 1;
		if (hoverAt !== null) i = points.indexOf(nearest(points, hoverAt) || points[i]) + dir;
		hover(points[Math.max(0, Math.min(i, points.length - 1))].t);
	}

	// ---------- bars ----------

	function renderBars() {
		var canvas = el("div", "history-canvas");
		body.append(canvas);
		var top = 1;
		shownSeries().forEach(function (s) {
			counters().forEach(function (c) { if (s.now) top = Math.max(top, s.now[c.key] || 0); });
		});
		shownSeries().forEach(function (s) {
			var group = el("div", "history-bars");
			group.append(el("h3", "", familyName(s.family)));
			canvas.append(group);
			if (!s.now) {
				group.append(el("span", "history-bars-name", "Session is down"));
				return;
			}
			counters().forEach(function (c) {
				if (!reports(s, c)) return;
				var v = s.now[c.key], track = el("div", "history-bars-track");
				if (v) {
					var fill = el("div", "history-bars-fill");
					fill.style.setProperty("--chart", colorOf(c));
					fill.style.width = v / top * 100 + "%";
					track.append(fill);
				}
				var value = el("span", "history-bars-value", v === null ? "–" : fmtCount(v));
				group.append(el("span", "history-bars-name", c.label), track, value);
			});
		});
	}

	// ---------- state ----------

	function paintControls() {
		controls.querySelector("[data-history-families]").hidden = !data || data.series.length < 2;
		controls.querySelectorAll("[data-history-set]").forEach(function (b) {
			var name = b.getAttribute("data-history-set"), on = prefs[name] === b.getAttribute("data-value");
			b.classList.toggle("active", on);
			b.setAttribute("aria-pressed", String(on));
			if (name !== "range") return;
			b.disabled = prefs.display === "bars";
			// Beyond the retention there is never anything to see.
			b.hidden = !on && !!data && data.retainS > 0 && Number(b.getAttribute("data-seconds")) > data.retainS;
		});
	}

	function render() {
		paintControls();
		unhover();
		chart = null;
		body.replaceChildren();
		if (data.err) return body.append(el("p", "error-text", data.err));
		if (!data.series.length) {
			return body.append(el("p", "text-muted", data.intervalS ? "Nothing recorded yet." : "Route history is off. Switch it on in Settings, Monitoring."));
		}
		if (prefs.display === "bars") return renderBars();
		if (!data.intervalS) body.append(el("p", "hint", "Recording is off, no new readings are added. Switch it on in Settings, Monitoring."));
		renderGraph();
	}

	function load() {
		var mine = ++request;
		return fetch("/api/peers/" + encodeURIComponent(peer) + "/history?range=" + encodeURIComponent(prefs.range), { credentials: "same-origin" })
			.then(function (r) { return r.ok ? r.json() : Promise.reject(new Error("HTTP " + r.status)); })
			.then(function (next) {
				if (mine !== request) return; // a newer range was picked meanwhile
				data = next;
				body.classList.remove("is-stale");
				render();
			})
			.catch(function () {
				if (mine !== request) return;
				body.classList.add("is-stale");
				if (!data) body.replaceChildren(el("p", "text-muted", "Could not load the route history. Trying again in a minute."));
			});
	}

	controls.addEventListener("click", function (e) {
		var b = e.target.closest("[data-history-set]");
		if (!b) return;
		var name = b.getAttribute("data-history-set");
		prefs[name] = b.getAttribute("data-value");
		try { localStorage.setItem(PREFS, JSON.stringify(prefs)); } catch (_) { /* only lost on reload */ }
		paintControls();
		if (name === "range") {
			body.classList.add("is-stale");
			load();
		} else if (data) {
			render();
		}
	});

	// Also fires when the tab panel around the card is opened.
	new ResizeObserver(function () { if (chart) draw(); }).observe(body);

	paintControls();
	load();
})();
