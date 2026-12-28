// Compares an IRR expansion with the list in the form before it replaces anything.
(function () {
	const root = document.querySelector("[data-irr-import]");
	if (!root) return;
	const part = (name) => root.querySelector("[data-irr-" + name + "]");
	const source = root.querySelector("#irr-source");
	const entries = document.getElementById("entries");
	const status = part("status");
	const result = part("result");
	const families = [...root.querySelectorAll("[data-irr-family]")];
	const noun = root.dataset.noun;

	// Keeps the posted form under the 10 MB the server accepts for a set.
	const maxEntries = 100000;
	const largeSet = 10000;
	const shownPerSide = 200;

	let found = [];
	let missing = [];
	let run = 0;

	const count = (n) => n.toLocaleString("en-US");
	const lines = (text) => text.split("\n").map((line) => line.trim()).filter((line) => line && !line.startsWith("#"));
	const key = (entry) => entry.replace(/\s+/g, "").toLowerCase();

	function say(message, isError) {
		status.textContent = message;
		status.className = isError ? "field-error" : "hint";
	}

	function range(entry) {
		const match = /^(\d+)(?:\.\.(\d+))?$/.exec(key(entry));
		return match && [Number(match[1]), Number(match[2] || match[1])];
	}

	// An AS range in the list stands for all its members, so it is compared by
	// what it covers. Everything else is compared as written.
	function compare(current, fresh) {
		const have = new Set(current.map(key));
		const want = new Set(fresh.map(key));
		const ranges = current.map(range).filter((r) => r && r[0] !== r[1]);
		const covered = (entry) => {
			const asn = range(entry);
			return asn && ranges.some((r) => r[0] <= asn[0] && asn[1] <= r[1]);
		};
		const complete = (entry) => {
			const r = range(entry);
			if (!r || r[0] === r[1] || r[1] - r[0] >= want.size) return false;
			for (let asn = r[0]; asn <= r[1]; asn++) if (!want.has(String(asn))) return false;
			return true;
		};
		return {
			added: fresh.filter((entry) => !have.has(key(entry)) && !covered(entry)),
			removed: current.filter((entry) => !want.has(key(entry)) && !complete(entry)),
		};
	}

	function diffLines(op, list) {
		const rows = list.slice(0, shownPerSide).map((entry) => [op, entry]);
		if (list.length > shownPerSide) rows.push([op, "… " + count(list.length - shownPerSide) + " more"]);
		return rows.map(([sign, text]) => {
			const row = document.createElement("div");
			row.className = "diff-line op-" + sign;
			const mark = document.createElement("span");
			mark.className = "op";
			mark.textContent = sign;
			row.append(mark, text);
			return row;
		});
	}

	function clear() {
		run++;
		result.hidden = true;
		part("run").disabled = false;
	}

	function showComparison(name) {
		const current = lines(entries.value);
		const { added, removed } = compare(current, found);
		missing = added;
		let message = name + ": " + count(found.length) + " " + noun + ", " + count(added.length) + " new, " + count(removed.length) + " not listed.";
		if (!added.length && !removed.length) {
			say(message + " The list is up to date.");
			return;
		}
		if (found.length >= largeSet) message += " A set this large makes the config file and its diff under Changes long.";
		say(message);
		part("diff").replaceChildren(...diffLines("-", removed), ...diffLines("+", added));
		part("replace").textContent = current.length ? "Replace list" : "Fill list";
		part("add").hidden = !current.length || !added.length || !removed.length;
		result.hidden = false;
	}

	async function lookUp() {
		const name = source.value.trim();
		clear();
		if (!name) {
			say("Enter an AS-SET or an AS number.", true);
			return;
		}
		const started = run;
		const query = new URLSearchParams({ source: name });
		const family = families.find((input) => input.checked);
		if (family) query.set("family", family.value);
		part("run").disabled = true;
		say("Asking the IRR for " + name + ". Large sets take up to a minute.");
		let answer;
		try {
			const response = await fetch(root.dataset.endpoint + "?" + query, { credentials: "same-origin" });
			answer = await response.json();
		} catch {
			answer = { err: "The lookup failed. Reload the page and try again." };
		}
		if (started !== run) return;
		part("run").disabled = false;
		if (answer.err) {
			say(answer.err, true);
			return;
		}
		found = lines(answer.entries);
		if (found.length > maxEntries) {
			say(name + " has " + count(found.length) + " " + noun + ". A set takes at most " + count(maxEntries) + " from here.", true);
			return;
		}
		showComparison(name);
	}

	function takeOver(list) {
		entries.value = list.join("\n");
		entries.dispatchEvent(new Event("input", { bubbles: true }));
		clear();
		say("The list now has " + count(list.length) + " " + noun + ". Stage it to keep the change.");
	}

	if (families.length && entries.value.includes(":")) families.find((input) => input.value === "ipv6").checked = true;

	part("run").addEventListener("click", lookUp);
	source.addEventListener("keydown", (event) => {
		if (event.key !== "Enter") return;
		event.preventDefault(); // Enter would submit the set itself.
		if (!part("run").disabled) lookUp();
	});
	part("replace").addEventListener("click", () => takeOver(found));
	part("add").addEventListener("click", () => takeOver(lines(entries.value).concat(missing)));
	part("discard").addEventListener("click", () => {
		clear();
		say("Discarded. The list is unchanged.");
	});
	// The comparison is only true for the list and the family it was made with.
	const outdated = () => {
		if (result.hidden && !part("run").disabled) return;
		clear();
		say("Look up again to compare with the current input.");
	};
	entries.addEventListener("input", outdated);
	for (const input of families) input.addEventListener("change", outdated);
	// Typing a name to look up is not yet an unsaved change of the set.
	for (const type of ["input", "change"]) root.addEventListener(type, (event) => event.stopPropagation());
})();
