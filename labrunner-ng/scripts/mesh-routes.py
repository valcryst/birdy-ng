#!/usr/bin/env python3
"""Writes the real routes of the mesh lab.

usage: mesh-routes.py BVIEW BGPTOOLS_DIR

BVIEW is a RIPE RIS table dump of rrc12 (DE-CIX Frankfurt), BGPTOOLS_DIR holds
table.txt, asns.csv and cdn.csv from https://bgp.tools/kb/api. Needs bgpdump.
Reading the dump takes about two minutes, its candidates are cached next to it.
"""
import csv
import random
import subprocess
import sys
import zlib
from collections import Counter, defaultdict
from pathlib import Path

# Each lab router shows the table of one real peer, so that paths, communities
# and MED fit together.
PEERS = {
    "e1": 12779, "e2": 680, "f1": 24961, "f2": 206356,
    "ua1": 2914, "ua2": 6762, "ub1": 6461, "ub2": 3257,
    "rr1": 47147, "rr2": 24482,
}
PER_ROUTER = {4: 1000, 6: 500}
EVERYWHERE = {4: 100, 6: 50}   # prefixes that all ten routers announce
SEVERAL = {4: 300, 6: 150}     # prefixes that three routers announce
MOAS = {4: 60, 6: 20}          # of these, with different origins
PER_ORIGIN = 8
SAMPLE = 24
NODES = Path(__file__).parent.parent / "internal/labs/builtin/mesh-lab/nodes"


def fam(prefix):
    return 6 if ":" in prefix else 4


def length(prefix):
    return int(prefix.rsplit("/", 1)[1])


def read_table(path):
    table = defaultdict(set)
    for line in open(path):
        prefix, asn = line.split()
        table[prefix].add(int(asn))
    return table


def wanted(prefix, origins):
    bits = length(prefix)
    low, high, rare = (8, 24, 12) if fam(prefix) == 4 else (16, 48, 28)
    if not low <= bits <= high:
        return False
    return len(origins) > 1 or bits <= rare or zlib.crc32(prefix.encode()) % SAMPLE == 0


def candidates(bview, table):
    cache = Path(f"{bview}.candidates")
    if not cache.exists():
        prefixes = {p for p, o in table.items() if wanted(p, o)}
        peers = {str(a) for a in PEERS.values()}
        partial = Path(f"{cache}.partial")
        dump = subprocess.Popen(["bgpdump", "-q", "-m", "-l", bview], stdout=subprocess.PIPE, text=True)
        with partial.open("w") as out:
            for line in dump.stdout:
                f = line.split("|", 7)
                if f[4] in peers and (f[5] in prefixes or f[6].count(" ") > 25):
                    out.write(line)
        if dump.wait():
            sys.exit("bgpdump failed")
        partial.rename(cache)
    return cache.open()


def usable(asn):
    return not (asn in (0, 23456) or 64496 <= asn <= 131071 or asn >= 4200000000)


class Route:
    def __init__(self, f):
        self.prefix, self.origin_attr = f[5], f[7]
        self.path = [int(a) for a in f[6].split()]
        self.med = int(f[10] or 0)
        # Names are well-known communities. no-export would stop the route
        # before it reaches our routers.
        self.communities = [c for c in f[11].split() if c.replace(":", "").isdigit()]
        self.large = f[12].split()

    def prepended(self):
        return len(set(self.path)) < len(self.path)

    def bird(self, names):
        lines = [f"  route {self.prefix} blackhole {{  # AS{self.path[-1]} {names.get(self.path[-1], '')}".rstrip()]
        lines.append("    " + " ".join(f"bgp_path.prepend({a});" for a in reversed(self.path)))
        if self.origin_attr != "IGP":
            lines.append(f"    bgp_origin = ORIGIN_{self.origin_attr};")
        if self.med:
            lines.append(f"    bgp_med = {self.med};")
        for name, values in (("bgp_community", self.communities), ("bgp_large_community", self.large)):
            if values:
                lines.append("    " + " ".join(f"{name}.add(({v.replace(':', ',')}));" for v in values))
        return "\n".join(lines + ["  };"])


def load(bview, table):
    routes = {r: {} for r in PEERS}
    router = {str(asn): r for r, asn in PEERS.items()}
    for line in candidates(bview, table):
        f = line.rstrip("\n").split("|")
        # BIRD cannot create the AS sets of old aggregates, nor set
        # bgp_atomic_aggr.
        if "{" in f[6]:
            continue
        r = Route(f)
        low, high = (8, 24) if fam(r.prefix) == 4 else (16, 48)
        if low <= length(r.prefix) <= high and r.path[-1] in table.get(r.prefix, ()) and all(map(usable, r.path)):
            routes[router[f[4]]].setdefault(r.prefix, r)
    return routes


