# 6-test-vyos

VyOS + OSPF end-to-end scenario to validate QEMU-based router workflows in KubeNDT:

- Topology import and deployment with QEMU-based nodes
- VyOS router configuration via `VyOSRouterDriver`
- External uplink attachment (physical VLAN)
- OSPF dynamic routing between two VyOS routers
- Static route and SNAT for upstream internet access
- Mounted files on nodes (custom web page)
- L3 connectivity across multiple routed subnets
- A firewall on the edge router: a guest LAN kept to the internet, only the web published
- Loopbacks: an address on `lo` of each router and an added loopback with a network of its own, announced by OSPF
- A backup static route behind OSPF and a null route for the site's block
- A DHCP pool and a DNS server on a router: a host that takes its address from it and reaches the web server by name
- A VXLAN tunnel between the routers: two hosts, one behind each, on one LAN

## Prerequisites

| What it needs | |
| --- | --- |
| Pods | 9 |
| Memory | Up to about 2.1 GiB |
| CPU | Up to about 2.5 cores |
| Images | Public ones, and the VyOS image `localhost/vyos-router:dev`, built once and imported on the workers ([how](../../custom_images/qemu/vyos-router/README-vyos.md)) |
| Licences | None |
| Cluster | `/dev/kvm` on the workers, internet from the pods for step 9, and a worker interface on an external network for step 10 |

Both routers are VM-based nodes and therefore require a locally built QEMU image. Unlike the container nodes (which pull public images), you must build `localhost/vyos-router:dev` yourself before deploying this scenario. Build instructions are in [`deploy/custom_images/qemu/vyos-router/`](../../custom_images/qemu/vyos-router/README-vyos.md). The worker nodes must expose `/dev/kvm` for hardware-assisted virtualization (see the `nodeSelector` note under Notable Characteristics when only some of them do).

The external uplink of `router-0` needs a worker interface on the host's external network. Only step 10 depends on it; everything else works without it.

## Topology Overview

![Topology](../../../doc/images/tests/6-test-vyos.png)

Nodes deployed:

| Node | Driver | Image | Replicas | Role |
| --- | --- | --- | --- | --- |
| `host` | `HostDriver` | `alpine:3.24.2` | 6 | Alpine hosts, one per LAN and two, `host-4` and `host-5`, for the LAN of step 15 |
| `router` | `VyOSRouterDriver` | `localhost/vyos-router:dev` (QEMU VM) | 2 | `router-0`: edge router with the external uplink, SNAT, DNAT and a static route to the web LAN; `router-1`: internal router. Both run OSPF |
| `web-server` | `HostDriver` | `nginx:1.31.6-alpine` | 1 | nginx serving the mounted `index.html` |

Each node names its driver, which gives its type, and each host the icon the graph draws it with (`icon`, one of `GET /network/node-icons`).

Network segments:

| Segment | Subnet | Purpose |
| --- | --- | --- |
| LAN 0 | `10.0.0.0/24` and `fd00:a::/64` | `host-0` (`.10`, `::10`); `router-0 eth2` (`.1`, `::1`) is the gateway for both families |
| LAN 1 | `10.0.1.0/24` | `host-1` (`.10`); `router-0 eth3` (`.1`) is the gateway |
| Transit | `10.0.10.0/30` and `fd00:10::/64` | Point-to-point link between `router-0 eth1` (`.1`, `::1`) and `router-1 eth1` (`.2`, `::2`) |
| LAN 2 | `10.0.2.0/24` | `host-2` (`.10`); `router-1 eth2` (`.1`) is the gateway |
| LAN 3 | `10.0.3.0/24` | `host-3` (`.10`, and from step 14 an address of the pool); `router-1 eth3` (`.1`) is the gateway |
| Web LAN | `10.0.4.0/24` | `web-server` (`.10`); `router-1 eth4` (`.1`) is the gateway |
| LAN 5 | `10.0.5.0/24` | `host-4` (`.10`) on `router-0 eth5` and `host-5` (`.20`) on `router-1 eth5`, two ports with no address that step 15 makes one LAN; `router-1 br0` (`.1`) is then the gateway |
| External uplink | lab-specific | `router-0 eth4` on the **host's external network** (labeled "External Network" in the topology, see Notable Characteristics) |

