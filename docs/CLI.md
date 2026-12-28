<div align="center">

[Home](../README.md) · [Installation](USAGE.md#3-installing-birdy-ng) · [User guide](USAGE.md) · [Features](FEATURES.md) · [Labs](LABS.md) · [Secure deployment](SECURITY.md)

</div>

# birdy-ng CLI reference

- [`init`](#birdy-init)
- [`server`](#birdy-server)
- [`doctor`](#birdy-doctor)
- [`config`](#birdy-config)
- [`config-mode`](#birdy-config-mode)
- [`version`](#birdy-version)

```text
birdy init [flags]
birdy server [flags]
birdy doctor [flags]
birdy config parse|check|migrate [flags] <bird.conf>
birdy config-mode [native|adaptive] [flags]
birdy version
```

Use `-h` after the command or subcommand to check the installed version’s
flags. Put flags before the file path in `birdy config`, but after the
mode name in `birdy config-mode`.

## birdy init

Creates the database and admin account. If an account already exists,
`init` refuses to run. Use the service account. When run as root, `init`
hands database ownership to the owner of the containing directory.

**Database and BIRD**

| Flag | Default | Description |
| :--- | :--- | :--- |
| `--db` | `/var/lib/birdy/birdy.db` | SQLite database path. A symlink is refused. |
| `--socket` | `/run/bird/bird.ctl` | BIRD control socket, stored in settings. |
| `--listen` | `0.0.0.0:8080` | Web UI address, stored in settings. Use `127.0.0.1:8080` with an [SSH tunnel](SECURITY.md). |

**Router identity**

| Flag | Default | Description |
| :--- | :--- | :--- |
| `--label` | empty | Friendly router name, such as the hostname. |
| `--asn` | `0` | Local AS number. Zero leaves it unset. |
| `--router-id` | empty | BGP router ID. Must be an IPv4 address. |

**Admin account**

| Flag | Default | Description |
| :--- | :--- | :--- |
| `--username` | `admin` | Admin username. Must not be empty. |
| `--password` | prompt | 8 to 72 bytes. Omit the flag to be prompted twice, which keeps it out of shell history. The prompt doesn't hide your input. |

**[Configuration mode](CONFIGURATION.md#configuration-modes)**

| Flag | Default | Description |
| :--- | :--- | :--- |
| `--config-mode` | `native` | `native` or `adaptive`. |
| `--bird-conf` | `/etc/bird/bird.conf` | Entry file for the Adaptive baseline. Ignored in Native. |
| `--root` | `/` | Directory that absolute `include` paths are anchored at. Ignored in Native. |

See [First run](USAGE.md#4-first-run) for separate Native and Adaptive
examples. Adaptive parses the entry file and its includes before creating
the account. If BIRD uses a custom path, pass the same `--bird-conf` to
`server` and `doctor`.

## birdy server

Runs the web UI and the background poller. Stop it with `SIGINT` or `SIGTERM`.
Active connections get 5 seconds to finish.

The database must be writable even in read-only mode: birdy-ng stores
logins, events and history there. A staged [restore](SETTINGS.md#backups-and-restore)
takes effect on startup.

**Listening and TLS**

| Flag | Default | Description |
| :--- | :--- | :--- |
| `--db` | `/var/lib/birdy/birdy.db` | SQLite database path. |
| `--listen` | from `init` | Overrides the stored listen address. |
| `--tls-cert` | empty | PEM certificate for HTTPS. Requires `--tls-key`. |
| `--tls-key` | empty | PEM private key. Requires `--tls-cert`. |

With the default `0.0.0.0:8080`, no TLS and an allow-all access list, the log
warns once at startup. See [Secure deployment](SECURITY.md).

**BIRD connection and config files**

| Flag | Default | Description |
| :--- | :--- | :--- |
| `--socket` | from `init` | Overrides the stored control socket. |
| `--bird-mode` | `3` | Socket dialect. Keep `3` for BIRD 3.3.x. The legacy `2` dialect is unmaintained. |
| `--bird-conf` | `/etc/bird/bird.conf` | File loaded by BIRD. For [apply](CONFIGURATION.md#apply-and-rollback), match the daemon’s `-c` path. |
| `--bird-binary` | `bird` | Executable used for `bird -p` checks. |
| `--bird-backup-dir` | `/var/lib/birdy/bird-backups` | Copy of the config before each apply overwrites it. |
| `--connect-timeout` | `30s` | How long to retry the socket at startup. |

With `--bird-mode=3`, startup checks that both the daemon and the `bird`
binary are 3.3.x. In write mode a mismatch stops the server. With
`--read-only` it only logs a warning. With `--bird-mode=2` in write mode,
a daemon that reports 3.x is refused.

**Safety**

| Flag | Default | Description |
| :--- | :--- | :--- |
| `--read-only` | `false` | Block writes to local BIRD, its files and the pending draft. [Remote targets](OPERATIONS.md#remote-control) enforce their own setting. |
| `--apply-timeout` | `60` | Seconds to confirm an applied config before BIRD [rolls it back](CONFIGURATION.md#apply-and-rollback). |

**Polling and history**

The first three can be changed under [Settings → Monitoring](SETTINGS.md#monitoring).
A value saved there takes precedence over the flag.

| Flag | Default | Description |
| :--- | :--- | :--- |
| `--poll-interval` | `5s` | Session state poll. |
| `--sample-interval` | `1m` | How often route counts are recorded for the [peer page](OPERATIONS.md#peer-detail). `0` disables. |
| `--sample-retain` | `168h` | How long recorded route counts are kept. |
| `--event-retain` | `2160h` | Timeline events. Operator actions are always kept. `0` keeps everything. |
| `--drift-check-interval` | `30s` | Check for `bird.conf` edits made outside birdy-ng. `0` disables. Inert until birdy-ng owns a config. |

**Alerts**

| Flag | Default | Description |
| :--- | :--- | :--- |
| `--alert-cooldown` | `5m` | Suppress repeats per session or remote instance. The latest held-back state is sent when the window closes. `0` disables. |
| `--prefix-drop-ratio` | `0.5` | Alert when imports fall to this fraction of the previous poll. `0` disables. |

**Snapshots**

| Flag | Default | Description |
| :--- | :--- | :--- |
| `--snapshot-dir` | `/var/lib/birdy/snapshots` | Nightly database snapshots. |
| `--snapshot-interval` | `24h` | Snapshot frequency. |
| `--snapshot-retain` | `14` | Snapshots to keep. |

**Optional features**

| Flag | Default | Description |
| :--- | :--- | :--- |
| `--metrics` | `true` | Prometheus `/metrics`. It has no login, so it returns 403 until you narrow the [access list](SECURITY.md#ip-allow-list-and-metrics). `--metrics=false` removes it. |
| `--peeringdb` | `true` | Allows PeeringDB lookups, which can also be switched off under [Settings → Lookups](SETTINGS.md#lookups). Dials out to peeringdb.com. |
| `--bgpq4` | `auto` | IRR expansion. `auto` uses `bgpq4` once it is installed, without a restart. `off`, `false` or `none` disable it. Any other value is the binary path. |
| `--irr-refresh-interval` | `24h` | Re-expand auto-refresh sets from IRR. `0` disables. Needs bgpq4. |
| `--netdiag` | `true` | Diagnostics page (ping, traceroute) when those tools exist. Safe in read-only mode. |

Use `--flag=false` for booleans. `--metrics false` is read as `--metrics`
followed by an argument.

```sh
birdy server --read-only --listen 127.0.0.1:8080
birdy server --tls-cert /etc/birdy/tls.crt --tls-key /etc/birdy/tls.key
```

## birdy doctor

Run preflight checks as the service account. The command checks the BIRD
binary, socket, configuration paths and permissions, including whether
`--bird-conf` matches the file BIRD loads.

Native writes files with mode `0640` under a `0750` directory. Check that
BIRD can read them. A failed check exits 1; warnings alone don’t.

| Flag | Default | Description |
| :--- | :--- | :--- |
| `--socket` | `/run/bird/bird.ctl` | Control socket to test. |
| `--config-dir` | `/etc/bird` | BIRD config directory. |
| `--bird-conf` | `/etc/bird/bird.conf` | File birdy-ng reads and, unless read-only, writes. |
| `--bird-mode` | `3` | `3` requires stable BIRD 3.3.x. `2` is the untested 2.x dialect. |
| `--bird-binary` | `bird` | Binary name or path, used for `bird -p`. |
| `--systemd-unit` | `bird` | systemd unit BIRD runs under. |
| `--db` | `/var/lib/birdy/birdy.db` | Database to check. |

```sh
sudo -u birdy birdy doctor --bird-conf /etc/bird/bird.conf
```

## birdy config

Checks and migrates BIRD config files from the command line. These commands
open no database or control socket and write no file, so you can run them on a
copy of a router's configuration. See [Labs](LABS.md).

```sh
birdy config parse   [--root DIR] <bird.conf>
birdy config check   [--root DIR] [--bird-binary PATH] <bird.conf>
birdy config migrate [--root DIR] [--bird-binary PATH] <bird.conf>
```

| Flag | Default | Applies to | Description |
| :--- | :--- | :--- | :--- |
| `--root` | `/` | all three | Directory that absolute `include` paths are anchored at. The file must sit inside it. |
| `--bird-binary` | `bird` | `check`, `migrate` | Binary for `bird -p`. Must be BIRD 3.3.x. |

With the default root, an absolute include such as `/etc/bird/filters.conf`
points to the host’s filesystem even if the entry file is a copy. To read
the copy under `input/r1`, set the include root explicitly:

```sh
birdy config parse   --root input/r1 input/r1/etc/bird/bird.conf
birdy config check   --root input/r1 input/r1/etc/bird/bird.conf
birdy config migrate --root input/r1 input/r1/etc/bird/bird.conf
```

| Subcommand | Output |
| :--- | :--- |
| `parse` | Files read and statement count per file. Parse diagnostics fail the command. |
| `check` | Result of `bird -p` on the include-expanded configuration. Line numbers refer to that expanded text. |
| `migrate` | Proposed BIRD 3.3.x syntax changes, per-file diffs, unresolved cases and the candidate’s syntax check. |

Both `check` and `migrate` exit 1 if the syntax check fails or cannot run,
including when the binary is missing or outside 3.3.x. Warnings from
`bird -p` alone don’t fail a check.

Migration covers supported changes to case arms, boolean functions, MD5
authentication, the OTC attribute and address-family splits in kernel or
static protocols. Review the entries marked *left unchanged*. No command
writes the proposed changes back to disk.

## birdy config-mode

Shows or switches the [configuration mode](CONFIGURATION.md#configuration-modes)
of an initialized database. This is the only way to switch after `init`. The web
UI shows the mode but can't change it. A switch writes no config file and
doesn't reload BIRD.

```sh
birdy config-mode                       # show mode and baseline
birdy config-mode adaptive              # record the files on disk as the baseline
birdy config-mode native                # preview, then confirm
```

| Flag | Default | Description |
| :--- | :--- | :--- |
| `--db` | `/var/lib/birdy/birdy.db` | Database. It must exist and be initialized. |
| `--bird-conf` | `/etc/bird/bird.conf` | Path to the configuration entry file. |
| `--root` | `/` | Anchor for absolute `include` paths. |
| `--yes` | `false` | Skip the confirmation for `native`. For scripts. |

Run the command as the service account. With a non-default database, pass the
same `--db` every time.

**No argument** prints the mode. In Adaptive it also lists the baseline: the
root, the entry file, a SHA-256 for each file and the logical hash.
It tells you if an apply is pending.

**`adaptive`** parses the files on disk and records them as the baseline for
future diffs. The command stops if parsing reports diagnostics. If the install
is already Adaptive, the baseline is refreshed and the output says how many
files differed from the previous one.

**`native`** prints the diff between your files and what Native would write,
with secrets masked. Then it asks you to type `native`. Any other answer, or a
closed stdin, leaves the mode unchanged. If the install has an adopted
baseline, its stored root and entry file replace `--root` and `--bird-conf`.
**The next Native apply replaces the whole configuration.** Hand edits are lost.

Resolve any [pending apply](CONFIGURATION.md#apply-and-rollback) before
switching. A configuration operation in progress also blocks the switch.

## birdy version

Prints `birdy <version>` and exits.
