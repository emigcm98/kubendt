# 14-test-two-domains-pce

Two providers side by side, each a domain of its own: its own IS-IS, its own segment routing and its own router that computes paths, a PCE. Their border routers speak eBGP, and a host of one reaches a host of the other across both cores. First by the shortest way in each domain. Then each PCE is asked for a path that keeps away from the links its domain made expensive, and a colour on what BGP learns sends the traffic into it. Three routers of the first domain and the PCE of the second are Cisco XRd, on an image each site builds on the one it has from Cisco, and the rest are FRR: both kinds take the same actions.

- Two domains joined by eBGP, each with a core that has no route for any host
- A PCE on an XRd router, which draws its map from the IS-IS it takes part in
- An XRd edge and an FRR edge as clients of a PCE, each with a policy
- A second metric on a link, and a path that keeps it least while IS-IS goes on routing by its own
- A colour in a BGP import policy, which is what sends traffic into a policy's path
- Cisco XRd and FRR routers in one core, through the same actions
- The PCE's clients and paths, and an edge's session and policies, read from the State tab

## Prerequisites

| What it needs | |
| --- | --- |
| Pods | 16 |
| Memory | Up to about 9 GiB, some 2.1 GiB for each of the four XRd routers |
| CPU | About 2 cores once it runs, and up to 3 for each XRd router while it starts |
| Images | FRR and the hosts' are public. The XRd node image, `localhost/xrd-router:24.4.2-3`, is built at each site, see [deploy/custom_images/xrd](../../custom_images/xrd/README-xrd.md) |
| Licences | Cisco's, for its XRd control plane image, which that one is built on |
| Cluster | The `mpls_router` and `mpls_iptunnel` kernel modules loaded on the workers, and `fs.inotify.max_user_instances` raised on them for XRd |

