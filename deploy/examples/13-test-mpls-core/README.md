# 13-test-mpls-core

A provider's core that knows nothing of its customer: two sites of one customer hang from the two edge routers of a provider, the edges tell each other the sites' networks over BGP, and the routers between them run IS-IS alone and have no route for either site. What goes from one site to the other can cross such a core only by label, and the example gets there one step at a time: with no label nothing crosses, then a path written by hand, then LDP, then segment routing, and last a path chosen by hand. Every image comes from a public registry. It exercises:

- A core that forwards by label what it has no route for, which is what MPLS is for
- BGP between two routers that are not neighbors, over their loopbacks, with the next hop a label away
- MPLS labels written by hand, one action a router, on FRR and on freeRtr
- LDP, the protocol that hands the same labels out by itself
- Segment routing over IS-IS, where a router's label is the same on the whole path and no second protocol is needed
- A static route with two labels that sends traffic through a router that is no neighbor
- A freeRtr router in the core next to the FRR ones, through the same actions
- The label table, the LDP sessions and the segment routing nodes read from the State tab

## Prerequisites

| What it needs | |
| --- | --- |
| Pods | 7 |
| Memory | Up to about 650 MiB |
| CPU | Up to about 1 core |
| Images | All public, pulled when it deploys |
| Licences | None |
| Cluster | The `mpls_router` and `mpls_iptunnel` kernel modules loaded on the workers |

An FRR router forwards labels with the kernel of the worker it runs on, so every worker needs the modules `mpls_router` and `mpls_iptunnel` loaded before the example is deployed (`modprobe -a mpls_router mpls_iptunnel`). The [cluster guide](../../../doc/How-to-deploy-a-K8s-cluster.md) has it. Without them the first action that needs a label is refused saying so.

## Topology Overview

![Topology](../../../doc/images/tests/13-test-mpls-core.png)

Nodes deployed:

| Node | Driver | Image | Role |
| --- | --- | --- | --- |
| `site-a`, `site-b` | `HostDriver` | `alpine:3.24.2` | A host in each of the customer's two sites |
| `pe1`, `pe2` | `FRRRouterDriver` | `quay.io/frrouting/frr:10.7.1` | The provider's edge routers: each has a site behind it and speaks BGP with the other |
| `p1`, `p3` | `FRRRouterDriver` | `quay.io/frrouting/frr:10.7.1` | Core routers: IS-IS and labels, no BGP |
| `p2` | `FreeRtrRouterDriver` | `ghcr.io/emigcm98/kubendt-freertr:26.12.18-2` | A core router that is a freeRtr |

Network segments:

| Segment | Network | Ends |
| --- | --- | --- |
| Site A | `192.168.1.0/24` | `site-a eth1` (`.10`) and `pe1 eth1` (`.1`), its gateway |
| Site B | `192.168.2.0/24` | `site-b eth1` (`.10`) and `pe2 eth1` (`.1`), its gateway |
| `pe1` to `p1` | `10.0.0.0/30` | `pe1 eth2` (`.1`), `p1 eth1` (`.2`) |
| `p1` to `p2` | `10.0.0.4/30` | `p1 eth2` (`.5`), `p2 ethernet1` (`.6`) |
| `p2` to `pe2` | `10.0.0.8/30` | `p2 ethernet2` (`.9`), `pe2 eth2` (`.10`) |
| `p1` to `p3` | `10.0.0.12/30` | `p1 eth3` (`.13`), `p3 eth1` (`.14`) |
| `p3` to `p2` | `10.0.0.16/30` | `p3 eth2` (`.17`), `p2 ethernet3` (`.18`) |

Each router has a loopback, `dum0`, and from step 6 an index in segment routing, which gives its label in the common block, 16000 to 23999:

| Router | Loopback | Index | Label |
| --- | --- | --- | --- |
| `pe1` | `10.255.0.1/32` | 1 | 16001 |
| `p1` | `10.255.0.2/32` | 2 | 16002 |
| `p2` | `10.255.0.3/32` | 3 | 16003 |
| `pe2` | `10.255.0.4/32` | 4 | 16004 |
| `p3` | `10.255.0.5/32` | 5 | 16005 |

The shortest way between the edges is `pe1`, `p1`, `p2`, `pe2`. `p3` hangs from `p1` and `p2` and is on it only when a route says so.

## Files In This Folder

- `topology-network-test-mpls-core.json`: the seven nodes and seven links, with the graph's layout. The two links toward the sites declare `mtu` 1400
- `network_conf_core.json`: the hosts' gateways, each router's loopback and IS-IS, and BGP between `pe1` and `pe2`
- `network_conf_by_hand.json`: a path of labels written by hand each way, six actions on four routers
- `network_conf_ldp.json`: the path by hand removed, and LDP on the five routers
- `network_conf_segment_routing.json`: LDP stopped, and segment routing on the five
- `network_conf_steer.json`: one route on `pe1` that sends site B's network through `p3`