`router-0` acts as the edge router: it holds the SNAT rule on `eth0`, the pod's Kubernetes interface, installs a static route toward `10.0.4.0/24` via `router-1`, and forwards TCP port 80 of its external uplink to `web-server`. Both routers run OSPF on area 0. LAN 0 and the transit link are dual stack: `host-0` has an IPv6 default route through `router-0`, and `router-1` reaches `fd00:a::/64` through a static IPv6 route (`protocols static route6`) back over the transit link, so `ping fd00:10::2` from `host-0` crosses both routers over IPv6.

## Files In This Folder

- `topology-network-test-vyos.json`: network inventory and links
- `network_conf.json`: post-deploy actions (default routes of both families and DNS on the hosts, external IP and DNAT on `router-0 eth4`, SNAT on `router-0 eth0`, static routes including the IPv6 one on `router-1`, OSPF configuration)
- `network_conf_firewall.json`: step 11, the firewall on `router-0`
- `network_conf_loopbacks.json`: step 12, the loopbacks of both routers
- `network_conf_backup_route.json`: step 13, the backup routes and the null route of `router-0`
- `network_conf_dhcp_dns.json`: step 14, the DHCP pool of LAN 3 and the DNS server on `router-1`, and the hosts that use them
- `network_conf_vxlan.json`: step 15, the VXLAN tunnel between the routers, a bridge on each and the gateway of LAN 5
- `files/`: ready-to-use content for the file that must exist in the Namespace File Manager before importing the topology

The `files/` directory has this structure:

```
files/
  web-server/
    index.html
```

It is mounted into the node at deploy time:

| Namespace path | Mounted into | Purpose |
| --- | --- | --- |
| `web-server/index.html` | `web-server:/usr/share/nginx/html/index.html` | Web page served by nginx |

> This file must exist in the Namespace File Manager **before** importing the topology. A missing file makes `web-server` serve the default nginx page instead of your content.

## Notable Characteristics

- Both `router-0` and `router-1` use the `VyOSRouterDriver`, which automatically runs them as full VyOS VMs inside the pod (the driver declares QEMU as its runtime, no extra flag needed).
- The VyOS pods need `/dev/kvm` on the worker they land on. If only some of your workers have it, keep the routers on those with a `nodeSelector`: label the KVM workers once (`kubectl label node <worker> kubendt/kvm=true` wherever `ls /dev/kvm` succeeds) and add `"nodeSelector": {"kubendt/kvm": "true"}` to the `router` node. With the selector in place a cluster with no labelled Ready worker is rejected up front with a `400` naming the selector, instead of the QEMU pods failing later in `ContainerCreating`. The scheduler still spreads the two replicas over the matching workers as it sees fit. The example ships without the selector because every worker in a typical lab has KVM.
- Only `router-0` has an external uplink (`eth4`). The link is labeled **"External Network"** in the topology. This refers to the **host's external network** (the physical underlay network that the Kubernetes worker nodes are connected to). In your environment the subnet and gateway will differ. `router-1` is purely internal and has no external uplink.
- `router-0` enables `SNAT` on `eth0`, the Kubernetes interface of the pod, so every downstream subnet reaches the internet through the cluster network, as the FRR routers of the other examples do. The external uplink is not on the internet path; it exists for the DNAT below.
- `router-1` uses `router-0` (`10.0.10.1`) as its default gateway.
- OSPF is configured declaratively via `ospf_*` driver actions in `network_conf.json`, each router in one of its two ways: `router-0` by network statements (`ospf_add_network`) with its interfaces passive by default, `router-1` interface by interface (`ospf_add_interface`) with its LANs made passive one by one (`ospf_passive_interface`). The two become neighbours all the same, and a router takes one way at a time.
- `router-0` also configures a DNAT rule on `eth4` that forwards external TCP port 80 to `web-server` (`10.0.4.10:80`), allowing the web server to be reached directly from the physical network.
- `web-server` mounts a custom `index.html` file from the namespace file manager.
- `router-0` ends with a firewall (step 11). KubeNDT reaches a VyOS guest outside its network, so no rule or policy of the router, an `input` at `drop` included, locks the platform out.
- The external IP assigned to `eth4` and the DNS server and search domain in `network_conf.json` are environment-specific and should be adapted to your lab before applying.

## Step-By-Step (UI)

### 1. Create namespace

Create a namespace (e.g. `vyos` or any name you prefer).

### 2. Open the Namespace File Manager

Go to the Namespace File Manager for that namespace.

### 3. Create `web-server/index.html`

- In the file manager, create a folder `web-server/` and, inside it, a file `index.html`.
- Paste the content from `files/web-server/index.html` in this example (or any HTML you want to serve).

### 4. Import topology

