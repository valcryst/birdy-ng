<div align="center">

[Home](../README.md) · [Installation](USAGE.md#3-installing-birdy-ng) · [User guide](USAGE.md) · Features · [Labs](LABS.md) · [Secure deployment](SECURITY.md)

</div>

# birdy-ng features

An overview of what birdy-ng does. The linked guides describe how to use it.

## Two ways to manage the configuration

| Mode | For | What an apply writes |
| :--- | :--- | :--- |
| **Adaptive** | Routers with a hand-written `bird.conf` | Only the files you changed |
| **Native** (default) | Routers that birdy-ng should configure completely | A generated `bird.conf` and `birdy.d/` |

[Configuration modes](CONFIGURATION.md#configuration-modes) compares both. The
dashboard and the Looking Glass also work [read-only](USAGE.md#read-only-trial),
without importing any peers.

## Peers and policies

- Edit peers and `template bgp` blocks in your own files, with a live preview of
  the BIRD code. [Fields](PEERING.md#adaptive-peer-fields)
- Build import and export filters as [numbered rules](PEERING.md#channel-rules).
  A filter that doesn’t fit rules opens as BIRD code.
- Build functions with `if`, `case` and loops in the
  [function builder](CONFIGURATION.md#adaptive-a-function).
- Connect routing tables with [pipes](CONFIGURATION.md#adaptive-a-pipe).
- Fill prefix and AS sets [from the IRR](PEERING.md#fill-from-irr).
- See under *Used by* which peers and filters depend on a policy.
- In Native, check the model for route leaks and share settings through
  [peer templates](CONFIGURATION.md#peer-templates).

[![RR1_V4 channel rules and the generated import filter in bgp.conf](screenshots/peer-form-dark1.png)](screenshots/peer-form-dark1.png)

The editors leave constructs they don’t support unchanged. If someone edits the
files while a draft is open, birdy-ng refuses to apply the draft.

## Safe changes

*Changes* shows the diff, the result of `bird -p` and the sessions the change
would remove. After the apply you have 60 seconds to confirm. Otherwise BIRD
returns to the previous configuration, even if you have lost access to the
router. [Apply and rollback](CONFIGURATION.md#apply-and-rollback)

## Looking Glass and Network Lookup

- [Look up](OPERATIONS.md#looking-glass) a prefix, an origin AS or a transit AS,
  and see what a peer sent and what it receives.
- Draw the [AS paths](OPERATIONS.md#as-path-trace) of a query as a graph.
- Look up a network in [PeeringDB, the registries and IRR Explorer](OPERATIONS.md#network-lookup)
  and start a new peer from the result.
- Run [`ping` and `traceroute`](OPERATIONS.md#diagnostics) from the router.

## RPKI

birdy-ng shows the state, serial and ROA count of each
[RTR session](OPERATIONS.md#rpki). In Adaptive it follows `roa_check()` through
your functions to the filters and peers that use them. In Native, a
[dry run](OPERATIONS.md#dry-run) lists the routes that *reject invalid* would
drop.

## Monitoring

- [Route counts over time](OPERATIONS.md#peer-detail) for each peer, and a
  [timeline](OPERATIONS.md#timeline) of session events and configuration changes
- [Request or resend routes](OPERATIONS.md#reload-routes) without restarting the
  session
- [Alerts](OPERATIONS.md#alerts) to Slack, Discord, email or a webhook
- [BMP](OPERATIONS.md#bmp-monitoring), [Prometheus metrics and a health check](OPERATIONS.md#metrics-and-health)

## Several routers

One panel can show [other birdy-ng instances](OPERATIONS.md#remote-control). It
can also apply their pending changes unless they run with `--read-only`.

## Labs

[labrunner-ng](LABS.md#labs-with-labrunner-ng) starts complete BGP labs in
containers. You can also [build a lab from your own routers](OWN-LAB.md).
