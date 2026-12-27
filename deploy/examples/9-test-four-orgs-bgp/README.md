# 9-test-four-orgs-bgp

Four organizations, each with its own interior routing, joined in a ring by eBGP: organization A runs RIPv2, B runs OSPFv2, C runs IS-IS over IPv4, and D is IPv6-only on IS-IS and reaches the other three through NAT64 at its border. The example exercises:

- BGP, IS-IS and NAT64 on FRR, next to the RIP and OSPF of the earlier examples: four IGPs redistributed into one eBGP ring
- An IPv6-only organization whose hosts talk to IPv4 ones through the well known prefix `64:ff9b::/96`
- Loopbacks in organization B: its router IDs become addresses on `lo` that the other organizations reach
- BGP policy on the ring: one organization prefers a transit with a local preference, another prepends its AS toward a neighbour
- A default route from every border router, each in its organization's protocol, and SNAT on the borders as the way out
- Aggregates and prefix filters on the ring: three organizations announce one prefix each, and two say what they will not carry
- A GRE tunnel between the borders of two organizations that are not neighbours, across the two in between
- A 32 pod, 36 link topology deployed and configured from twelve files, read back from the State tab of the node panel (BGP and IS-IS neighbours, BGP and kernel routes) and the routers' consoles

## Prerequisites

| What it needs | |
| --- | --- |
| Pods | 32 |
| Memory | Up to about 950 MiB |
| CPU | Up to about 1 core |
| Images | All public, pulled when it deploys |
| Licences | None |
| Cluster | KubeNDT Meshnet for its link kinds, and internet from the pods for the last check of step 11 |

## Topology Overview

![Topology](../../../doc/images/tests/9-test-four-orgs-bgp.png)

Nodes deployed:

| Node | Driver | Image | Replicas | Role |
| --- | --- | --- | --- | --- |
| `ra` | `FRRRouterDriver` | `quay.io/frrouting/frr:10.7.1` | 4 | Organization A routers, RIPv2. `ra-0` is A's border router |
| `sa` | `OpenVSwitchDriver` | `ghcr.io/emigcm98/kubendt-ovs:3.7.1` | 2 | Organization A switches, one per LAN |
| `ha` | `HostDriver` | `alpine:3.24.2` | 2 | Organization A hosts, one per LAN |
| `rb`, `sb`, `hb` | as above | as above | 4, 2, 2 | Organization B, OSPFv2 in area 0. `rb-0` is B's border router |
| `rc`, `sc`, `hc` | as above | as above | 4, 2, 2 | Organization C, IS-IS level 2 over IPv4. `rc-0` is C's border router |
| `rd`, `sd`, `hd` | as above | as above | 4, 2, 2 | Organization D, IPv6 only, IS-IS level 2 over IPv6. `rd-0` is D's border router and its NAT64 |

Every organization has the same shape: a square of four routers, `rX-0` to `rX-3`, with the border router `rX-0` holding the two ring links and the LANs hanging off `rX-1` and `rX-3`, each behind its own switch with one host. The diagram names the routers from 1 and Kubernetes numbers replicas from 0, so `ra-3` is RA4; the tables below use the pod names.

Organization A, `172.16.0.0/16`, AS 65001, RIPv2:

| Segment | Subnet | Ends |
| --- | --- | --- |
| LAN A1 | `172.16.1.0/24` | `ra-1 eth1` (`.1`), `ha-0` (`.10`) behind `sa-0` |
| LAN A2 | `172.16.2.0/24` | `ra-3 eth1` (`.1`), `ha-1` (`.10`) behind `sa-1` |
| RA1-RA2 | `172.16.255.0/30` | `ra-0 eth3` (`.1`), `ra-1 eth2` (`.2`) |
| RA2-RA3 | `172.16.255.4/30` | `ra-1 eth3` (`.5`), `ra-2 eth1` (`.6`) |
| RA3-RA4 | `172.16.255.8/30` | `ra-2 eth2` (`.9`), `ra-3 eth3` (`.10`) |
| RA4-RA1 | `172.16.255.12/30` | `ra-3 eth2` (`.13`), `ra-0 eth4` (`.14`) |