- Go back to the namespace graph view.
- Click **Import topology**.
- Before importing, set the `peerIntf` of the **External Network** link (`ens18` in the file) to your workers' interface on the external network, where the uplink's macvlan is created. A worker with a single NIC gives that one, `eth0` included. The network has to let the macvlan's own MAC through, which many clouds and some hypervisors filter, and the worker itself does not reach the router through it.
- Select `topology-network-test-vyos.json`.
- Wait until all nodes are running and visible. QEMU-based nodes (`router-0`, `router-1`) take longer to become Ready than regular pods: the guest has to boot and its SSH and HTTP API have to answer.
- Nodes can be moved to the preferred position and saved by clicking **Save layout**.

### 5. Edit `network_conf.json` for your environment

- The `replace_ip` action for `router-0 eth4` contains a lab-specific IP (`10.208.11.114/16`). Replace it with the address appropriate for your physical network.
- Update the `add_dns_nameserver` and `add_dns_search` values if needed.

### 6. Apply network configuration

- Click **Load network conf**.
- Select `network_conf.json`.
- Confirm successful actions in the result dialog. This applies default routes and DNS on all hosts, the external IP and the DNAT on `router-0 eth4`, SNAT on `router-0 eth0`, the static route, and the full OSPF configuration on both routers.

### 7. Validate OSPF adjacency and learned routes

- Open a serial shell on `router-0` and run:

  ```bash
  show ip ospf neighbor
  ```

  Expected: neighbor relationship with `router-1` in `Full` state.

- On `router-0`, check learned routes:

  ```bash
  show ip route
  ```

  Expected OSPF-learned routes for `10.0.2.0/24` and `10.0.3.0/24`, and `10.0.4.0/24` as the static route via `router-1`, which does not announce the web LAN.

- On `router-1`, check learned routes:

  ```bash
  show ip route
  ```

  Expected OSPF-learned routes for `10.0.0.0/24` and `10.0.1.0/24`.

### 8. Validate end-to-end connectivity

- From `host-0` to `host-1` (same router, different subnets):

  ```bash
  ping -c 3 10.0.1.10
  ```

- From `host-0` to `host-2` (across both routers via OSPF):

  ```bash
  ping -c 3 10.0.2.10
  ```

- From `host-0` to `web-server`:

  ```bash
  ping -c 3 10.0.4.10
  ```

- From `host-3`, verify web server reachability:

  ```bash
  wget -qO- http://10.0.4.10
  ```

  Expected: the HTML content of the mounted `index.html`.

- From `host-0` to `router-1` over IPv6, across both routers (the transit link is dual stack and `router-1` holds a static `route6` back to LAN 0):

  ```bash
  ping -c 3 fd00:10::2
  ```

  On `router-1`, `show ipv6 route` lists `fd00:a::/64` as a static route via `fd00:10::1`.

### 9. Validate internet access (requires internet access from the cluster network)

- From any `host-*`, run:

  ```bash
  ping -c 3 8.8.8.8
  ```

  Expected: successful replies through `router-0`, which translates them on `eth0` toward the cluster network.

### 10. Validate the DNAT port-forward (requires the external uplink)

- From a machine on the physical network, run:

  ```bash
  curl http://<router-0-external-ip>
  ```

  Expected: the HTML content from `web-server`, forwarded by the DNAT rule on `router-0 eth4` (TCP 80 → `10.0.4.10:80`).

- You can also verify the rule is active from a serial shell on `router-0`:

  ```bash
  show nat destination rules
  ```

### 11. Firewall

Until now every LAN reaches every other, and the uplink answers on any port. This step makes `router-0` an edge: LAN 1 becomes a guest network that gets the internet and nothing else, the outside reaches only the published web, and the router itself takes connections from LAN 0 and `router-1` alone.

Before loading it, note what is open: from `host-1`, `ping -c 2 10.0.0.10` reaches `host-0` and `wget -qO- http://10.0.4.10` gets the page; `nc -z -w 3 10.0.1.1 22` fails at once, refused by `router-0`, which has nothing on that port.

