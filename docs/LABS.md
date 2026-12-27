<div align="center">

[Home](../README.md) · [Installation](USAGE.md#3-installing-birdy-ng) · [User guide](USAGE.md) · [Features](FEATURES.md) · Labs · [Secure deployment](SECURITY.md)

</div>

# BGP labs

You can check a copy of your BIRD configuration with birdy-ng without
connecting to the router. In a running lab, you can also check what reaches
the other end of each session.

labrunner-ng starts complete labs in containers. The offline checks work
without one.

- [Labs with labrunner-ng](#labs-with-labrunner-ng)
- [Check your own files](#check-your-own-files)
- [Test a policy change](#test-a-policy-change)
- [Mesh examples](#mesh-examples)

## Labs with labrunner-ng

labrunner-ng runs BGP labs with Docker or Podman. Every router is a container
with BIRD 3.3.4 and birdy-ng. It has a terminal UI and a command line, and
always carries the same version as birdy-ng.

[![labrunner-ng with the mesh lab running and a map of its BGP sessions](screenshots/labrunner-overview.png)](screenshots/labrunner-overview.png)

### Start the first lab

The [releases page](https://github.com/valcryst/birdy-ng/releases) has
labrunner-ng for Linux, macOS and Windows. Download birdy for Linux as well and
name it with `labrunner-ng birdy --binary FILE`. Building both from source needs
Go 1.27 or later:

```sh
cd labrunner-ng
make local
bin/labrunner-ng birdy --source ..    # where the labs get birdy-ng from
bin/labrunner-ng rebuild mesh-lab     # build and start
```

The central UI is at `https://127.0.0.1:18080`, user `admin`, password
`birdy-lab`. The certificate is self-signed.

| Built-in lab | What it shows | Memory |
| :--- | :--- | :--- |
| `mesh-lab` | 13 routers with iBGP, an exchange, private peers and two transit providers | about 2.5 GB |
| `fulltable-lab` | One border router with two full tables and a customer that sends faulty routes | about 4 GB |
| `backbone-lab` | Three POPs with OSPF, large communities and ASPA | about 7 GB |

The first build of the last two downloads a RIPE RIS dump of about 330 MB.

### Terminal UI

`labrunner-ng` without a command opens it. `enter` on a lab lists everything you
can do with it, `tab` leads to its containers, topology and logs, and `?` shows
all keys.

| Actions of a lab | Sessions of a router |
| --- | --- |
| [![Menu with all actions of the mesh lab](screenshots/labrunner-menu.png)](screenshots/labrunner-menu.png) | [![Topology tab with the BGP sessions of the route server rr1](screenshots/labrunner-topology.png)](screenshots/labrunner-topology.png) |

### Commands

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

`--dry-run` prints the commands of an action instead of running them. The
[labrunner-ng README](../labrunner-ng/README.md) describes the topology file, the
configuration and the labs with full tables.

## Check your own files

Make a separate directory for each router. Copy `bird.conf` and everything
it includes, keeping the paths relative to that router’s filesystem root.
For example, R1 in the Birdy mesh lab reads three includes:

```text
input/
└── r1/
    └── etc/
        └── bird/
            ├── bird.conf
            ├── filters.conf
            ├── static.conf
            └── bgp.d/
                └── sessions.conf
```

With `input/r1` as the root, `include "/etc/bird/bgp.d/*.conf";` picks up
the copy of `sessions.conf` under R1. A second router can use the same
absolute paths under `input/r2`.

Keep the copies out of version control. Replace production credentials,
including BGP session passwords, with lab credentials before using the files
in a lab or sharing them.

Run these commands from the directory containing `input/`, with
[`birdy`](USAGE.md#option-a-build-from-source) and BIRD 3.3.x on your path:

```sh
birdy config parse --root input/r1 input/r1/etc/bird/bird.conf
birdy config check --root input/r1 input/r1/etc/bird/bird.conf
```

The first command lists the files birdy-ng read. Check the list against the
router’s includes, especially wildcard matches. The second runs `bird -p`
on the expanded configuration. For the tree above, it reports:

```text
parse: ok, 4 files parsed
check: ok
```

Neither command needs a birdy-ng database or a running BIRD daemon.
For a migration to BIRD 3.3.x, `birdy config migrate` takes the same arguments
and shows the proposed diff and syntax check without rewriting the files.

## Test a policy change

The following example works in an isolated lab with an edge router and two
simulated upstreams. The edge should announce its own prefixes to both
upstreams and never carry routes from one to the other.

> [!WARNING]
> Before starting BIRD, isolate the lab from production peers and management
> networks. Use lab addresses for neighbors and RTR caches. Give each router
> its own network namespace, control socket and writable copy of the files.
> Never mount the live router’s socket or configuration into the lab.

1. Have upstream A announce a test prefix. On the edge, open the Looking
   Glass and verify that the route came from A. Check that the edge has its
   own IPv4 and IPv6 prefixes. Record what B imports from the edge before
   you change the policy.
2. On the edge, open the peer for upstream B in [Adaptive mode](CONFIGURATION.md#adaptive).
   Stage the export policy change. If it uses a shared filter, check which
   other sessions use it before applying.
3. Review the diff under *Changes* and apply it. While the timer runs,
   check the edge’s exports to B and the routes B imported from the edge.
4. Confirm only if the expected routes arrived and the transit route stayed
   out. Otherwise roll back and compare the results with the original policy.

| Route on the edge | Expected at upstream B |
| :--- | :--- |
| Own IPv4 prefix, e.g. `198.51.100.0/24` | Imported from the edge |
| Own IPv6 prefix, e.g. `2001:db8:100::/48` | Imported from the edge |
| Test prefix learned from A, e.g. `203.0.113.0/24` | No path from the edge |

Check the source peer, not just the presence of the prefix. B might already
have a route to the test prefix through another network. Repeat with the
upstreams reversed.

## Mesh examples

The [AS-path trace](OPERATIONS.md#as-path-trace) shows R1 in the Birdy mesh
lab. The lab runs 13 BIRD routers. Three routers in AS64500 peer over iBGP.
Two transit providers, two peering partners and a pair of IX route servers
give them several paths to the same destinations.

A central panel connects to all 13 routers. R1, R2 and R3 are writable, the
other routers run read-only. You can change a policy on R1 and check the
result from a neighbor’s Looking Glass.

### Where did the route server go?

Trace `203.0.113.0/24` on R1. These are three of the paths in the mesh:

| Received from | AS path |
| :--- | :--- |
| Bilateral peer E1 | `64501 64510 64496` |
| Transit UA1 | `64503 64508 64496` |
| IX route server RR1 | `64506 64496` |

RR1 is in AS64505. It passes the member’s path to R1 without prepending
its own ASN. In the graph, look for the session to AS64505 and the first
path hop at AS64506.

### What happens to an invalid route?

The mesh uses a test RTR feed. The import filters on R1 reject invalid routes
and mark all others with their validation state (RFC 8097).

| Route from UA1 | Expected result on R1 |
| :--- | :--- |
| `172.16.0.0/24`, origin AS1037 | Valid. The ROA authorizes AS1037. |
| `10.9.0.0/24`, origin AS64503 | Invalid. The ROA names AS1036. R1 rejects the route. |
| `2001:db8::/32`, origin AS222 | Valid. R1 accepts the route. |
| `2001:db8:9::/48`, origin AS64503 | Invalid. The covering ROA allows AS222 up to /32. R1 rejects the route. |

On the RPKI page, follow the import filters to `is_rpki_invalid_v4()` and
`is_rpki_invalid_v6()`. For the rejected routes, check UA1’s exports as well to
establish that UA1 offered them.
