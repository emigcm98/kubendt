# 7-test-dual-stack

IPv6 end-to-end scenario, dual stack where it makes sense and IPv6 only where a real network would be, to validate the IPv6 workflows of KubeNDT:

- Links that carry several addresses, one per family, declared as arrays in the topology JSON
- IPv4 routed by OSPFv2 and IPv6 by OSPFv3, both set from the same `network_conf.json`
- A freeRtr router next to the two FRR ones, in both OSPF processes through the same actions
- An IPv6-only host next to dual stack ones on the same L2 segment
- Traceroute, mtr and iperf3 toward IPv6 targets from the dashboard
- NAT66 on the lab router: the lab masqueraded behind its transit address and a port forwarded to the web server over IPv6
- OSPFv3 areas: the lab side becomes a stub area of its own and the transit link gets a cost
- Router advertisements on the lab router: a host finds its gateway and makes an address with nothing set on it
- A router restart that brings back its addresses and its IPv6 routes

## Prerequisites

| What it needs | |
| --- | --- |
| Pods | 10 |
| Memory | Up to about 500 MiB |
| CPU | Under half a core |
| Images | All public, pulled when it deploys |
| Licences | None |
| Cluster | Nothing beyond [the cluster guide](../../../doc/How-to-deploy-a-K8s-cluster.md) |

## Topology Overview

![Topology](../../../doc/images/tests/7-test-dual-stack.png)

Nodes deployed:

| Node | Driver | Image | Replicas | Role |
| --- | --- | --- | --- | --- |
| `laptop` | `HostDriver` | `alpine:3.24.2` | 2 | Dual stack hosts on the office LAN |
| `sensor` | `HostDriver` | `alpine:3.24.2` | 1 | IPv6-only host on the lab LAN |
| `web` | `HostDriver` | `nginx:1.31.6-alpine` | 1 | Dual stack web server on the lab LAN, serves the mounted `index.html` on both families |
| `printer` | `HostDriver` | `alpine:3.24.2` | 1 | Dual stack host on the branch LAN |
| `office-router` | `FRRRouterDriver` | `quay.io/frrouting/frr:10.7.1` | 1 | Office gateway: OSPFv2 for IPv4 and OSPFv3 for IPv6 |
| `lab-router` | `FRRRouterDriver` | `quay.io/frrouting/frr:10.7.1` | 1 | Lab gateway: OSPFv2 for IPv4 and OSPFv3 for IPv6 |
| `branch-router` | `FreeRtrRouterDriver` | `ghcr.io/emigcm98/kubendt-freertr:26.12.18-2` | 1 | Branch gateway, a freeRtr: OSPFv2 and OSPFv3 with `office-router` |
| `office-sw`, `lab-sw` | `LinuxSwitchDriver` | `alpine:3.24.2` | 1 each | Linux bridge switches, one per LAN |

Each node names its driver, which gives its type, and each host the icon the graph draws it with (`icon`, one of `GET /network/node-icons`).

Network segments:

| Segment | IPv4 | IPv6 | Purpose |
| --- | --- | --- | --- |
| Office LAN | `192.168.10.0/24` | `fd00:10::/64` | `laptop-0` (`.11`, `::11`) and `laptop-1` (`.12`, `::12`) behind `office-sw`; `office-router eth1` (`.1`, `::1`) is the gateway for both families |
| Transit | `10.0.0.0/30` | `fd00:1::/64` | Point-to-point link between `office-router eth2` (`.1`, `::1`) and `lab-router eth2` (`.2`, `::2`) |
| Lab LAN | `192.168.20.0/24` | `fd00:20::/64` | `web-0` (`.10`, `::10`) and `sensor-0` (`::50`, IPv6 only) behind `lab-sw`; `lab-router eth1` (`.1`, `::1`) is the gateway |
| Branch transit | `10.0.0.4/30` | `fd00:2::/64` | Point-to-point link between `office-router eth3` (`.5`, `::1`) and `branch-router ethernet2` (`.6`, `::2`) |
| Branch LAN | `192.168.30.0/24` | `fd00:30::/64` | `printer-0` (`.10`, `::10`) on a link of its own to `branch-router ethernet1` (`.1`, `::1`), its gateway |

## Files In This Folder