- Load `network_conf_firewall.json`. It sends the rules first and the policies last, so nothing the lab needs is cut in between.
- Panel of `router-0`, tab **State**, **Firewall rules**: per family and chain the policy, `drop` here, then the rules by number with what each matches, as VyOS renders it in nftables, and their packet and byte counters.

  | Family | Chain | Rule | Lets through |
  | --- | --- | --- | --- |
  | IPv4 | `forward` | 10 | The replies of what a rule let through (established, related) |
  | IPv4 | `forward` | 20 | LAN 0 (`eth2`) to anywhere |
  | IPv4 | `forward` | 30 | `router-1`'s LANs (`eth1`) to the internet (`eth0`) |
  | IPv4 | `forward` | 40 | `router-1`'s LANs to LAN 0 |
  | IPv4 | `forward` | 50 | LAN 1 (`eth3`) to the internet, and nowhere else |
  | IPv4 | `forward` | 60 | The uplink (`eth4`) to `10.0.4.10`, TCP 80, the published web |
  | IPv4 | `input` | 10 | The replies of the router's own connections |
  | IPv4 | `input` | 20 | Everything from `router-1`, OSPF included |
  | IPv4 | `input` | 30 | Everything from LAN 0, the router's management |
  | IPv4 | `input` | 40 | ICMP from anywhere |
  | IPv6 | `forward` | 10 | Replies |
  | IPv6 | `forward` | 20 | LAN 0 to anywhere |

- What still works: step 8 from `host-0`, `ping -c 3 10.0.0.10` from `host-2`, from `host-1` its gateway and `ping 8.8.8.8` when the cluster has a way out, and from outside the published web of step 10.
- What no longer does:
  - From `host-1`, `ping -c 2 10.0.0.10` and `wget -qO- -T 5 http://10.0.4.10`: the guests reach the internet only.
  - From `host-1`, `nc -z -w 3 10.0.1.1 22` now waits three seconds, while from `host-0` `nc -z -w 3 10.0.0.1 22` is still refused at once (input 30).
  - From a serial shell on `router-1`, `ping -c 2 fd00:a::10`: IPv6 goes into LAN 0 as replies only.
  - From outside, a connection to another port of the uplink's address waits instead of being refused.
- **Firewall rules** again: rule 50 counted `host-1`'s way out and rule 20 LAN 0's traffic.
- Restart `router-0` from its menu: the VM boots again, KubeNDT puts the rules back with the policies, and the adjacency with `router-1` comes back to `Full`, its hellos let in by input 20.
- To try, each undone with `firewall_remove_rule` or by sending the rule again:
  - Remove input 20: within the dead interval, 40 s, the adjacency with `router-1` goes down and `host-0` loses LANs 2 and 3, while the web, behind `router-0`'s static route, still answers. Sent again, it is `Full` in seconds.
  - Add rule 55 to `forward`, `accept`, in `eth3`, destination `10.0.4.10/32`, protocol `tcp`, port 80: the guests get the web page too, and still nothing else of the inside.

Notes on the rules:

- A rule is `firewall_add_rule` with a chain (`forward`, `input` or `output`), a number and an action (`accept`, `drop` or `reject`), and what it matches: interfaces in and out, source and destination, protocol (`tcp`, `udp` or `icmp`), destination port and connection state. The chain is checked from the lowest number up and the first match decides; nothing matching, the policy does (`firewall_set_policy`). A rule sent again with the same number replaces it whole, and `firewall_remove_rule` takes it by number. It is the same on the FRR and Linux routers of example 4.
- The rules are VyOS's own `firewall ipv4 forward filter`, `input filter` and `output filter` rules under their numbers, as `show firewall` in the node's shell lists them.
- A port forward changes the destination before the forward chain sees the packet, so rule 60 names the web's own address, not the uplink's.
- OSPF is protocol 89, not one a rule takes, so input 20 lets in all of `eth1`.
- VyOS writes its chains anew at each commit of the firewall, so the counters start again from it.

### 12. Loopbacks

Every address so far belongs to a cable, and goes with it. This step gives each router an address on `lo`, which answers while any path to the router is up, and `router-1` a loopback of its own with a whole network on it, all three announced by OSPF.

- Load `network_conf_loopbacks.json`.
- Panel of `router-0`, tab **State**, **Routes**: `10.255.0.2/32` and `10.0.50.0/24` learned by OSPF through `eth1`. **Interfaces** on `router-1` lists `lo` with `10.255.0.2/32` and `dum0` with `10.0.50.1/24`.
- From `host-0`:

  ```bash
  ping -c 3 10.255.0.2    # router-1's lo
  ping -c 3 10.0.50.1     # the loopback added on router-1
  ```

- From `host-2`, `ping -c 3 10.255.0.1` reaches `router-0`'s `lo`, let in by input 20 of step 11.

Notes on the loopbacks:

- `lo` takes addresses like any interface, with `set_ip`, `replace_ip` and `remove_ip`; `127.0.0.1` stays whatever is sent.
- `add_loopback` creates another one, named `dum<N>` (`dum0`, `dum1`), with an address if given, and `remove_loopback` deletes it with what was configured on it. VyOS has them under `interfaces dummy`, the FRR and Linux routers as dummy links (example 9 uses them on FRR). No link end can be named `dum<N>`.
- Each router announces them in the way its OSPF is set: `router-0` with a network statement for the `/32` of its `lo`, `router-1` by adding `lo` and `dum0` as interfaces.
- A router ID is a number, not an address: `ospf_set_router_id` with the address on `lo` is the usual pairing, left as it was here so the adjacency of step 7 is not restarted.

### 13. A backup route and a null route

`router-0` knows LAN 2 and LAN 3 through OSPF alone. This step puts a static route behind each, on distance 200, which the router keeps aside while OSPF (distance 110) has the prefix and uses when OSPF loses it, and a null route for the whole `10.0.0.0/16`, so a packet for a LAN the site does not have dies on the edge router and does not leave through its SNAT.

- Load `network_conf_backup_route.json`.
- Panel of `router-0`, tab **State**, **Routes**: `10.0.2.0/24` and `10.0.3.0/24` still by OSPF, each with a static twin that is not installed, and `10.0.0.0/16` static with no gateway.
- Silence OSPF on the transit link: load a network conf with `ospf_remove_no_passive` and `iface: eth1` on `router-0`. After the dead interval, 40 s, the neighbour is gone and **Routes** shows the two prefixes as static, distance 200. From `host-0`:

  ```bash
  ping -c 3 10.0.2.10    # still answers, over the backup route
  ```

- `ospf_no_passive` with `iface: eth1` brings the adjacency back, and OSPF takes the two prefixes again.
- From `router-0`'s console, `show ip route 10.0.77.1`, a LAN nobody has: it matches `10.0.0.0/16` and is `unreachable (blackhole)`. Before this step it followed the default route out of the topology.

Notes on the routes:

- `add_static_route` takes a `distance`, 1 to 255. Routes to one prefix on different distances stand side by side and the lowest is the one in use, two on one distance share it; sent again, a route takes the distance of the last call. On a plain Linux node, which has no distance, it is the route's metric, and a second route on one metric takes the place of the first.
- The default route has a backup the same way: `add_static_route` to `0.0.0.0/0` (or `::/0`) with a `distance` of 2 or more. `set_default_route` and `remove_default_route` own the default route alone, the one with no distance, so a change of gateway or a removal leaves the backup where it is. Without a distance the static route is refused: that place is the default route's, which takes `bfd` to be watched as a static route does.
- Both backups name their `device`, which ties each to its cable: when the cable goes down the route goes with it, and the next one to the prefix takes over.
- `add_blackhole_route` and `remove_blackhole_route` take a prefix, and a `distance` too. VyOS and FRR refuse a blackhole on the distance of a gateway to the same prefix: behind it, on a higher one, it is the last resort when the gateway goes.

### 14. DHCP and DNS

Until here every host has the address its link declares. This step makes `router-1` the DHCP server of LAN 3 and a DNS server for LAN 2 and LAN 3: `host-3` gives up its fixed address and asks for one, and `host-2`, which keeps its own, only takes the router as its resolver.

- Load `network_conf_dhcp_dns.json`.
- Panel of `router-1`, tab **State**, **DHCP leases**: `host-3` under `10.0.3.0/24`, with an address between `.100` and `.199` and the seconds its lease has left.
- Panel of `host-3`, **State**, **DHCP client**: its address, `10.0.3.1` as gateway and resolver and `lab` as domain. `ip addr` in its terminal no longer shows `10.0.3.10`.
- From `host-3`, the web server by a name the router was given:

  ```bash
  wget -qO- http://web.lab
  ```

- From `host-2`, `host-3` by the name of its lease:

  ```bash
  nslookup host-3.lab
  ```

Notes on the servers:

- A pool is the subnet it serves: `dhcp_add_pool` with the range, the gateway, the resolvers and the domain its hosts are told. Sent again it is written whole. `static_leases` keeps an address for a host by its MAC.
- `dns_set_server` names the router's own addresses it answers on. It knows the names given with `dns_add_host` and the hosts its DHCP server named, each under the pool's domain. `dns_servers` would be who it asks for the rest.
- The client on `host-3` is `dhcp_client_enable`: it takes the address, the default route and the resolver from the lease and renews it. `dhcp_client_disable` gives the address back and leaves the host with the default route and the resolver it had before.

