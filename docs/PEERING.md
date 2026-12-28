<div align="center">

[Home](../README.md) · [Installation](USAGE.md#3-installing-birdy-ng) · [User guide](USAGE.md) · [Features](FEATURES.md) · [Labs](LABS.md) · [Secure deployment](SECURITY.md)

</div>

# Peering and routing policy

- [Peer parameters](#peer-parameters)
- [Channel rules](#channel-rules)
- [Policy parameters](#policy-parameters)
- [Library](#library)

| [Mode](CONFIGURATION.md#configuration-modes) | Peer configuration | Routing policy |
| :--- | :--- | :--- |
| Adaptive | [Existing BGP blocks](#adaptive-peer-fields) and templates | [Channel rules](#channel-rules), named filters and functions |
| Native | [Peer parameters](#native-peer-fields) in the model | Reusable [policy chains](#policy-chains) |

## Peer parameters

### Adaptive peer fields

Open a peer to see which values come from the peer block and which come
from a template. An IPv4 session can carry both IPv4 and IPv6 channels.
Check each channel separately.

| Section | Examples |
| :--- | :--- |
| General | Name, template, description, source and neighbor address, local and remote AS |
| Connection | Multihop, passive, BFD, TTL security, password, timers, graceful restart |
| Interface | Interface, onlink, check link, strict and free bind |
| Routing | BGP role, route reflector client, cluster ID, route server client, enforce first AS, deterministic MED, allow local AS |
| IPv4 or IPv6 channel | Import and export filters, limits, next hop self, keep filtered |

**Default** means the peer block doesn’t state the option. The template’s
value applies, or BIRD’s own default if the template states none. Choosing
**Default** for an option the block states removes that statement.

In a channel tab, the **Import** and **Export** tiles name the policy in
each direction. Select a tile to edit that policy below it.

The form hides options BIRD rejects for the session, such as a BGP role on
iBGP or a route reflector client on eBGP. If birdy can’t tell the two apart
from the AS numbers, it shows them all.

The fields available depend on the block. Leave **Local AS** empty to use the
one from the template. If the template sets none, it is required. See
[Builders](CONFIGURATION.md#builders) for an example.

### Native peer fields

Native generates one `protocol bgp` block per peer. The neighbor address
determines the channel family. Changing the role clears settings that no
longer apply, such as route reflection on an eBGP session.

### Identity and transport

| Parameter | Notes |
| :--- | :--- |
| Name | Up to 55 letters, digits or underscores. Start with a letter or underscore. |
| Description | Rendered as the protocol description. |
| Enabled | Off renders `disabled;` on apply. The session stops connecting and no longer raises down or flap alerts. |
| Import limit | Maximum accepted prefixes. `0` disables the limit. Actions: `warn`, `block`, `restart`, `disable`. |
| Export limit | Limit on prefixes advertised to the peer. `0` disables the limit. Actions: `warn`, `block`, `restart`, `disable`. BIRD 3.3.4 treats this as experimental; a reload can temporarily exceed the limit. |
| Neighbor address | IPv4 or IPv6, without a `%zone`. For a link-local address, enter the interface in **Interface** (up to 15 characters). |
| Local address | Same family as the neighbor. Blank lets BIRD choose. |
| Tunnel endpoint | Outer address of a GRE, WireGuard or IPsec session. |
| Remote AS | 1 to 4294967294, excluding AS23456 and AS65535. |
| Multihop TTL | `0` for a direct peer, otherwise 1 to 255. Rendered only when above 0. |
| Passive | Wait for the peer to connect. |
| MD5 password | Masked in the UI. Blank on the edit form keeps the stored value. Quotes and line breaks are rejected. |

### Role

The role decides whether the session is eBGP or iBGP and which tag the import
filter stamps on every route it accepts.

| Role | Session | Tag added on import |
| :--- | :--- | :--- |
| Upstream | eBGP | `FROM_UPSTREAM`, `(ASN, 1, 1000)` |
| IX peer | eBGP | `FROM_IX`, `(ASN, 1, 2000)` |
| Customer | eBGP | `FROM_CUSTOMER`, `(ASN, 1, 3000)` |
| iBGP | iBGP | None. Routes keep the tag from the edge router. |

ASN is your local AS. Export policies select routes by these tags, so you can
announce what your customers sent without listing their prefixes.

On every eBGP import, birdy-ng first deletes any large community from your own
ASN. A peer cannot fake a tag by sending it. On iBGP it keeps them, because
the far router needs them for its own export decisions.

### eBGP safeguards

| Parameter | Notes |
| :--- | :--- |
| RFC 9234 role | Advertise a local role of `customer` to an upstream, `provider` to a customer or `peer` to an IX peer. |
| Require first AS | Match the first AS against the neighbor ASN. Disable for transparent IX route servers. |
| Origin peer only | Require the peer’s ASN at the end of the path. For downstreams, use an [origin AS set](#reject-rules) instead. |
| GTSM | Enables `ttl security`. Set the multihop TTL to match the path. |

Check the negotiated role before changing an established session. A role
conflict can prevent it from coming back up.

### eBGP route transforms

| Parameter | Notes |
| :--- | :--- |
| Import communities | Added to each accepted route. Runs before the import policies and before the role tag. |
| Export communities | Added to every announced route. |
| AS-path prepend | 0 to 10 extra copies of your AS on export. BGP adds its own copy as well, so a value of 2 gives three copies in total. |
| Drain | See [Draining a peer](#draining-a-peer). |

Both community fields take one entry per line or comma-separated. An entry is
a name from the [library](#communities), a standard community `ASN:value`, or a
large community `ASN:x:y`. Lines may carry `#` comments.

#### Draining a peer

Drain prepares a session for maintenance without disabling it. On import it
sets `bgp_local_pref = 0` after the policy chain. A policy that sets a
local preference cannot undo it. On export it adds `GRACEFUL_SHUTDOWN`
(`65535:0`, RFC 8326) before everything else.

### iBGP options

| Parameter | Notes |
| :--- | :--- |
| Next-hop-self | On by default. If disabled, check that internal routers can resolve the external next hop. |
| Route reflector client | Renders `rr client`. See [cluster ID](SETTINGS.md#router-identity). |
| Export fallback | `all` (default) or `none`. Applies only without an export policy. |

For a session over a tunnel, check how the router reaches the [outer
endpoint](SETTINGS.md#tunnel-sessions) before accepting a default route.

### Session timing and restart

| Parameter | Notes |
| :--- | :--- |
| BFD | Renders `bfd;`. Needs a BFD-capable path. |
| BFD interval, multiplier | Interval 10 to 10000 ms, multiplier 1 to 255. `0` keeps BIRD’s defaults. Both are ignored while BFD is off. |
| Graceful restart | `aware` (default, writes nothing), `on`, or `off`. |

BFD negotiates timers with the neighbor. With matching settings at both
ends, 100 ms × 5 gives a 0.5 s detection time; 300 ms × 10 gives 3 s.
Sessions sharing a BFD neighbor can share timers.

### Policy chains

| Direction | Composition | With no chain |
| :--- | :--- | :--- |
| Import | AND. A route must survive every policy, in order. A policy permit does not end the chain: later policies and the drain transform still run, and the channel accepts after the chain. | eBGP: peer safeguards and tagging still apply. iBGP: `import all`. |
| Export | The first accept or explicit rejection ends evaluation. | eBGP: `export none` (RFC 8212). iBGP: per **Export fallback**. |

A policy carries no direction of its own. The chain assignment is the
explicit use, so the same policy can stand in both chains of one peer.

### Cloning and templates

Clone copies the role, chains, limits and transforms. It drops name, addresses,
AS number and password. A clone of a linked peer links to the same template.
For which fields a template owns, see
[Peer templates](CONFIGURATION.md#peer-templates).

## Channel rules

In Adaptive, choose *Numbered chain* for import or export on a channel.
Other choices include `all`, `none` and named filters. For a template,
check the [builder](CONFIGURATION.md#builders) or edit its BIRD block.

The first matching rule accepts or rejects the route. If no rule matches,
*Default* decides.

### Conditions

A rule can require all or any of its conditions, and each can be negated.

| Condition | Matches |
| :--- | :--- |
| Function | A function in your config. |
| Prefix set | `net ~ SET`. |
| Prefix length | A length window. |
| AS path length | `bgp_path.len`. |
| AS path mask | A path pattern. |
| AS set anywhere in path | `bgp_path ~ SET`. |
| AS at path position | A set or ASN for the first AS, last (origin) AS or last non-aggregated AS. |
| Community match | A standard or large community. |
| Route source | One or more of 16 route source constants. |
| Expression | A free BIRD expression. |

Named filters offer three more: an exact prefix, RPKI origin validation
(`roa_check`) and ASPA path validation. The [function
builder](CONFIGURATION.md#adaptive-a-function) has its own, longer list.

For example, selecting both static and BGP sources renders
`source ~ [ RTS_STATIC, RTS_BGP ]`.

### AS-path expressions

| Expression | Matches |
| :--- | :--- |
| `bgp_path ~ [= 65000 =]` | A path with exactly one element, AS 65000 or an AS set containing it. |
| `bgp_path ~ [= * 65000 * =]` | AS 65000 anywhere. Enter `* 65000 *` in the mask field. |
| `bgp_path ~ AS_SET` | Any AS in the path is a member of `AS_SET`. |
| `bgp_path.first = 65000` | First AS. Works on both directions. |
| `bgp_path.last = 65000` | Origin AS. |
| `bgp_path.last_nonaggregated = 65000` | Last AS before a trailing AS set. |

- On export the filter sees the path before BGP prepends your AS, so a
  locally originated route has an empty path.
- `first` is `0` for an empty path or one that does not start with an
  `AS_SEQUENCE`. `last` is `0` if the path ends in an AS set.
- On import, **Remote AS** is only a starting value for First AS. You can
  choose any ASN or set.

### Actions

Import and export rules offer the same actions:

| Group | Actions |
| :--- | :--- |
| Communities | Add, delete, keep only or clear. Separate for standard, extended and large communities. |
| Route attributes | Local preference, preference, MED, IGP metric, BGP next hop, BGP origin, remove an attribute, blackhole |
| AS path | Prepend, delete ASNs |
| Function | Call a function |

BIRD accepts all of them in both directions, but not all have an effect.
A neighbor in another AS never sees your local preference, for example.

Actions run before an accepting rule or an accepting default returns.
Rejecting rules on a channel have no actions.

An attribute takes a number or a change of its own value, such as
`bgp_local_pref + 10`. A called function can itself accept or reject the
route. The rules after it then no longer run.

Rules of named filters can do more. *Continue* runs the actions and leaves the
decision to the next rule. **Add action** below the rules creates a continuing
rule without conditions. It shows *Always* and runs for every route. Named
filters can also run actions before a rejection and log a message.

### Existing filters

The builders read inline filters and `where` expressions as numbered chains
when the logic fits ordered rules and a default. Unchanged filters keep their
text. Use **BIRD block** for anything the rule editor cannot represent, such
as `case` or `print`. For rules that continue, use a named filter instead of an
inline one.

### RPKI in rules

For a rule that rejects when a function returns true, check the function’s
return value first. A function that only tags invalid routes and returns false
never triggers the rule. The example below returns true for invalid routes and
requires a populated ROA table.

### Examples

Import: reject RPKI-invalid routes, your own prefix and paths longer than 64.
Tag the rest and accept them.

```bird
router id 192.0.2.1;
roa4 table r4;

function is_rpki_invalid_v4() -> bool {
  return roa_check(r4, net, bgp_path.last) = ROA_INVALID;
}

function is_own_prefix_v4() -> bool {
  return net = 203.0.113.0/24;
}

protocol bgp example_import {
  local as 65000;
  neighbor 192.0.2.2 as 65001;
  ipv4 {
    import filter {
      if (is_rpki_invalid_v4()) then reject;
      if (is_own_prefix_v4()) then reject;
      if (bgp_path.len > 64) then reject;
      bgp_community.add((65000, 300));
      accept;
    };
    export none;
  };
}
```

Export: announce only the example prefix, tag it and prepend AS 65000 twice,
on top of the normal eBGP prepend. Reject everything else.

```bird
router id 192.0.2.1;

function ok_v4() -> bool {
  return net = 203.0.113.0/24;
}

protocol bgp example_export {
  local as 65000;
  neighbor 192.0.2.2 as 65001;
  ipv4 {
    import none;
    export filter {
      if (ok_v4()) then {
        bgp_community.add((65000, 300));
        bgp_path.prepend(65000);
        bgp_path.prepend(65000);
        accept;
      }
      reject;
    };
  };
}
```

## Policy parameters

A native policy is a reusable rule set with no import or export direction of
its own. The channel assignment is the explicit use: attach it to a peer's
import or export chain, and the same policy can stand in both. A rule keeps
its action wherever the policy is assigned; the policy does not change
meaning because it is called from the other chain.

An import chain accepts a route unless a policy rejects it. An export chain
announces a route once a policy accepts it and rejects what is left. Put a
bogon veto before any rule that could accept a route.

A policy renders one function per address family (`NAME_v4()`, `NAME_v6()`).
Set **Families** to IPv4 or IPv6 to limit that. A peer skips policies that
are not rendered for its channel.

### Reject rules

| Parameter | Notes |
| :--- | :--- |
| Default route | `reject`, `accept`, `only`, or no rule. `accept` and `only` permit the default route at the end of the policy; on an import chain later policies still run. `only` rejects everything that is not `0.0.0.0/0` or `::/0` and ignores the length window. |
| Prefix length | Minimum and maximum, per family (0 to 32, 0 to 128). `0/0` is no bound. The default route is exempt when it is accepted. |
| Reject bogon prefixes | Rejects prefixes in `BOGONS_V4` or `BOGONS_V6`. Edit these under Settings. |
| Accept only from set | Rejects anything outside a prefix set. A disabled set or a set of the other family rejects everything. |
| Accept only from AS set | Rejects a route whose origin AS (`bgp_path.last`) is not in an AS set. |
| RPKI ROV | `off`, `log`, or `reject`. See [below](#rpki-validation). |
| Max AS-path length | 1 to 255, `0` to skip. |
| Reject own ASN | Rejects a path containing your AS. |
| Bogon ASNs | `off`, `all`, or `except_private`. Ranges come from Settings. |
| Local preference | Sets `bgp_local_pref` when above 0. The last policy that sets it wins. |
| Accept blackhole | See [below](#blackhole-requests). |

#### RPKI validation

With `reject`, the policy drops RPKI-invalid routes. With `log`, it adds
`RPKI_INVALID` (`ASN:2:1`) instead. Other checks still apply.
Validation requires at least one enabled RTR server. See the [dry run](OPERATIONS.md#dry-run).

#### Blackhole requests

With Accept blackhole, a host route (`/32` or `/128`) tagged with `65535:666`
(RFC 7999) becomes a discard (`dest = RTD_BLACKHOLE`). It is only honoured if
the peer's import chain contains at least one policy with an Accept-only
prefix set, because that set is the only record of which addresses the peer
may null-route. Without it the option does nothing.

The request must pass every policy in the peer's import chain. Prefix-length
bounds and RPKI do not apply, since a ROA rarely covers a host route. An
allow-list is read as "inside one of these prefixes", not as a pattern match.

### Permit rules

A policy with no permit rule permits nothing; attach it beside a policy that
does if you only want its reject rules in the chain. For receive-only eBGP,
leave the export chain empty. For iBGP, also set *Export fallback* to `none`.

| Parameter | Notes |
| :--- | :--- |
| Announce everything | Accepts every route. Ends the policy. |
| Announce default | Accepts `0.0.0.0/0` or `::/0`. |
| Announce sets | Accepts prefixes in the chosen sets of the matching family. A disabled set is skipped. An empty set permits nothing and lint says so. |
| Announce from upstream, IX, customer | Accepts routes carrying the matching [role tag](#role). |

### Community match

Match routes carrying one community and choose the action stored with the
policy: reject the route or accept it. The same match means the same thing
in an import and in an export chain. A single name or literal.

### Starter pack

A fresh install seeds these policies. Adjust them or attach your own sets.

| Policy | Typical chain | Behavior |
| :--- | :--- | :--- |
| `IMPORT_SANITY` | Import | Reject default, bogons, own AS in path and paths over 64. Lengths: IPv4 /8 to /24, IPv6 /12 to /48. |
| `IMPORT_SANITY_PRIVATE_AS` | Import | As above, but allows private ASNs. |
| `IMPORT_DEFAULT_ONLY` | Import | Default route only. Rejects paths containing your own ASN. |
| `EXPORT_OWN` | Export | Uses the seeded `ANNOUNCE_V4` and `ANNOUNCE_V6` sets. Fill them with your aggregates. |
| `EXPORT_FULL_TABLE` | Export | Full table except the default route and bogon prefixes, for a transit customer. |
| `EXPORT_DEFAULT_ONLY` | Export | Default route only. |
| `EXPORT_OWN_AND_CUSTOMERS` | Export | Customer routes and your announcement sets. |
| `EXPORT_DOWNSTREAM` | Export | Default, IX peers and customers, plus any sets. |

## Library

The following options apply to Native. For file-based objects, see
[Library in Adaptive](#library-in-adaptive).

### Prefix sets

A set is a named list of prefixes. An entry takes an optional suffix: `+`,
`-` or `{low,high}`. The range must start at or above the prefix length and
end within the family's bit length. Entries with host bits set are rejected.

| Setting | Notes |
| :--- | :--- |
| Family | IPv4 or IPv6. A set never applies to the other family. |
| Originate | Install static anchors for the prefixes as `blackhole`, `unreachable` or `prohibit`. The export policy still controls announcements. |
| IRR source | An IRR AS-SET to expand with `bgpq4`. |
| Auto-refresh | Refresh the model daily by default. Review the diff before applying. An empty expansion keeps the previous list. |
| Disabled | Omit both the `define` and the generated static protocol. |

A disabled set does not break the parse, because policies drop the reference.
An export policy stops announcing it. An import allow-list fails closed and
permits nothing. Lint flags both. Bogon sets cannot be disabled, renamed or
deleted. The generated filters name them directly.

### AS sets

Pair a set of AS numbers or ranges with a prefix set on an import policy.
The prefix set limits the address space; the AS set limits the origins.

- **Expand from IRR** fills the members for review. **Auto-refresh** and
  **Refresh now** update the model only.
- Hand-written notes on a member survive a refresh.
- An empty expansion is treated as a failure and the previous members stay,
  because an empty set would reject every route. An AS set cannot be saved with
  no entries.

### Communities

A named community is a standard value `ASN:value` or a large value `ASN:x:y`.
Each one renders as a BIRD `define`.

- Use the name in a peer's import or export communities or in a policy's match
  community, mixed with literals. The config reads `bgp_community.add(NAME)`
  instead of a tuple.
- A community cannot be renamed or deleted while a peer, peer template or
  policy refers to it.
- A name cannot be one that birdy-ng or BIRD already defines.
- `BLACKHOLE` (`65535:666`, RFC 7999) and `GRACEFUL_SHUTDOWN` (`65535:0`,
  RFC 8326) are seeded.
- The generated `FROM_UPSTREAM`, `FROM_IX`, `FROM_CUSTOMER` and `RPKI_INVALID`
  defines are not library entries.

### Static routes

| Setting | Notes |
| :--- | :--- |
| Prefix | One route per prefix. Host bits must be clear. |
| Action | `via`, `blackhole`, `unreachable`, `prohibit`. |
| Next hop | Required for `via`, same family as the prefix. Must not lie inside the route's own prefix, since it would resolve through itself. |

In Adaptive, one form covers a whole `protocol static` block with IPv4, IPv6 or
ROA entries. A ROA entry has a prefix, a maximum length and an origin AS. Blocks
with Flowspec, ASPA or MPLS routes open as BIRD code.

A static route is not a prefix set. Filters match against sets, while static
routes live in the routing table. Whether they reach the kernel is set under
[Kernel routing](SETTINGS.md#kernel-routing).

### Library in Adaptive

Adaptive edits the definitions that exist in your files, so the Native
features below do not apply.

| Native | Adaptive |
| :--- | :--- |
| IRR expansion | [Fill from IRR](#fill-from-irr). |
| Auto-refresh | Not offered. The set does not remember its AS-SET. |
| Originate | Not offered. Use a static route. |
| Disable | Not offered. A define has no disabled state in a config file. |
| Seeded communities | Only what your files define. |

Renaming a prefix set, an AS set or a community also changes every place in
your files that uses the name. Birdy refuses a new name that is already taken.

#### Fill from IRR

The form of a prefix set or an AS set can look up an AS-SET or AS number with
`bgpq4`. birdy-ng shows which entries are new and which the IRR does not list.

- **Replace list** takes over the result. **Only add new** keeps every
  existing entry. Neither writes anything until you stage the form.
- A prefix set holds one address family, so choose IPv4 or IPv6 first.
- An unknown name or an empty answer is an error and leaves the list alone.
- At most 100,000 entries can be taken over.

Without `bgpq4`, the form asks you to install it. The field is hidden while
[IRR expansion](SETTINGS.md#lookups) is off.

The [Adaptive builder](CONFIGURATION.md#builders) uses the sets and ROA
tables declared in your files. For role-based exports, enter the community
that your import filter adds to those routes.
