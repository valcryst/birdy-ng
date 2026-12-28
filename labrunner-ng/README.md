# Birdy Lab (labrunner-ng)

Runs labs for Birdy-ng: three built-in ones, labs generated from a BGP topology, or
your own Compose stacks. Works with Docker and Podman, including Docker contexts
and Podman connections.

Available now: the terminal UI and the command line. The desktop app is not
built yet.

## Quick start

```bash
make local                                    # or make build for all platforms

bin/labrunner-ng birdy --source ..            # or --binary /path/to/birdy
bin/labrunner-ng build mesh-lab
bin/labrunner-ng up mesh-lab
bin/labrunner-ng status mesh-lab
```

The UI is at https://127.0.0.1:18080 (`admin` / `birdy-lab`), the routers at
http://127.0.0.1:18081 to 18093. All routers run Birdy-ng in adaptive mode on their
configuration files, `r1` to `r3` are writable.
The image contains ping and traceroute for the
diagnostics page.

The mesh lab is a topology lab: `labrunner-ng topology edit mesh-lab` changes it,
`restore` brings the shipped state back. Ten of its 13 routers announce 1500 real
routes each, every one with the view of a real peer at DE-CIX Frankfurt including
communities, MED and prepending. `scripts/mesh-routes.py` writes these files from
a RIPE RIS dump and data from bgp.tools. BIRD cannot set AS sets, `aggregator` and
`atomic_aggregate`, so those are missing.

## Commands

| Command | Effect |
| :--- | :--- |
| `labrunner-ng status [LAB]` | Show all labs, or the containers of one |
| `labrunner-ng up LAB` | Start a lab |
| `labrunner-ng down LAB` | Stop it and remove its containers, the data stays |
| `labrunner-ng rebuild LAB` | Stop, build and start |
| `labrunner-ng logs LAB` | Show the logs |
| `labrunner-ng new LAB` | Create a lab from a BGP topology |
| `labrunner-ng topology edit LAB` | Change routers, links and routes |
| `labrunner-ng add PATH` | Add a lab from existing Compose files |
| `labrunner-ng restore LAB` | Reset a built-in lab |

`--dry-run` prints the commands of an action instead of running them.

## Build

`make build` puts stripped binaries for Linux, macOS and Windows into `bin/`.
`PLATFORMS="linux/amd64 linux/arm64"` limits them, `VERSION=1.2.3` sets the
version. `make check` runs formatting, vet and tests.

## Labs with full tables

Two more built-in labs replay what real networks announced at DE-CIX Frankfurt,
including communities, MED, prepending and AS sets. The routes come from a RIPE RIS
table dump of about 330 MB. The first build downloads it from RIPE, checks it and
keeps it in the data folder for both labs:

```bash
bin/labrunner-ng rebuild fulltable-lab
bin/labrunner-ng rebuild backbone-lab
```

`labrunner-ng dump --download` fetches it beforehand, `labrunner-ng dump FILE`
uses a file you already have. It has to be a `bview.*.gz` from
https://data.ris.ripe.net/rrc12/ in which all neighbors of the lab occur.

| | `fulltable-lab` | `backbone-lab` |
|---|---|---|
| Network | AS64496, a regional carrier with one border router `bgw1` | AS65550 with POPs in Frankfurt, Ashburn and Singapore: `fra1`, `iad1`, `sin1` |
| Transit | GTT, NTT | Sparkle, Zayo and SG.GS, one per POP |
| Peers | DE-CIX and W-IX route servers, Hurricane Electric, COLT, private interconnects with Meta, Akamai and DigitalOcean | Hurricane Electric in two POPs, GEANT, China Telecom Global |
| Customer | `stadtwerk`, sends faulty and special routes on purpose | `tenant`, connected to two POPs |
| Policy | marks first, then decides: rejected routes carry the reason as a community | large communities per POP and region, ASPA, traffic to Asia leaves in Singapore |
| Inside | blackholing (RFC 7999), IRR lists, limits, import tables | OSPFv2 and OSPFv3, iBGP between loopbacks |
| IPv4 and IPv6 in one session | NTT, Hurricane Electric, Meta, DigitalOcean | all iBGP, and in Ashburn Zayo, Hurricane Electric and `tenant` |
| Routes | 3.5 million in `bgw1` | up to 3.2 million per POP |
| Memory | about 4 GB | about 7 GB |
| UI | https://127.0.0.1:18200 | https://127.0.0.1:18300 |

Some things to try with `birdc` in a container of the labs:

```
# bgw1: what was rejected and why, the numbers are in constants.conf
show route filtered where (64496, 1101, 7) ~ bgp_large_community
show route filtered protocol STADTWERK_V4 all
# bgw1: everything that passes through AS4134
show route where bgp_path ~ [= * 4134 * =] primary
# fra1: a leaked route that fails the ASPA check
show route filtered 198.18.9.0/24 all
```

The routers of the own network are written by hand in `nodes/`. They do not
follow changes to `topology.yml`, a new session has to be added in both places.
The other routers are generated. BIRD 3.3 rejects paths with AS sets by default,
so a few hundred routes per full table carry the mark `(65536, 9774, 1)` and are
only visible on the router that replays them. Only own, customer and backbone routes
are in the kernel.

## Terminal UI

`labrunner-ng` without a command opens it. The list on the left shows all labs
with their live state, below it what has changed since the start. While the list
has the focus, the right side is an overview: totals, problems, the map or the
containers of the selected lab, and the last actions or the output of a running
one. `tab` leads to its containers, topology, logs and the output of actions.
`enter` on a lab lists everything it can do, `?` shows all keys.

Activity and last actions are kept in memory only and start empty.

The mouse works everywhere: click, scroll, right click for a menu. Dragging in
logs and output selects text, `ctrl+c` or `y` copies it.

`w` opens a web interface in the browser, for the selected container or for one
of the lab. The published ports are asked whether they speak HTTPS or HTTP. If
the engine runs on another machine, its host name is used, and ports published
only on 127.0.0.1 there cannot be opened from here. Without a browser, for
example over SSH, the address is copied instead.

CPU and memory of the containers are measured every ten seconds, 100% CPU is one
core.

Labs with a topology also have a map. In the Topology tab, moving dots on a link
mean that its BGP sessions are established, a still line that the state is not
known yet. The map in the overview does not move: a colored line is up, a pale
one unknown. In both, a dashed link has sessions that are up and others that are
down, a red dashed one has none that is up, and on a pale dashed one a container
is not running. The selected router lists its sessions for IPv4 (`4`) and IPv6 (`6`).
Sessions that are down for more than 30 seconds count as a problem. Only the
sessions from `topology.yml` are watched, not those added in `custom.d` or those
to the central UI. `i` hides the router details to give the map all the room, `v`
switches to a list, dragging moves a map that is larger than the window.

`--motion reduced` or `--motion off` calms the animations down, for example on a
slow connection.

Labs are created with `a` and changed with `e` (settings) and `t` (topology).
Saving in the topology editor rewrites `topology.yml` without its comments. `E`
in the editor opens the file in `$EDITOR` instead and keeps them.

Below 90 columns only one side is visible, `tab` switches. The smallest usable
size is 60x16.

## Where Birdy-ng comes from

| Option | Needs |
|---|---|
| `--source DIR` | Birdy-ng source folder and Go on this machine |
| `--binary FILE` | Linux binary for the architecture of the engine |
| `--image REF` | container image with `/usr/local/bin/birdy` |

The setting is global. `--lab LAB` overrides it for one lab.

## New labs from a topology

```bash
labrunner-ng new my-net             # starts with a small multihomed network
labrunner-ng topology edit my-net
labrunner-ng rebuild my-net
```

```yaml
subnet: 10.210.0.0/16
subnet6: 2001:db8:210::/48
ui_port: 20000                       # routers get the ports after it
routers:
  - name: r1
    asn: 64500
    announce: [198.51.100.0/24, "3fff:100::/48"]
    rov: true                        # reject RPKI-invalid routes
    keep_invalid_v4: true            # only mark invalid IPv4 routes (optional)
    pipes: true                      # own tables per kind of neighbor (optional)
    writable: true                   # Birdy-ng may change this router
  - name: transit1
    asn: 64501
    routes:                          # simulated networks behind the router
      - prefix: 203.0.113.0/24
        as_path: [64508, 64496]
  - name: transit2
    asn: 3257
    feed: 3257                       # announce the real routes of this AS (optional)
links:
  - name: transit
    type: transit
    members: [r1]
    providers: [transit1]
    multiprotocol: true              # IPv4 and IPv6 in one session (optional)
```

| Link type | Sessions |
|---|---|
| `ibgp` | full mesh, all members share one ASN |
| `transit` | each member buys transit from each of `providers` |
| `peer` | members with different ASNs peer with each other |
| `ix` | members peer with `route_servers`, or directly if there are none |

All labs run BIRD 3.3.4. A link has one session per address family (`_V4`, `_V6`),
or with `multiprotocol` one session over IPv4 that carries both (`_MP`). Customers get all
routes, peers and providers only own and customer routes. Sessions use the
matching BGP role (RFC 9234).