### 15. One LAN on both routers

`host-4` and `host-5` have been since the deploy on a port of each router that has no address, `eth5`, each alone on its cable. This step makes one LAN of the two, `10.0.5.0/24`, with a VXLAN tunnel between the routers: it carries the LAN's frames whole inside UDP packets, so a LAN reaches across a routed network. It needs the loopbacks of step 12, the tunnel's two ends.

- Load `network_conf_vxlan.json`. Each router gets the tunnel, `vxlan10`, and a bridge, `br0`, with the tunnel and `eth5` as its ports. On `router-1` the bridge takes `10.0.5.1/24`, the LAN's gateway, and joins OSPF.
- Panel of either router, tab **State**, **VXLAN tunnels**: `vxlan10` with its number, 10, its two ends, `br0` as its bridge and an MTU of 1450.
- From `host-4`:

  ```bash
  ping -c 3 10.0.5.20          # host-5, behind the other router
  traceroute -n 10.0.5.20      # one hop, no router in between
  wget -qO- http://10.0.4.10   # the web server, through a gateway that is on router-1
  ```

- **MAC table** on `router-0`: the MAC of `host-5` behind `vxlan10`, learnt as on any port.
- From `host-0`, `ping -c 3 10.0.5.10` reaches `host-4`. `router-0` knows `10.0.5.0/24` by OSPF, through `router-1`: the packet crosses to `router-1` routed and comes back to `router-0` inside the tunnel.
- To try: a pool for `10.0.5.0/24` on `router-1` (`dhcp_add_pool`, as in step 14) and `dhcp_client_enable` on `eth1` of `host-4`. It takes its lease from the other router, its broadcast crossing the tunnel.

Notes on the tunnel:

- `vxlan_add_tunnel` takes a name, `vxlan<N>`, a number (`vni`) that both ends share, this router's address as `local` and the other's as `remote`. Sent again it changes the tunnel where it stands, and `vxlan_remove_tunnel` deletes it, out of its bridge first. FRR and Linux routers take the same two actions.
- The tunnel is a port for a bridge, `setup_bridge`, whose name on VyOS is `br<N>`, and the LAN's address goes on the bridge. With an address of its own and no bridge it is a routed link between the two routers, as the GRE tunnel of example 9.
- Its ends are the loopbacks, which answer by whatever path OSPF has, and `router-0`'s firewall lets its packets in with the rest of what `router-1` sends (input 20). What crosses the bridge is not routed, so the forward chain does not see it.
- A packet as large as the links carry, 1450 bytes, does not fit with the tunnel's 50 around it. The first one is answered with the size that does, 1400, and the host sends the next ones smaller: `ping -s 1422 10.0.5.20` loses its first packet and no other.

## Troubleshooting

- QEMU-based pods boot slower than regular pods. If `router-0` or `router-1` appear `Running` but are not yet Ready or reachable via serial shell, wait a few more seconds for the VyOS VM to finish booting.
- If `show ip ospf neighbor` is empty, verify that the `10.0.10.0/30` link is up on both routers and that `eth1` is active in OSPF on each: `ospf_no_passive` on `router-0`, `ospf_add_interface` on `router-1`.
- If inter-subnet ping fails, verify both routers have OSPF-learned routes with `show ip route`.
- If `web-server` is unreachable, verify `router-0` has its static route to `10.0.4.0/24` via `10.0.10.2` and that `web-server` has a default route via `10.0.4.1`.
- If internet access does not work, verify `router-0` has `SNAT` enabled on `eth0` and that pods in the cluster can reach the internet at all (the routers leave through the cluster network, not through the external uplink).
- If DNAT does not forward traffic, verify the rule appears in `show nat destination rules` on `router-0`, that the external IP on `eth4` is reachable from the physical network, and that `router-0` has a static route to `10.0.4.0/24` via `router-1` so it can reach `web-server` after translating.
- If `wget` to `web-server` returns a default nginx page instead of your content, verify the `web-server/index.html` file was created in the namespace file manager before importing the topology.
- If `host-4` does not reach `host-5` after step 15, check that step 12 was applied: the tunnel runs between the routers' loopbacks, and **VXLAN tunnels** shows it `UP` even when its far end does not answer.
- If a path stops after step 11, **Firewall rules** on `router-0` shows each rule with its counter; a rule that should match and stays at zero has its interfaces swapped (`in_iface` is where the packet came in) or names the address the packet had before the DNAT. Setting the policies back to `accept` opens the router while looking.

> Last reviewed: 23 Dec 2026