Apply them in that order.

## Notable Characteristics

- The sites' networks are in BGP and nowhere else: IS-IS carries the core's links and loopbacks only. `pe1` learns `192.168.2.0/24` from `pe2` with `pe2`'s loopback as next hop, and the routers between them never hear of it. That is the point of the design, a core whose routing table does not grow with the customers, and it works only if the core forwards without looking at the destination.
- A label is given to a router's loopback and to nothing else, by LDP and by segment routing alike. So `pe1` puts on a packet for site B the label that leads to `pe2`'s loopback, the core swaps labels, and `pe2`, which does have a route, takes the packet from there.
- BGP runs between the loopbacks (`update_source`) with `next_hop_self`, so the next hop each edge announces is an address the core has a label for.
- Every label is four bytes in front of the packet. The links of the core carry 1450 bytes, so the two links toward the sites declare `mtu` 1400 in the topology and a full-size packet of a host still fits with three labels on it.
- A path by hand is one action on each router it crosses: the first router's `add_static_route` with its `labels`, then a `mpls_add_label_swap` on each router after it, the last one with no `out_label` so the packet reaches the far edge as plain IP. The way back is a path of its own.
- LDP and segment routing are two ways to give the same loopbacks a label, and a core runs one of them. `network_conf_segment_routing.json` stops the first as it starts the second.
- With segment routing every router keeps the same block of labels and announces an index for its loopback in IS-IS itself. The label for `pe2` is 16004 on every router that keeps that block, where LDP gives each hop a number of its own.
- `labels` on a route takes several, the outermost first: `[16005, 16004]` on `pe1` says go to `p3`, then to `pe2`. `p1` reads the first, `p3` the second. This is what segment routing adds over LDP, a path the first router chooses.
- `p2` is a freeRtr, and its link ends carry the names the router gives them, `ethernet1` to `ethernet3`. It runs LDP by interface with no id for the router, so its file has no `ldp_set_router` and its neighbors list it under the address of its end of each link. It keeps a segment routing index only once segment routing runs, so `isis_set_segment_routing` goes before `isis_set_node_index` in its file, as it does for all five.
- A freeRtr does not always keep its block of labels where it is asked: about one start in ten it keeps it somewhere else, and its neighbors use the labels it tells them, so everything here still works. Only the labels `p1`, `p3` and `pe2` put on what they send to `p2` change then. No label written in these files is read by `p2`, which is why it sits where it does. See [Troubleshooting](../../../doc/TROUBLESHOOTING.md).
- A core router has no route back to a host, so an FRR one does not answer a trace: the hops between the edges show as stars. The freeRtr does answer.

## Step-By-Step (UI)

### 1. Create namespace

Create a namespace (e.g. `mpls-core` or any name you prefer).

### 2. Import topology

- Go to the namespace graph view.
- Click **Import topology**.
- Select `topology-network-test-mpls-core.json`.
- Wait until the seven nodes are running.

### 3. The core and BGP: nothing crosses

- Click **Load network conf** and select `network_conf_core.json`.
- Panel of `pe1`, tab **State**, **BGP neighbors**: `10.255.0.4`, `Established`. **BGP routes**: `192.168.2.0/24` with next hop `10.255.0.4`.
- Panel of `p1`, **State**, **Routing table**: the core's links and the five loopbacks by IS-IS, and no `192.168` network. The same on `p2` and `p3`.
- From `site-a`:

  ```bash
  ping -c 3 192.168.2.10
  ```

  Every packet is lost. `pe1` knows the way and hands the packet to `p1`, which has no route for `192.168.2.0/24` and drops it. A trace from `site-a` shows `pe1` and then nothing.

### 4. A path written by hand

- Load `network_conf_by_hand.json`.
- The ping from `site-a` answers.
- In the terminal of `pe1`:

  ```bash
  ip route get 192.168.2.10
  ```

  `encap mpls 2001 via 10.0.0.2`: the packet leaves with label 2001.

- Panel of `p1`, **State**, **Label table**: `2001` handed on as `2002` toward `10.0.0.6`, and `3002` taken off toward `pe1`, the last step of the way back. On `p2`, the freeRtr: `2002` taken off toward `pe2`, and `3001` handed on as `3002`.
- **Routing table** on `p1` still has no `192.168` network. It forwards by the label alone.

Six actions for two networks and one path each way, and nothing to fall back on if a link goes. The next two steps have the routers do it themselves.

### 5. LDP