- `topology-network-test-dual-stack.json`: network inventory and links, with `localIp` and `peerIp` as arrays where an end carries both families
- `network_conf.json`: post-deploy actions (bridges, default routes of both families on the hosts, OSPFv2 and OSPFv3 on the routers)
- `network_conf_nat66.json`: NAT66 on `lab-router`, SNAT on its transit interface and a port forward to `web`
- `network_conf_ospf6_area.json`: step 9, the lab side of OSPFv3 moved to area 1, a stub, and a cost on the transit link
- `network_conf_ra.json`: step 10, `lab-router` advertising on its LAN and `sensor` without the gateway it was told
- `files/web/index.html`: the page `web` serves, mounted into the nginx image

## Notable Characteristics

- An end of a link takes one address or an array: `["192.168.10.11/24", "fd00:10::11/64"]`. The first one is wired with the link by Meshnet; the rest are set by the platform right after wiring and again after every recreation, so a restart brings them back. `GET /network/get-network` and the topology export echo the array, and the link, node and interface panels list every address of an interface.
- `sensor` has an IPv6 address only. The two ends of a link must share at least one family, so its link to `lab-sw` carries no IPv4 at all, while `web` next to it is dual stack.
- Routers forward both families out of the box: `net.ipv4.ip_forward` and `net.ipv6.conf.all.forwarding` are set on every router and switch pod. The cluster's kubelet must allow both sysctls, see the cluster guide.
- IPv4 is routed by OSPFv2 and IPv6 by OSPFv3 between the two routers, both interface by interface (`ospf_add_interface` and `ospf6_add_interface`, an interface joins an area), each in its own FRR daemon (`ospfd` and `ospf6d`); the routers declare no startup command, the `FRRRouterDriver` enables the daemons behind its capabilities and creates the files vtysh expects when a node sets none, as the stock FRR image enables nothing. The LAN interfaces are passive in both (`ospf_passive_interface`, `ospf6_passive_interface`); the two processes share nothing but the router ID the configuration gives them. OSPFv2 also takes network statements (`ospf_add_network`, as in example 2), one of the two ways in a router.
- `branch-router` is a freeRtr: a router process that keeps its own configuration and is told through its API, where the FRR ones are told through vtysh. It takes the same actions, `ospf_add_interface`, `ospf6_add_interface` and the passive ones, since by interface is the only way a freeRtr joins OSPF, and its two processes get a router ID that is none of its addresses. Its link ends carry the names the router gives them, `ethernet1` and `ethernet2`, in the topology and in every action. What it leaves out and how it differs is in [Troubleshooting](../../../doc/TROUBLESHOOTING.md#ospf-on-a-freertr-router).
- A host's default routes are two `set_default_route` actions with a gateway of each family; `remove_default_route` takes `family` (`4` or `6`) to drop one of them.
- Every link is set to the platform MTU (1450 by default), which is above the 1280 bytes IPv6 needs. A link that declares its own `mtu` below 1280 with an IPv6 address on it is refused.
- The web server listens on both families, so `wget http://192.168.20.10` and `wget http://[fd00:20::10]` return the same page.

## Step-By-Step (UI)

### 1. Create namespace

Create a namespace (e.g. `dual-stack` or any name you prefer).

### 2. Upload the web page

- Open the **File Manager** of the namespace.
- Upload `files/web/index.html` to `web/index.html`, the path the topology mounts.

### 3. Import topology

- Go to the namespace graph view.
- Click **Import topology**.
- Select `topology-network-test-dual-stack.json`.
- Wait until all nodes are running and visible. Open the link panel of `laptop-0` and its Interfaces tab: its end lists both addresses, the IPv4 and the IPv6.

### 4. Apply network configuration

- Click **Load network conf**.
- Select `network_conf.json`.
- Confirm successful actions in the result dialog. This sets up the bridges, the default routes of both families on the hosts, OSPFv2 and OSPFv3 on the routers in one step.

### 5. Validate routing on the routers

- Open a shell on `office-router-0` and check both OSPF processes and the IPv6 table:

  ```bash
  vtysh -c "show ip ospf neighbor"
  vtysh -c "show ipv6 ospf6 neighbor"
  vtysh -c "show ipv6 route"
  vtysh -c "show ipv6 route"
  ```

  Expected: `lab-router` and `branch-router` in `Full` state in both outputs (`show ipv6 ospf6 neighbor` lists them by router ID, `10.0.0.2` and `10.0.0.3`), and `fd00:20::/64` as an OSPFv3 route (`O`) via the link-local address of `lab-router` on `eth2`, which is how OSPFv3 next hops look.

- Open the panel of `branch-router`, **State**: **OSPF neighbors** and **OSPFv3 neighbors** list `office-router` (`10.0.0.1`) as `Full`, read from the freeRtr the way the FRR ones are read. Its own console is the **freeRtr CLI** shell:

  ```
  show ipv4 ospf 1 neighbor
  show ipv6 ospf 1 neighbor
  show ipv6 route v1
  ```

### 6. Validate end-to-end connectivity

- From `laptop-0` to `web-0` over IPv4, through OSPF:

  ```bash
  ping -c 3 192.168.20.10
  ```

- From `laptop-0` to `web-0` and to `sensor-0` over IPv6, through OSPFv3:

  ```bash
  ping -c 3 fd00:20::10
  ping -c 3 fd00:20::50
  ```

- From `laptop-0` to `printer-0`, behind the freeRtr, over both families, and from `printer-0` to `sensor-0` across the three routers:

  ```bash
  ping -c 3 192.168.30.10
  ping -c 3 fd00:30::10
  ping -c 3 fd00:20::50      # on printer-0
  ```

- From `sensor-0`, which has no IPv4, fetch the page over IPv6:

  ```bash
  wget -qO- http://[fd00:20::10]
  ```

  Expected: the mounted page, "Hello from the dual stack web server".

### 7. Trace and measure over IPv6

- Right-click `laptop-0`, open **Tools** and **Traceroute from here**. Pick `sensor` as the node: the panel lists its addresses, here only `fd00:20::50`. Run it and watch the packet cross `office-router`, `lab-router` and reach `sensor`. Over IPv6 the ICMP method sends UDP probes (BusyBox traceroute only matches those in the routers' Time Exceeded replies), the **Metrics** mode runs mtr over IPv6 with real ICMP, and TCP traceroute stays IPv4, the tool behind it has no IPv6.
- Right-click `laptop-0` again, open **Throughput test from here** and pick `web`: choose its IPv6 address from the list and run. The platform starts the iperf3 server on `web-0` itself.

### 8. NAT66 on the lab router

- Apply `network_conf_nat66.json` to `lab-router-0`: `enable_snat` on `eth2` with `family: "6"` masquerades everything the lab sends toward the office behind `fd00:1::2`, and `enable_dnat` on `eth2` forwards TCP 8080 to `web` on port 80; the family of a port forward comes from its internal address.
- From `laptop-0`, `wget -qO- http://[fd00:1::2]:8080` returns the page: the forward hands the request to `web`.
- Ping `fd00:10::11` from `sensor-0` and capture on `laptop-0 eth1` meanwhile: the echo requests arrive from `fd00:1::2`, not from the sensor. Without the SNAT they carry `fd00:20::50`.
- The rules live in `ip6tables` inside the router's network namespace, run from the pod's toolbox since the FRR image ships no iptables; the node's history keeps both actions and replays them when the pod is recreated.

### 9. OSPFv3: an area of its own for the lab

Up to here both routers are in area 0 for IPv6. This step puts the lab side in area 1 and makes it a stub: `office-router` becomes the border between the two areas, and `lab-router` stops carrying the office's prefixes one by one and follows a default route to the border. The transit link gets a cost of 50 on the office side. IPv4 stays as it was, one OSPFv2 area.

- Load `network_conf_ospf6_area.json`. It adds `eth2` of `office-router` and both interfaces of `lab-router` again with `ospf_area: "1"`, which moves them, sets the area type on both routers (`totally-stub` on the border, `stub` inside: every router of a stub area has to say so, or they do not become neighbours) and the cost on `office-router eth2`.
- Panel of `office-router`, **State**, **OSPFv3 interfaces**: `eth1` in area `0.0.0.0`, `eth2` in `0.0.0.1` with cost 50. **OSPFv3 neighbors** shows `lab-router` in `Full` again within a minute: an interface that changes area makes its adjacency anew.
- Panel of `lab-router`, **State**, **Routing table**: its only OSPFv3 route is `::/0` through `eth2`, and `fd00:10::/64` is gone. On `office-router` the lab prefix `fd00:20::/64` has metric 60, the 50 of its `eth2` and the 10 of the lab's LAN. From the consoles:

  ```bash
  vtysh -c "show ipv6 route ospf6"    # on both
  vtysh -c "show ipv6 ospf6"          # on office-router: Area 1[Stub, No Summary]
  ```

- The pings of step 6 work as before, `laptop-0` to `fd00:20::50` now through the lab's default route on the way back. `branch-router` stays in area 0 and reaches the lab through the border, so `printer-0` still pings `fd00:20::50`.

OSPFv3 takes the interface and area settings OSPF does: `ospf6_set_cost`, `ospf6_set_priority`, `ospf6_set_timers`, `ospf6_set_network_type` and `ospf6_mtu_ignore` on an interface, `ospf6_set_area_type` (`stub`, `totally-stub`, `nssa`, `totally-nssa`) and `ospf6_add_area_range` on an area, each with its `remove`.

### 10. Router advertisements: the sensor finds its gateway

Up to here every host was told its IPv6 gateway with `set_default_route`. In this step the hosts of the lab hear it from their router, as on a real LAN.

- Load `network_conf_ra.json`. It takes the IPv6 default route off `sensor` (`remove_default_route` with `family: "6"`) and has `lab-router` advertise on `eth1` the prefix of the LAN every 10 seconds (`ra_add_interface`).
- On `sensor-0`:

  ```bash
  ip -6 route show default
  ip -6 addr show dev eth1
  ```

  Expected: a default route through the link-local address of the router (`fe80::...`) and, next to `fd00:20::50`, a second address in `fd00:20::/64` marked `dynamic`, which the sensor made from the advertised prefix and its MAC. `web` hears the same advertisements and makes one too.

- Panel of `lab-router`, **State**, **Router advertisements**: `eth1` with its prefix and its interval.
- `ping -c 3 fd00:10::11` from `sensor-0` works again, through the gateway it found.

A host keeps the router for three intervals after its last advertisement, and the address it made for the `lifetime` of the prefix, 30 days unless the action gives one. An interface's advertisement is written whole: `ra_add_interface` sent again replaces its prefixes and times, and the hosts hear of it at once. `ra_remove_interface` stops it, and the hosts lose the gateway at once and keep the address until its lifetime ends. On a VyOS router an interface that stops while another still advertises says nothing to its hosts, which keep the gateway until those three intervals have passed.

### 11. Restart a router

- Right-click `lab-router-0` and choose **Restart pod**. The pod comes back with both addresses on every link end (the first from the link, the second from the platform) and its persisted operations replayed, OSPFv3 included: both adjacencies come back, in area 1 for IPv6, with the default route of the stub area. The NAT66 rules come back with them: the `wget` through the forward works again. So do the advertisements, and `sensor-0` has its gateway from them.
- Repeat the IPv6 ping from `laptop-0` to `sensor-0`.
- Restart `branch-router-0` the same way. A freeRtr starts from the configuration its image carries, so everything it runs comes from the replay: its addresses, both OSPF processes and their interfaces. `office-router` lists it as `Full` again in both and `laptop-0` reaches `printer-0` over both families.

### 12. A link down and up

- Disable `lab-router-0 eth2`, the transit link, from the interface menu: the lab is cut off from the office in both families. Enable it again.
- `ip -o addr show dev eth2` on `lab-router-0` lists `10.0.0.2/30` and `fd00:1::2/64` again. The kernel drops the IPv6 addresses, the neighbour entries and the routes of an interface that is set down, and enabling it puts them back; the OSPFv3 adjacency returns and the `wget` through the forward of step 8, which listens on `fd00:1::2`, works again.
- The same on `sensor-0 eth1`, IPv6 only: it comes back with its address, makes the other again and hears of its gateway from the router, and answers `laptop-0`.

## Troubleshooting

- If `show ip ospf neighbor` is empty, verify both routers have the OSPF actions applied and that the `10.0.0.0/30` link is up.
- If the IPv6 pings fail but the IPv4 ones work, check the OSPFv3 adjacency on both routers (`vtysh -c "show ipv6 ospf6 neighbor"`) and the IPv6 default route on the host (`ip -6 route show default`), which `sensor` gets from `lab-router`'s advertisements after step 10 (**Router advertisements** in the router's **State** says whether it sends them). An OSPFv3 action failing with "ospf6d is not running" means the router was started without that daemon.
- If `branch-router` is not `Full` with `office-router`, or behaves unlike the FRR ones, see [OSPF on a freeRtr router](../../../doc/TROUBLESHOOTING.md#ospf-on-a-freertr-router).
- If an end shows only its first address, look at the `warnings` of the deploy or restart response: the platform reports an address it could not set as `link_address_not_set`.
- If a router pod stays in `SysctlForbidden`, the kubelet does not allow `net.ipv6.conf.all.forwarding`; the cluster guide has the `allowedUnsafeSysctls` list.
- If `wget http://[fd00:20::10]` fails while the ping works, make sure the mounted page is in place and that `web-0` has its IPv6 default route; the nginx image listens on `[::]:80` by default.

> Last reviewed: 27 Dec 2026
