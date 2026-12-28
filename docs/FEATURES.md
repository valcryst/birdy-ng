<div align="center">

[Home](../README.md) · [Installation](USAGE.md#3-installing-birdy-ng) · [User guide](USAGE.md) · Features · [Labs](LABS.md) · [Secure deployment](SECURITY.md)

</div>

# birdy-ng features

- [Configuration modes](#configuration-modes)
- [Peer and policy builders](#peer-and-policy-builders)
- [Looking Glass](#looking-glass)
- [Network Lookup](#network-lookup)
- [AS-path trace](#as-path-trace)
- [RPKI](#rpki)
- [Remote control](#remote-control)
- [Apply and rollback](#apply-and-rollback)
- [Monitoring](#monitoring)
- [Labs](#labs)

## Configuration modes

If you already maintain `bird.conf` and its includes, start with **Adaptive**.
Choose **Native** if you want birdy-ng to generate the entire configuration.
Native is the default.

| | Adaptive | Native |
| :--- | :--- | :--- |
| Source of configuration | Your BIRD files | The birdy-ng database |
| When you save | Edits accumulate in a draft against the files you opened. | The database model changes. |
| When you apply | birdy-ng writes only the files affected by the draft. | birdy-ng replaces the entire configuration with a generated `bird.conf` and `birdy.d/` tree. |

### Adaptive

Open a peer to see where it’s defined, which settings it inherits from a BGP
template and what BIRD is running. You can edit the IPv6 export policy in an
included file without importing the rest of the router into birdy-ng.

You can also edit templates, filters, functions, prefix and AS sets,
community definitions, static routes, pipes, RTR servers, BMP stations
and the kernel, device and direct protocols.
The editors leave unsupported constructs alone. For example, the prefix set
editor won’t replace a list if doing so would erase comments inside it.

If someone edits the files while you have a draft open, birdy-ng blocks the
stale draft. Discard it and make the change against the current files.

### Native

Start with an empty model or use *Import from BIRD* to populate it from live
BGP and RTR sessions. Importing a session doesn’t reconstruct the filters
behind it. Review the generated configuration before adopting a router.
Adoption backs up the existing configuration and authorizes its replacement.

Native checks the model for policy errors that pass a syntax check. It can
flag a full table headed for an upstream, for example, or two import policies
that together reject every route. A raw BIRD block covers options outside
the model. It gets a syntax check but no policy analysis.

### Read-only access

You can [try birdy-ng read-only](USAGE.md#read-only-trial) in either mode.
The dashboard and Looking Glass query BIRD directly, even with no peers in
the database. `--read-only` protects the BIRD instance on that router.
For a central panel, see [Remote control](#remote-control).

Set `--config-mode=adaptive` during [initialization](CONFIGURATION.md#configuration-modes)
or switch modes locally with `birdy config-mode`. Leave `--bird-mode=3` at
its default for either mode. It selects the BIRD 3.3.x control socket dialect.

## Peer and policy builders

### Channel rules in Adaptive

On the IX route server session `RR1_V4`, the first import rule rejects
a route if `is_unwanted_v4()` or `is_rpki_invalid_v4()` returns true. The second
rejects AS paths longer than 20. All other routes are marked by a call to
`learned_from()`, get local preference 150 and are accepted.

[![RR1_V4 channel rules and the generated import filter in bgp.conf](screenshots/peer-form-dark1.png)](screenshots/peer-form-dark1.png)

The export side uses the filter `export_to_ix`, inherited from the template.

Build rules in evaluation order for each IPv4 or IPv6 channel. Combine
conditions with AND, OR and negation. You can match an AS path mask, call a
function from your configuration or check membership in a prefix set. The
BIRD preview updates as you edit, including the final decision for routes
that match no rule.

If a hand-written filter doesn’t fit numbered rules, open *BIRD block* to
work on the source directly.

### Reusable filters and functions

Start from a policy preset or build a filter around the sets and functions
in your files. For customer transit, you can restrict announcements to a
prefix set and check the origin against an AS set covering the customer
and its downstreams.
For a customer using RTBH, the builder can accept RFC 7999 blackhole requests
within the allowed address space.

The import policy builder generates a separate filter for each selected family.
Existing filters open as [numbered rules](screenshots/policies-dark1.png), as
long as their statements fit.

In Adaptive, creating a filter and assigning it to a channel are separate
edits. You can stage both in one draft. Before changing an existing filter
or function, check *Used by* to see which peers or filters depend on it.

In Native, `bgpq4` can expand an IRR AS-SET into origin ASNs or prefixes
and refresh the [resulting sets](PEERING.md#library)
on a schedule. You review the changes before applying them. In Adaptive, the
set forms [compare the expansion](PEERING.md#fill-from-irr) with the current
list before you take it over.

### Peers and templates

For a network with two upstreams, a single Native [peer template](CONFIGURATION.md#peer-templates)
can hold the export policy for both. Import and export limits can be overridden
independently. For example, give the peer that sends a full table its own
import limit without changing its export limit.
Changes to the template appear in the diff for all linked peers.

Native profiles for transit, IX route servers, bilateral peering, customers
and iBGP suggest transport settings and limits. You choose the export policy.
The peer editor also supports PeeringDB lookups, BFD and route reflection.
For maintenance, drain a session with graceful shutdown (RFC 8326) before
taking it down.

In Adaptive, you can edit an existing `template bgp` or clone a peer that
inherits from one. The clone keeps the channels and template reference but
omits an explicit password. The live enable and disable controls act on BIRD
immediately, without changing the files. A reconfigure can bring a disabled
session back.

## Looking Glass

A peer reports a missing prefix. Look it up on your router, then check
*Exported* and *Rejected on export* for that peer. These views show how
BIRD evaluates the export policy. To verify receipt, look at imports on the
other end.

| Question | Query |
| :--- | :--- |
| Which route did BIRD select for this address? | Look up a prefix or IP and compare the next hop, local preference, MED and AS path across routes. |
| Do we have another path that avoids this transit? | Exclude the transit ASN from the prefix lookup. |
| What does this network originate? | Search by origin AS, optionally restricting the result to IPv4 or IPv6. |
| Which routes cross that AS on the way to another origin? | Search by intermediate AS. |

R1 has [seven routes to `203.0.113.0/24`](screenshots/looking-glass-dark2.png).
The trace highlights the one BIRD selected and shows which session each of the
others came from.

For a reachability check from the router itself, the Diagnostics tab runs
`ping` or `traceroute` when installed and enabled.

## Network Lookup

Before you set up a peer or customer, look up its AS number:
[contacts, exchange addresses, AS-SETs and prefixes](OPERATIONS.md#network-lookup)
from PeeringDB, the regional registries and IRR Explorer appear on one page.
Each service can be switched off.

## AS-path trace

Trace an origin ASN to see where its paths converge. R1 has 13 paths to
AS2856 through AS5400 in this example. Select a link to see which routes use
it, or switch to *Best only* to see which paths BIRD selected.

[![AS-path trace from R1 to AS2856 through AS5400, with best and alternative paths](screenshots/looking-glass-dark1.png)](screenshots/looking-glass-dark1.png)

The dotted links on the left represent BGP sessions. A route learned from
an IX route server can start with a member’s ASN, and an iBGP neighbor can
pass on the path unchanged. The graph shows the neighbor separately rather
than inserting it into `AS_PATH`.

You can also trace a prefix or IP address and select a routing table.
A trace shows up to 500 matching routes. For a large origin, narrow the
trace to a particular transit ASN or table.

## RPKI

An established RTR session can keep reporting the same serial for hours.
Each feed shows the negotiated RTR version, serial and time since it last
changed, alongside the IPv4 and IPv6 ROA counts.

In **Adaptive**, the RPKI page follows `roa_check()` calls through named
functions to the import filters and peers that use them. A call alone
doesn’t tell you whether the filter drops invalid routes. Open the function
to see what it returns. New RTR sessions use ROA tables already declared in
your files.

In **Native**, the [dry run](OPERATIONS.md#rpki) counts routes tagged
`RPKI_INVALID` by policies in *log only* mode. Review the totals by table and
inspect each prefix, source protocol and AS path before switching to
*reject invalid*. You can restart an RTR session without restarting BGP.

## Remote control

Connect other birdy-ng instances to one panel with a token from each router.
Switch routers to compare session state, run the same Looking Glass query
or trace a path from another point in the network.

On a writable target, you can review its redacted diff, apply the candidate
and confirm or roll back the change from the central panel. The target checks
the candidate hash against the preview and writes its own files. If you
switch routers while a form is open, birdy-ng refuses to send the change
to the new selection.

For an Adaptive peer with its own neighbor address, you can also stage a
new IPv4 or IPv6 address remotely. Adopting a configuration and switching
modes are local operations.

> [!IMPORTANT]
> Set `--read-only` on each router you want to monitor without granting
> write access. Running the central panel read-only still lets it send
> commands to writable targets. Protect their tokens accordingly.

## Apply and rollback

[Changes](screenshots/changes-dark1.png) shows the file diff, the result of
`bird -p` and any live BGP sessions the candidate would remove. In this
Adaptive draft, one line changes in `filters.conf`: the local preference for
routes from the exchange. The other seven files stay untouched.

On apply, birdy-ng backs up the affected configuration, writes the candidate
and asks the running daemon to check it. BIRD then loads it with a rollback
timer. **You have 60 seconds by default to confirm.** If the change cuts off
your access, BIRD reverts on its own.

During the countdown, check the routes you expected to change. The panel
flags sessions that were established before the apply and have since gone
down. You can roll back immediately rather than wait for the timer.

With a soft reload, birdy-ng requests a route refresh so new filters also
affect existing routes. It reports peers that couldn’t be refreshed.
Apply history records the outcome. Native can reapply a stored configuration;
Adaptive history records the change but can’t rebuild your source files.

## Monitoring

The dashboard separates BGP sessions from infrastructure protocols. Open a
peer to compare channel counters with its route history and the raw BIRD
output. If imports dropped while the session stayed up, the timeline puts
prefix-limit events and configuration changes next to each other, including
who made the change.

- [Alerts](OPERATIONS.md#alerts) can send prefix drops, flaps, BIRD outages and
  remote instance failures to different destinations via Slack, Discord,
  SMTP or JSON webhooks.
- [BMP stations](OPERATIONS.md#bmp-monitoring) stream pre-policy and post-policy
  routes to a collector. Prometheus can scrape [`/metrics`](SECURITY.md#ip-allow-list-and-metrics)
  once you restrict the access list.
- [`/healthz`](OPERATIONS.md#metrics-and-health) reports when birdy-ng
  last polled BIRD and whether it could reach the daemon.

## Labs

[Check a copy of your router configuration](LABS.md) with its original
include paths, then test a policy change from both sides of a BGP session.
To try birdy-ng without a router, start a complete lab with
[labrunner-ng](LABS.md#labs-with-labrunner-ng) in Docker or Podman.