Organizations B (`172.17.0.0/16`, AS 65002, OSPFv2) and C (`172.18.0.0/16`, AS 65003, IS-IS) repeat the plan on their own block: the same LANs, links, interfaces and host numbers with `172.17` and `172.18` in place of `172.16`. B's OSPF router IDs are `172.17.0.1` to `172.17.0.4` for `rb-0` to `rb-3`; C's IS-IS NETs are `49.0003.0000.0000.0001.00` to `49.0003.0000.0000.0004.00` for `rc-0` to `rc-3`, area `49.0003`.

Organization D, `fd00:4::/32`, AS 65004, IS-IS over IPv6, NETs `49.0004.0000.0000.0001.00` to `49.0004.0000.0000.0004.00`:

| Segment | Subnet | Ends |
| --- | --- | --- |
| LAN D1 | `fd00:4:1::/64` | `rd-1 eth1` (`::1`), `hd-0` (`::10`) behind `sd-0` |
| LAN D2 | `fd00:4:2::/64` | `rd-3 eth1` (`::1`), `hd-1` (`::10`) behind `sd-1` |
| RD1-RD2 | `fd00:4:f1::/64` | `rd-0 eth3` (`::1`), `rd-1 eth2` (`::2`) |
| RD2-RD3 | `fd00:4:f2::/64` | `rd-1 eth3` (`::1`), `rd-2 eth1` (`::2`) |
| RD3-RD4 | `fd00:4:f3::/64` | `rd-2 eth2` (`::1`), `rd-3 eth3` (`::2`) |
| RD4-RD1 | `fd00:4:f4::/64` | `rd-3 eth2` (`::1`), `rd-0 eth4` (`::2`) |

D owns one IPv4 block, `172.19.0.0/24`, which nothing in D carries: it is the NAT64 pool of `rd-0`, the addresses its hosts borrow when they talk to the other organizations, and what `rd-0` announces to the ring. The translation prefix is the well known `64:ff9b::/96`, so from D the host `ha-0` is `64:ff9b::172.16.1.10`.

The ring, `172.31.0.0/28`, one /30 per border link, each a serial line between two organizations (`kind: serial`, 1.544 Mbit/s each way). It needs KubeNDT Meshnet with link kinds (`supported` in `GET /network/link-kinds`); on another Meshnet drop the `kind` fields of the topology file.

| Link | Subnet | Ends |
| --- | --- | --- |
| A-B | `172.31.0.0/30` | `ra-0 eth2` (`.1`), `rb-0 eth1` (`.2`) |
| B-C | `172.31.0.4/30` | `rb-0 eth2` (`.5`), `rc-0 eth1` (`.6`) |
| C-D | `172.31.0.8/30` | `rc-0 eth2` (`.9`), `rd-0 eth1` (`.10`) |
| D-A | `172.31.0.12/30` | `rd-0 eth2` (`.13`), `ra-0 eth1` (`.14`) |

## Files In This Folder

- `topology-network-test-four-orgs-bgp.json`: the 32 nodes and 36 links of the four organizations, the ring included
- `network_conf_a_rip.json`: organization A: hosts, switches and RIP on the four routers
- `network_conf_b_ospf.json`: organization B: hosts, switches and OSPF in one area, every router link point-to-point
- `network_conf_c_isis.json`: organization C: hosts, switches and IS-IS level 2 over IPv4
- `network_conf_d_isis.json`: organization D: hosts with an IPv6 default route, switches and IS-IS level 2 over IPv6
- `network_conf_d_nat64.json`: NAT64 on `rd-0` and the translation prefix handed to D's IS-IS
- `network_conf_bgp.json`: eBGP on the four border routers, each trading its IGP for what the ring sends
- `network_conf_b_loopbacks.json`: step 9, the loopbacks of organization B
- `network_conf_bgp_policy.json`: step 10, a local preference on `ra-0` and a prepend on `rd-0`
- `network_conf_defaults.json`: step 11, a default route from each border and SNAT on its cluster interface
- `network_conf_bgp_filters.json`: step 12, an aggregate on three borders and prefix filters on two
- `network_conf_gre.json`: step 13, a GRE tunnel between `ra-0` and `rc-0` and the routes through it

Apply them in that order. After the first four each organization routes within itself and knows nothing of the others; the fifth gives D a way out; the sixth joins the four; the last five are steps 9 to 13.

## Notable Characteristics