- Load `network_conf_ldp.json`. It removes the six actions of the step before and starts LDP on the five routers.
- Panel of `p1`, **State**, **LDP neighbors**: `10.255.0.1` on `eth1`, `10.255.0.5` on `eth3` and `10.0.0.6` on `eth2`, all `operational`. The last is `p2`, listed by its link's address since a freeRtr has no id for LDP.
- **LDP labels** on `pe1`: for `10.255.0.4/32`, the label `p1` gave, marked in use.
- The ping from `site-a` answers again, and `ip route get 192.168.2.10` on `pe1` says `encap mpls` with a label `p1` chose. BGP's route did not change: its next hop, `pe2`'s loopback, is now reached by label, and what goes to site B follows.
- **Label table** on `p1`: an entry from `ldp` for each of the other loopbacks.

### 6. Segment routing

- Load `network_conf_segment_routing.json`. It stops LDP and starts segment routing on the five.
- Panel of `pe1`, **State**, **Segment routing nodes**: the five routers, each with its index, its label and the block `16000-23999`. **LDP neighbors** is empty.
- `ip route get 192.168.2.10` on `pe1` now says `encap mpls 16004`, `pe2`'s label. **Label table** on `p1`: `16004` handed on toward `p2`, and `16001` taken off toward `pe1`.
- On `pe2`, `ip route get 192.168.1.10` carries `pe1`'s label as its neighbor `p2` reads it: 16001 while the freeRtr keeps the common block, and its own block's first label plus 1 when it does not.
- From `site-a`, a packet that fills its link:

  ```bash
  ping -c 3 -s 1372 192.168.2.10
  ```

  It answers: 1400 bytes and a label fit in the core.

### 7. A path chosen by hand

- Open the counters of `p3 eth1` from the interface menu and leave a ping running from `site-a` to `192.168.2.10`. The counter barely moves: the shortest way does not go through `p3`.
- Load `network_conf_steer.json`.
- The counter of `p3 eth1` now climbs with the ping. In the terminal of `pe1`:

  ```bash
  ip route show 192.168.2.0/24
  ```

  `encap mpls 16005/16004 via 10.0.0.2`: `p3`'s label for `p1` to read, then `pe2`'s for `p3`.

- Capture on the link between `p1` and `p3` from its menu: the echo requests go by with label 16004, the first one already taken off by `p1`. The replies do not: `pe2` has no such route, and its way back is the shortest still.

### 8. Restart a router

- Restart `pe1` from its menu. Its loopback, IS-IS, BGP, segment routing and the route with its two labels are replayed, and the ping through `p3` comes back.
- Restart `p2`. It comes back into IS-IS and segment routing, and **Segment routing nodes** on `pe1` lists it again with the block it keeps this time.

## Experiments

- **The other way round.** Send the route of step 7 again with `"labels": [16004, 16005]`. `pe1` takes it and every packet is lost: `p1` reads `pe2`'s label first, and `pe2` gets a packet labelled for `p3`.
- **Take the route away.** `remove_static_route` on `pe1` for `192.168.2.0/24` through `10.0.0.2`: BGP's route is back and the traffic leaves `p3`.
- **A link goes.** Set `p1 eth2` down from its menu with the route of step 7 removed: IS-IS finds the way through `p3` and the labels follow in about half a minute, with nobody writing anything. With the path by hand of step 4 the same cut is the end of it.
- **A router with none.** Stop segment routing on `p2` with `isis_remove_segment_routing`: the sites lose each other. Every router of a path has to run it.
- **Back to LDP.** Load `network_conf_ldp.json` again after `isis_remove_segment_routing` on the five: the removals of the path by hand find nothing to do and LDP starts.

## Troubleshooting

- An action fails with "the worker's kernel has no MPLS": load `mpls_router` and `mpls_iptunnel` on every worker and restart the routers. With "FRR started before the worker's kernel had MPLS", restart that router.
- The ping fails after step 5 or 6: read **LDP neighbors** or **Segment routing nodes** on each router of the path. One that is missing drops what comes in with a label.
- `isis_set_node_index` is refused on `p2`: a freeRtr wants `isis_set_segment_routing` first. The file has them in that order.
- **Segment routing nodes** shows `p2` with a block other than `16000-23999`: the freeRtr kept its block elsewhere at this start. Nothing here depends on it. Restart `p2` to have it pick again.
- The route of step 7 is in place and the ping fails: its two labels are in the wrong order, or `p3` does not run segment routing.
- A trace from `site-a` shows stars between the edges: the core's FRR routers have no route back to the host to answer with.

More in [Troubleshooting](../../../doc/TROUBLESHOOTING.md), under MPLS.

> Last reviewed: 27 Dec 2026
