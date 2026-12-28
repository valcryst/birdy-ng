<div align="center">

[Home](../README.md) · [Installation](USAGE.md#3-installing-birdy-ng) · [User guide](USAGE.md) · [Features](FEATURES.md) · [Labs](LABS.md) · [Secure deployment](SECURITY.md)

</div>

# birdy-ng operations

- [Monitoring](#monitoring)
- [Looking Glass](#looking-glass)
- [Network Lookup](#network-lookup)
- [AS-path trace](#as-path-trace)
- [RPKI](#rpki)
- [BMP monitoring](#bmp-monitoring)
- [Alerts](#alerts)
- [Remote control](#remote-control)

## Monitoring

### Dashboard

The dashboard shows which sessions are up and how many routes they carry. For
the course over time, open the [peer](#peer-detail).

### Peer detail

*Routes over time* charts imported and exported routes, IPv4 as a solid and
IPv6 as a dashed line. *All counters* adds filtered and preferred routes, *Bars*
shows the current values side by side. *IPv4* and *IPv6* limit both views to one
family, *Combined* shows them together without adding them up. Click a name in the legend to see that
line alone on its own scale, and again for all of them. Ctrl or Shift and a
click shows or hides a single line. Ranges go from one hour to seven days, as far
as the history is kept. If the imported count drops while a session stays
established, look for the first low reading and compare its time with the
[timeline](#timeline) and the most recent apply.

[![Session page of RR1_V4 with the route history, session details and the reload buttons above the channels](screenshots/peer-detail-dark1.png)](screenshots/peer-detail-dark1.png)

- Longer ranges keep the lowest and highest reading of each point, so a short
  drop stays visible.
- A gap in the line means that the session was down or birdy-ng wasn’t running.
- BIRD only reports filtered routes for channels with `import keep filtered`.
  Without it, the metric is hidden.
- Readings are written to the database every five minutes and on a normal stop.
  A crash can lose the last few minutes.

An open page updates every minute from birdy-ng’s last poll. The route browser
doesn’t reload on its own. Interval and retention are set under
[Settings → Monitoring](SETTINGS.md#monitoring).

Below the chart is one row per channel (IPv4, IPv6) with its table, import
and export filter, route counts and how much of the import limit is used. Below
that, the route browser has three tabs:

| Tab | Shows |
| :--- | :--- |
| Imports | Routes BIRD accepted from this peer. |
| Exports | Routes that pass the current export policy for this peer. |
| Rejected on export | Routes rejected by that policy. |

For a missing prefix, compare *Exports* and *Rejected on export*. A route
in *Exports* doesn’t prove the neighbor received it. Check the neighbor’s
imports, particularly after a soft reconfigure.

### Reload routes

After a filter change outside birdy-ng, or if a table looks incomplete, you can
exchange the routes of a session again. The session stays up and the
configuration doesn’t change.

| Button | BIRD command | Effect |
| :--- | :--- | :--- |
| Request routes (in) | `reload bgp in NAME` | Asks the neighbor to send its routes again. |
| Resend routes (out) | `reload bgp out NAME` | Sends your routes to the neighbor again. |
| Both | `reload bgp NAME` | Does both. |

The buttons are above the channels on the session page. In Adaptive, the peer
list has the first two as arrows. They appear only while the session is up and
not in read-only mode.

Requesting routes needs a neighbor that supports route refresh. If BIRD skips a
part, birdy-ng shows its reason. With an `import table`, BIRD still asks the
neighbor instead of using the stored copy. A full table causes load on both
routers, so reload such sessions one at a time.

The *Soft reload* option on [apply](CONFIGURATION.md#apply-and-rollback) already
refreshes the routes for changed filters.

### Timeline

Compare session transitions, flaps, prefix-limit events and BIRD outages
with configuration changes. The audit trail keeps operator actions and the
account responsible. Other events expire after `--event-retain` (90 days
by default).

### Diagnostics

*Looking Glass → Diagnostics* runs `ping` or `traceroute` on the local
router. It requires the corresponding tool and `--netdiag` (on by default).
The selected remote instance cannot run these commands for you.

### Metrics and health

| Endpoint | What to check |
| :--- | :--- |
| `/healthz` | `birdReachable` reports the last poll’s result. Check `lastPollUnix` for its age. |
| `/metrics` | Prometheus metrics. Returns 403 until you [restrict the access list](SECURITY.md#ip-allow-list-and-metrics). |

Neither endpoint requires a login. A successful HTTP response from
`/healthz` alone doesn’t tell you whether BIRD answered the poll.

## Looking Glass

Select the router first. The *Routes* tab queries its BIRD daemon directly.

| Query | Input | Use it to |
| :--- | :--- | :--- |
| Prefix / IP | `203.0.113.0/24` or an address | Compare the routes BIRD holds for it. |
| Origin AS | `64496` | See what a network originates. |
| Intermediate AS | `64500` | Find routes that cross a transit. |
| Imported | Peer name | List routes accepted from the peer. |
| Exported | Peer name | Check what passes the export policy. |
| Rejected on export | Peer name | Find routes the policy rejects. |

`203.0.113.0/24` has seven routes in this example: from a private peer, two
transit providers, two IX route servers and over iBGP from R2 and R3. In the
prefix lookup, compare *Best*, *Pref* and *Next hop* to see why BIRD chose one.
The AS-path trace draws the same routes:

[![AS-path trace of 203.0.113.0/24 with the selected path highlighted](screenshots/looking-glass-dark2.png)](screenshots/looking-glass-dark2.png)

Run the same lookup with *Exclude transit ASN* set to `64510` to look for
alternatives. This option applies only to prefix and IP queries.

Use *Address family* to restrict the query to IPv4 or IPv6. The route type,
protocol and best-path filters above the results act on the current page.

## Network Lookup

Looks up an AS number, an AS-SET or a prefix in public registries. Nothing on
the page changes your router. Choose the services under
[Settings → Lookups](SETTINGS.md#lookups).

| Panel | Query | Shows |
| :--- | :--- | :--- |
| PeeringDB | AS | Peering policy, prefix limits, AS-SET and every exchange with its addresses. *bilateral only* means that the network doesn’t use the route server there. |
| Registration and contacts | AS | Holder and the admin, technical and abuse contacts the registry publishes. |
| IRR Explorer | AS, AS-SET, prefix | Prefixes in BGP, IRR and RPKI with problems first, or the members of an AS-SET. Also lists the AS-SETs that contain the network. |

[![Network Lookup for AS2856 with its PeeringDB entry and exchange addresses](screenshots/lookup-dark1.png)](screenshots/lookup-dark1.png)

In Adaptive, *New peer*, *New prefix set* and *New AS set* open the form with
the values filled in. An exchange address that one of your peers already uses
links to that peer.

Answers stay in memory for ten minutes. *old data* names registries that IRR
Explorer hasn’t updated for three days or more. Objects registered there since
then are missing.

## AS-path trace

The *AS-path trace* tab draws the paths behind a query. Use it to see where
paths converge before you act on one transit.

| Field | Meaning |
| :--- | :--- |
| Query type | *Prefix / IP* includes a route list. *ASN* traces routes originated by that AS. |
| Transit ASN | Optional. Applies to an ASN query only. |
| Routing table | Defaults to BIRD’s own tables. Pick a table such as `master4`. |

R1 holds 13 paths to AS2856 through AS5400. Select a link in the graph to list
the routes that use it. *Best only* hides everything BIRD didn’t select. *Fit*
and *Expand* resize the graph.

[![AS-path trace from R1 to AS2856 through AS5400, with best and alternative paths](screenshots/looking-glass-dark1.png)](screenshots/looking-glass-dark1.png)

Dotted links show BGP sessions. A route server or iBGP neighbor can appear
here without adding its ASN to the path. Select the session and compare it
with the first AS in `AS_PATH`. The [mesh example](LABS.md#where-did-the-route-server-go)
shows this with AS64505. The graph groups AS sets and confederation segments.

A trace displays at most 500 matching routes. If the result is truncated,
choose a routing table or narrow an ASN trace to one transit.

## RPKI

Open **RPKI** to see the RTR feeds that fill BIRD’s ROA tables. Each feed
shows the RTR version, session ID, serial, the imported, exported and
preferred counts per channel and how long the serial has been unchanged.

A successful refresh can leave the serial unchanged. If one feed looks
stale, compare its imported counts and serial with another router using the
same cache. The corresponding Prometheus metrics are:

```text
birdy_rpki_roas
birdy_rpki_serial
birdy_rpki_serial_unchanged_seconds
birdy_rpki_feed_established
```

### Policies

In Adaptive, follow `roa_check()` through your functions and filters under
*Policies* and read the invalid branch to see whether it tags or rejects. In
Native, *Which policies validate* on the RPKI page lists each policy’s
validation mode and the peers using it.

In Adaptive, a new RTR session needs an existing `roa4` or `roa6` table.
Removing a server leaves the tables and filters in place. If no server
feeds a table, the checks return unknown once its data expires.

### Dry run

In Native, set the relevant policy to *log only*, apply it and
check the RPKI page. The dry run counts routes carrying `RPKI_INVALID`
across all log-only policies, grouped by table. Review the prefix, source
protocol and AS path before switching a policy to *reject invalid*.

For an Adaptive policy that uses its own marker, inspect the function and
the routes it tags. See the [IPv4 and IPv6 example](LABS.md#what-happens-to-an-invalid-route).

### Import what BIRD already runs

In Native, *RPKI → Import from BIRD* lists running sessions without a model
entry. Check the proposed endpoint and timers. Missing intervals use the
model defaults. SSH and TCP-MD5 sessions aren’t eligible for import.

Import updates the model only and works in read-only mode. On a writable
local Native instance, *Restart* reconnects one RTR session without
restarting BGP.

### RTR version

If an RTR cache fails to negotiate down from version 2, set *Highest RTR
version* to `1` on the Native server entry. This renders `max version 1;`.
Leave it unset for normal negotiation.

## BMP monitoring

A [BMP](https://www.rfc-editor.org/rfc/rfc7854) station streams session data
to a collector. The BIRD build must include BMP support. Check the candidate
with `bird -p` under *Changes*.

| Field | Meaning |
| :--- | :--- |
| Station address | The collector’s IP address. A hostname isn’t accepted. |
| Port | TCP port of the collector. `1790` by convention. |
| Pre-policy routes | What a peer sent, before your import filters. Needs `import table` on the peer's channel. |
| Post-policy routes | What survived the import filters. |
| Send buffer limit | Queue for a slow collector, in MB. An empty field uses BIRD’s default (1024). |

Enable both views to compare routes before and after import filtering.
With both off, the collector still receives session state, but no
routes. If the send buffer fills, BIRD reconnects the station.

In Adaptive, editing an existing station changes its address, port and
buffer limit. The `monitoring rib in` statements stay as written. In Native,
disabling a station removes it from the generated configuration.

## Alerts

Under *Settings → Alerts*, add a Slack, Discord, SMTP or JSON webhook
destination. Save it and select *Test* to check delivery.

| Group | Events |
| :--- | :--- |
| Sessions | Session down, session recovery, flap, import limit, prefix drop |
| BIRD | BIRD unreachable, with its recovery |
| Configuration | Config applied, config reverted |
| Remote routers | Remote instance down, remote instance recovery |

Leave the filter empty to receive every event, including configuration
drift and IRR refresh notices. Those two events have no individual checkbox.
Drift checks compare files on disk with the configuration Native last wrote.

| Setting | Default | Effect |
| :--- | :--- | :--- |
| `--alert-cooldown` | `5m` | Holds repeats for the same session or remote. The latest state is sent when the window closes. `0` disables. |
| `--prefix-drop-ratio` | `0.5` | Prefix drop fires when imports fall to this fraction of the previous poll. `0` disables. |
| `--drift-check-interval` | `30s` | How often to compare `bird.conf` with what birdy-ng applied. `0` disables. |

## Remote control

> [!IMPORTANT]
> In *System → Instances* the field is labeled *Read-only API token*.
> A token for a writable router can authorize changes. Set `--read-only`
> **on the target** for monitoring only. The central panel’s flag protects
> its own BIRD instance.

1. On the target, generate a token under [Settings → General](SETTINGS.md#remote-dashboard-access).
2. Allow the central panel’s address in the target’s [access list](SECURITY.md#ip-allow-list-and-metrics).
3. On the central panel, open *System → Instances*. Enter the target’s
   HTTPS URL and token, test the connection and add the instance.
4. Select the router in the top bar. Check its name before opening *Changes*.

| Page | Remote |
| :--- | :--- |
| Dashboard, timeline, peer list, peer detail and routes | Yes |
| Looking Glass (Routes and AS-path trace) | Yes |
| RPKI and BMP | Yes, view only |
| Policies, prefix and AS sets, communities, static routes, templates | Yes, view only |
| Changes and apply history | Review on all supported targets. Apply, confirm and roll back on writable targets. |
| Diagnostics, settings, backups, library edits, RPKI restart, session enable, disable and reload | No, local only |

The token is valid only on the router that issued it. Older instances that
lack the remote apply API remain view-only. The central panel stores the
token in its database, so protect [backups](SETTINGS.md#backups-and-restore)
as you would the original token.

### Apply from the central panel

Select the router and open **Changes**:

1. Read the router’s redacted diff, `bird -p` result and the sessions the
   candidate would remove.
2. Choose soft or hard reload and acknowledge listed risks if needed.
3. Select **Apply**. The target checks and writes its own candidate and
   starts BIRD’s rollback timer.
4. Confirm or roll back within the router’s `--apply-timeout`.

If the candidate has changed since your preview, the target rejects the
apply because the hashes differ. Confirm and rollback refer to that specific
pending apply. Switching routers while a form is open invalidates the form.

This works in both [configuration modes](CONFIGURATION.md#configuration-modes).
See [Apply and rollback](CONFIGURATION.md#apply-and-rollback) for the timer
and what a soft reload does.

### Change a neighbor address

An Adaptive peer with its own `neighbor` line shows a pencil on the remote
peer list. Enter a single IPv4 or IPv6 address. The router stages the new value in
its draft and reports the draft revision. The change doesn’t reach BIRD
yet. Review it under **Changes**, then apply and confirm it as above.

Remote edits require a writable Adaptive target that supports peer changes.
The address must be declared on the peer itself, not inherited from a
template. Resolve any pending apply before editing the peer again.

Adoption and configuration mode changes remain local to the target.