def choose(routes, cdn, rng):
    chosen = {r: {} for r in PEERS}
    used, per_origin, count = set(), Counter(), Counter()

    def full(r, family):
        return count[r, family] >= PER_ROUTER[family]

    def take(prefix, routers):
        used.add(prefix)
        for r in routers:
            chosen[r][prefix] = routes[r][prefix]
            count[r, fam(prefix)] += 1
            per_origin[routes[r][prefix].path[-1]] += 1

    seen = defaultdict(list)
    for r in PEERS:
        for prefix in routes[r]:
            seen[prefix].append(r)
    order = sorted(seen)
    rng.shuffle(order)

    for family in (4, 6):
        ours = [p for p in order if fam(p) == family]
        everywhere = [p for p in ours if len(seen[p]) == len(PEERS)]
        for prefix in everywhere[:EVERYWHERE[family]]:
            take(prefix, PEERS)
        several = 0
        for prefix in ours:
            if several == MOAS[family]:
                break
            by_origin = {routes[r][prefix].path[-1]: r for r in seen[prefix]}
            if prefix not in used and len(by_origin) > 1 and len(seen[prefix]) >= 3:
                pair = list(by_origin.values())[:2]
                take(prefix, pair + [rng.choice([r for r in seen[prefix] if r not in pair])])
                several += 1
        for prefix in ours:
            if several == SEVERAL[family]:
                break
            if prefix not in used and len(seen[prefix]) >= 3:
                take(prefix, rng.sample(seen[prefix], 3))
                several += 1

        rare = 14 if family == 4 else 28
        strata = [
            (6, lambda x: len(x.path) > 25),
            (60, lambda x: length(x.prefix) <= rare),
            (40, lambda x: x.path[-1] in cdn),
            (150, Route.prepended),
            (PER_ROUTER[family], lambda x: True),
        ]
        for quota, match in strata:
            for r in PEERS:
                left = quota
                for prefix in ours:
                    if not left or full(r, family):
                        break
                    x = routes[r].get(prefix)
                    if x and prefix not in used and per_origin[x.path[-1]] < PER_ORIGIN and match(x):
                        take(prefix, [r])
                        left -= 1
        for r in PEERS:
            if not full(r, family):
                sys.exit(f"not enough IPv{family} routes for {r}")
    return chosen


def main():
    if len(sys.argv) != 3:
        sys.exit(__doc__)
    bview, tools = sys.argv[1], Path(sys.argv[2])
    table = read_table(tools / "table.txt")
    names = {int(row["asn"][2:]): " ".join(row["name"].split()) for row in csv.DictReader(open(tools / "asns.csv"))}
    cdn = {int(row[0][2:]) for row in csv.reader(open(tools / "cdn.csv"))}
    chosen = choose(load(bview, table), cdn, random.Random(1))
    for r, routes in chosen.items():
        out = [f"# Real routes as AS{PEERS[r]} {names.get(PEERS[r], '')} sends them at DE-CIX Frankfurt.",
               f"# From RIPE RIS {Path(bview).name} (rrc12), names from bgp.tools. Written by scripts/mesh-routes.py."]
        for family in (4, 6):
            out.append(f"\nprotocol static REAL_NETS{family} {{\n  ipv{family};")
            for prefix in sorted((p for p in routes if fam(p) == family), key=lambda p: (length(p), p)):
                out.append(routes[prefix].bird(names))
            out.append("}")
        target = NODES / r / "custom.d/real-routes.conf"
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_text("\n".join(out) + "\n")

    every = [x for routes in chosen.values() for x in routes.values()]
    origins = defaultdict(set)
    for x in every:
        origins[x.prefix].add(x.path[-1])
    print(f"{len(every)} routes, {len(origins)} prefixes, {len({x.path[-1] for x in every})} origins")
    print("MOAS", sum(len(o) > 1 for o in origins.values()), "| prepended", sum(x.prepended() for x in every),
          "| longest path", max(len(x.path) for x in every), "| MED", sum(x.med > 0 for x in every),
          "| communities", sum(bool(x.communities) for x in every), "| large", sum(bool(x.large) for x in every),
          "| CDN", sum(x.path[-1] in cdn for x in every))
    print("origin", Counter(x.origin_attr for x in every))
    print("v4 masks", sorted(Counter(length(x.prefix) for x in every if fam(x.prefix) == 4).items()))


main()
