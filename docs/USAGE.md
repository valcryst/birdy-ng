<div align="center">

[Home](../README.md) · [Installation](USAGE.md#3-installing-birdy-ng) · User guide · [Features](FEATURES.md) · [Labs](LABS.md) · [Secure deployment](SECURITY.md)

</div>

# birdy-ng user guide

birdy-ng runs alongside BIRD 3.3.x on the router. It reads live state from
BIRD’s control socket and stores settings and history in SQLite.

- [Requirements](#1-requirements)
- [Dependencies](#2-installing-the-dependencies)
- [Read-only trial](#read-only-trial)
- [Build from source](#option-a-build-from-source)
- [Docker](#option-b-docker)
- [First run](#4-first-run)

> [!WARNING]
> **Native mode replaces the entire configuration on apply.**<br>
> To edit your existing files, choose [Adaptive](CONFIGURATION.md#configuration-modes).
>
> Test birdy-ng in a [lab](LABS.md) and back up your
> configuration before the first apply.

## Guides and reference

| Guide | Topics |
| :--- | :--- |
| [Configuration](CONFIGURATION.md) | [Adaptive and Native](CONFIGURATION.md#configuration-modes) · [Builders](CONFIGURATION.md#builders) · [Peer templates](CONFIGURATION.md#peer-templates) · [Apply and rollback](CONFIGURATION.md#apply-and-rollback) |
| [Peering and routing policy](PEERING.md) | [Peer parameters](PEERING.md#peer-parameters) · [Channel rules](PEERING.md#channel-rules) · [Policies](PEERING.md#policy-parameters) · [Library](PEERING.md#library) |
| [Operations](OPERATIONS.md) | [Looking Glass](OPERATIONS.md#looking-glass) · [Network Lookup](OPERATIONS.md#network-lookup) · [AS-path trace](OPERATIONS.md#as-path-trace) · [RPKI](OPERATIONS.md#rpki) · [BMP](OPERATIONS.md#bmp-monitoring) · [Alerts](OPERATIONS.md#alerts) · [Remote control](OPERATIONS.md#remote-control) |
| [Settings](SETTINGS.md) | [Router identity](SETTINGS.md#router-identity) · [Kernel routing](SETTINGS.md#kernel-routing) · [Backups and restore](SETTINGS.md#backups-and-restore) · [Updates](SETTINGS.md#updates) |
| [CLI reference](CLI.md) | [Server flags](CLI.md#birdy-server) · [Preflight checks](CLI.md#birdy-doctor) · [Offline commands](CLI.md#birdy-config) · [Switching modes](CLI.md#birdy-config-mode) |
| [Secure deployment](SECURITY.md) | [HTTPS and SSH](SECURITY.md#network-access-and-https) · [Access control](SECURITY.md#ip-allow-list-and-metrics) · [Reverse proxies](SECURITY.md#reverse-proxies) |
| [Labs](LABS.md) | [Check your own files](LABS.md#check-your-own-files) · [Test a policy change](LABS.md#test-a-policy-change) · [Mesh examples](LABS.md#mesh-examples) |
| [Own lab](OWN-LAB.md) | [Copy your files](OWN-LAB.md#2-copy-your-files) · [Describe the network](OWN-LAB.md#4-describe-the-network) · [Add it to labrunner-ng](OWN-LAB.md#7-add-it-to-labrunner-ng) |

## 1. Requirements

| Component | Required for |
| :--- | :--- |
| BIRD 3.3.x, tested with 3.3.4 | Running daemon and local `bird -p` syntax checks |
| Access to the control socket, usually `/run/bird/bird.ctl` | Live queries and BIRD commands |
| A writable SQLite database directory | All installations, including read-only viewers |
| Go 1.26 or later | Building from source outside Docker |

The [Docker image](../Dockerfile) includes the syntax checker. The daemon
runs on the host. For a binary installation, put `bird` on the service’s
`PATH` or set [`--bird-binary`](CLI.md#birdy-server).

## 2. Installing the dependencies

### BIRD 3.3.x

If BIRD is already running, check its version with `sudo birdc show status`.
The default socket dialect (`--bird-mode=3`) targets the 3.3.x branch.
This fork no longer maintains BIRD 2.x support.

For a new Debian 12 installation, the following commands select the same
3.3.4 package as the Docker image. Check the version before upgrading:
the CZ.NIC repository also carries other BIRD branches.

```sh
sudo apt update
sudo apt install -y ca-certificates wget
sudo wget -O /usr/share/keyrings/cznic-labs-pkg.gpg https://pkg.labs.nic.cz/gpg
echo "deb [signed-by=/usr/share/keyrings/cznic-labs-pkg.gpg] https://pkg.labs.nic.cz/bird3 bookworm main" \
  | sudo tee /etc/apt/sources.list.d/cznic-labs-bird3.list
sudo apt update
sudo apt install "bird3=3.3.4-cznic.1~bookworm"
sudo birdc show status
```

### Optional services and tools

| Feature | Dependency |
| :--- | :--- |
| [IRR expansion](PEERING.md#library) | `bgpq4` on the service’s `PATH` (`sudo apt install bgpq4` on Debian) |
| [Origin validation](OPERATIONS.md#rpki) | An RTR cache reachable from BIRD |
| [Diagnostics](OPERATIONS.md#diagnostics) | `ping` and `traceroute` on the router |
| [Network Lookup](OPERATIONS.md#network-lookup), PeeringDB | Outbound HTTPS from birdy-ng |
| [Alerts](OPERATIONS.md#alerts) | SMTP or access to the configured webhook |

## 3. Installing birdy-ng

### Read-only trial

To inspect live routes without importing peers, use an unprivileged account
that can open the control socket. Install [Go](https://go.dev/dl/) and run:

```sh
git clone --branch ng https://github.com/valcryst/birdy-ng.git
cd birdy-ng
CGO_ENABLED=0 go build -trimpath -o birdy ./cmd/birdy
./birdy init --db "$HOME/birdy-trial.db" --listen 127.0.0.1:8080
./birdy server --db "$HOME/birdy-trial.db" --read-only
```

The password prompt displays what you type. Use a private terminal.

[Sign in](#sign-in) as `admin`. Open the [Looking Glass](OPERATIONS.md#looking-glass)
and look up a prefix you know. For another session, repeat just the last
command. The trial database is separate from the system service.

### Ready-made downloads

The [releases page](https://github.com/valcryst/birdy-ng/releases) has binaries
for Linux, FreeBSD and macOS and packages for Debian and RPM systems.
`SHA256SUMS.txt` holds their checksums. The same page has
[labrunner-ng](LABS.md#labs-with-labrunner-ng) in the matching version.

To install a package, use the command for your system:

```sh
sudo apt install ./birdy_*.deb    # Debian, Ubuntu
sudo dnf install ./birdy-*.rpm    # Fedora, RHEL
```

The package installs `/usr/bin/birdy`, the systemd unit and the `birdy` account.
It adds the account to the group `bird` and gives this group write access to
`/etc/bird`. The service doesn’t start on its own. Continue with
[First run](#4-first-run), then run `sudo systemctl enable --now birdy`.

### Option A: build from source

If you already built the trial binary, skip to `sudo install`. Otherwise,
run these commands with Go 1.26 or later:

```sh
git clone --branch ng https://github.com/valcryst/birdy-ng.git
cd birdy-ng
CGO_ENABLED=0 go build -trimpath -o birdy ./cmd/birdy
sudo install -m 0755 birdy /usr/local/bin/birdy
birdy version
```

To build on a workstation for a Linux x86-64 router, run this from the
checkout instead. The embedded revision enables [development update checks](SETTINGS.md#updates).

```sh
COMMIT=$(git rev-parse HEAD)
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath \
  -ldflags="-s -w -X github.com/valcryst/birdy-ng/internal/buildinfo.Commit=$COMMIT" \
  -o birdy ./cmd/birdy
scp birdy user@router:/tmp/birdy
ssh user@router 'sudo install /tmp/birdy /usr/local/bin/birdy'
```

#### Service account

The [systemd unit](../deploy/birdy.service) runs as `birdy` with group
`bird`. On Linux, if that group owns the socket:

```sh
sudo useradd --system --gid bird --home-dir /var/lib/birdy --shell /usr/sbin/nologin birdy
sudo install -d -m 0750 -o birdy -g bird /var/lib/birdy
```

For Adaptive, the account needs read access to `bird.conf` and its includes.
For apply, it also needs write access to the directories where it replaces
files by rename. BIRD must be able to read those files.

The unit allows writes under `/var/lib/birdy` and `/etc/bird`. If you keep
includes elsewhere, check both filesystem permissions and the unit’s
`ReadWritePaths` before [first run](#4-first-run).

### Option B: Docker

The [Compose example](../docker-compose.yml) runs a read-only viewer on
the BIRD host. It publishes the UI on `127.0.0.1:8080` and keeps the database
in a named volume.

1. Clone the [repository](https://github.com/valcryst/birdy-ng/tree/ng) and
   open its root directory.
2. On Linux, run `stat -c %g /run/bird/bird.ctl`. Uncomment `group_add` in
   `docker-compose.yml` and replace `<gid>` with that number.
3. Build the image, initialize the database once and start the viewer.
   Substitute your ASN, router ID and label.

```sh
docker compose build
docker compose run --rm birdy init --asn 64496 --router-id 192.0.2.1 --label rtr1
docker compose up -d
```

Continue with [Sign in](#sign-in). The example mounts the socket directory,
not the router’s configuration. Adaptive needs the configuration tree too.

> [!IMPORTANT]
> Keep `--read-only` on the viewer. Mounting the socket directory with
> `:ro` does not prevent commands from reaching BIRD.

## 4. First run

These steps use the binary and [service account](#service-account) from
Option A. Run **one** of the following `init` commands. Both bind the UI to
loopback and prompt for the admin password in clear text.

### Adaptive: keep your files

```sh
sudo -u birdy birdy init --listen 127.0.0.1:8080 \
  --config-mode adaptive --bird-conf /etc/bird/bird.conf
```

Check the reported file count against your includes. If your entry file is
elsewhere, pass the same `--bird-conf` to `doctor` and `server`, including
the systemd unit.

### Native: generate the entire configuration

```sh
sudo -u birdy birdy init --listen 127.0.0.1:8080 \
  --asn 64496 --router-id 192.0.2.1 --label edge1
```

Replace the example values with your own. For an existing router, review
[what adoption does](CONFIGURATION.md#adoption) before the first apply.

### Preflight and startup

Run the [preflight checks](CLI.md#birdy-doctor) as the service account:

```sh
sudo -u birdy birdy doctor
```

For a foreground session, run `sudo -u birdy birdy server`. To use systemd
instead, install the unit from the checkout on the router. Packages already
contain it:

```sh
sudo install -m 0644 deploy/birdy.service /etc/systemd/system/birdy.service
sudo systemctl daemon-reload
sudo systemctl enable --now birdy
```

### Sign in

Open <http://127.0.0.1:8080> and sign in as `admin` with the password you
set during `init`. From another machine, open an [SSH tunnel](SECURITY.md#network-access-and-https)
first.

Compare the dashboard with the router’s live sessions. Before applying a
change, check the selected router and [review the diff](CONFIGURATION.md#preview-and-diff).

## Example IP addresses and AS numbers

| Type | Values | Reference |
| :--- | :--- | :--- |
| IPv4 | `192.0.2.0/24`, `198.51.100.0/24`, `203.0.113.0/24` | [RFC 5737](https://www.rfc-editor.org/rfc/rfc5737) |
| IPv6 | `2001:db8::/32` | [RFC 3849](https://www.rfc-editor.org/rfc/rfc3849) |
| Documentation ASNs | `64496–64511`, `65536–65551` | [RFC 5398](https://www.rfc-editor.org/rfc/rfc5398) |
| Private ASNs in [channel rules](PEERING.md#channel-rules) | `65000`, `65001` | [RFC 6996](https://www.rfc-editor.org/rfc/rfc6996) |
