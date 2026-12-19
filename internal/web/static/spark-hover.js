// Look up the chart under the pointer on each update because a poll can replace its SVG.
(function () {
	var SVG = "http://www.w3.org/2000/svg";
	var MINUTE = 60000, HOUR = 60 * MINUTE, DAY = 24 * HOUR;
	var pointer = null;
	var active = null;
	var activePoint = null;
	var marked = [];
	var frame = 0;
	var tip = null;
	var parsed = new WeakMap();

	function el(tag, className, text) {
		var node = document.createElement(tag);
		node.className = className;
		if (text !== undefined) node.textContent = text;
		return node;
	}

	function fmtCount(n) {
		return String(n).replace(/\B(?=(\d{3})+(?!\d))/g, ",");
	}

	function fmtTime(ms) {
		return new Date(ms).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
	}

	function fmtDay(ms) {
		return new Date(ms).toLocaleDateString([], { month: "short", day: "numeric" });
	}

	function fmtWhen(ms) {
		var today = new Date(ms).toDateString() === new Date().toDateString();
		return today ? fmtTime(ms) : fmtDay(ms) + " " + fmtTime(ms);
	}

	// Mirrors the scales in sparkline.go and dashboard.js, or the marker would sit
	// beside the line it names.
	function chart(svg) {
		var c = parsed.get(svg);
		if (c) return c;
		var points;
		try { points = JSON.parse(svg.getAttribute("data-spark")) || []; } catch (_) { points = []; }
		if (points.length < 2) return null;
		var w = Number(svg.getAttribute("data-spark-w"));
		var h = Number(svg.getAttribute("data-spark-h"));
		var pad = Number(svg.getAttribute("data-spark-pad"));
		var lo = points[0].v, hi = points[0].v;
		points.forEach(function (p) { lo = Math.min(lo, p.v); hi = Math.max(hi, p.v); });
		var from = points[0].t, to = points[points.length - 1].t;
		c = {
			points: points, from: from, to: to, height: h,
			x: function (t) { return pad + (t - from) / Math.max(1, to - from) * (w - 2 * pad); },
			y: function (v) { return hi === lo ? h / 2 : h - pad - (v - lo) / (hi - lo) * (h - 2 * pad); },
			fraction: function (t) { return c.x(t) / w; },
			time: function (f) { return from + (f * w - pad) / (w - 2 * pad) * (to - from); }
		};
		parsed.set(svg, c);
		return c;
	}

	function nearest(points, t) {
		return points.reduce(function (best, p) {
			return Math.abs(p.t - t) < Math.abs(best.t - t) ? p : best;
		});
	}

	function mark(svg, c, p) {
		var g = svg.querySelector(".spark-marker");
		if (!g) {
			g = document.createElementNS(SVG, "g");
			g.setAttribute("class", "spark-marker");
			["spark-guide", "spark-dot"].forEach(function (name) {
				var path = document.createElementNS(SVG, "path");
				path.setAttribute("class", name);
				g.appendChild(path);
			});
			svg.appendChild(g);
		}
		var x = c.x(p.t);
		g.firstChild.setAttribute("d", "M" + x + ",0V" + c.height);
		// The SVG is stretched to its cell. A cap on a near-zero line keeps its shape
		// where a circle would turn into an ellipse.
		g.lastChild.setAttribute("d", "M" + x + "," + c.y(p.v) + "h0.01");
		marked.push(svg);
	}

	function unmark() {
		marked.forEach(function (svg) {
			var g = svg.querySelector(".spark-marker");
			if (g) g.remove();
		});
		marked = [];
	}

	function span(c, p) {
		var node = el("div", "spark-tip-span");
		var track = el("div", "spark-tip-track");
		var at = el("i", "");
		at.style.left = (p.t - c.from) / Math.max(1, c.to - c.from) * 100 + "%";
		track.appendChild(at);
		node.append(el("span", "", fmtTime(c.from)), track, el("span", "", fmtTime(c.to)));
		return node;
	}

	function show(svg) {
		var c = chart(svg);
		if (!c) return hide();
		var rect = svg.getBoundingClientRect();
		var p = nearest(c.points, c.time((pointer.x - rect.left) / rect.width));
		if (svg === active && p === activePoint) return place(svg, c, p);
		var group = svg.closest("[data-spark-group]");

		unmark();
		if (!tip) {
			tip = el("div", "spark-tip");
			document.body.appendChild(tip);
		}
		// data-spark can hold a remote instance's history: set it as text, never
		// parse it as markup.
		var rows = [];
		if (group) {
			group.querySelectorAll("svg.sparkline[data-spark]").forEach(function (other) {
				var oc = chart(other);
				if (!oc) return;
				var op = nearest(oc.points, p.t);
				mark(other, oc, op);
				var row = el("div", "spark-tip-row");
				row.append(el("span", "", other.closest("[data-spark-label]").getAttribute("data-spark-label")),
					el("span", "spark-tip-count", fmtCount(op.v)));
				rows.push(row);
			});
		} else {
			mark(svg, c, p);
			rows.push(el("div", "spark-tip-count", fmtCount(p.v) + " routes"));
		}
		rows.push(el("div", "spark-tip-when", fmtWhen(p.t)));
		if (!group) rows.push(span(c, p));
		tip.replaceChildren.apply(tip, rows);
		tip.hidden = false;
		active = svg;
		activePoint = p;
		place(svg, c, p);
	}

	// Anchored to the sample, not the pointer, so it only moves when the sample does.
	// Below a single chart it leaves the figure above readable; above a group it
	// covers none of the charts being compared.
	function place(svg, c, p) {
		var rect = svg.getBoundingClientRect();
		var group = svg.closest("[data-spark-group]");
		var w = tip.offsetWidth, h = tip.offsetHeight;
		var x = rect.left + c.fraction(p.t) * rect.width - w / 2;
		var above = (group || svg).getBoundingClientRect().top - h - 8;
		var below = rect.bottom + 8;
		var fitsBelow = below + h + 8 <= window.innerHeight;
		var y = above >= 8 && (group || !fitsBelow) ? above : below;
		x = Math.max(8, Math.min(x, document.documentElement.clientWidth - w - 8));
		tip.style.transform = "translate(" + Math.round(x) + "px," + Math.round(y) + "px)";
	}

	function hide() {
		unmark();
		active = activePoint = null;
		replaced.disconnect();
		if (tip) tip.hidden = true;
	}

	function update() {
		frame = 0;
		var under = pointer && document.elementFromPoint(pointer.x, pointer.y);
		var svg = under && under.closest("svg.sparkline[data-spark]");
		if (!svg) {
			if (active) hide();
			return;
		}
		if (!active) replaced.observe(document.body, { childList: true, subtree: true });
		show(svg);
	}

	function schedule() {
		if (!frame) frame = requestAnimationFrame(update);
	}

	// A poll can replace the chart while the pointer rests on it, with no pointer
	// event to follow.
	var replaced = new MutationObserver(function () {
		if (active && !active.isConnected) schedule();
	});

	function track(e) {
		pointer = { x: e.clientX, y: e.clientY };
		schedule();
	}
	function leave() {
		pointer = null;
		schedule();
	}
	document.addEventListener("pointermove", track, { passive: true });
	document.addEventListener("pointerdown", track, { passive: true });
	document.addEventListener("pointercancel", leave);
	document.documentElement.addEventListener("pointerleave", leave);
	window.addEventListener("blur", leave);
	window.addEventListener("scroll", function () { if (active) schedule(); }, { capture: true, passive: true });

	// ---------- time axis ----------

	var STEPS = [MINUTE, 5 * MINUTE, 10 * MINUTE, 15 * MINUTE, 30 * MINUTE, HOUR, 2 * HOUR, 3 * HOUR, 6 * HOUR, 12 * HOUR, DAY];
	var LABEL_WIDTH = 72;

	function drawAxis(axis) {
		var svg = axis.closest("[data-spark-group]").querySelector("svg.sparkline[data-spark]");
		var c = svg && chart(svg);
		if (!c || !axis.clientWidth) return;
		var fits = Math.max(1, Math.floor(axis.clientWidth / LABEL_WIDTH));
		var step = STEPS.find(function (s) { return (c.to - c.from) / s <= fits; }) || DAY;
		// Counting local minutes from local midnight lands on round hours in every
		// zone, also across a clock change.
		var at = new Date(c.from);
		at.setHours(0, 0, 0, 0);
		var ticks = [];
		for (; at.getTime() <= c.to; at.setMinutes(at.getMinutes() + step / MINUTE)) {
			var t = at.getTime();
			if (t < c.from) continue;
			var midnight = at.getHours() === 0 && at.getMinutes() === 0;
			var tick = el("span", midnight ? "is-day" : "", midnight ? fmtDay(t) : fmtTime(t));
			tick.style.left = c.fraction(t) * 100 + "%";
			ticks.push(tick);
		}
		axis.replaceChildren.apply(axis, ticks);
	}

	// Also fires when a hidden tab panel with a chart in it is opened.
	var resized = new ResizeObserver(function (entries) {
		entries.forEach(function (entry) { drawAxis(entry.target); });
	});
	document.querySelectorAll("[data-spark-axis]").forEach(function (axis) { resized.observe(axis); });
})();