- Four interior protocols, each kept quiet towards the hosts in its own way: RIP with `rip_passive_interface` on the LAN, OSPF with `ospf_passive_default` and `ospf_no_passive` on the router links, IS-IS with `isis_passive_interface`. OSPF and IS-IS make every router link `point-to-point`, so no DR or DIS is elected on them.
- IS-IS runs level 2 only, one area per organization, and carries one address family per organization: `isis_add_interface` without `family` puts an interface in IS-IS for IPv4 (C), with `family: "6"` for IPv6 (D). The NET of each router ends in its replica number plus one.
- Only the border routers speak BGP. Each one redistributes its IGP into BGP (`bgp_redistribute`) and BGP back into its IGP (`rip_redistribute`, `ospf_redistribute`, `isis_redistribute` with `bgp`), so the interior routers of A learn C's LANs as RIP routes, B's as OSPF `E2` routes, C's as IS-IS routes, with no idea the ring exists; from step 12 an organization is one /16 to the others. The border's own links are not redistributed (`connected` would carry the pods' management network along), so a border's /30s stay private to its organization, as in example 8. `rd-0` announces its pool with `bgp_add_network` instead, since D has no IPv4 IGP to redistribute.
- NAT64 is tayga from the toolbox: `nat64_enable` with the pool creates the `nat64` tun device, starts the translator, which takes the first pool address as its own, and routes the pool and the prefix into the device once the translator holds it. The prefix reaches `rd-1` to `rd-3` by `isis_redistribute` of the `kernel` routes for IPv6, so the hosts of D route `64:ff9b::/96` to the border like any other prefix. A host of A answers to a pool address, which the ring carries back to `rd-0`.
- The ring gives every pair of organizations two paths. BGP prefers the shorter AS path, so A reaches B and D directly and C through one of them; which one is the tie-break between two equal paths, visible in `show ip bgp` on `ra-0`, until step 10 settles it with a policy.
- Nothing in D but `rd-0` has an IPv4 address on the topology (the pods keep their IPv4 `eth0` for Kubernetes). The hosts ping, trace and fetch over IPv6 only.

## Step-By-Step (UI)

### 1. Create namespace

Create a namespace (e.g. `four-orgs` or any name you prefer).

### 2. Import topology

- Go to the namespace graph view.
- Click **Import topology**.
- Select `topology-network-test-four-orgs-bgp.json`.
- Wait until the 32 nodes are running (about a minute).

### 3. Organization A: RIPv2

- Click **Load network conf** and select `network_conf_a_rip.json`.
- Open the panel of `ra-2`, tab **State**, section **RIP routes**: both LANs and the two far links, within a RIP update (30 s). The same from the console:

  ```bash
  vtysh -c "show ip rip"
  ```

- From `ha-0` (LAN A1), reach LAN A2:

  ```bash
  ping -c 3 172.16.2.10
  ```

### 4. Organization B: OSPFv2

- Load `network_conf_b_ospf.json`.
- Panel of `rb-2`, **State**, **OSPF neighbors**: `rb-1` and `rb-3` in `Full/-`, the point-to-point state. **OSPF interfaces** shows `eth1` and `eth2` as `point-to-point`.
- From `hb-0`:

  ```bash
  ping -c 3 172.17.2.10
  ```

### 5. Organization C: IS-IS over IPv4

- Load `network_conf_c_isis.json`.
- Panel of `rc-2`, **State**, **IS-IS neighbors**: `rc-1` and `rc-3` at level 2, state `Up`. From the console, the adjacencies and what IS-IS put in the table:

  ```bash
  vtysh -c "show isis neighbor"
  vtysh -c "show ip route isis"
  ```

- From `hc-0`:

  ```bash
  ping -c 3 172.18.2.10
  ```

### 6. Organization D: IS-IS over IPv6

- Load `network_conf_d_isis.json`.
- Panel of `rd-2`, **State**, **IS-IS neighbors**: the same picture as in C. The routes are IPv6:

  ```bash
  vtysh -c "show ipv6 route isis"
  ```

- From `hd-0`, reach LAN D2:

  ```bash
  ping -c 3 fd00:4:2::10
  ```

### 7. NAT64 at D's border

- Load `network_conf_d_nat64.json`.
- On `rd-0`, the translator and its routes:

  ```bash
  ip addr show nat64
  ip route show 172.19.0.0/24
  ip -6 route show 64:ff9b::/96
  ```

  Expected: the `nat64` tun device up, the pool and the prefix routed into it (`K` routes in `vtysh -c "show ip route"` and `show ipv6 route`).

- On `rd-2`, the prefix arrived by IS-IS:

  ```bash
  vtysh -c "show ipv6 route 64:ff9b::/96"
  ```

  Nothing answers through it yet: the pool is not announced anywhere until the ring is up.

### 8. The ring

- Load `network_conf_bgp.json`.
- Panel of any border router, **State**, **BGP neighbors**: two neighbours `Established` with prefixes received on both. From `ra-0`'s console, the whole table:

  ```bash
  vtysh -c "show bgp summary"
  vtysh -c "show ip bgp"
  ```

  Expected: B's and D's prefixes with an AS path of one hop, C's with two; `172.19.0.0/24` from AS 65004 is all that D announces.

- On `ra-2`, the rest of the world arrives through RIP; on `rb-1` as `E2` routes; on `rc-2` as IS-IS routes:

  ```bash
  vtysh -c "show ip rip"              # on ra-2
  vtysh -c "show ip ospf route"       # on rb-1
  vtysh -c "show ip route isis"       # on rc-2
  ```

- End to end over IPv4:

  ```bash
  ping -c 3 172.17.2.10    # from ha-0 to hb-1
  ping -c 3 172.18.2.10    # from hb-0 to hc-1
  ping -c 3 172.16.2.10    # from hc-0 to ha-1, two ASes away
  ```

- From D, IPv6 only, through NAT64:

  ```bash
  ping -c 3 64:ff9b::172.16.1.10    # from hd-0 to ha-0
  ping -c 3 64:ff9b::172.18.2.10    # from hd-1 to hc-1
  ```

- Capture on `rd-0 eth2` (the D-A link) from the node's or the link's menu while `hd-0` pings: the packets on the wire are IPv4, from a `172.19.0.x` address of the pool to `172.16.1.10`, and the replies come back to the pool. Capture on `rd-0 eth3` for the IPv6 side of the same exchange.
- Trace from `hd-0` to `64:ff9b::172.16.1.10` from the **Tools** menu, or `traceroute6 -n 64:ff9b::172.16.1.10` from its shell: `rd-1` and `rd-0` over IPv6, the translator itself (`fd64:ac13::1`, tayga's own address), `rd-0` again on its IPv4 side, then `ra-0` as `64:ff9b::172.31.0.14`, `ra-1` as `64:ff9b::172.16.255.2` and the host. Every IPv4 hop answers as an address under the prefix: the ICMP errors are translated too. The IPv4 hop of `rd-0` shows the pod's own `eth0` address, the only IPv4 one the kernel can pick for a packet leaving through the tun device.

### 9. Loopbacks in organization B

B's router IDs, `172.17.0.1` to `172.17.0.4`, were numbers until now. This step puts each on its router's `lo` and into OSPF, so a router has an address that is no cable's, and gives `rb-2` a loopback of its own with a network, `172.17.100.0/24`, that no host is on.

- Load `network_conf_b_loopbacks.json`.
- Panel of `rb-0`, **State**, **Routing table**: `172.17.0.2/32` to `172.17.0.4/32` and `172.17.100.0/24` by OSPF. **Interfaces** on `rb-2` lists `lo` with `172.17.0.3/32` and `dum0` with `172.17.100.1/24`.
- From `hb-0`, inside B, and from `ha-0`, in A, where they arrive as any other prefix `rb-0` redistributes:

  ```bash
  ping -c 3 172.17.0.3      # rb-2's lo
  ping -c 3 172.17.100.1    # the loopback added on rb-2
  ```

- Disable `rb-2 eth1` (its link to `rb-1`) from the interface menu: `172.17.0.3` keeps answering `hb-0`, now round the square through `rb-0` and `rb-3`. Enable the interface again.
- `172.17.0.1`, on the border itself, stays inside B: `rb-0` redistributes what it learns by OSPF, not its own addresses.

`lo` takes addresses with `set_ip`; `add_loopback` creates another loopback, named `dum<N>`, with an address if given, and `remove_loopback` deletes it. Example 6 does the same on VyOS.

### 10. Policy on the ring

So far the ring ran on BGP's defaults, and between two paths of the same length the tie-break chose. Here two organizations say what they want. A takes D as its transit: `ra-0` gives every route `rd-0` announces a local preference of 200, which BGP looks at before the AS path. D wants what comes to its pool to arrive through C: `rd-0` prepends its AS twice on what it announces to `ra-0`, so from A's side everything D offers looks two ASes further.

- Load `network_conf_bgp_policy.json`.
- Panel of `ra-0`, **State**, **BGP routes**: C's LANs, `172.18.1.0/24` and `172.18.2.0/24`, have two paths each and the best is the one through `172.31.0.13` (`rd-0`), LocPrf 200, AS path `65004 65004 65004 65003`, four ASes against the two through B: the preference comes first, and the prepend rides on everything D announces to A, its own pool (`65004 65004 65004`) and what it passes on. B's LANs may show there through D too, or straight as before: D offers A a path to B only when its own runs through C.
- Panel of `rb-0`, **BGP routes**: `172.19.0.0/24` through A is `65001 65004 65004 65004`, through C `65003 65004`, the best. B now reaches D's pool through C, where before it was a tie.
- Trace from `ha-0` to `172.18.2.10` from the **Tools** menu: `ra-1`, `ra-0`, then `172.31.0.13`, D's border, and into C from there.

`bgp_set_import_policy` and `bgp_set_export_policy` take a neighbour and what to set on its routes (`local_preference`, `med`, `prepend` with the AS numbers to put ahead), and write the whole policy each time; the `remove` of each takes it away. Sessions that are up pick the change by themselves. `bgp_add_neighbor` also takes `next_hop_self`, `route_reflector_client`, `default_originate` and `password`, and `bgp_set_timers` the keepalive and holdtime of the sessions made after it.

### 11. A default route from every border, and a way out

So far an organization knows the prefixes of the other three and nothing else: a packet for any other address dies at the first router. Here each border gives its organization a default route, in the organization's own protocol, and takes SNAT on its cluster interface, so the default leads somewhere.

- Load `network_conf_defaults.json`. The borders originate the default: `rip_originate_default` on `ra-0`, `ospf_originate_default` on `rb-0`, `isis_originate_default` on `rc-0` and, with `family: "6"`, on `rd-0`. Each one also takes `enable_snat` on `eth0`. The other routers of A, B and C drop the default route their pod came with (`remove_default_route`), which they would otherwise keep ahead of the one they learn; D's routers have none for IPv6.
- Panel of `ra-2`, **State**, **Routing table**: `0.0.0.0/0` by RIP. On `rb-2` it comes by OSPF, on `rc-2` by IS-IS, and on `rd-2` it is `::/0` by IS-IS.
- From `ha-0`, `hb-0` or `hc-0`, where the cluster reaches the internet:

  ```bash
  ping -c 3 8.8.8.8
  ```

  A trace from the **Tools** menu shows the routers of the organization up to its border and the packet leaving the topology there.

- From `hd-0`, IPv6 only, the same internet is `64:ff9b::8.8.8.8`: the NAT64 of `rd-0` turns the packet into IPv4 from its pool and the SNAT sends it out.

  ```bash
  ping -c 3 64:ff9b::8.8.8.8
  ```

IS-IS takes three more things this example does not use: `isis_set_overload_bit`, for a router that stays in the topology and carries nobody's traffic, `isis_set_timers` with the hello interval and multiplier of an interface, and passwords, `isis_set_authentication` on an interface and `isis_set_area_authentication` for the LSPs of a level.

### 12. Summaries and filters on the ring

Every border has announced its organization network by network, and taken whatever its neighbours offered. Here A, B and C announce one prefix each, their /16, and two of them say what they will not carry: A stops offering B a way to D's pool, and C takes from D nothing but the pool, so D is no transit for it.

- Load `network_conf_bgp_filters.json`.
- Panel of `rb-0`, **State**, **BGP routes**: A is `172.16.0.0/16` and C `172.18.0.0/16`, with none of their LANs. `172.19.0.0/24` has one path left, through C: the one through A of step 10 is gone, since `ra-0` denies the pool in what it exports to `rb-0`.
- Panel of `rc-0`, **BGP routes**: from `172.31.0.10` (`rd-0`) only `172.19.0.0/24`. A's /16 comes through B alone, where D offered a path too.
- Panel of `ra-2`, **Routing table**: B and C are one RIP route each, `172.17.0.0/16` and `172.18.0.0/16`.
- The pings of step 8 still answer. `ha-0` reaches `hc-1` through D, as step 10 left it, and the replies come back through B: C no longer hears of A from D.
- On `ra-0`, `vtysh -c "show ip route 172.16.77.1"`, a network A does not have: it matches `172.16.0.0/16` and is `unreachable (blackhole)`. A router holds a null route for the aggregate it announces, so what no LAN matches dies at the border and does not follow the default of step 11 out of the topology.

`bgp_add_aggregate` takes a `cidr` and announces it while the router has a more specific prefix in its BGP table, next to them or, with `summary_only`, in their place; `bgp_remove_aggregate` takes it back. A policy takes `permit` and `deny`, lists of prefixes, next to what it sets. A prefix stands for itself and what is inside it (`0.0.0.0/0` for the default route alone), what is denied is looked at first, and with a `permit` list nothing else passes.

### 13. A private tunnel between A and C

A and C are not neighbours on the ring: what one sends the other crosses B or D, router by router. Here their borders set up a GRE tunnel between them and send each other's LANs through it, so the organizations in between carry packets from one border to the other and are no hop on the way.

- Load `network_conf_gre.json`. Each border gets a loopback inside its own /16 (`172.16.0.1` on `ra-0`, `172.18.0.1` on `rc-0`), which the other reaches through the aggregates of step 12, a tunnel `tun0` from its loopback to the other's with an address of its own (`10.255.13.1/30` and `.2`), and a static route to each LAN of the other organization through the far end of the tunnel.
- Panel of `ra-0`, **State**, **GRE tunnels**: `tun0` from `172.16.0.1` to `172.18.0.1`, up, with an MTU of 1426, the links' 1450 less the 24 bytes GRE adds. `ping 10.255.13.2` from its shell answers: that is `rc-0`, one hop away.
- Right-click `ha-0`, open **Tools** and **Traceroute from here** to `hc-0`: `ra-1`, `ra-0`, `rc-0` at `10.255.13.2`, `rc-1` and `hc-0`. No router of B or D is on the path, where step 12 left the way out through D and the way back through B.
- The routes through the tunnel name the two LANs, not the /16. The far end of the tunnel, `172.18.0.1`, is inside that /16 and has to be reached outside the tunnel, or the tunnel would be sent into itself.

`gre_add_tunnel` takes the tunnel's name (`tun0`, `tun1`), its two ends as `local` and `remote`, and optionally its own address as `cidr` and an `mtu`; `gre_remove_tunnel` takes it away with what ran on it. Both ends get the same MTU, the platform's link MTU less 24 unless one is given, since a routing protocol across a tunnel whose ends disagree does not come up. Once there the tunnel is an interface like any other: a static route or `ospf_add_interface` names it. FRR, Linux and VyOS routers take these actions.

## Experiments

- **Break the ring.** Disable `ra-0 eth1` (the D-A link) from the interface menu: `ra-0` loses its session with `rd-0` and the routes it preferred with it, so C comes back through B and D's pool is three ASes away. Enable the interface again and the preferred paths return.
- **Restart the NAT64.** Restart `rd-0` from its menu: IS-IS, BGP and the translator are replayed, the two sessions come back and `hd-0` reaches `ha-0` again within a minute.
- **An IPv6 island.** Remove the NAT64 (`nat64_disable` on `rd-0` through **Load network conf**): D keeps routing inside and loses the other three, since nothing in D has an IPv4 address to send from.

## Troubleshooting

- An IS-IS neighbour stuck in `Init` on the State tab has the two ends in different families or levels: both need `isis_add_interface` with the same `family` and a level the router runs (`level-2` here). The LSP MTU is 1277 on purpose, the lowest the standard allows, so links below 1500 never drop LSPs.
- A BGP neighbour in `Active` or `Connect` has the wrong address or AS on one end: the neighbour is the far end's ring address and the remote AS its organization's.
- If `hd-0` cannot reach `64:ff9b::172.16.1.10`, check in this order: `ip -6 route` on `rd-2` holds `64:ff9b::/96` by IS-IS (the `kernel` redistribution on `rd-0`), `show ip bgp 172.19.0.0/24` on `ra-0` has the pool, and `tayga` is running on `rd-0` (`pgrep tayga` in its toolbox). The platform starts tayga with `wkpf-strict no`, so private IPv4 addresses behind the well known prefix are translated, which a stock tayga refuses.
- The hosts of D resolve nothing: no DNS64 here. Use addresses, `64:ff9b::` followed by the IPv4 one.

> Last reviewed: 27 Dec 2026
