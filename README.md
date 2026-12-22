<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/brand/birdy-ng-logo-dark.png">
  <img src="docs/brand/birdy-ng-logo-light.png" alt="birdy-ng" width="335">
</picture>

A web UI for BGP and RPKI on BIRD 3.3.x

[Installation](docs/USAGE.md#3-installing-birdy-ng) · [User guide](docs/USAGE.md) · [Features](docs/FEATURES.md) · [Secure deployment](docs/SECURITY.md)

</div>

[![Dashboard with the BGP peer map, IPv4 and IPv6 route counts, session state and recent events](docs/screenshots/dashboard-dark1.png)](docs/screenshots/dashboard-dark1.png)

birdy-ng runs on the router as a single Go binary or in a container. The
dashboard and Looking Glass read directly from BIRD’s control socket. You can
[run birdy-ng read-only](docs/USAGE.md#read-only-trial) without importing
your peers or changing `bird.conf`.

**birdy-ng is in beta.** Test it in a lab before using it on a production router.

## Peers and routing policy

The route browser shows what BIRD learned from each peer. If a peer is missing
a prefix, you can check whether BIRD advertised it or the export filter rejected it.
The timeline shows when a session flapped or hit its prefix limit relative to
the last config change.

With a [peer template](docs/CONFIGURATION.md#peer-templates), you can share import and
export policies across IX peers and still set a separate prefix limit for each one.

| Peers in `bird.conf` and its includes | Peer editor with live BIRD preview |
| --- | --- |
| [![BGP peers defined in the router’s configuration files](docs/screenshots/peers-dark1.png)](docs/screenshots/peers-dark1.png) | [![IPv4 peer editor with channel rules and a live code preview](docs/screenshots/peer-form-dark1.png)](docs/screenshots/peer-form-dark1.png) |

With RPKI validation set to *log only*, the [dry run](docs/OPERATIONS.md#rpki)
lists the routes you’d lose by switching to *drop invalid*. Each RTR session
shows the ROA count and how long the serial has stayed the same.

## Building policies and complex functions

In **Native** mode (the default), birdy-ng replaces the entire configuration
with one generated from its database.

If you maintain `bird.conf` by hand, choose **Adaptive**. It edits supported
entries in `bird.conf` and its includes, including filters and functions.

| Import policy and generated filter | Function rule builder with live BIRD code |
| --- | --- |
| [![Import policy editor with the generated BIRD filter](docs/screenshots/policies-dark1.png)](docs/screenshots/policies-dark1.png) | [![Function rule builder for is_v4_rpki_invalid with the generated BIRD code beside it](docs/screenshots/policies-function-dark1.png)](docs/screenshots/policies-function-dark1.png) |

birdy-ng checks the syntax and shows you the diff before you apply a change.
If you don’t confirm it in time, BIRD rolls back on its own, even if you’ve
lost access to the router.

## Looking Glass

BIRD learned `43.170.27.0/24` twice, once from an eBGP peer and once over
iBGP from R2. Both routes follow the same AS path: `64501 293 6453 139341`.

The Looking Glass shows which route BIRD chose. You can also look up an origin
AS and narrow the results to paths through a particular transit AS.

| Two routes to the same prefix | 48 paths to AS2856 via AS5400 |
| --- | --- |
| [![Prefix lookup with the selected path highlighted](docs/screenshots/looking-glass-dark2.png)](docs/screenshots/looking-glass-dark2.png) | [![AS-path graph for 48 paths to AS2856 through AS5400](docs/screenshots/looking-glass-dark1.png)](docs/screenshots/looking-glass-dark1.png) |

## Documentation

| Topic | Guides and reference |
| :--- | :--- |
| **Installation** | [Requirements](docs/USAGE.md#1-requirements) · [Read-only trial](docs/USAGE.md#read-only-trial) · [Build from source](docs/USAGE.md#option-a-build-from-source) · [Docker](docs/USAGE.md#option-b-docker) · [First run](docs/USAGE.md#4-first-run) |
| **Configuration** | [Adaptive and Native](docs/CONFIGURATION.md#configuration-modes) · [Peers](docs/PEERING.md#peer-parameters) · [Policies](docs/PEERING.md#policy-parameters) · [Prefix and AS sets](docs/PEERING.md#library) |
| **Operations** | [RPKI](docs/OPERATIONS.md#rpki) · [BMP](docs/OPERATIONS.md#bmp-monitoring) · [Alerts](docs/OPERATIONS.md#alerts) · [CLI reference](docs/CLI.md) |
| **Security** | [HTTPS and SSH tunnels](docs/SECURITY.md#network-access-and-https) · [Read-only mode](docs/SECURITY.md#read-only-mode-and-audit-log) · [Report a vulnerability](SECURITY.md) |

---

birdy-ng is a fork of [floreabogdan/birdy](https://github.com/floreabogdan/birdy)
for BIRD 3.3.x, tested with 3.3.4. This fork no longer maintains support for BIRD 2.x.

[Contributing](CONTRIBUTING.md) · [PolyForm Shield license](LICENSE) · [Font licenses](internal/web/static/fonts/LICENSE.txt)
