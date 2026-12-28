<div align="center">

[Home](../README.md) · [Installation](USAGE.md#3-installing-birdy-ng) · [User guide](USAGE.md) · [Features](FEATURES.md) · [Labs](LABS.md) · [Secure deployment](SECURITY.md)

</div>

# Configuring BIRD with birdy-ng

- [Configuration modes](#configuration-modes)
- [Builders](#builders)
- [Peer templates](#peer-templates)
- [Preview and diff](#preview-and-diff)
- [Apply and rollback](#apply-and-rollback)
- [Adoption](#adoption)
- [History](#history)

## Configuration modes

Choose **Adaptive** to keep your existing files. **Native** (the default)
generates a complete configuration from the database. The choice applies
to the whole router.

| | Adaptive | Native |
| :--- | :--- | :--- |
| Save | Stage an edit against the current files | Update the database model |
| Apply | Write only the files the draft touches | Replace the configuration with `bird.conf` and `birdy.d/` |
| External edits | Invalidate a pending draft | Block replacement until [adoption](#adoption) |
| Policy lint | No | Yes |
| Reapply from history | No | Yes, for Native versions |

Set the mode at [first run](USAGE.md#4-first-run). The dashboard and
Looking Glass work in either mode, even with no peers in the database.

### Switching later

The web UI shows the mode but has no switch. Run the command on the router, as
the service account, with the same `--db` the server uses.

Check the current mode with `birdy config-mode`. To switch, choose one of
these commands:

| Command | Effect |
| :--- | :--- |
| `birdy config-mode adaptive` | Read the current files as the baseline. Repeat to refresh it. |
| `birdy config-mode native` | Show the masked replacement diff and ask you to type `native`. |

Neither command changes the files or reloads BIRD. Resolve any pending
apply first. See [CLI options](CLI.md#birdy-config-mode) for other paths.

## Adaptive

Open a configured peer to see which file declares it and which settings
come from a template. A read-only field means the editor can’t rewrite
that particular statement. You can still work on supported parts of the
same configuration.

### Drafts

Saving an edit adds it to the pending draft in the database. The source
files stay unchanged until apply.

| Situation | Result |
| :--- | :--- |
| Save a second change | It joins the same draft. A repeated save of the same peer replaces only the fields you changed. |
| The updater can't write one change | The whole draft is refused, with the file, line and reason. Nothing is partly written. |
| Someone edits the files | The draft is stale and can't be applied. Discard it and redo the change on the current files. |
| **Discard draft** on Changes | Deletes the stored draft only. No file or BIRD state changes. |

### Live session controls

*Enable* and *Disable* act on BIRD immediately. They don’t change the
draft or the files. A reconfigure or restart can restore the state declared
in the configuration. The two arrows next to them
[reload the routes](OPERATIONS.md#reload-routes) of a running session.

## Native

The model holds peers, policies, sets and infrastructure protocols. Each
apply regenerates the entry file and the contents of `birdy.d/`, including
one file per peer. Keep hand-written additions in the [raw configuration
block](SETTINGS.md#raw-configuration) rather than editing generated files.

To start with the sessions BIRD already runs, [import and review them](#adoption)
before replacing the existing configuration.

## Builders

### Adaptive: a session

Suppose `IX_RS` already defines your local AS, IPv4 channel and route
server policies. To add a neighbor using those settings:

1. Under *Peers*, select *Add peer* and choose the template `IX_RS`.
2. Name the session `RS1_V4`. Enter neighbor `192.0.2.1` and remote AS `64496`.
3. Leave the channel inherited. Check the destination file and the BIRD
   preview before selecting *Stage new peer*.

```bird
protocol bgp RS1_V4 from IX_RS {
  neighbor 192.0.2.1 as 64496;
}
```

To override a channel’s import or export policy, select a named filter or
build a [numbered chain](PEERING.md#channel-rules). The *BIRD block* mode
shows the whole declaration, name and `from` clause included, and writes it as
typed. BIRD checks it when you save.

To add a second session of the same kind, open an existing peer and choose
**Clone**. The copy keeps its channels and template. It leaves out an explicit
password, and refuses a source block it can't copy exactly, such as one with
TCP-AO keys.

### Adaptive: a policy

1. Under *Policies*, choose *Add filter* and select an import or export recipe in the builder. This selects the rules the builder offers, not a direction declared on the BIRD filter. Import or export is set when you attach the filter to a channel.
2. Start from a [preset](PEERING.md#starter-pack) or choose your own checks.
   Select IPv4, IPv6 or both. The builder generates one filter per family,
   named `NAME_v4` and `NAME_v6`.
3. Select the prefix and AS sets declared in your files. Check the preset
   notices: if a required set is missing, the corresponding check can be
   absent from the generated filter.
4. Choose a file BIRD reads after those definitions and before the peers
   that will use the filter. Review the generated code and stage the policy.

[![Rules of the filter import_ix_v4 with the BIRD code beside them](screenshots/policies-dark1.png)](screenshots/policies-dark1.png)

Existing filters open as numbered rules. This one rejects the default route,
unwanted prefixes and RPKI-invalid announcements. For all other routes it
deletes our own large communities, calls `learned_from()` and accepts.
Statements in front of the first `if` appear as a rule that always runs. A
filter that doesn’t fit numbered rules opens as BIRD code.

For RPKI in a generated filter, select a ROA table for each family. *Log only*
also needs a community to mark invalid routes.

Creating a filter doesn’t assign it to a peer. Select it on the peer’s
channel in the same draft or a later one. Before editing a shared filter
or function, check *Used by* to see who depends on it.

### Adaptive: a function

Under *Policies → Functions*, choose *Add function* or open an existing one. The
builder draws the function as a flow. Select a box to edit it, or a plus sign
to insert a rule. The BIRD code beside it follows your changes.

[![Function rule builder for is_rpki_invalid_v4 with the generated BIRD code beside it](screenshots/policies-function-dark1.png)](screenshots/policies-function-dark1.png)

| Rule | Use |
| :--- | :--- |
| If | One or more conditions joined with *And* or *Or*, with an optional *Else* |
| Case | Branches for RPKI origin or ASPA validation, route source, address family or your own expression |
| For each | Loop over a path, a set or a community list |
| Action or return | Communities, route attributes, AS path, function calls, variables, log output |

[![Dialog for a new If rule with a prefix length, a community set and the suggestions for its name](screenshots/function-rule-dark1.png)](screenshots/function-rule-dark1.png)

These conditions have their own fields. `!` negates a condition.

| Group | Conditions |
| :--- | :--- |
| Prefix | Exact prefix, prefix set, prefix length, address family |
| AS path | AS path mask, AS set anywhere in path, AS at path position, AS path length |
| Communities | A single community, or any community from a set |
| Validation | RPKI origin validation, ASPA path validation |
| Route | Route source |
| Other | A function call, or any BIRD expression |

A `bool` function can also return the result of such a condition.

While you type, the fields suggest names from your files. BIRD only knows what
it has read before the function, so later definitions are left out. If a name
is missing, move its definition further up or into a file that is included
earlier.

Parts you don’t change keep their exact text. *BIRD block* shows the whole
function as code.

### Adaptive: a pipe

*Policies → Pipes* lists the pipes in BIRD and in your files. A pipe copies
routes between two tables of the same type:

- **Export** passes routes from the primary table to the peer table.
- **Import** passes them from the peer table to the primary table.

Each direction takes `all`, `none`, a named filter or a
[numbered chain](PEERING.md#channel-rules). Native shows the live state only.

### Adaptive: a template

Under *Peers → Templates*, choose *Add template*. Set the name, destination
file and optional parent template. Define shared session options and
channel rules, then select *Stage template*. Use *BIRD block* for policies
that the numbered rules can’t represent.

### Adaptive: kernel, device and direct

*Internal* lists the protocols that connect BIRD to the operating system. Each
one has a form and a *BIRD block* mode. Templates are shown, but can only be
edited in the config file.

For a kernel protocol, import and export take a named filter or a numbered
chain. The *Source address* action sets `krt_prefsrc`, the address the router
uses for its own traffic.

Some kernel options restart the protocol when you apply them: kernel table,
BIRD table, metric, scan time, learn and merge paths. The editor warns you
before you stage such a change:

| Running config | What happens to the kernel routes |
| :--- | :--- |
| Without `persist` | BIRD removes all routes of the protocol and adds them again. |
| With `persist` | They stay. After a new metric or kernel table, the old ones stay too, until you delete them. |

BIRD uses the options it was running with, so turning on `persist` in the same
change does not help. Apply it first.

Birdy also refuses two kernel protocols on the same kernel table and address
family. BIRD accepts such a config, but starts only the first one.

### Native: a session

1. Choose a profile for transit, IX route servers, bilateral peering,
   customers or iBGP. The profile suggests transport settings and limits.
2. Enter the [peer details](PEERING.md#peer-parameters) and review the limits.
3. Attach [import and export policies](PEERING.md#policy-parameters).
   The profile leaves export policy to you. An eBGP session without an
   export policy announces nothing.
4. Save the peer and review the generated files under *Changes*.

## Peer templates

| | Adaptive | Native |
| :--- | :--- | :--- |
| What it is | Your `template bgp` block | A database object birdy-ng renders as `template bgp` |
| Edit under *Peers → Templates* | Stage the template | Save the template |
| Effect of an edit | Every peer that inherits sees it when BIRD loads the file | Every linked peer is rewritten in one transaction |
| Per-peer override | Supported settings in the peer block | Import and export limits with their actions |
| Delete | Staged as a draft change | Refused while a peer links to it |

In Native the template controls policy chains, role, transport, limits
and route transforms. Each peer keeps its name, addresses, remote AS,
interface, tunnel endpoint, password and the *Enabled* and *Drain* switches.
A linked peer can override either limit without changing the other. Each
override covers the limit and its action together.

### Example: two upstreams

With two upstreams that share an export policy, a single template holds it. One
peer carries a full table, so it keeps its own limit.

1. Create template `TRANSIT`. Pick the Transit provider profile, then an export
   policy.
2. Link `UP1` and `UP2` through the **Template** field.
3. On `UP1`, tick *Use this peer's own import limit* and set the full-table
   limit. `UP2` keeps the template's limit.
4. Open **Changes**. Both peers appear as changed sections.

To link several existing peers at once, select them on the peers list.
Attaching replaces their policy chains, limits and safeguards with the
template values. To detach a peer, choose *None*. It keeps the inherited
values.

In Native, identical lint findings on peers of one template fold into one line
that names the peers.

## Preview and diff

Open *Changes* to review the candidate before writing any files.

| Check | Adaptive | Native |
| :--- | :--- | :--- |
| 1. Source | Parses your files | Renders the model |
| 2. Syntax | `bird -p` on the candidate | Same |
| 3. Policy | Not linted | Lint: leaks, sessions that accept nothing, unreachable branches, unused RTR servers |
| 4. Apply | Ready, blocked or in sync | Same |

Review the file diff and the list of live sessions the candidate would
remove. Both sides of the diff mask passwords. In Adaptive, expand the
changed include to inspect the exact lines. In Native, check the generated
sections under `birdy.d/`.

If the candidate would remove live sessions or has serious lint findings,
resolve them or explicitly acknowledge the risk before applying.

[![Changes view with the syntax check and the one line that changes in filters.conf](screenshots/changes-dark1.png)](screenshots/changes-dark1.png)

## Apply and rollback

> [!IMPORTANT]
> BIRD starts the rollback timer when it loads the candidate. You have
> **60 seconds by default** to confirm. If you lose access, BIRD reverts
> without waiting for birdy-ng.

Before applying, birdy-ng checks the candidate with `bird -p`. It blocks a
second pending apply and refuses a change that would remove its control
socket. A read-only target doesn’t offer apply.

1. birdy-ng backs up the files it will replace, writes the candidate and
   runs `configure check` on the daemon.
2. BIRD loads the candidate with `configure timeout`. With *Soft reload*
   selected, birdy-ng also requests a refresh so the new filters take effect
   on existing routes.
3. While BIRD runs the candidate in memory, birdy-ng puts the previous
   files back on disk. A restart during the countdown loads the previous
   configuration.

Soft reload is the default. Check for peers that couldn’t refresh. A
non-soft reconfigure can restart affected protocols and interrupt sessions.

### Confirm

During the countdown, check that your sessions are up and you can still reach
the router. The panel lists sessions that were established before the apply and
aren't now.

| Action | Result |
| :--- | :--- |
| **Keep it** | Writes the files, tells BIRD to drop the timer, records the version as confirmed. Native then owns this config. |
| **Roll back now** | Tells BIRD to undo, restores the files, records the version as reverted. In Adaptive the draft returns to pending, so you can fix it and apply again. |
| Do nothing | BIRD reverts at the deadline. birdy-ng records it as an auto-revert and alerts. |

Check the affected routes as well as session state. For an export change,
verify the prefix at the receiving peer. The [lab guide](LABS.md#test-a-policy-change)
shows a two-upstream test.

For another router, see [remote apply](OPERATIONS.md#apply-from-the-central-panel).

## Adoption

Native checks ownership before replacing an existing configuration.
Adaptive edits your files directly and doesn’t require adoption.

| State of `bird.conf` | Apply |
| :--- | :--- |
| Absent, never written by birdy-ng | Allowed |
| Written by birdy-ng, unchanged | Allowed |
| Existing file written outside birdy-ng | Blocked until adopted |
| Written by birdy-ng, edited since | Blocked until adopted |

The ownership check includes the files in `birdy.d/`. *Adopt this router*
backs up the current configuration and records its hash. It doesn’t import
policies or change the running daemon. Adoption is local to the router.

1. Under *Peers → Import from BIRD*, check each proposed role. A matching
   neighbor ASN suggests iBGP; other sessions start as upstreams.
2. [Import RTR sessions](OPERATIONS.md#import-what-bird-already-runs) and
   recreate your filters and sets. Session import doesn’t reconstruct them.
3. In *Changes*, compare the whole candidate with the current configuration.
   Resolve any unexpected session removals.
4. If you intend to replace those files, choose *Adopt this router* and
   review the diff before applying.

## History

Open *Changes → Apply history* to compare an applied version with the
current configuration. The list records the mode and outcome of each apply.

Native can reapply a stored Native version with a soft reload and a new
confirmation timer. Adaptive history doesn’t hold a complete replacement
file set. To undo a confirmed change, stage the reverse edit and review
the diff. Switching modes doesn’t convert old versions.