The routers that share the ASN of the first one also send their routes to the
BIRD of the central UI, over the iBGP sessions `COLLECTOR_V4` and `COLLECTOR_V6`.
Both sides are generated, so the sessions come up with the lab. The central UI runs
in adaptive mode and keeps its BIRD configuration in its volume. If you change that,
it no longer follows the topology.

A router with `feed` announces what the network with this ASN sent to the RIPE RIS
collector, see "Labs with full tables" for the dump. `build` reads the routes
from it. Most networks at DE-CIX send only their own routes, the ones with a full
table include AS2914, AS3257, AS6461, AS6762 and AS24482.

Routers with `rov` mark accepted routes with their validation state (RFC 8097).

| File of a router | Content |
|---|---|
| `defines.conf` | own ASN, communities, prefix and AS sets |
| `functions.conf` | checks and changes shared by the filters |
| `filters.conf` | one import filter per kind of neighbor and family, one export filter |
| `pipes.conf` | tables per kind of neighbor and their pipes, only with `pipes` |
| `templates.conf` | BGP templates per kind of neighbor and family |
| `bgp.conf`, `static.conf` | sessions and own routes |
| `feed.conf` | session that receives the recorded routes, only with `feed` |

Reserved prefixes and ASNs are rejected, except those that appear in
`topology.yml`. Customers can steer their routes with large communities:
`(ASN, 2, 2..4)` keeps them from peers, transit or exchanges, `(ASN, 3, 1..3)`
prepends.

Put additions to a router into `nodes/ROUTER/custom.d/*.conf`. If you change a
generated file, it is kept as is and no longer updated. Addresses and ports
follow the order of routers and links, so append new ones at the end. The volume
of a removed router stays until you delete it with `docker volume rm`.

RPKI data comes from the NLnet Labs testbed, not from the RIRs. It has ROAs for
`192.0.2.0/24` and `2001:db8::/32`, which makes most routes inside them invalid.
Routinator needs about half a minute after the start; until then nothing is
rejected.

## Existing Compose stacks

```bash
labrunner-ng discover ~/stacks
labrunner-ng add ~/stacks/edge
labrunner-ng add compose/compose.yml compose/birdy.yml --root . --id my-lab
labrunner-ng import ~/stacks/labrunner.yml --lab my-lab
labrunner-ng edit my-lab
```

[Build a lab from your own routers](https://github.com/valcryst/birdy-ng/blob/ng/docs/OWN-LAB.md)
shows how such a stack runs copies of your BIRD files. A `topology` entry in the
lab definition adds the map with the state of the BGP sessions.

`remove` only forgets a lab; files, containers and volumes stay. Removed
built-in labs come back with `restore`.

## Configuration

`~/.config/labrunner-ng/config.yml`. For built-in labs it holds only your
changes. Every write keeps the previous version as `config.yml.bak`.

```yaml
birdy:
  mode: source                 # source | binary | image
  source: ~/src/birdy-ng
dump: ~/ris/bview.gz           # RIPE RIS dump for labs with real routes
defaults:
  engine: docker               # docker | podman
  context: ""                  # Docker context or Podman connection
labs:
  my-lab:
    root: ~/stacks/edge        # relative paths below refer to this folder
    compose_files: [compose.yml]
    birdy:
      stage: build/birdy       # where the image build expects the binary
    env:
      UI_PORT: "18080"
    actions:
      build:
        kind: engine           # docker/podman with the lab's context
        birdy: true            # place the binary at birdy.stage first
        args: [build, -t, "my-image:dev", .]
      check:
        kind: script
        script: scripts/check.sh
```

| Kind | Runs |
|---|---|
| `compose` | `args` with the lab's Compose files and project |
| `engine` | `args` with docker or podman and the lab's context |
| `script` | `script` with `args` |
| `command` | any program: `command` plus `args` |
| `sequence` | other actions in the order of `steps` |
| `none` | nothing, disables an action |

`up`, `down`, `restart`, `build`, `rebuild` and `logs` exist for every lab and
can be replaced. Others run with `labrunner-ng run LAB ACTION`.

Paths, arguments and variables can use `${LAB_ROOT}`, `${LAB_ID}`,
`${LAB_PROJECT}`, `${LAB_ENGINE}`, `${LAB_CONTEXT}`, `${BIRDY_SOURCE}`,
`${BIRDY_BINARY}`, `${BIRDY_IMAGE}` and the lab's own `env`. Scripts get them as
environment variables. `-e NAME=VALUE` sets a variable for one run.
`--dry-run` prints the commands instead of running them.
