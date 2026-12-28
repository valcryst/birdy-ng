<div align="center">

[Home](../README.md) · [Installation](USAGE.md#3-installing-birdy-ng) · [User guide](USAGE.md) · [Features](FEATURES.md) · [Labs](LABS.md) · [Secure deployment](SECURITY.md)

</div>

# Build a lab from your own routers

This guide turns the BIRD files of two routers into a lab on your workstation.
Each router runs in a container with its own files, addresses and interface
names. Two more containers play the upstreams.

Start with the finished example in [`docs/examples/two-routers`](examples/two-routers),
then replace its parts with yours.

- [Start the example](#1-start-the-example)
- [Copy your files](#2-copy-your-files)
- [Check them](#3-check-them)
- [Describe the network](#4-describe-the-network)
- [Simulate the neighbors](#5-simulate-the-neighbors)
- [Start and compare](#6-start-and-compare)
- [Add it to labrunner-ng](#7-add-it-to-labrunner-ng)
- [Troubleshooting](#troubleshooting)

You need Docker 28.1 or later, because the example names the interfaces and
isolates its networks. It has not been tested with Podman.

## 1. Start the example

```text
   upstream-a             upstream-b
    AS64500                AS64510
       |                      |
     vlan20                 vlan30
       |                      |
     edge1 ----- vlan10 ----- edge2
              AS64496, iBGP
```

Build the birdy-ng image in the root of the repository, then start the lab:

```sh
docker build -t birdy-ng:dev .
cp -R docs/examples/two-routers ~/my-lab
cd ~/my-lab
docker compose up -d --build
docker compose exec edge1 birdc show protocols
```

All four BGP sessions of `edge1` should be `Established`. birdy-ng runs at
<http://127.0.0.1:18601> for `edge1` and at <http://127.0.0.1:18602> for
`edge2`. Sign in as `admin` with the password `birdy-lab`.

| File | Purpose |
| :--- | :--- |
| `configs/ROUTER/etc/bird/` | The BIRD files of one router |
| `compose.yml` | Containers, networks, addresses and interface names |
| `Dockerfile` | The birdy-ng image with BIRD 3.3.4, plus `iproute2` and `tcpdump` |
| `entrypoint.sh` | Copies the files to `/etc/bird` and starts BIRD and birdy-ng |
| `topology.yml` | The map in labrunner-ng, optional |

## 2. Copy your files

Replace the folders `configs/edge1` and `configs/edge2` with the files of your
routers. Keep the paths as they are on the router, then absolute includes such
as `/etc/bird/bgp.d/*.conf` work without a change:

```sh
rm -r configs/edge1/etc/bird
scp -r router1:/etc/bird configs/edge1/etc/
```

If a router includes files from another folder, copy that folder as well, for
example to `configs/edge1/usr/local/etc/`. birdy-ng can only change files in
`/etc/bird` in this lab.

You can rename the routers. The folder, the `hostname` in `compose.yml` and the
name in `topology.yml` have to match.

> [!IMPORTANT]
> Replace BGP passwords and other credentials before you build the image. It
> contains a copy of all files. Keep the folder out of public repositories.

A few lines usually differ from production:

| In your files | In the lab |
| :--- | :--- |
| `log syslog all;` | `log stderr all;`, so that `docker compose logs` shows it |
| Address of the RTR cache | A cache in the lab. Without one, all routes stay `unknown`. |
| `password "..."` | The same lab password on both ends of the session |

## 3. Check them

The [offline checks](LABS.md#check-your-own-files) find missing includes and
syntax errors before you start a container. With the image from step 1 you
need neither BIRD nor birdy-ng on your workstation:

```sh
docker run --rm -v "$PWD/configs:/configs:ro" birdy-ng:dev \
  config check --root /configs/edge1 /configs/edge1/etc/bird/bird.conf
```

If the files still use BIRD 2 syntax, `config migrate` with the same arguments
shows the changes for BIRD 3.3.x.

## 4. Describe the network

Look for three things in your files: every `local` address, every `neighbor`
address and every interface name. Each link between routers becomes a network
in `compose.yml`:

```yaml
networks:
  core:
    <<: *link
    ipam: {config: [{subnet: 192.0.2.0/29}, {subnet: "2001:db8:0:1::/64"}]}
```

Then connect both ends with the addresses from the BIRD files:

```yaml
services:
  edge1:
    environment:
      ASN: 64496
      ROUTER_ID: 192.0.2.1
      LOOPBACK: 198.51.100.1/32
    networks:
      core: {ipv4_address: 192.0.2.1, ipv6_address: "2001:db8:0:1::1", interface_name: vlan10}
```

| Setting | Where it comes from |
| :--- | :--- |
| `subnet` | The network both ends share. Docker accepts a `/31` as well. |
| `ipv4_address`, `ipv6_address` | `local` or source address of the session |
| `interface_name` | The name that `interface "..."` or OSPF uses on the router |
| `LOOPBACK` | Addresses on `lo`, separated by spaces |
| `ASN`, `ROUTER_ID` | For birdy-ng. A container without `ROUTER_ID` runs BIRD only. |

You can keep your real addresses. The networks with `<<: *link` are isolated:
the workstation gets no address and no route in them, so the real systems stay
reachable. Only `mgmt`, which publishes the web UI, is a normal network.

## 5. Simulate the neighbors

A neighbor needs a short `bird.conf`. It mirrors the session of your router and
announces the routes you want to test:

```bird
protocol static ROUTES_V4 {
  ipv4;
  route 0.0.0.0/0 blackhole;
  route 203.0.113.0/25 blackhole;
}

protocol bgp EDGE1_V4 {
  local 192.0.2.9 as 64500;
  neighbor 192.0.2.10 as 64496;
  ipv4 { import all; export where source = RTS_STATIC; };
}
```

Include routes that your filters should reject. The example announces a default
route that `edge1` must not accept. To simulate a longer AS path, add
hops to the route:

```bird
route 203.0.113.0/25 blackhole { bgp_path.prepend(64511); };
```

If the next hop of a real session is not the BGP neighbor itself, add a second
container with that address. BIRD needs a route to the next hop.

## 6. Start and compare

```sh
docker compose up -d --build
docker compose exec edge1 birdc show route
docker compose exec upstream-b birdc show route
```

In the example, `upstream-b` receives `198.51.100.0/24` from `edge2` and nothing
from `upstream-a`. Test the data path from an address the neighbor has a route
to:

```sh
docker compose exec edge2 ping -I 198.51.100.2 203.0.113.129
```

Compare the lab with production before you rely on it: the number of sessions,
the filters they use and a few known prefixes. Then continue with
[Test a policy change](LABS.md#test-a-policy-change).

Changes made in birdy-ng stay in the container. They survive a restart.
`docker compose up --build` after a change in `configs/` creates new containers
from your files. To keep a change, copy it back first:

```sh
docker compose cp edge1:/etc/bird/filters.conf configs/edge1/etc/bird/
```

`docker compose down -v` removes the lab.

## 7. Add it to labrunner-ng

This step is optional. [labrunner-ng](LABS.md#labs-with-labrunner-ng) starts the
lab from its terminal UI and shows containers and logs:

```sh
labrunner-ng add ~/my-lab
labrunner-ng edit two-routers
```

The lab gets its name from the `name` line in `compose.yml`. For a map with the
state of the BGP sessions, add this line in the editor:

```yaml
topology: topology.yml
```

In `topology.yml`, list the same routers and connect them with links:

```yaml
subnet: 10.230.0.0/16
subnet6: 2001:db8:230::/48
ui_port: 18600
routers:
  - {name: edge1, asn: 64496, announce: [198.51.100.0/24, "2001:db8:100::/48"], writable: true}
  - {name: upstream-a, asn: 64500, announce: [203.0.113.0/25, "2001:db8:a00::/48"]}
links:
  - {name: uplink-a, type: transit, members: [edge1], providers: [upstream-a]}
```

- The router names are the service names in `compose.yml`.
- The map finds a session by its name in BIRD: the neighbor in capital letters
  with `_V4` or `_V6`, for example `UPSTREAM_A_V4`. With other names the lab
  works, but the map shows the session state as unknown.
- `subnet`, `subnet6` and `ui_port` are required but have no effect here. The
  addresses come from `compose.yml`.
- labrunner-ng also creates the folders `nodes/` and `image/` with files for
  generated labs. This lab doesn’t use them.

The [labrunner-ng README](../labrunner-ng/README.md#new-labs-from-a-topology)
describes all link types.

## Troubleshooting

| Problem | Cause |
| :--- | :--- |
| `Pool overlaps with other one on this address space` | Another lab or network uses the same subnet. Stop it or change the subnet. |
| A container restarts again and again | `bird -p` rejects the files. `docker compose logs edge1` shows the line. |
| A session stays in `Active` or `Connect` | Compare `local` and `neighbor` on both ends with the addresses in `compose.yml`. |
| Session up, routes `unreachable` | BIRD has no route to the next hop. Check `show route all` for the prefix. |
| `include` finds no file | A folder outside `/etc/bird` is missing below `configs/ROUTER/`. |