An FRR router forwards labels with the kernel of the worker it runs on, so every worker needs the modules `mpls_router` and `mpls_iptunnel` loaded before the example is deployed. An XRd router needs more inotify instances than a worker gives by default. The [XRd image's README](../../custom_images/xrd/README-xrd.md) says how to build the image and what the workers need.

## Topology Overview

![Topology](../../../doc/images/tests/14-test-two-domains-pce.png)

Nodes deployed:

| Node | Driver | Image | Role |
| --- | --- | --- | --- |
| `pa`, `pb`, `pc`, `pd` | `HostDriver` | `alpine:3.24.2` | A host behind each edge router |
| `e1`, `e2` | `XRDRouterDriver` | `localhost/xrd-router:24.4.2-3` | Domain 1's edges. `e2` is its border |
| `c1`, `c2`, `b1` | `FRRRouterDriver` | `quay.io/frrouting/frr:10.7.1` | Domain 1's core: `c1` and `c2` in the row, `b1` the way below |
| `pce1` | `XRDRouterDriver` | `localhost/xrd-router:24.4.2-3` | Domain 1's PCE |
| `e3`, `e4` | `FRRRouterDriver` | `quay.io/frrouting/frr:10.7.1` | Domain 2's edges. `e3` is its border |
| `c3`, `c4`, `b2` | `FRRRouterDriver` | `quay.io/frrouting/frr:10.7.1` | Domain 2's core |
| `pce2` | `XRDRouterDriver` | `localhost/xrd-router:24.4.2-3` | Domain 2's PCE |

A link end on an XRd router is named as the router's interface, `Gi0-0-0-N` for `GigabitEthernet0/0/0/N`, and on an FRR router `ethN`.

Each domain has the same shape, and the second one's addresses are the first one's with `10.2` for `10.1`:

| Segment | Domain 1 | Domain 2 |
| --- | --- | --- |
| The row | `e1`, `c1`, `c2`, `e2` | `e3`, `c3`, `c4`, `e4` |
| The way below | `e1`, `b1`, `e2`, and `b1` to `c1` | `e3`, `b2`, `e4`, and `b2` to `c3` |
| The PCE | `pce1` to `c1` and to `c2` | `pce2` to `c3` and to `c4` |
| Links | `10.1.0.0/30` to `10.1.0.28/30` | `10.2.0.0/30` to `10.2.0.28/30` |
| Hosts | `pa` in `192.168.11.0/24` behind `e1`, `pb` in `192.168.12.0/24` behind `e2` | `pc` in `192.168.21.0/24` behind `e3`, `pd` in `192.168.22.0/24` behind `e4` |
| AS | 65001 | 65002 |

The two borders, `e2` and `e3`, share `10.0.0.0/30`.

Each router has its address on `lo` and, from step 4, an index in segment routing, which gives its label in the block every router keeps, 16000 to 23999. The two domains are two IS-IS, so the same labels serve in both:

| Place | Domain 1 | Domain 2 | Loopback | Index | Label |
| --- | --- | --- | --- | --- | --- |
| The first edge | `e1` | `e3` | `10.D.255.1/32` | 1 | 16001 |
| The row's first | `c1` | `c3` | `10.D.255.2/32` | 2 | 16002 |
| The row's second | `c2` | `c4` | `10.D.255.3/32` | 3 | 16003 |
| The far edge | `e2` | `e4` | `10.D.255.4/32` | 4 | 16004 |
| Below | `b1` | `b2` | `10.D.255.5/32` | 5 | 16005 |
| The PCE | `pce1` | `pce2` | `10.D.255.6/32` | 6 | 16006 |

Between the two edges of a domain the shortest way is the one below, two links against the row's three.

## Files In This Folder

- `topology-network-test-two-domains-pce.json`: the sixteen nodes and twenty-one links, with the graph's layout. The four links toward the hosts declare `mtu` 1400
- `network_conf_core.json`: the hosts' gateways, each router's loopback and IS-IS, and BGP: between the edges of each domain and between the two borders
- `network_conf_segment_routing.json`: segment routing on the twelve routers
- `network_conf_pce.json`: every router tells its links in IS-IS, `pce1` and `pce2` compute, the way below costs 1000 in the second metric, and `e1` and `e3` each ask their PCE for a path to the far edge
- `network_conf_colour.json`: on `e1` and `e3`, what the far edge tells takes colour 10

Apply them in that order.

## Notable Characteristics

- Each domain is the core of [example 13](../13-test-mpls-core/README.md): the hosts' networks are in BGP alone, IS-IS carries the links and the loopbacks, and what goes from one edge to the other crosses by the label of the far edge's loopback. Here there are two of them, and the border routers hand each other the hosts' networks over eBGP, on a link that carries plain IP.
- A PCE is a router of its domain's IS-IS like any other, which is where it learns the map: it computes for the others and nothing of what they carry needs to go through it. A router is in that map with its links only if it tells them, `isis_set_traffic_engineering`, so every router of a domain does.
- A link has the metric IS-IS routes by and may carry a second one, `te_set_link_metric`, that IS-IS does not look at. The way below is made expensive in the second one alone, at both ends of its two links: IS-IS goes on preferring it, and a path asked to keep the second metric least goes round by the row.
- A policy, `srte_add_policy`, is a colour and the far edge, and its path is the PCE's answer: a short list of labels, here `16003/16004`, the row's second router and then the far edge. The first router of the path puts them on a packet and the routers after it only read them, so nothing but segment routing is asked of the core.
- A policy carries nothing until something is sent into it. `color` in `bgp_set_import_policy` gives a colour to what a neighbor tells, and a route goes into the policy of that colour whose far edge is the route's next hop. That is why the far edge tells its networks with itself as next hop, its loopback.
- A path is one way. `e1` and `e3` have a policy, so what `pa` sends to `pd` goes by the row in both domains and what comes back goes below. The first experiment gives the way back its own.
- Each PCE knows its own domain and no more. The path of a packet from `pa` to `pd` is two paths, one in each domain, joined at the border by BGP.
- The routers' addresses are on `lo` and not on a loopback an action adds: an FRR router marks an index as the router's own only on `lo`, and a PCE names a router by its label only when the index is marked so. On a `dumN` loopback everything else works, and the PCE answers with the labels of the links instead.
- `e1` (XRd) and `e3` (FRR) are given the same four actions for the same role, and so are `pce1` and `pce2`. An FRR router cannot compute paths, so both PCEs are XRd.
- Every label is four bytes in front of the packet. The links of the cores carry 1450 bytes, so the links toward the hosts declare `mtu` 1400 and a full-size packet still fits with its two labels.

## Step-By-Step (UI)

### 1. Create namespace

Create a namespace (e.g. `two-domains` or any name you prefer).

### 2. Import topology

- Go to the namespace graph view.
- Click **Import topology**.
- Select `topology-network-test-two-domains-pce.json`.
- Wait until the sixteen nodes are running. The four XRd routers take about a minute.

### 3. The cores and BGP: only the borders' hosts meet

- Click **Load network conf** and select `network_conf_core.json`.
- Panel of `e2`, tab **State**, **BGP neighbors**: `10.1.255.1`, the other edge of its domain, and `10.0.0.2`, the border of the other, both `Established`.
- Panel of `e1`, **State**, **BGP routes**: the three other hosts' networks, all with next hop `10.1.255.4`, and the two of the other domain with `65002` as their path.
- Panel of `c1`, **State**, **Routing table**: its domain's links and six loopbacks by IS-IS, and no `192.168` network.
- From `pb`, the host behind one border, to `pc`, behind the other:

  ```bash
  ping -c 3 192.168.21.10
  ```

  It answers: the two borders are neighbors and both have a route.

- From `pa`:

  ```bash
  ping -c 3 192.168.22.10
  ```

  Every packet is lost, and so it is to `pb`, in its own domain. `e1` knows the way and hands the packet to a core router that has no route for it.

### 4. Segment routing: everything crosses, the shortest way

- Load `network_conf_segment_routing.json`.
- Panel of `e1`, **State**, **Segment routing nodes**: the six routers of its domain, each with its index and its label. The same on `e3`, with the same labels for the routers of its own.
- The ping from `pa` to `192.168.22.10` answers, and so does a full-size one, `ping -c 3 -s 1372 192.168.22.10`.
- In the terminal of `e3`:

  ```bash
  ip route get 192.168.22.10
  ```

  `encap mpls 16004 via 10.2.0.14`: `e4`'s label, toward `b2`. The shortest way is the one below.

- Open the counters of `b1 eth1` and of `c2 eth1` from their interface menus and leave a ping running from `pa` to `192.168.22.10`: `b1`'s climbs and `c2`'s does not.
- A trace from `pa`, from its menu: `e1`, a silent hop, `e2`, `e3`, a silent hop, `e4`, `pd`. The core routers have no route back to the host to answer with.

### 5. The PCEs and a policy in each domain

- Load `network_conf_pce.json`.
- Panel of `pce1`, **State**, **PCE clients**: `10.1.255.1`, `up`. **PCE paths**: one, to `10.1.255.4`, keeping `te` least, with the labels `16003/16004`.
- Panel of `e1`, **State**, **PCE session**: `10.1.255.6`, `up`. **Policies**: colour 10 to `10.1.255.4`, `up`, with the same two labels and a binding label of the router's own.
- The same on `pce2` and on `e3`, the FRR edge, whose policy shows its binding label too, `1000000`.
- The PCE takes its first clients some forty seconds after it starts, so the policies come up a moment after the file is applied.
- The counters have not changed side: `b1`'s still climbs with the ping. The path is there and nothing goes into it.

### 6. The colour: through the row

- Load `network_conf_colour.json`.
- The counter of `c2 eth1` now climbs with the ping from `pa` and `b1 eth1`'s stops, and in the other domain `c4 eth1` climbs and `b2 eth1` stops.
- In the terminal of `e3`:

  ```bash
  ip route get 192.168.22.10
  ```

  `encap mpls 16003/16004 via 10.2.0.2`: the PCE's two labels, toward `c3`.

- In the XR CLI of `e1`, from its shells:

  ```
  show cef 192.168.22.0/24
  ```

  The route goes through `srte_c_10_ep_10.1.255.4`, the policy.

- The counters of `b1 eth3` and of `b2 eth3` climb too: they take what comes back from `pd`, which has no policy and goes the shortest way.
- From `pa`, fetch something from `pd` over TCP, or run a throughput test from `pa`'s menu to `192.168.22.10`: it goes through four XRd and FRR routers by label in each domain.

### 7. Restart a router

- Restart `e1` from its menu. Its loopback, IS-IS, BGP, segment routing, its PCE, its policy and the colour are replayed, and the ping goes by the row again. An XRd edge takes a couple of minutes to bring its policy up after a restart, and what it sends goes the shortest way meanwhile.
- Restart `e3`, the FRR edge: the same.
- Restart `pce1`. `e1` loses its session and gets it back, and its policy has its path again once the PCE has taken its clients.

## Experiments

- **The way back.** On `e4`: `srte_set_pce` with `pce` `10.2.255.6` and `local` `10.2.255.4`, `srte_add_policy` with `color` 10, `endpoint` `10.2.255.1` and `minimize` `te`, and `bgp_set_import_policy` with `neighbor` `10.2.255.1` and `color` 10. The same on `e2` toward `e1`, with domain 1's addresses. What `pd` sends to `pa` now goes by the row in both domains.
- **A link of the row goes.** Set `c1 eth2` down from its menu. **Policies** on `e1` shows `16006/16004` within a few seconds: through `pce1` itself, which is a router of the core like the others and the way left that keeps off the links below. The ping from `pa` goes on. Set the link up again and the path returns to `16003/16004`.
- **The metric IS-IS routes by.** Send `srte_add_policy` to `e1` again with `color` 10, `endpoint` `10.1.255.4` and no `minimize`: the PCE answers with `16004` alone, the shortest way, and a few seconds later the traffic of domain 1 goes below with the policy still in place.
- **A colour nobody has.** Send `bgp_set_import_policy` to `e3` with `neighbor` `10.2.255.4` and `color` 77: with no policy of that colour the routes go the shortest way.
- **A router that tells nothing.** `isis_remove_traffic_engineering` on `c2`: the PCE has `c2` in its map with no link, and `e1`'s policy gets a path that keeps off it, `16002/16004`, which **PCE paths** on `pce1` shows at a cost of 1020. `isis_set_traffic_engineering` on `c2` again, with `router_id` `10.1.255.3`, brings the first one back.
- **Cheaper below.** `te_remove_link_metric` on the four ends of the way below in domain 2: the PCE's answer for `e3` becomes `16004`, the shortest way being the cheapest again.

## Troubleshooting

- A node is refused at the deploy for its image: the XRd node image is not on the workers. It is built at each site, see [its README](../../custom_images/xrd/README-xrd.md).
- An XRd router never gets Ready: the worker gives too few inotify instances, see the same README.
- An action fails with "the worker's kernel has no MPLS": load `mpls_router` and `mpls_iptunnel` on every worker and restart the routers.
- A policy stays `down`: read **PCE session** on the edge and **PCE clients** on the PCE. A PCE takes its first clients some forty seconds after it starts.
- A policy is `up` with labels nobody set, 15000 and up or 24000 and up: a router of the path has its index on an address the PCE does not take as the router's own. On an FRR router the address goes on `lo`.
- The policies are up and the traffic still goes below: nothing is coloured. Read **BGP routes** on the edge, and check that the far edge tells its networks with its loopback as next hop, the address the policy names.
- A trace shows silent hops in each domain: the core's routers have no route back to the host to answer with.

More in [Troubleshooting](../../../doc/TROUBLESHOOTING.md), under MPLS.

> Last reviewed: 27 Dec 2026
