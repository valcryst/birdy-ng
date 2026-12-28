<div align="center">

[Home](../README.md) · [Installation](USAGE.md#3-installing-birdy-ng) · [User guide](USAGE.md) · [Features](FEATURES.md) · [Labs](LABS.md) · [Secure deployment](SECURITY.md)

</div>

# Settings and account

| Where | Settings |
| :--- | :--- |
| General | [Router identity](#router-identity) · [Kernel routing](#kernel-routing) · [Backups and restore](#backups-and-restore) · [Remote access](#remote-dashboard-access) |
| Routing policy | [Bogons](#bogon-lists) · [Advanced: raw configuration](#raw-configuration) |
| Monitoring | [Polling and route history](#monitoring) |
| Lookups | [Outside services](#lookups) |
| Administration | [Access control](#access-control) · [Alerts](OPERATIONS.md#alerts) · [Updates](#updates) |
| Personal preferences | [Theme and navigation](#theme-and-navigation) · [Your profile](#your-profile) |

## Router identity

In **Settings → General**, Native uses the following values to generate the
configuration. Changes take effect on [apply](CONFIGURATION.md#apply-and-rollback).

| Field | Use |
| :--- | :--- |
| Router label | Identifies this router in alerts. The dashboard still shows the system hostname. |
| Router ID | IPv4 notation, for example `192.0.2.1`. |
| Local ASN | Used in `LOCAL_ASN` and the AS-path loop check. |
| Reflector cluster ID | Optional. Defaults to the router ID. |

In Adaptive, *From your config files* shows the router ID and local ASN
birdy-ng could identify. The form below it only has the router label and the
local ASN for the dashboard; the other fields are Native only. If it shows *not proven*, check the reason beside
the field. Saving the form doesn’t rewrite your router ID or `local as`
statements.

## Kernel routing

In **Native**, set kernel export separately for IPv4 and IPv6 under
*Settings → General*. In **Adaptive**, edit the kernel protocols in your
own files. The page hides the settings below there.

> [!WARNING]
> With *Install IPv4 BGP routes* or *Install IPv6 BGP routes* on, a full-table feed can put an
> entire Internet routing table into the Linux FIB. Check available memory
> before enabling it.

| Source address | Install BGP routes | Routes exported to the kernel |
| :--- | :--- | :--- |
| Blank | Off | None (fresh installation) |
| Set | Off | Static routes with the preferred source |
| Blank | On | Static and selected BGP routes |
| Set | On | Static and selected BGP routes, with the preferred source |

Static routes include originated aggregates and [library routes](PEERING.md#static-routes).
The generated protocols use `import none`. These settings don’t enable IP
forwarding or change the host firewall.

When upgrading from a version that generated `export all`, the migration
enables BGP route installation for both families. Check both switches on
upgraded routers.

### Source address

Set *IPv4 source address* and *IPv6 source address* to a local address, usually an announced loopback.
birdy-ng sets `krt_prefsrc` on every exported route in that family. Linux
uses it for traffic originating on the router. If the address isn’t assigned
locally, Linux can refuse the route. Leave the field blank for kernel source
selection.

### Control-plane guard

The export filter excludes BGP prefixes that cover a configured peer address,
local session address, tunnel endpoint or kernel source address. For IPv4 it also
protects the router ID. The default routes `0.0.0.0/0` and `::/0` are exempt.

### Tunnel sessions

For GRE, WireGuard or IPsec, enter the remote outer address in *Tunnel
endpoint* on the Native peer form. Keep a host route to that address through
the underlay. Otherwise a default route learned over the tunnel can send
traffic to the endpoint back through the tunnel itself.

### Netlink receive buffer

If BIRD reports the following message during a burst of route changes,
the Linux FIB can lag behind BIRD until the next scan:

```text
Kernel dropped some netlink messages, will resync on next scan
```

*Netlink receive buffer* accepts 0 to 1024 MiB. Start with 16 to 64 MiB if
you see repeated overflows. Both kernel protocols use the same setting.

- A blank field or `0` keeps the host default (`net.core.rmem_default`).
- An explicit value uses `SO_RCVBUFFORCE`, so `net.core.rmem_max` doesn’t cap it.

## Monitoring

| Setting | Values | Effect |
| :--- | :--- | :--- |
| Poll BIRD every | 5, 10, 15, 30 seconds, 1 minute | Reads the protocol list and the details of every BGP session that is up. A longer interval means fewer queries, but session changes are noticed and alerted later. |
| Record route counts | Off, 1 minute, 5 minutes | Stores the counts of the last poll for the chart on the [peer page](OPERATIONS.md#peer-detail). Causes no extra queries. |
| Keep history for | 6 or 12 hours, 1, 3 or 7 days | Older readings are deleted every hour while birdy-ng runs. |

Changes apply at once, without a restart. Until you save this page, the
[server flags](CLI.md#birdy-server) apply.

## Lookups

Each service has its own switch. Queries leave from the router birdy-ng runs
on, so it needs access to the hosts below.

| Setting | Default | Host | Effect |
| :--- | :--- | :--- | :--- |
| IRR expansion | On | `rr.ntt.net`, TCP 43 | Fills [prefix sets and AS sets](PEERING.md#library) from an AS-SET with `bgpq4`. Off also stops the scheduled refresh in Native. |
| PeeringDB | On | `www.peeringdb.com` | [Network Lookup](OPERATIONS.md#network-lookup) and the peer form in Native. |
| Registration and contacts | Off | `data.iana.org` and the RDAP servers of the five regional registries | Holder and contacts in Network Lookup. |
| IRR Explorer | Off | `irrexplorer.nlnog.net` | Compares BGP, IRR and RPKI in Network Lookup. |
| IRR Explorer address | Blank | | Uses your own IRR Explorer instead of the public one. |

All hosts except the IRR server are queried over HTTPS. While
[`--bgpq4`](CLI.md#birdy-server) is `off` or `--peeringdb` is `false`, that
switch is locked.

## Bogon lists

Native filters reference the lists under **Settings → Bogons** directly.
*Restore defaults* replaces all three lists. Adaptive has no Bogons tab:
check the sets referenced by your own filters instead.

| List | Format |
| :--- | :--- |
| IPv4 prefixes | One per line. A trailing `+` also matches more specifics. |
| IPv6 prefixes | One per line. Rendered as `define BOGONS_V6`. |
| AS numbers | `64512` or `64512-65534`, optionally followed by `private` and a `#` comment. |

The *all except private* policy skips ranges marked `private`.

## Raw configuration

**Settings → Advanced** appends up to 64 KiB of BIRD configuration after the
Native sections. Use it for extra tables or protocols. Set BFD timers on
the peer instead of adding a second BFD protocol here.

Before saving, birdy-ng runs `bird -p` on the complete candidate. The
policy linter doesn’t inspect the raw block. Adaptive has no Advanced tab.

## Access control

Under **Settings → Access**, enter the client IPs or CIDRs allowed to
connect and the host names you use in the browser. Add your own address
before restricting access. Loopback remains available.

See [IP access and metrics](SECURITY.md#ip-allow-list-and-metrics) and
[reverse proxies](SECURITY.md#reverse-proxies) for the effect on monitoring
and client addresses.

### Sign-in limits

| Limit | Value |
| :--- | :--- |
| Failed attempts per client | 5 in 15 minutes trigger a 5-minute lockout. IPv6 clients are grouped by /64. |
| Concurrent password checks | 2 |
| Router-wide budget | 20 attempts, replenished at one per minute |

Loopback and addresses that signed in recently are never charged against the
router-wide budget. The profile page's password check uses the same limits.

## Backups and restore

Under **Settings → General → Database snapshots**, both download options
take a fresh SQLite snapshot.

| Download | Contents |
| :--- | :--- |
| Database only | A `.db` file with accounts, settings, model and history |
| Download backup bundle | ZIP with `birdy.db`, `MANIFEST.txt` and, in Native, a masked rendering of the configuration |

> [!IMPORTANT]
> In Adaptive, back up `bird.conf` and its includes separately. The bundle
> doesn’t contain them. In either mode, protect database downloads like
> credentials: they can contain BGP passwords, instance tokens and SMTP
> passwords.

| Automatic backup | Default location | When |
| :--- | :--- | :--- |
| Database | `/var/lib/birdy/snapshots` | Every 24 hours, newest 14 retained |
| BIRD configuration | `/var/lib/birdy/bird-backups` | Before apply |

The [server flags](CLI.md#birdy-server) control paths and snapshot retention.

### Restore

A restore replaces the database on the next birdy-ng restart. It does not
reload BIRD. Staging a restore is unavailable in read-only mode.

1. Under **Database snapshots**, choose a `.db` file and select *Stage restore*.
   birdy-ng validates it (SQLite integrity, schema version, at least one
   user). Limit: 64 MiB. A symlinked database path is refused.
2. Restart birdy-ng, for example `systemctl restart birdy`. On start it copies
   the current database, with its WAL, to `<db>.before-restore-<timestamp>`,
   then swaps in the staged file.

Check *Changes* against the running configuration before applying anything
from the restored database.

## Remote dashboard access

Under **Settings → General**, generate an instance token. Choose 30 days,
90 days (default), one year or no expiry. Copy the full token when it
appears. Later you can check expiry and last use or revoke it. Revocation
takes effect on the next request.

A token for a writable router permits [remote configuration changes](OPERATIONS.md#remote-control).
For monitoring only, start the target router’s birdy-ng with `--read-only`.

## Updates

**System → Updates** checks GitHub and caches the result for 15 minutes.
It never installs software. Changing the channel requires write access.

| Channel | Comparison |
| :--- | :--- |
| Stable releases | Installed version against the latest release |
| Development branch | [Embedded commit](USAGE.md#option-a-build-from-source) against the tip of `ng` |

## Theme and navigation

Under **Settings → Theme**, choose System, Light, Dark or NG Dark. The
account stores your theme and accent color. New accounts start with Dark and
the green accent. NG Dark uses gold and keeps your preferred accent for the
other modes.

The browser stores sidebar state, table density and dashboard columns.
Press `Ctrl+K` or `Cmd+K` to search pages and actions.

## Your profile

Open *Profile* from the avatar menu. Both changes require your current
password.

| Field | Requirements | Effect |
| :--- | :--- | :--- |
| Username | Up to 64 bytes, no spaces or control characters | Keeps you signed in |
| Password | 8 to 72 bytes, different from the current password | Signs out other sessions |
