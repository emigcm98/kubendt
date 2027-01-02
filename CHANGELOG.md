# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [1.24.0] - 2027-01-02

### Added

- `GET /drivers` says what each parameter of an action takes: its closed set of words or the range of its number. The Catalog shows it.
- `GET /drivers` says which action undoes each one, and the Catalog shows it on a driver's page.
- `POST /network/undo-conf/{namespace}` takes rows of the history and answers how they leave their nodes: the configure request with their undos, and what only goes with a restart. `GET /drivers/history` says it per row.
- `DELETE /drivers/history/namespace/{namespace}/pod/{pod}/{id}` deletes one row of a pod's history.
- **Edit** lists the configuration applied on each running pod and takes away what is marked with Apply, by its undo or by a restart of the pod.
- The owner of a namespace can turn configuring through KubeNDT off in it, with `PUT /namespaces/configuration/{namespace}`. Driver actions and custom commands are then refused to everybody, shaping and the tools go on.
- `POST /namespaces/` takes the guests and the options a namespace starts with.
- A node on an image built on site warns with `image_not_on_workers` when a worker does not report having it, and the editor's image picker says which do.
- `GET /drivers` says where a driver's site-built image is built from and whose software it is. The editor shows it where the image is chosen.
- Example 3 has a tenth phase: an OSPF network taken away in **Edit** and put back.

### Changed

- The **Config** tab of a node in **Operate** only reads. What it deleted from the history is now taken away in **Edit**, from the node too.
- Sharing a namespace and its external network are in one **Options** dialog, at its creation too. `GET /namespaces/access` also answers `configuration` and `registries`.

### Fixed

- An address an action put and `remove_ip` took off leaves nothing in the history. The removal stayed as a row, as it must only for an address the link declares.
- Two pods configured at once no longer get history rows with the same id, and `DELETE /drivers/history/{id}` refuses an id two pods hold. It deleted the first it found, in any namespace.
- Taking away IS-IS BFD on FRR and OpenWrt, a PCE on FRR or a controller on Open vSwitch no longer leaves a line of theirs on the node.
- Configuration taken away from a VyOS no longer leaves empty nodes in its config, such as a static route with no next hop.

## [1.23.0] - 2026-12-31

### Added

- `update` in a modify changes nodes in place and keeps their links, and their configuration unless the driver changes. A node that does not come up goes back to what it was.
- `update` changes a running link too: its name, MTU, kind and shaping, with no pod recreated.
- `POST /network/diff-network/{namespace}` takes a topology and answers the modify that turns the lab into it, with the pods it would recreate. It changes nothing.
- `POST /namespaces/edit/{namespace}` keeps a lab for one person while they change it. What others send to change it gets a 409 with who is editing, and the UI says so.
- Private registries: an admin adds them in the Settings page with their credential and who may use them, and sees which driver each of their images is for. A lab pulls from them with nothing set on the workers.
- A lab can be drawn in the UI on an empty namespace, with its notes and shapes, and deployed from there. The draft stays in the browser until then.
- `GET /network/image/{namespace}` says whether a registry has an image and where its page is, from its name or that page's address. The editor uses it to pick an image.
- An admin can turn the external network off in a namespace, and new links to it are refused there. `KUBENDT_EXTERNAL_LINKS=off` has it off in new namespaces.
- A running lab opens in the editor too, with a switch between **Operate** and **Edit**. It shows what changes and which pods start again, and applies it all as one modify.
- Example 3 has a ninth phase: changes drawn by hand in **Edit** on its running lab.

### Changed

- Nodes and links are made and deleted by hand only in **Edit**. In **Operate** the topology changes by JSON, and **Edit** in the menu of a node or a link opens the editor on it.

### Fixed

- A modify checks the whole request before it writes anything. One refused for its `add` had already applied its `delete` and its `scale`.
- A link to a replica the same modify makes is refused when the other end's interface is in use.
- A topology read back or exported is the one deployed. It lacked `readiness` and `devices`, and gave the start command and the privileges of the driver as the node's own.
- Each uplink of a node keeps its own label. All of them came back with the last one.
- A link made again under the same uid no longer takes the name of the old one.
- A slow node, an XRd or an EXOS, always gets its driver's time to become Ready. It could get three minutes only.
- The UI's proxy waits for a deploy or a modify longer than five minutes. It cut them and the answer was lost.
- A node whose name ends in a number, such as `pe-1`, can be linked, deleted and scaled in a modify.
- One modify can make a replica and link it to a node or another replica it makes too. It stopped half way.
- A modify that stopped while it made nodes or replicas can be sent again. It was refused for what it had left.
- The Settings page shows who may open a port when nobody has chosen. It said "left to the scheduler".
- A node name Kubernetes would not take, such as `Router1`, is refused before anything is made. The deploy stopped half way.
- The node panel no longer calls untested an image a site built and keeps in its own registry.
- The count of nodes selected on the graph is no longer hidden under the top bar.
- The style bar of a note or a shape by the edge of the graph is no longer cut.

## [1.22.0] - 2026-12-27

### Added

- Cisco XRd routers: the XRd control plane as a router node, with addresses, static routes, static neighbours and its resolver as actions committed over gNMI. Each site builds the image on the one it has from Cisco, see `deploy/custom_images/xrd`.
- A driver may name its interfaces its own way (`template` in a driver's naming rules): a link end on an XRd node is `Gi0-0-0-N`, and the add link dialog proposes it.
- An XRd router's console and its CLI over ssh are shells of the node, and the pod's network is its management interface, with SSH and gNMI on it. Its login is `USERNAME` and `PASSWORD` in the node's `env`.
- IS-IS, BGP and loopbacks on XRd routers, with the same actions and reads as on FRR. BFD is declined, the image brings no session up.
- LDP, segment routing over IS-IS and label entries on XRd routers, with the label table and the reads FRR has. A label on a static route is declined.
- Paths from a PCE: an XRd router computes them and XRd and FRR edges ask it for a policy's path. A path can keep least a second metric the routers tell per link in IS-IS.
- `color` in `bgp_set_import_policy`, on XRd and FRR routers: what the policy permits goes into the path of that colour to the route's next hop.
- Example 14, `14-test-two-domains-pce`: two domains on eBGP, each with its PCE, on four XRd and eight FRR routers.

### Changed

- The VyOS and EXOS image folders are `deploy/custom_images/vyos` and `deploy/custom_images/exos`.
- An image each site builds is known by its name and tag in any registry, so one kept in a private registry no longer warns `image_untested`.
- An FRR router starts `pathd`, with its PCEP module.
- A freeRtr node's link ends carry the router's own names, `ethernet1` on, and `eth1` is refused in a topology and in an action. Its image is `kubendt-freertr:26.12.18-2`.
- An EXOS node's link ends are `port1` to `port12`, each the switch's port of that number. Its image is built again for it.
- `doc/ARCHITECTURE_FLOWS.md` and the two `doc/IMPLEMENTATION_*.md` are gone. `doc/ARCHITECTURE.md` tells each operation step by step and `doc/TOOLS.md` capture, trace and throughput tests.

### Fixed

- Traffic control on a link of an EXOS node ran on the switch's port number, not on the pod's interface.
- The add link dialog proposed a thirteenth interface on a full EXOS switch, and the JSON editors did not check a link end against its driver's names.
- The capabilities page showed one driver's sample parameters above every driver's commands.
- A port named `port<N>` on a Linux switch was left out of its VLAN read.
- An FRR router took labelled packets only on links named `ethN`.
- TCP through an EXOS switch ran at a few Mbit/s for about half the address pairs.
- A modify that added nodes and no links did not check them: a missing mount file, a bad env name or no image passed.
- A link to a replica made by the same modify's scale-up lost its shaping, MTU, kind and extra addresses, and a scale-down left a removed replica's on the pod that stayed.
- A deploy took a link to a node the topology does not have. It answers 400 now.

## [1.21.0] - 2026-12-23

### Added

- MPLS labels written by hand on FRR and freeRtr routers: `add_static_route` takes `labels`, `mpls_add_label_swap` hands a label on or takes it off, and the label table is a read. FRR needs the `mpls_router` and `mpls_iptunnel` modules on the workers.
- MPLS with LDP on FRR and VyOS routers: `ldp_set_router` and `ldp_add_interface`, with the sessions and the labels learned as reads.
- LDP on freeRtr routers, by interface with `ldp_add_interface`, and its two reads.
- Segment routing over IS-IS on FRR and VyOS routers: `isis_set_segment_routing` and `isis_set_node_index`, with the nodes and their indexes as a read.
- Segment routing over IS-IS on freeRtr routers, with the same two actions and read.
- A static route with more than one label on FRR routers, the outermost first, to send traffic through a router that is no neighbor.
- Example 13, `13-test-mpls-core`: a provider's core that knows no customer network, crossed by label with a path by hand, LDP, segment routing and a route of two labels.

### Changed

- FRR routers start `ldpd`. A lab deployed before has to be deployed again to use LDP.
- Every example's README says what it needs: pods, memory and CPU, images, licences and what it asks of the cluster.

### Fixed

- A request sent the instant a deploy answers is no longer refused with a 409 by the recovery of recreated pods.

## [1.20.0] - 2026-12-21

### Added

- freeRtr as a router node: the `FreeRtrRouterDriver` and its image, `ghcr.io/emigcm98/kubendt-freertr`, with addresses, static routes, loopbacks and VLAN subinterfaces through the router's own API.
- OSPFv3 on the freeRtr router, its actions and its reads.
- OSPF interface by interface on FRR and VyOS routers: `ospf_add_interface` and `ospf_passive_interface`, with their removals, next to the network statements. Examples 6 and 7 use them.
- OSPF on the freeRtr router, interface by interface, with its reads.
- Capabilities are listed under families, from interfaces and switching to routing protocols and LAN services: `GET /drivers` gives each capability its `family`, and the Catalog groups by it.
- IS-IS on the freeRtr router, its actions and its neighbours read.
- VRRP on the freeRtr router, one group with one shared address on an interface, and its groups read.
- BFD timers by interface, `bfd_set_interface`, on FRR, VyOS and freeRtr routers, and BFD on the freeRtr router for OSPF, OSPFv3 and IS-IS.
- RIP interface by interface on FRR and VyOS routers, `rip_add_interface`, next to the network statements. Example 2 uses it.
- RIP and RIPng on the freeRtr router, interface by interface, with its routes read.
- Example 7 has a branch site behind a freeRtr router, in OSPF and OSPFv3 with its two FRR routers.
- GRE tunnels on FRR, Linux and VyOS routers: `gre_add_tunnel` and `gre_remove_tunnel`, an interface between two routers that routes and routing protocols use like any other, and its read. Example 9 joins two organizations with one.
- Bridges on VyOS routers: `setup_bridge` and the other bridge actions make VyOS's own bridges, named `br<N>`, with the MAC table read.
- VXLAN tunnels on FRR, Linux and VyOS routers: `vxlan_add_tunnel` and `vxlan_remove_tunnel`, a port for a bridge that makes one LAN of two, and its read. Example 6 joins two hosts across its routers with one.
- Multicast routing on FRR, VyOS and OpenWrt routers: PIM with IGMP by interface, `pim_add_interface`, and a rendezvous point, `pim_set_rp`, with reads of neighbours, group members and multicast routes.
- Hosts join multicast groups: `multicast_join` and `multicast_leave` keep a receiver that counts what each stream brings. Example 2 sends one across its three routers.
- Optional sign-in with an OpenID Connect provider next to the passwords, set from the settings page or `KUBENDT_OIDC_*`. Roles are kept in KubeNDT, or the provider's groups decide who signs in and who is an admin.

### Changed

- Each driver's code lives in a folder of its own under `backend/drivers/drivers/`, a Go package with its tests.
- `ospf_set_bfd`, `ospf6_set_bfd` and `isis_set_bfd` no longer take `bfd_profile`: a protocol's session runs on its interface's timers. Example 8 sets them so.
- A redistribution of connected, static or kernel routes on FRR, VyOS and OpenWrt routers leaves out the pod's own network and the cluster's routes. IS-IS still sends them.
- FRR, VyOS and OpenWrt routers announce the opaque LSA capability when they join OSPF, which a freeRtr neighbour needs to form its adjacency.
- FRR routers start `pimd`, and the OpenWrt image carries it. A lab deployed before has to be deployed again to use PIM.
- The toolbox image carries iperf 2, for multicast receivers and streams.

### Fixed

- `ospf6_add_interface` on an FRR router with no OSPFv3 router id set starts the OSPFv3 process.
- VyOS and EXOS nodes hand their guest the pod's link ends alone, so they start on a worker whose kernel left tunnel devices of its own in every pod. Both images have to be built again.
- GRE tunnels on FRR and Linux routers no longer go through the kernel's `gre0`, which a pod may not have, and a tunnels read no longer fails on a BusyBox image before the node's first action.

## [1.19.0] - 2026-12-17

### Added

- `KUBENDT_TRUSTED_PROXIES`, the proxies whose `X-Forwarded-For` the backend believes: loopback and the private ranges by default, `none` for a backend reached directly.
- The State page says what the objects on show weigh together, next to their count.

### Changed

- A shell, a capture or a log stream opens only from the backend's own host or an origin named in `CORS_ALLOWED_ORIGINS`. A `*` there no longer lets any site's page open one.
- An account that may only view a lab is not shown its secrets: an action's keys and passwords come masked in the history and the exported configuration, and a file marked sensitive is not served.
- The UI's nginx compresses the build and lets browsers keep its hashed files: the page's first load is under a third of what it was.
- The backend's Deployment replaces its pod where it rolled, so an upgrade no longer runs two backends at once.
- A driver still in development is registered only with `KUBENDT_EXPERIMENTAL_DRIVERS=true`: without it, it is not in the catalogue and a topology that names it is refused.
- A shell or a tool opened on a pod, and a lab's configuration or files exported, leave a line in the log with their account.
- Go 1.26.12 and newer `golang.org/x/net`, `x/text` and `spdystream` in the backend, and `react-router-dom` 7.18.8 in the UI, for the vulnerabilities known in the ones before.
- The toolbox is built on Alpine 3.24, its 3.20 being out of support, and the backend's image with it. The UI is built with Node 24.24.

### Fixed

- The toolbox lives as long as its pod. It ended a day after its injection and took a router's NAT64 or a host's DHCP client with it.
- An action whose process went with its toolbox is no longer skipped as a duplicate when sent again.
- A file whose name is another file's in the cluster is refused with a `409`, where it replaced that file and answered 200.
- A file with a long path can be mounted, and reading a file that is not there answers `404`.
- The login limit counts each client behind the UI's nginx or a site's proxy, where eight wrong passwords from one of them locked everybody out.
- The UI's nginx takes uploads of up to 64 MB. Its megabyte refused a file of the size the backend allows and most archives.
- An idle shell or a quiet log stream is no longer cut after five minutes behind the UI's nginx: the backend pings them.
- Every exec into a pod ends at `KUBECTL_EXEC_TIMEOUT_SECONDS`, the reads and probes too, which could hang for good.
- A namespace's lock is not renewed past thirty minutes, so an operation that never ends no longer holds its namespace until the backend restarts.
- A refresh that fails keeps the lab on screen under a notice. It replaced the page, its shells and captures included, with the error page.
- A link toggle the backend refuses says why, and the State page's pointer no longer shows on the pod panel's rows.
- A deploy the cluster refuses half way is rolled back and says why. It left half a lab that the next deploy answered 409 to.
- A restart of a pod that is no node's answers `400` with its reason, not a bare 500.
- A click on a node counts when the mouse travels a few pixels between press and release. It opened nothing, which is what a hand moving on to the next node does.
- The same for picking an annotation and for the link tool, and a slow click no longer nudges the node.
- Every copy button works over plain HTTP, the generated password of a new account first. It copied nothing there, so what was pasted to the user was something else.
- The State page no longer keeps a filter, or takes a late answer, from the view it came from: a namespace's objects showed as none, or as the whole cluster's.
- A page that fails while it draws shows the error page, where the window went blank.

## [1.18.0] - 2026-12-16

### Added

- DHCP server on the VyOS router: `dhcp_add_pool` and `dhcp_remove_pool`, a pool with its range, what its hosts are told and the addresses kept for known MACs.
- A `dhcp_leases` inspection, with the host, the pool and the time left of every lease.
- DNS server on the VyOS router: `dns_set_server` and `dns_add_host`, with their removals, for names given by hand and those of the DHCP leases.
- A DHCP client on hosts: `dhcp_client_enable` and `dhcp_client_disable`, for an interface that takes its address, gateway and resolver from a server, and a `dhcp_client` inspection with its lease.
- OpenWrt as a router node: the `OpenWrtRouterDriver` and its image, `ghcr.io/emigcm98/kubendt-openwrt`, with FRR from OpenWrt's packages behind the routing actions of the FRR router.
- An OpenWrt router keeps its interfaces in its own configuration: the addresses its links declare, the ones set on them, its VLAN subinterfaces and its bridges are sections of `/etc/config/network`. Its bridges take no VLAN filtering or spanning tree.
- NAT on an OpenWrt router is its own firewall's: source NAT and port forwards are zones and redirects of `/etc/config/firewall`.
- DHCP and DNS servers on the OpenWrt router, with the actions and the `dhcp_leases` inspection of the VyOS ones, kept as sections of `/etc/config/dhcp` for its dnsmasq.
- Example 12, working from home: two homes whose PCs join their office's WireGuard VPN through OpenWrt routers, with VLANs, a DMZ and a firewall that says how far each user gets. All from public images.
- WireGuard on the OpenWrt router: `wg_add_interface` and `wg_add_peer`, with their removals, and the `wg_interfaces` and `wg_peers` inspections. The workers' kernel has to carry the `wireguard` module.
- Firewall rules on an OpenWrt router are rules of its own firewall, nftables, at the head of its chains, with counters its reloads do not empty.
- Example 6 ends with a DHCP pool and a DNS server on a VyOS router, a host that takes its address from it and names for the lab.
- A node's port opened on the workers, on a port the cluster picks, from its panel, `POST /pods/expose/{namespace}/{pod}` or `expose` in the topology. Admins only unless `KUBENDT_EXPOSE_PORTS` says otherwise, up to `KUBENDT_QUOTA_EXPOSED_PORTS` per namespace.
- `enable_dnat` on a node's own `eth0`, so a router's exposed port reaches a server behind it. Examples 4, 5 and 12 gain a step that opens a page of theirs in the browser.

### Changed

- Examples 8 to 11 name only the links that matter and mark their LANs and zones with annotations.
- The backend's ClusterRole lists `services`, for the ports opened on the workers.
- Example 5's two routers are nodes of their own, `edge-router` and `inet-router`, no longer two replicas of `router`.
- The VyOS image masquerades what a port forward on `eth0` sends into the lab, from a table of its own, so the image has to be rebuilt.

### Fixed

- A change of NAT on the Linux and FRR routers now reaches the connections already open, which kept the translation they began with. The toolbox ships `conntrack` for it.
- A router is marked as a way out to the internet only when it masquerades through the pod's own interface or an external uplink, not on any NAT.

## [1.17.0] - 2026-12-13

### Added

- Firewall on the FRR, Linux and VyOS routers: numbered filter rules and a policy per chain, and a `firewall_rules` inspection with what each rule matched.
- A shell in the node's toolbox, among the tools of every node that is not a VM, with the network tools its image may lack. The toolbox now ships `nftables`.
- Loopbacks on the FRR, Linux and VyOS routers: `lo` takes addresses on VyOS too, and `add_loopback` and `remove_loopback` manage others, named `dum<N>`.
- BGP policy per neighbour on the FRR and VyOS routers: `bgp_set_import_policy` and `bgp_set_export_policy` set a local preference, a MED or an AS path prepend on its routes.
- `bgp_set_timers`, and `next_hop_self`, `route_reflector_client`, `default_originate` and `password` on `bgp_add_neighbor`.
- A `bgp_routes` inspection: the BGP table with the local preference, the MED and the AS path of every path.
- OSPFv3 on the FRR and VyOS routers takes the interface and area settings OSPF has, as `ospf6_` actions.
- An `ospf6_interfaces` inspection, with the area, state and cost of each interface in OSPFv3.
- The hops of a trace carry their `legs`, the link of each step, and mark as estimated the ones no hop answered for, which the graph draws dotted.
- IS-IS on the FRR and VyOS routers gains a default route, the overload bit, hello timers and passwords.
- `rip_originate_default`, for RIP and RIPng.
- Static routes take a `distance`, so a backup route waits behind another to its prefix, and `add_blackhole_route` and `remove_blackhole_route` set a null route.
- BGP policies take `permit` and `deny`, lists of prefixes that filter what crosses a neighbour, and `bgp_add_aggregate` announces a summary.
- Redistribution takes a `metric` on the FRR and VyOS routers, and a `metric_type` into OSPF and OSPFv3.
- BFD on the FRR and VyOS routers, for the routing protocols and static routes, with timer profiles.
- A `bfd_peers` inspection, with the state and the timers of every session.
- A view by capability next to the drivers page: who implements each one, and the commands of every driver side by side.
- IPv6 router advertisements on the FRR and VyOS routers: `ra_add_interface` and `ra_remove_interface`, so hosts find their gateway and make their address by themselves.
- A `router_adverts` inspection, with what each interface advertises.
- `set_default_route` takes `bfd` and `bfd_profile` on the FRR and VyOS routers, for a default route watched by BFD. A node that runs none refuses them, where they were taken and ignored.
- VRRP on the FRR and VyOS routers: `vrrp_add_group` and `vrrp_remove_group`, for a gateway address that routers share and one takes over when another stops.
- A `vrrp_groups` inspection, with the state and the priority of every group.

### Changed

- `doc/DEPLOYMENT.md` says how to upgrade an install in the cluster, and that `optional/nodeport.yaml` is applied again after it.
- Example 4's DMZ hangs from the edge router on a subnet of its own, and the example ends with a firewall on the edge and another before the services.
- Example 6 ends with a firewall on its edge router.
- The VyOS image is built on rolling 2026.12.10 and reaches its guest through a virtio-serial port, outside the guest's network, so no firewall, route or ssh setting of the router cuts KubeNDT off.
- A VyOS guest has no management NIC of the platform's: `eth999` is a free name, and its firewall rules go to VyOS's own chains with nothing kept open for KubeNDT.
- A link end cannot be named `dum<N>`, the name of an added loopback.
- Examples 6 and 9 end with loopbacks announced by OSPF.
- The `kubendt-internal-iface-counts` ConfigMap only exists while the lab has a VM node.
- On VyOS `bgp_set_router` and `bgp_add_neighbor` clear what the request does not set, as on FRR.
- On VyOS `isis_set_router` and `isis_add_interface` clear a level the request does not set, as on FRR.
- Example 9 ends with a BGP policy on its ring.
- Example 7 moves its lab side to an OSPFv3 stub area and sets a cost on the transit link.
- Example 9 ends with a default route from every border router and SNAT on them as the way out.
- On VyOS `add_static_route` honours `device`.
- Example 6 ends with a backup route behind OSPF and a null route for its block.
- Example 8 ends with a metric on each redistribution and one organization summarized towards the other.
- Example 9 ends with aggregates and prefix filters on its ring.
- Example 7 ends with a link brought down and up.
- On an FRR router a second static route to a prefix on the same distance no longer takes the place of the first: both stand and share the prefix, as on VyOS.
- FRR routers start `bfdd`. A lab deployed before has to be deployed again to use BFD.
- Example 8 ends with BFD on its OSPF backbone.
- The header's Drivers button is now Catalog, since the page reads by driver or by capability.
- Example 7 has a host take its gateway from the router's advertisements.
- `add_static_route` to `0.0.0.0/0` or `::/0` needs a `distance` of 2 or more, which makes it a backup: without one it is the default route, which `set_default_route` sets.
- FRR routers start `vrrpd`. A lab deployed before has to be deployed again to use VRRP.
- Example 3 gains a phase: its VyOS router gets a link to the other LAN, and both routers share that LAN's gateway over VRRP.
- The bar of minimized windows stops at the drawing tools and the minimap, and unfolds under the pointer to show the chips that did not fit. It has a Close all button.

### Removed

- The VyOS image's `MGMT_NET`, `MGMT_GATEWAY`, `MGMT_VM_IP`, `SSH_FORWARD_PORT` and `HTTPS_FORWARD_PORT` variables, with the slirp NIC they set up.

### Fixed

- A `custom` whose command wraps its script in `sh -c '...'` runs in the toolbox when the node's image lacks the tool.
- Closing a terminal with a command still running, or inside `vtysh`'s configure mode, no longer leaves it in the node and its session open in the backend.
- `replace_ip` on `lo` of a Linux node keeps `127.0.0.1`.
- A trace to a loopback address, or to one a VyOS router got from an action, ends on that router.
- `remove_vlan_subinterface` on a VyOS router goes through while a routing protocol still names the subinterface.
- What was configured on a removed subinterface, or on those of a removed link, leaves the history and no longer comes back or fails at the node's next restart.
- `add_vlan_subinterface` sent again with another address keeps its place in the history, so a restart no longer loses what was set on the subinterface in between.
- `bgp_set_router` and `bgp_add_neighbor` sent again keep their place in the history, so an FRR router no longer loses its neighbours at its next restart.
- `ospf6_add_interface` sent again with another area moves the interface on FRR, which answered without doing it.
- On VyOS `ospf_set_area_type` sent again replaces the area's type, where it left the earlier one next to the new.
- A trace between two nodes joined by several links runs on the link each hop used, where it was drawn between them.
- `isis_redistribute` of OSPFv3 or RIPng on a VyOS router, which failed on the source's name.
- `isis_add_interface` and `isis_set_router` sent again keep their place in the history, so an FRR router no longer loses the metric of the interface at its next restart.
- An interface brought down and up keeps its IPv6 addresses, its static neighbours and the routes through it, which the kernel dropped and `link_up` now puts back.
- On a Linux node, removing a route or a static neighbour that is not there is no longer an error.
- `bgp_remove_router` takes the route-maps and prefix lists of its neighbours' policies off the router, where they stayed unbound.
- `remove_default_route` with `family: "6"` on a Linux node leaves the default route it learned from a router's advertisements.
- An FRR router lets go of what was set on an interface removed with its link or by an action, which one of the same name took again.
- A route through the second address of a removed link's end, its IPv6 one, leaves the history with the link, where it stayed and could not be set again.
- An FRR or VyOS router that keeps running lets go of the routes that went with a removed link or a deleted subinterface, which came back with the next one.
- `set_default_route` and `remove_default_route` leave a backup, a route to `0.0.0.0/0` or `::/0` with a `distance`, which they took with them on FRR and VyOS.
- On VyOS `set_default_route` with another gateway takes the place of the old one, which stayed next to it.
- `setup_bridge` sent again with other ports keeps its place in the history, so a restart no longer loses what was set on the bridge.
- `teardown_bridge` takes what hung from the bridge out of the history, and `remove_interface_from_bridge` what the port held as one and its place in the bridge.
- A route through the subnet of a subinterface, a loopback or a bridge removed by its action leaves the history and the router with it.
- A trace to an address more than one node carries ends on the node that has it up, where it ended on any of them.
- On the stock Meshnet a neighbour's restart puts back what was set on the subinterfaces of the interface facing it, which came back bare.
- The graph's drawing tools lie in a row, where their strip ran under the node panel.

## [1.16.0] - 2026-12-04

### Added

- A link may name a `kind`, one of `GET /network/link-kinds`, kept with it. A deploy or a modify that names one answers `LINK_KIND_UNSUPPORTED` where the cluster does not take it.
- A link's kind gives it the speed of its cable on KubeNDT Meshnet, under the user's shaping, and a configure changes it on a running link. A shaping above that speed warns `shaping_above_link`.
- The graph draws a serial link with a bolt, a radio one dashed and a Wi-Fi one dotted and names a link's kind under the pointer, and the link panel shows the kind and changes it.
- An FRR router is told the speed of its links' kinds as the interface's `bandwidth`, so OSPF's cost follows the cable. A failure warns `link_bandwidth_not_set`.
- The `OSPF interfaces` inspection shows each interface's bandwidth.
- A switch in the graph's bar shows or hides the annotations, remembered per browser and namespace.
- The cluster views show each node's pods against its limit (`pods`, `pods_allowed` in `GET /cluster/status`), and a node's panel how much of its pod range is taken (`pod_ranges` in `GET /cluster/nodes/{name}`).
- The state browser marks what no lab uses any more as `orphan`, and `DELETE /state/{namespace}/{kind}/{name}` removes one, for the owner account alone.
- A node may name the icon the graph draws it with (`icon`, one of `GET /network/node-icons`), or name only its driver, which gives its type.
- A link tool in the graph joins two nodes with a click on each, added by a modify.
- `tcparams.slot` is netem's slots, which release packets in bursts as a radio or Wi-Fi MAC sends, in the API and in the traffic control panel.
- A running node's icon is changed from its panel or with `PUT /network/node-icon/{namespace}/{node}`, for every replica and with no pod recreated.
- `KUBENDT_LOG_LEVEL`, also a setting, is the level the backend logs from (`debug`, `info`, `warn`, `error`). A request that only reads is `debug`.
- The cluster page has a Logs tab with the backend's log since it started, for admins (`GET /backend/logs`).

### Changed

- The cluster guide says how to upgrade Kubernetes on a kubeadm cluster, how to join a worker later and how to turn a machine that ran Docker into one.
- The link panel has two tabs, Summary and Interfaces, and reads the interface counters only while Interfaces shows.
- The cluster guide says how to give each node a larger pod range and a higher pod limit.
- The external network is drawn as a cloud. The examples name each node's driver, give their hosts icons and use link kinds, so 5, 8 and 9 need KubeNDT Meshnet with them.
- On KubeNDT Meshnet the recovery tells an interface made anew from the daemon's count of remakes, and asks the pod only when the count does not say.
- `add_qdisc` changes a netem or a tbf of the same kind in place, keeping what it has queued, and a configure runs a pod's shaping actions in one exec.
- A netem with a `rate` and no `limit` gets a queue sized to that rate in place of netem's 1000 packets, and the panel leaves the limit to the platform unless one is typed.
- On KubeNDT Meshnet a jitter distribution, a Gilbert-Elliott loss and a slot are declared in the Topology like the rest of a netem, where the installed CRD has them.
- A line of the backend's log starts with its level in place of an emoji.
- `deploy/meshnet` and `deploy/meshnet-k3s` install KubeNDT Meshnet v1.1.0, which link kinds need. A cluster on v1.0.0 applies it again.
- The cluster guide says how to reach the UI of a KubeNDT in a minikube and how to bring that minikube back after a reboot.

### Fixed

- The import, modify and network conf dialogs take a link's `mtu`, which they refused as an unknown field.
- A link removed from a running VyOS router takes that interface's OSPF, OSPFv3 and IS-IS settings out of the guest. Left there, they made every later commit of the protocol fail.
- On KubeNDT Meshnet a `del_qdisc` always clears the pod's qdisc too, and a qdisc action with `persist_history: false` runs in the pod. It warns `shaping_still_declared` when the link keeps a declared shaping under it.
- The link panel's traffic rates no longer swing when a read of the counters is slow: `GET /pods/counters` returns the node's clock read with them (`uptime_ms`) and the pod's UID.
- A link added by a modify keeps its `name`.
- The graph draws a lab's annotations together with its nodes when it loads, and keeps them on the way back from the File Manager.

## [1.15.0] - 2026-12-01

### Added

- The cluster views and `GET /cluster/status` name the Meshnet that runs, the stock one or KubeNDT Meshnet (`emigcm98/meshnet-cni`), and `GET /cluster/nodes/{name}` gains the node's `meshnet_pod`. In-cluster installs apply the manifests again for a new ClusterRole rule.
- A deploy or a modify warns `meshnet_unsupported` when the Meshnet is not the stock one or KubeNDT Meshnet from 1.0.0 and below 2.0.0.
- The cluster views count Ready and Meshnet as one and mark a node that takes no lab pods, `schedulable` in the API.
- `GET /cluster/status` and a modify's response say how the links are kept (`meshnet.path`, `meshnet_path`), and a modify the daemon did not settle in time warns `meshnet_links_unsettled`.
- A modify warns `operations_forgotten` naming what each pod had configured on a link it lost, and a delete from the graph shows the response's warnings.
- The node panel and `GET /pods/{namespace}` say whether a node takes a link added or removed while it runs (`liveLinks`), which is what decides whether a modify recreates it.
- `GET /network/links` and the link panel show what KubeNDT Meshnet reports of each end of a link: its state, its error and the shaping in place.
- A deploy rolled back because of its pods answers with the end of their logs (`pod_logs`), and the error dialog shows them.
- A pod Kubernetes recreates on its own gets its configuration back without a Restart, and one that could not shows in the pod listing (`recovery`) and on the graph. `KUBENDT_RECOVERY=off` turns it off.
- The in-cluster ClusterRole may create events, where the recovery says what it did.
- A node whose container restarts in place and loses what it was told (FRR, Open vSwitch, P4, a VM) has its pod recreated and recovered. One that keeps restarting is left failed after three recreations in ten minutes.
- `experiments/matrix.py`, the test matrix: each event taken through each kind of node on one lab, with the same checks after every event.
- `deploy/meshnet` and `deploy/meshnet-k3s` install KubeNDT Meshnet at the release this version pins, v1.0.0.
- The MTU each node carries between workers without fragmenting, read from KubeNDT Meshnet: in the node's panel, and as a `link_mtu_fragments` warning when a link is set above it.
- `tc_fidelity.py --tcp-loss` counts what a dropped packet costs a TCP stream under a netem loss, and the regression checks it on KubeNDT Meshnet's path.

### Changed

- Every experiment run names the Meshnet it measured, and the regression keeps the pods, logs, events and links of an example whose check fails.
- A P4 switch reads every port through a veth pair of its own, not only those on VXLAN links, so it forwards TCP whatever offloads its neighbours keep.
- A modify on a cluster running KubeNDT Meshnet leaves the pods running and the daemon wires and removes the links, only guest VMs are still recreated. `KUBENDT_MESHNET_PATH=stock` keeps the old passes.
- A restart on a cluster running KubeNDT Meshnet leaves the neighbours' interfaces as they are, with nothing re-applied on them, and its response says `meshnet_path`.
- On a cluster running KubeNDT Meshnet each link's MTU and extra addresses are declared in its Topology for the daemon to apply, and a deploy checks its links by the daemon's status and says `meshnet_path`. An MTU above what the underlay carries is no longer refused there, links across workers fragment it.
- A link the KubeNDT Meshnet daemon reports failed no longer makes a deploy or a modify restart pods, the daemon keeps trying it.
- Recording a topology's link attributes writes only the Topologies whose attributes change.
- On a cluster running KubeNDT Meshnet a link end's shaping is declared in its Topology for the daemon to apply, wherever it comes from, and the readback says so. htb, jitter distributions, Gilbert-Elliott loss and uplinks stay in the pod.
- On a cluster running KubeNDT Meshnet a P4 or Open vSwitch switch drops the port of a link removed while it runs, and the modify warns `interface_not_released` when it cannot. `p4_ports` reads a port whose interface went as `gone`.
- On a cluster running KubeNDT Meshnet an operation that declares a shaping answers once the daemon reports it applied, `applied` in the readback, and warns `shaping_not_applied` when it does not.
- A Restart claims its pod, so a second one on the same pod answers 409 until the first ends, and every pod KubeNDT leaves configured carries the `kubendt/applied` annotation.
- A configure on a pod that is being restarted or recovered answers 409, as a deploy, a modify or a clear do while a pod of the namespace is recovered.
- The VyOS image boots sooner: its initramfs no longer sits through two fixed waits and the guest's locale and time zone come generated. A VyOS pod writes to a thin overlay of the image's disk, not to a copy of it on its worker.
- A VyOS router takes and gives up a link while it runs: with KubeNDT Meshnet a modify gives its guest a NIC or removes one, where it recreated the router. It needs the VyOS image rebuilt, an older one is recreated as before.
- The cluster guide installs KubeNDT Meshnet instead of the stock one, and says how to upgrade it and how to move a cluster from the stock Meshnet.

### Fixed

- The in-cluster backend may write a Topology's status, so a pod added next to a running one gets its links with the stock Meshnet.
- Removing or adding links retries when the Meshnet daemon writes a Topology's status in between, instead of failing with "the object has been modified". A link a failed modify left at one end can be deleted or added again.
- A configure of a bridge port, an address or a route that went with a link deleted and added back is applied again, not skipped as already done.
- `nat64_enable` starts tayga before routing the pool into it, so FRR no longer drops the pool's route at times and BGP keeps announcing it.
- A node whose command ends as it starts no longer passes a small deploy or modify as if it ran.
- A request that reaches a VyOS router while its HTTP API restarts, as it does for a moment after booting, is sent again instead of failing the configure with a 502.
- A VyOS container that starts a second time in the same pod stops with an error that says to recreate the pod, where it booted a router with no links that still answered Ready.
- The backend no longer exits when its cluster's API does not answer at start: it serves the UI, which says so, and binds by itself once the API answers. `/readyz` reports it as `checks.kubernetes: unreachable`.
- The UI's nginx resolves the backend's name when a request needs it, so it starts before the backend and follows it to a new address, and the UI says when the backend is not answering.
- On the stock Meshnet, the first link given to a running pod that had none is wired: that pod is the end recreated. A deploy or a modify that leaves a link without an interface says so (`links_not_wired`).
- An interface deleted inside a running pod, which KubeNDT Meshnet makes again bare, no longer leaves the node without what it carried on it: the pod is recreated and recovered. `KUBENDT_RECOVERY_INTERFACES=report` only reports it.
- An action that needs the toolbox right after a deploy no longer fails at times with a conflict on the pod: the injection is tried again.
- A click on the graph's background closes the open panel also when the mouse moves a little between press and release, where it could take several clicks.

## [1.14.0] - 2026-11-26

### Added

- The namespace list gives each namespace's guests, the size of its lab in pods and links, and its creation time in RFC 3339.
- A profile page with one's account, password, API tokens, quota and namespaces, in place of the password and tokens dialogs.
- `GET` and `PUT /settings`, for the owner to override some of the environment's settings from the portal, applied at once. Admins read them.
- A settings page for those values, saved by the owner and read by the admins.
- `GET /kube/config` says how the backend reaches its cluster (`mode`) and gives the active cluster's ID.
- A k3s option in the cluster guide, with the patch Meshnet needs there, and what each cluster needs for KubeNDT in it or outside it.
- A dark theme, following the system or chosen per browser with the button on the bars. Pictures of the graph stay light.

### Changed

- Most colors, shadows and radii of the frontend come from shared design tokens instead of values repeated in each stylesheet, the groundwork for dark mode.
- `users`, `state`, `cluster`, `profile` and `settings` are refused as namespace names, like `drivers`, since the UI has pages under them.
- The Home is redone around the namespace list, which says who is in each namespace and how big its lab is. The cluster and the kubeconfig move to a `/cluster` page for admins.
- The sign-in shows a bigger logo, what KubeNDT is in one line, and links to its site and to GitHub.
- Every page's blue bar has the same height and the same brand, which leads to the main page, in place of the Home buttons. The pages outside a namespace share the Home's bar, with their title beside the brand.
- The error page keeps the bar and says what happened, with a way back.
- The file manager is redone as two cards as tall as the window, the files and the open file, with its actions named and its dialogs in the same look.
- Every dialog shares the file manager's look, and the browser's own confirm boxes are gone.
- The tool windows take the dialogs' light frame and share one header. Only the terminal and the log stay dark.
- The node panel and the `/cluster` page take the Home's node tiles and chips, and a pod's history opens in the shared dialog.
- Every page uses the interface's font, and code one monospace, from the design tokens.
- Only the owner switches the kubectl context. A context on another cluster asks for that cluster's owner password and signs in to its KubeNDT, and a backend running in its cluster has no switch.
- The compose backend copies the mounted kubeconfig at every start, so a context added to it shows after a restart.
- `KUBENDT_ADMIN_PASSWORD` only sets the owner's password on a cluster that has no owner yet, so a restart no longer undoes the owner's change. A lost one is reset by deleting the owner's Secret and restarting.
- The compose moves to `deploy/compose/compose.yaml`, next to the cluster manifests, under the fixed project name `kubendt`.
- The UI image is built from `frontend/` with its own Dockerfile, as the backend's is from `backend/`.

### Removed

- `POST /kube/config` and the kubeconfig upload on the cluster page. The kubeconfig is mounted and read, never written.
- `docker-compose.yml`, the compose that built the images from source.

### Fixed

- A wrong current password when changing it no longer signs the account out.
- A tool window opened on a short screen no longer starts with its foot off screen.
- Esc on a pod's operation details closes them, not the whole pod panel.
- Swagger UI's requests in the published images go through `/api`.
- Signing in and the shells through a port-forward or a NodePort no longer get 403, as nginx passes the port in `Host`.
- The namespace and file manager bars keep their buttons as icons on narrower desktop windows, so the namespace's name no longer runs into them.
- A long file in the file manager scrolls, as its editor now takes the card's height.
- An external link may hang from a worker's `eth0`, often its only NIC. A pod's `eth0` stays reserved.

## [1.13.0] - 2026-11-24

### Added

- Accounts with a role (`owner`, `admin` or `user`), one Secret per user in the system namespace, managed through `/users`. The login takes a `username`, `admin` when absent.
- The accounts page for admins, with each account's namespaces, and the sign-in with an account name, a new look and the forced change of a first password. A namespace card and the namespace menu show its owner, the guests and one's level, with sharing and hand-over for the owner.
- A password policy for chosen passwords, a minimum length from `KUBENDT_PASSWORD_MIN_LENGTH`. Failed logins are also counted per account.
- `doc/USERS.md`: accounts, levels, quotas and the trust model, with a two-user walkthrough.

### Changed

- The `admin` account is the owner, and an API token acts as the account that minted it.
- Every route carries a permission, checked against the account's level in the namespace (`viewer`, `operator`, `editor` or its owner, from annotations on the Namespace) or against its role. The namespace list says the owner and the level.
- A namespace is shared through `/namespaces/access/{namespace}`, its owner naming the guests and their level. A deleted account's namespaces pass to whom the delete names, or to the admins.
- Quotas per account (namespaces owned, pods across them and in any one), with the environment's defaults, checked before a namespace is created and before a deploy or a modify. A LimitRange from the environment gives every container of a lab default requests and limits.

## [1.12.0] - 2026-11-20

### Added

- A system namespace, `kubendt-system` (`KUBENDT_SYSTEM_NAMESPACE`), where a namespace deleted keeping its layout leaves it until a namespace of the same name takes it back.
- A state browser, `GET /state`, `/state/{namespace}` and `/state/{namespace}/{kind}/{name}`, and its page from Home and from a namespace: every Kubernetes object KubeNDT creates or uses, told for what it is to the platform, each opening as YAML with a Secret's values replaced by their sizes.
- Manifests to run KubeNDT inside the cluster it manages, `deploy/k8s` with `kubectl apply -k`: the system namespace, the ServiceAccount with the ClusterRole the backend needs, the backend and the UI. The UI image takes the backend's host from `BACKEND_HOST`.
- The backend moves everything an older one kept in its database and on disk into the cluster as it starts, every lab at once, so an install can be carried into its cluster in one restart. An optional NodePort Service for a reverse proxy outside the cluster.

### Changed

- The operation lock is a Lease in the namespace, renewed while the operation runs and taken over once it expires, so two backends can share a cluster. Whether a namespace has a topology and which link uids are in use are read from the cluster, not kept in SQLite.
- The attributes a topology declares on a link live on the Topology object of its pod, as an annotation, and die with it. Rows an older backend kept move there on first use.
- The files of a namespace are ConfigMaps and Secrets in it from the moment they are uploaded, the same objects the pods mount, so the file manager works from any backend and `FILES_BASE_PATH` is only read to move what an older backend kept on disk. A file deleted or renamed while pods mount it stays for them until they are redeployed.
- An archive import answers how many files it wrote and which entries it skipped, and the files page says so.
- The operations applied to a pod are a ConfigMap of its namespace, `kubendt-internal-history-<pod>`, written once per request and read by any backend for the replay. The rows an older backend kept move there the first time the namespace is used.
- The admin password and the API tokens are Secrets in the system namespace of the first cluster the backend connects to, and a browser session is a signed cookie every backend of that cluster accepts. `KUBENDT_DB_PATH` is optional, a database is only read to move what an older backend kept in it.

## [1.11.0] - 2026-11-19

### Added

- `GET` and `PUT /network/layout/{namespace}`: the graph's node positions and annotations as one document kept in the namespace, the `kubendt-internal-layout` ConfigMap, so a lab carries its layout and any backend sees it. `/network/positions` works on the same document, and the SQLite rows fill it once and mirror it while a database is open.
- Annotations on the graph: notes, rectangles and ellipses, drawn by dragging with the tools next to the zoom controls, moved, resized and edited in place, deleted with the key, kept under the nodes and links. Save positions becomes Save layout, keeps them in the namespace's layout with the positions, and carries the unsaved marker while the graph has changes, with Ctrl+S to save.
- A style bar over a selected annotation: ink colour from the palette, fill (none, glass or solid), dashed border, text size, where the text sits in the shape, send to back and bring to front, lock, and delete. A locked shape does not move, resize, edit or go with the key.
- A delete tool in the strip, under select: the cursor becomes a bin and the shape it clicks goes. Pods and links stay, they come from the topology. Under a tool nothing else on the graph reacts, and a click outside the canvas goes back to select.
- The topology export carries the graph's layout, positions and annotations, under `layout` (`GET /network/get-network/{namespace}?layout=true`), and the deploy takes the same optional field and applies it once the pods are up, so a scenario replicates with its picture. What the file brings replaces that part of the namespace's layout and what it leaves out stays.
- A modify takes the graph with it: `add.annotations` draws shapes or replaces the ones with their id, `delete.annotations` removes them by id, and `positions` places nodes, merged per pod.
- Export image in the top bar: the graph painted as a picture of its own, a plain SVG, a vector PDF or a PNG at the scale picked, nodes, links, interface labels and annotations with the margin asked around them, on a white or a transparent background.
- An `interfaces` inspection on every node: state, MTU, MAC, addresses, bridge and VLAN parent, so subinterfaces and SVIs show in the State tab.
- A Drivers page from the Home header with what every driver offers, each action with the commands it runs for sample parameters, where the node panel's driver reference now points. `GET /drivers` adds `shells`, `aliases` and those examples, and `drivers` is a reserved namespace name.
- A `placement` on the topology, `pack` or `spread`, with `KUBENDT_PLACEMENT` as the default, so a lab that fits lands on one worker with every link a veth. It is kept on the namespace, a modify's add follows it and the export carries it.
- The examples' topologies carry their layout, with annotations where they help, and their README pictures come from the graph's own image export through `experiments/pictures`. The topology export leaves link uids out unless asked.

### Changed

- The graph's top bar is one row of three quiet groups: Import, Modify, Clear and Load network conf, the search with the External switch, and Save layout with an Export menu for the topology, the network conf and the image. One look for every button, the main action of the state filled.
- The namespace bar follows: the mark with Home beside it, chips for File Manager and a Namespace menu with Delete history and Delete namespace, the name alone in its pill. The minimap's minimize is a bare dash.
- The node panel shows CPU and memory as one Usage line and ends where its card ends. The annotation tools sit beside the zoom strip, clear of any panel.
- The node, link and external panels and the graph's context menus take the look of the bars. Every summary card has the same height.

### Fixed

- The cluster guide's kubeadm option installs flannel before Meshnet and points at a Kubernetes repository that reads its `v1beta4` configuration.
- A capture stops by itself at a size cap, `KUBENDT_CAPTURE_MAX_MB` (100 by default), so one left running cannot fill a worker's disk and get the lab evicted.
- The Open5GS example's NFs wait for their link address before starting, so the deploy no longer reports them crashed and restarted.

## [1.10.0] - 2026-11-13

### Added

- A BMv2 image of our own, `ghcr.io/emigcm98/kubendt-p4`: bmv2 1.15.8 built for forwarding (Release, without the logging macros, the event logger and the debugger) on Ubuntu 24.04 with iproute2 and ethtool, published by bmv2 version on every change to its folder.
- `P4SwitchDriver`, BMv2's `simple_switch` on the `kubendt-p4` image as a switch node: `setup_bridge` gives it the pod's interfaces as ports numbered by name, and `P4Capable` loads a compiled program from the file manager (`load_program`, swapped in place with empty tables) and fills its tables (`table_add`, `table_delete`, `table_set_default`), with the `p4_ports`, `p4_tables` and `p4_entries` inspections. The image starts the switch empty, with swapping enabled.
- `set_mac` on L2 nodes and `add_static_neighbor` and `remove_static_neighbor` on L3 nodes, an ARP or NDP entry that never ages out. Both name the interface, so a neighbour's restart puts them back and the MACs in a P4 table stay valid.
- Example 11, `11-test-p4`: three BMv2 switches in a triangle running the tutorials' `basic.p4`, the hosts with fixed MACs and static neighbours as the tutorials' Mininet sets them, the entries from files, a path changed by one entry and a switch restart. Then one switch swaps live to `ecmp.p4`, the same program with equal-cost multipath, and parallel flows spread over its two uplinks. A third part puts the three on `mcast.p4`, the same program with a multicast action, with a group per switch forming a tree over the triangle, so a host's echoes to `224.1.1.1` reach the other two. A fourth part closes it with `arp.p4`, the switch answering ARP for its gateway, learning the hosts' MACs in a register and asking for a host it has not learned, so the hosts drop their static neighbours and the entries carry the port alone. The README says how to compile a program of one's own.
- A P4 switch port on a link to another worker reads through a veth pair with its offloads off, so the frames the worker NIC's receive offload merges out of a flow's TCP segments are split again before the switch sees them. The switch could not send a frame larger than the MTU, and TCP across workers crawled while UDP and pings passed.
- `add_multicast_group` and `remove_multicast_group` on the P4 switch, a group of the replication engine with the ports it copies to, and the `p4_multicast_groups` inspection. The groups live outside the program and survive a swap.
- `p4_counters` and `p4_registers` inspections on the P4 switch, read from what the loaded program declares: every entry of a direct counter by its handle, and the cells of an indexed counter or a register that hold something.

### Fixed

- A configure request that undoes a piece of state and sets it again in the same request (a static neighbour removed and added back, a program load followed by its entries) ran the set instead of skipping it as already applied. `load_program` now takes every table entry and default of the switch with it in the history, whatever their key.
- The Swagger of `POST` and `GET /network/positions/{namespace}` described a `positions` wrapper the endpoints never took or returned: the body and the answer are the map of node name to `{x, y}` itself, and the save answers 204.


## [1.9.0] - 2026-11-07

### Added

- An Open vSwitch image of our own, `ghcr.io/emigcm98/kubendt-ovs`: Alpine's package under tini, built and published by Open vSwitch version on every change to its folder. The driver lists it first among its tried images and the examples run on it, in place of a third-party `latest` last built in 2018. The driver attaches ports with a `linux-noop` QoS, since OVS 3.x replaces the qdisc of a port without one on attach and that wiped the netem of the link attributes.
- `set_dns` and `clear_dns` on every L3 node: the first replaces the resolver with the given nameservers and search domains, keeping the file kubelet wrote so the second can put it back; VyOS maps them to `system name-server` and `system domain-search`.
- `VLANCapable` on both switch drivers: `vlan_set_access`, `vlan_set_trunk` with an allowed list and an optional native VLAN, and `vlan_clear_port`, through `bridge vlan` with filtering turned on by the first rule on the Linux bridge and `tag`, `trunks` and `vlan_mode` on Open vSwitch, plus a `vlan_ports` inspection with the port to VLAN table. `bridge` is a toolbox tool class of its own, since busybox ships `ip` without it.
- `SubinterfaceCapable` on hosts and routers: `add_vlan_subinterface` and `remove_vlan_subinterface` hang `eth1.10` off a trunk, with an address if given, as a vlan link on Linux and FRR and as `vif 10` under the parent on VyOS, whose other interface actions accept the dotted name too and whose UI interface list shows the vifs.
- `SwitchCapable` and `VLANCapable` on the Linux and FRR routers, and the VLAN actions accept the bridge device itself (`self` rules), so a bridge on a router with a trunk on `br0` and `br0.10` subinterfaces is an SVI routing between its VLANs. The OVS VLAN inspection lists a bridge's internal port when it has VLAN settings.
- `STPCapable` on the switches and on the Linux and FRR routers: `stp_enable` (classic STP on the Linux bridge, RSTP by default or STP on Open vSwitch), `stp_disable`, `stp_set_bridge_priority` and `stp_set_port` for cost and priority, with `stp_bridges` and `stp_ports` inspections showing the root, the root port and each port's role and state. An `ip` call with bridge options runs through the toolbox on busybox images, as `bridge` does.
- `OpenFlowCapable` on the Open vSwitch driver: `set_controller` with the OpenFlow versions to offer, `remove_controller`, `set_fail_mode` (secure or standalone), `set_datapath_id` so a controller's configuration can name the switch, and `add_flow` and `delete_flow` for flows installed by hand, with `openflow_bridges` (controller, connection, fail mode, datapath id) and `openflow_flows` inspections.
- An Extreme EXOS (Switch Engine) switch as a QEMU guest, a simple lab switch with a real CLI next to VyOS: the image folder `deploy/custom_images/qemu/exos-switch/`, built by hand and `EXOSSwitchDriver` with link and bridging actions, the port states and the MAC table.
- `VLANCapable` and `STPCapable` on the EXOS switch, with the `vlan_ports`, `stp_bridges` and `stp_ports` inspections: a VLAN per tag, and the one spanning tree domain `s0` that a bridge joins, RSTP by default. The image runs the guest on two vCPUs, names it after its pod and turns its auto-provision off with an address on the Default VLAN.
- `FaucetControllerDriver`, an SDN controller as a host node on the official `faucet/faucet` image, with `SDNControllerCapable`: `controller_apply_config` takes a `faucet.yaml` from the file manager by name, writes it into the pod and reloads Faucet, and the `datapaths`, `datapath_ports` and `learned_hosts` inspections read its metrics. An action parameter of kind `file` names a file of the namespace, read when the action runs.
- Example 10, `10-test-layer2-sdn`: one site at layer 2 with two VLANs across three switches in a triangle (two OVS and a Linux bridge), classic spanning tree with a chosen root, a router on a stick on FRR and an SVI on the Linux bridge. Then the two OVS switches handed to Faucet over a management network, the VLANs from its YAML in the file manager, an ACL applied by a reload, fail mode secure through a controller restart and the OpenFlow session in a capture.

### Changed

- An executor may declare a longer exec deadline than the global thirty seconds. The EXOS API gets four minutes.
- `LinuxSwitchDriver` carries the layer 3 and VLAN subinterface capabilities, so a Linux bridge with addresses on its VLAN interfaces is a layer 3 switch without turning it into a router.
- `set_controller` takes several targets separated by spaces or commas, so a bridge can keep a second controller.
- A link may carry an address on a switch whose driver has no layer 3 actions, as a management address does. The check that rejected it only saw links written with the node name.
- The OpenFlow flows cards are headed by the flow's match, with the bridge as a field, and a table-miss flow reads `any`.

### Fixed

- The DNS actions that rewrite `resolv.conf` read it whole before writing: piping it into `tee` on itself could truncate it first and leave an empty file with no error.
- The MTU pass of a deploy retries a node whose container was restarting when it tried to write, waiting for it to be Ready again, instead of leaving the default MTU behind a warning.
- After a deploy whose nodes were still restarting the graph stayed on the placeholders until a page reload. It now draws what the cluster has, with each node's state, and a forced refresh waits for the one in flight instead of being dropped.
- A restart whose pod is not Ready in time no longer replays its history against a node still coming up, which pruned it. The wait for Ready covers a driver's readiness budget when it is longer than the default, and the neighbours' ends are re-wired in that case too.
- Two EXOS switches shared a bridge id, since their guests got the same management MAC. It now derives from the pod's own MAC.
- An EXOS guest that gave up loading its configuration at boot could stay dead at the login prompt. The pod now reboots it on the same taps, and the readiness budget covers two such boots.
- `stp_disable` on a Linux bridge left its ports in their last state, so a blocked port stayed blocked. It bounces the ports that were not forwarding now.
- The OVS driver pins each port's OpenFlow number to the one in its name, `eth3` is port 3, since a neighbour's restart renumbered it and the controller's configuration no longer matched.
- A long value in a State card, as a flow's actions, wraps instead of running past the card's edge.


## [1.8.0] - 2026-11-01

### Added

- BGP as a capability of FRR and VyOS routers: `bgp_set_router`, `bgp_add_neighbor`, `bgp_add_network` and `bgp_redistribute`, each with its removal, IPv4 and IPv6 by the address. FRR starts `bgpd` with the other daemons and creates the process with `ebgp-requires-policy` off. Stopping BGP drops its neighbours, networks and redistributions from the history too.
- IS-IS as a capability of FRR and VyOS routers: `isis_set_router` (NET and level), `isis_add_interface` (both families unless `family` says one, with a circuit type), passive, metric and network type per interface, and `isis_redistribute` per family and level, each with its removal. FRR starts `isisd` with the other daemons, both drivers set an LSP MTU that fits any link, and an interface leaving IS-IS or the process stopping drops their rows from the history too.
- NAT works for IPv6 too: `enable_snat` and `disable_snat` take `family: "6"` (ip6tables on Linux routers, `nat66` on VyOS) and a port forward follows the family of its internal address. Example 7 masquerades the lab behind its router's transit address and forwards a port to the web server over IPv6.
- The toolbox ships tayga, built from source since no Alpine release carries it, for the NAT64 of the Linux routers. A toolbox with a moving tag (`latest`) is pulled afresh on every injection, so a change to it reaches a development backend without a release. The toolbox runs under tini, which reaps what the tools leave behind, with the plain sleep as the fallback on an image without it.
- NAT64 as a capability of routers: `nat64_enable` takes the IPv4 pool and an optional prefix (64:ff9b::/96 by default) and `nat64_disable` removes it. Linux routers run tayga from the toolbox, which is injected privileged on a privileged pod for the tun device; VyOS uses its own `nat64`.
- Inspections: live reads of a node, declared per capability and served by `GET /pods/inspect/{namespace}/{pod}?what=<id>`, with `GET /drivers` listing what each driver offers. Routing table and ARP/NDP on every L3 node, NAT rules, the MAC table of a switch, OSPF neighbours and interfaces, OSPFv3 neighbours, RIP routes, the BGP summary and IS-IS neighbours on FRR and VyOS. The regression reads the OSPF adjacencies through it.
- The node panel has a State tab with the inspections of the node, one collapsible section per read grouped by capability, read when opened and on demand. The Driver tab is now Config: the node's history grouped by the capability of each action, with a delete per capability, and the driver's reference folded underneath.
- A driver declares the images it was tried with (`knownImages` in `GET /drivers`) and a deploy or modify warns with `image_untested` on a node running any other. The node panel lists them in the driver reference and marks an untested image in the summary.
- The node menu offers the capture with a submenu of the node's interfaces, in link order, as the link menu does per end.
- Example 9, four organizations in an eBGP ring on 32 nodes: A on RIPv2, B on OSPFv2, C on IS-IS over IPv4 and D IPv6-only on IS-IS with NAT64 at its border.

### Changed

- The node panel's Summary names the runtime as `container` or `VM (QEMU/KVM)`, with a note on what that means for the driver and the tools, instead of `k8s linux host-based`.
- The Linux switch and router drivers also declare `ubuntu:26.04` among the images they were tried with.

## [1.7.0] - 2026-10-25

### Added

- RIP comes as a capability of FRR and VyOS routers, RIPv2 and RIPng with the same actions: `rip_add_network` (the prefix decides the family), `rip_passive_interface`, `rip_redistribute` (connected, static, ospf, bgp, kernel) and `rip_set_timers`, each with its removal and `family: "6"` for RIPng. OSPF gains `ospf_redistribute` (connected, static, rip, bgp, kernel) and its removal. Example 2 is now `2-test-frr-ospf-rip`: three replicas of one FRR router node, OSPF on one side with two LANs, RIP on the other with two more, and the border router in between redistributing each into the other, in three configuration files (the OSPF side, the RIP side, the redistribution).
- OSPFv3 comes as its own capability of FRR and VyOS routers, configured per interface as the protocol is: `ospf6_set_router_id`, `ospf6_add_interface` (an interface joins an area), `ospf6_passive_interface`, `ospf6_redistribute` (connected, static, ripng, bgp, kernel) and `ospf6_originate_default`, each with its removal; FRR runs it in `ospf6d`, VyOS under `protocols ospfv3`. Example 7 routes IPv6 with it instead of static routes.
- Any image that keeps running can be a node: `ip`, `bridge`, `tc` and `iptables` run from the pod's toolbox when the image lacks them (the heal and MTU passes, the interface reads and the Linux actions alike, decided once per pod at first contact), a plain node is Ready as soon as its container runs instead of when `ip` answers, and NAT works on routers without iptables. The toolbox is KubeNDT's own image now, `ghcr.io/emigcm98/kubendt-toolbox`, built from `deploy/custom_images/toolbox` with iptables added and published with every release under its version, `latest` for a development backend; `KUBENDT_TOOLBOX_IMAGE` still overrides it. Every FRR router of the examples loses its startup command. A node whose startup installs or starts what the lab uses can declare a `readiness` command in the topology JSON, run every 2 s until it exits 0, and a deploy or a modify waits for it, as the debian host of example 3 and the MongoDB node of example 5 do.
- An FRR router on the stock image needs no startup command: when a node sets no `commands`, its driver enables the routing daemons behind its capabilities, creates the files vtysh expects and starts FRR as the image does (`StartupCommandsProvider`, for drivers tied to an image). Example 7 drops the command its routers carried.
- Before the actions of a capability run on an FRR router, the backend checks that the daemon they need is up (`ospfd` for OSPF) and fails them with a message that says what to enable in `/etc/frr/daemons`, instead of a vtysh error; the check rides in the pod's batch, so it costs no exec. A driver declares it with `CapabilityPrecondition`.
- A node that sets no `commands` runs its image with a tty and an open stdin, so an image whose entrypoint is a shell (alpine, ubuntu) stays up without `sleep infinity`; `commands` keeps replacing the entrypoint and then has to stay running itself.
- OSPF interface parameters on FRR and VyOS routers: `ospf_set_cost`, `ospf_set_priority` (the DR and BDR election), `ospf_set_timers` (hello and dead intervals) and `ospf_set_network_type` (point-to-point on a /30 skips the DR election), each with its reset.
- OSPF areas and authentication on FRR and VyOS routers: `ospf_set_area_type` (stub, totally-stub, nssa, totally-nssa, the Cisco names), `ospf_add_area_range` (the ABR summarizes its area; FRR gets the range with its host bits set, since ospfd crashes when the summary's Link State ID collides with a more specific one of its own) and `ospf_set_authentication` (plain or MD5 per interface), each with its removal.
- Example 8, `8-test-two-orgs-rip-ospf`, two organizations on 27 nodes: A on RIPv2 over a six router mesh, B on OSPFv2 in four areas with DR and BDR, stub and totally stubby areas, summarization and MD5, and a border router redistributing between them, in four configuration files.
- The minimap hides behind a button on its corner and comes back from the same corner; the browser remembers the choice.

### Changed

- Static and default routes on FRR routers go through staticd (`ip route` and `ipv6 route` in vtysh) instead of the kernel, so they are in the running-config and `redistribute static` picks them up. Setting or removing a default route also drops the pod's own default route through `eth0`, as `ip route replace` did before.
- The examples no longer install packages at startup: the alpine hosts and switches run their image as it is, the ubuntu switches moved to alpine, the Open vSwitch nodes run the image's own entrypoint, and the mongo and iperf3 nodes start only their service. `commands` is left where the command is the application, and the hosts that install `ping` for their guide declare `readiness` on it.
- `HostDriver` is the one host driver and the default for type `host`; `BasicHostDriver` differed only in a `replace_ip` that skips an address already there, which every Linux driver does now.
- The log stream WebSocket moved from `/pods/logs/ws/{namespace}/{pod}` to `/pods/logstream/{namespace}/{pod}`: with a static `ws` where a namespace goes, a namespace named `ws` could not read its logs.

### Deprecated

- `BasicHostDriver` as a driver name: it resolves to `HostDriver` with a `driver_deprecated` warning in the deploy response and goes in the next version.

### Fixed

- A node whose process ends (`commands` that finish, a one-shot image) deployed as a success and looped on restarts while the heal pass restarted it in vain; the deploy now fails naming the pod when its process finished (exit code 0) and rolls back, a modify reports it the same way, an exit with an error is a warning in the response since the application may start on a later restart, and the heal pass leaves such a pod alone.
- One exec against a container that was not running made the backend fall back to SPDY for every exec from then on: the WebSocket upgrade failure of a 5xx about the pod no longer counts as the API server refusing the upgrade.
- The trace tool spaces its probes 10 ms apart: the toolbox's traceroute fires them at once, and on a link between workers the identical ICMP probes share one VXLAN flow whose simultaneous first packets the worker's conntrack drops, so hops in the middle of a path read as timeouts.
- The trace panel's node picker shows the node it picked, as the throughput panel does.

## [1.6.0] - 2026-10-21

### Added

- Every link gets the same MTU once it is wired, 1450 by default and `KUBENDT_LINK_MTU` to change it, on both ends and inside a VyOS guest, so throughput and OSPF adjacencies no longer depend on where each pod landed. The interface listing and the link panel show it, the pass is the `mtu` phase of the operation timeline and the response of a deploy, modify, restart or configure reports what it did as `link_mtu`.
- A link can declare its own `mtu` in the topology JSON, between 68 and `KUBENDT_LINK_MTU`, and the `links` section of a configure request changes it on a running lab; the platform applies it on both ends like the namespace value, and the link panel lists it with the other declared properties. Examples 3, 4 and 6 drop `ospf_mtu_ignore`, since both ends of a link now share the MTU.
- Links between container nodes take IPv6 addresses, with one family per link: routers and switches forward IPv6 (their pods set `net.ipv6.conf.all.forwarding`, which the kubelet must allow next to `net.ipv4.ip_forward`, as the cluster guide does), the L3 actions build the `ip -6` form for a v6 gateway, `remove_default_route` takes a `family`, and the interface listing reports `ipv6` next to `ipv4`.
- VyOS nodes take IPv6 too: the guest boots with every address of its links in both families, a static or default route with a v6 next hop goes to `protocols static route6`, and the node panel reports the guest's `ipv6`.
- A link end takes several addresses: `localIp` and `peerIp` accept an array (dual stack, a second IPv4), the first is wired with the link and the rest are set by the platform after every wiring, on a VyOS guest at boot. `GET /network/get-network` echoes the array, the interface listing returns every address as `addresses`, and the link, node and interface panels list them.
- The trace and throughput tools take IPv6 targets: `traceroute -6` and `mtr -6` by the address family, the hop index covers every address of every pod, and iperf3 needs nothing. TCP traceroute stays IPv4, tcptraceroute has no IPv6. When a node is picked as the target, the panel lists every address of the node to choose from.
- Example 7, dual stack: two FRR routers with OSPF for IPv4 and static routes for IPv6, dual stack laptops and web server, an IPv6-only sensor, and the tools over IPv6; example 6 gets IPv6 on two of its links and a VyOS `route6`. Both are in the regression.

### Changed

- The interface hover on the graph wears the panels' style, with the interface name as its title, the addresses in monospace and the MAC dimmed.
- `set_ip` uses `ip addr replace`, so repeating it no longer fails with "File exists", and `remove_ip` of an address that is not there is nothing to do rather than an error, so a replay never drops it from the history.
- Every pod exec goes over WebSocket, as kubectl does, with SPDY as the fallback and `KUBENDT_EXEC_TRANSPORT=spdy` to force it; the Linux actions of a pod in a configure, a replay or a peer replay run as one shell script, one exec per pod instead of one per command, still reported one by one; and the peer replay runs over the neighbours in parallel.
- The heal pass lists each pod's interfaces once instead of running one exec per link endpoint, and the MTU pass reuses what it read. A VyOS pod receives `KUBENDT_LINK_MTU` in its environment and sets it at boot, and the pass asks a guest before committing, so a deploy or a restart no longer commits in the guest.

### Fixed

- A set, its undo and the same set again (`set_ip` and `remove_ip`, `set_default_route` and `remove_default_route`, `link_up` and `link_down`, static routes, DNS, bridge, NAT and OSPF) skipped the third as a duplicate because a replay re-stamps the history. Every action now declares the state it sets or clears, the history keeps the last word on each piece of it.
- A restart or a modify puts the declared extra addresses back before replaying the history, so a route through one of them is applied instead of failing and dropping out of the history.
- A traceroute over IPv6 in ICMP mode showed every router as a timeout: BusyBox traceroute only matches UDP probes inside an ICMPv6 Time Exceeded, so the ICMP method sends UDP probes over IPv6.

## [1.5.0] - 2026-10-16

### Added

- Several nodes can be selected on the graph with a box (the wheel zooms while it is open) or with Shift or Ctrl and a click, and moved together.
- Links in the topology JSON take `delay`, `jitter`, `loss` and `bandwidth`. They are applied on both ends once the link is wired, persisted like any operation so a restart replays them, echoed by `GET /network/get-network` and shown in the link panel.
- The traffic control panel creates and edits htb class trees: link rate, and per class its rate, ceil, priority, matches and leaf queue, with the default class marked.
- Shaping requests take `qdisc: htb` with `classes`: a link rate split into classes with guaranteed rate, ceil, priority, flower matches (protocol, addresses, ports, DSCP, VLAN) and a leaf queue, pfifo, fq_codel, sfq or a netem with impairments. The read-back returns the tree with its classes, matches and leaves, and `tc_fidelity.py` has a QoS case.
- A configure request takes a `links` section that shapes a link by one of its ends: the peer comes from the topology, `symmetric` repeats the shaping on it, `reverse` puts a different one there and `remove` clears both. The panel offers to shape the other end too, and the link menu opens it for both ends.
- A shaping request combines delay, jitter, loss, duplicate, corrupt, reorder and a rate in one netem, with a jitter distribution and a Gilbert-Elliott loss model as options. The panel edits all of them and offers presets, and `tc_fidelity.py` measures the composite and the models.
- `GET /pods/tc/{namespace}/{pod}` returns the traffic control state of every interface of a pod. The Links tab uses it and marks the shaped interfaces.
- Every action is validated before it runs: a missing or malformed field fails the action with the field named, and nothing reaches the pod.
- A `custom` action takes an optional `executor`: `kubectl` by default, `ssh_qemu` for a shell in a VyOS guest or `vyos_ssh_cli` for an op-mode command there.
- A deploy that times out on a node that never gets Ready quotes its readiness probe, so an image without `ip` reads as such.
- `GET /network/export-conf/{namespace}` returns the configuration applied in a namespace as a configure request, and the dashboard downloads it with Export network conf, ready for Load network conf.
- The namespace bar shows the pods and links of the topology on one side of the name and the vCPU and MiB the namespace uses on the other.
- `GET /pods/counters/{namespace}/{pod}` returns the kernel counters of every interface of a pod. The interface detail of the node panel and both ends of the link panel show rates, packets, errors and drops, read every 5 s while open.
- View logs in the node menu and a button in the node panel open a floating viewer that follows the log, with filter, timestamps, the previous instance after a restart and download. `GET /pods/logs/{namespace}/{pod}` returns it as text and the WebSocket variant streams it.
- `GET /iperf/run/{namespace}/{pod}` runs an iperf3 throughput test from a pod toward an address of the namespace, TCP or UDP, with the server started by the backend on the destination node or one the lab already runs, and the WebSocket variant streams it interval by interval.
- New iperf (throughput test) window opens from Tools in the node menu: destination node or address, the server started by KubeNDT or one already running, TCP or UDP, duration, rate, streams and reverse, with one bar per second as it runs, the end totals and a JSON export.
- `doc/DRIVERS.md` explains how to write a driver: the minimum per node type, every optional interface and what happens when it is missing, where a tool runs, and the tests a new driver has to pass.
- Throughput tests run on VyOS nodes too, as source or as server: the image build puts a static iperf3 3.21 in the guest, since VyOS ships 3.12, and the driver declares it.

### Changed

- Every traffic control action runs as one `tc -b` batch instead of one exec per command, so an apply costs one round trip whatever its size and the action's commands are reported as a single batch.
- The traffic control panel is per node: it lists the node's interfaces with their shaping state and edits the one picked. It opens from the node's context menu too, and the link menu and the Links tab open it on that interface.
- Traffic control state is read from tc's JSON output in canonical units, with a `shaped` flag and the settings the old parser ignored: netem rate, reorder, Gilbert-Elliott loss and child qdiscs. A `tc` without `-j` is read through the toolbox container.
- Actions are declared once in a registry next to their capability. `GET /drivers` lists each action's parameters with the JSON names the API takes, their kind and whether they are required, instead of the Go method names.
- Drivers name the executor their actions run through and map guest interface names when they differ from the pod, instead of planning every action by hand. `GET /drivers` reports `vyos_api_apply` for VyOS. The configure request's action entry is now fully described in Swagger.
- The configure request, the replay after a restart, the peer replay and the link attributes run actions through one pipeline. An action stops at its first failing command and the configure summary counts actions, not commands.
- The node and link menus of the graph group the shells, the tools, the captures and the traffic control entries into submenus, so each menu stays at five or six rows.
- Capture, traceroute and traffic control share one `toolbox-*` ephemeral container per pod, reused whichever tool injected it, and `KUBENDT_TOOLBOX_IMAGE` names its image. The slim image moves to `deploy/custom_images/toolbox` and ships every tool the toolbox runs.
- Where a tool runs on a node is declared by its driver: a guest VM driver implements `GuestToolProvider` with the wrapper into the guest and the tools its image ships, the trace and the throughput test go through one runner, and the pod listing and `GET /drivers` publish `tools`.
- A driver declares the devices its pods need and the shells its nodes offer (`DeviceProvider`, `ShellProvider`). The pod listing publishes `shells`, the node menu builds its Shell group from it, and the shell endpoint takes any declared mode.
- Pods carry the `kubendt/runtime` label only. The `kubendt/qemu` label is no longer set, and the backend reads the runtime in one place, still understanding that label on pods from older versions. A double-click on a node opens the driver's own console when it has one.
- The VyOS disk build pins the rolling release the image is validated with instead of taking the newest because rollings from 2026.09 on rename the interfaces at boot before the per-pod configuration lands.

### Fixed

- Traffic control rejects a malformed or out-of-range value instead of dropping it and reporting success. The error names the field and the accepted range.
- Re-applying shaping starts from a clean root qdisc. `tc qdisc replace` kept the parameters a new request did not mention, so a `corrupt` set once survived later updates.
- `del_qdisc` on an interface without shaping succeeds instead of failing with "Cannot delete qdisc with handle of zero".
- A `tbf` request only needs `rate`. `burst` and `latency` default to `32kbit` and `50ms`. A request without `tcparams` or with an unsupported qdisc says so instead of "unrecognized or unsupported action".
- A replayed `custom` action runs through kubectl, as it did the first time, instead of the driver's default executor.
- An action that fails because the image lacks a program names the program, instead of the raw exec error.
- A configure request that names a pod twice, by hand or through a `links` entry, runs its actions as one job in request order, instead of two jobs at once persisted in whichever order they landed.
- The traffic control panel reports the backend's error when an action is rejected instead of saying it was applied, keeps tc units for rate and burst instead of whole Mbit and mislabeled kilobytes, and shows an interface on the kernel default qdisc as unshaped.
- Opening traffic control on a node whose image has no `tc` is faster the first time: a toolbox left by capture or trace is used directly, and a new one is awaited every 200 ms instead of every second.
- Two links between the same two nodes are both returned by `GET /network/get-network` and drawn side by side on the graph. The read deduplicated links by node pair, so a second parallel link never reached the graph or the export, and the graph drew the two on top of each other.
- The chip that counts a multi-node selection sits under the search row of the graph instead of over it.

## [1.4.0] - 2026-09-26

### Added

- Nodes accept an optional `terminationGracePeriodSeconds` in the topology JSON. The platform default is now 2 s instead of the Kubernetes 30 s, since emulated nodes are stateless and the usual `sleep infinity` entrypoint ignores SIGTERM, so every operation that recreates a pod finishes sooner. Set it higher per node for workloads that need an orderly shutdown.
- Deploy, modify and restart responses carry a `timeline` block next to `took_time`: the Kubernetes lifecycle stamps of every pod the operation created or recreated, plus `backend_ms` with the backend's own phases. See `doc/TIMING.md`.
- Nodes accept `nodeSelector` and `nodeName` in the topology JSON, validated against the cluster before anything is created (a `400` names the problem instead of pods left Pending). `nodeName` also fixes whether Meshnet realizes each link as a veth pair or a VXLAN tunnel. `GET /network/get-network` echoes both, and `terminationGracePeriodSeconds`, so an exported topology imports back identically.
- New `GET /network/links/{namespace}` lists every link as it exists on the cluster, with the worker behind each endpoint and its `realization` (`veth`, `vxlan`, `external` or `pending`). The link panel in the dashboard shows it.
- `doc/FAILURE_MODEL.md` describes what KubeNDT survives and what it does not: where each piece of state lives, how interrupted operations and stale locks are recovered, which recreations replay covers, and what stays manual.
- `experiments/`: scripts that measure the platform through its public API (deployment, configure, in-place modification, restart, replay, link fidelity, traffic control, VM routers, footprint, telemetry) plus the end-to-end regression over the six examples. They need a cluster and are not part of CI. See `experiments/README.md`.
- Restart and modify responses report the re-application of neighbour state apart from the replay, as `took_time.peer_replay` and `timeline.backend_ms.peer_replay`. `replay` covers the recreated pods' own history only.

### Changed

- The default readiness probe runs immediately and every 2 s instead of after 5 s and every 5 s, so a container that starts in a second is Ready in about a second. Its failure threshold is raised to 30. Drivers with their own probe (VyOS) are unchanged.
- Deploy, modify and restart watch pod events instead of polling every 5 s, and the fixed settle sleeps after them are gone. The interface validation re-checks a link that looks broken a few times over 3 s before restarting a pod.
- The post-operation interface check and repair is called the heal pass everywhere instead of "reconciliation". No behavior change. `took_time.reconciliation` keeps its key and equals `timeline.backend_ms.heal`.
- Ready means configurable for nodes whose control daemon starts after the container: the VyOS probe also waits for the guest's HTTP API, and Open vSwitch nodes are probed with `ovs-vsctl show`. VyOS becomes Ready a few seconds later than before.
- Example images are pinned to version tags. FRR moves to `quay.io/frrouting/frr:10.7.1`, `ubuntu:20.04` and `mongo:6.0` are replaced by current releases, and the capture and traffic-control helper is pinned to `nicolaka/netshoot:v0.16`. Images that publish no version tags keep their moving tag.
- FRR nodes in the examples start through the image's own init (`watchfrr` under `tini`). The startup command installs `iptables`, which the NAT actions need, and enables `ospfd`.
- FRR nodes are Ready only when zebra and every daemon enabled in `/etc/frr/daemons` answer on their vty socket.
- Deploy validation reads the namespace's Topology objects once instead of one per pod, so the validation phase takes about 0.3 s whatever the size.
- The cluster deployment guide puts the kubelet's `allowedUnsafeSysctls` in the KubeletConfiguration that kubeadm manages instead of a hand edit of `/var/lib/kubelet/config.yaml`, which a minor upgrade rewrites.
- The samples of the import, modify and configure dialogs, the node tables of the example READMEs and the Swagger examples use the pinned images and the current FRR startup. The six example READMEs share one structure, and the VyOS and all-features READMEs describe what their configurations actually do.

### Fixed

- Restarting a pod left its neighbours half configured: Meshnet recreates the neighbour's interface with the pod, and the bridge port, qdiscs, addresses and routes on it were lost. Every recreation KubeNDT orchestrates now re-applies the persisted operations that touch the recreated interface on each neighbour and refreshes the TC redirect of guest-VM neighbours. Replay also retries a failing command for about 12 s before pruning it from the history, and the OVS `setup_bridge` and `add_port` actions use `ovs-vsctl --may-exist`.
- Operation history left behind by a deleted namespace could make configure skip actions in a new namespace with the same name and replay them onto its pods. An action now counts as already applied only when its row is newer than the target pod, and rows older than the Namespace object are dropped.
- Adding a link between two existing pods took about 20 s and reported no restarted pod, because the wiring was left to the heal pass. The endpoint is now recreated in the modify's own restart phase and listed in `restarted_pods` with its timeline.
- The Kubernetes client allows 100 requests per second with a burst of 200 instead of client-go's default 5 and 10, which queued every per-pod call on large topologies. `KUBENDT_K8S_QPS` and `KUBENDT_K8S_BURST` tune it.
- The `add_static_route` action ran `ip route add`. It now runs `ip route replace`, like the default route already did, so re-applying is a no-op and a new next hop for the same prefix wins.

## [1.3.0] - 2026-08-13

### Added

- The running build version is shown as a badge next to the title on the Home dashboard, read from the public `GET /version` endpoint. Releases show `vX.Y.Z`, local builds show `dev`, and hovering reveals the commit and build date.
- VyOS routers now own their pod's cluster IP. The primary CNI interface (eth0) is passed through to the guest VM like the data interfaces, so a VyOS node is reachable at its pod IP and can act as the twin's internet gateway with `enable_snat` on eth0, matching the native-container routers.
- The backend drives VyOS through the guest's HTTP API. Reads come from a single `POST /retrieve` (config as JSON, briefly cached and deduplicated) and configure actions are merged into one atomic `POST /configure` per batch. Namespace IP polling on VyOS drops from ~2.2 s to ~1.1 s and a 13-action cold commit from 10-20 s to ~7 s. SSH (`ssh_qemu`) remains as the rescue path.
- `build-vyos-qcow2.sh` builds the virgin VyOS qcow2 unattended. It downloads the chosen rolling ISO (latest by default, `--list` to browse) and answers the installer over the serial console inside a throwaway container, using whichever engine (podman or docker) can reach /dev/kvm.
- New VyOS image tunables `CPU_CORES` (vCPUs, default 1) and `HTTPS_FORWARD_PORT`.
- The interactive shell window can be resized from its bottom-right corner. The terminal reflows as you drag, snaps to whole rows so no blank strip is left at the bottom, and tells the pod its new size. Minimizing and restoring keeps the size and position it had.
- File Manager can now take files dropped straight from your computer, onto the sidebar (root or a folder) or onto the empty editor. Archives are extracted, other files are uploaded into the target folder, folders over 1 MiB are skipped and folder drops are rejected with a hint to zip them.
- Empty File Manager namespaces show a real empty state with New file / New folder / Import actions, right-clicking the empty editor opens the same create/import menu, files can be downloaded one at a time from their right-click menu, and the sidebar shows a file count.
- The File Manager export now opens a dialog to pick the archive format (ZIP or gzipped tar), backed by a new `format` query param on `GET /file-ops/{namespace}/export` (`zip` default, or `tar.gz`).

### Changed

- VyOS management secrets (SSH keypair, HTTP API key) are generated per pod at startup.
- Faster VyOS boot. GRUB menu timeout is patched to 0 wherever the release keeps it, the ephemeral qcow2 runs with cache=unsafe, ssh_qemu multiplexes SSH sessions, and the readiness probe starts at 30 s. Observed Ready time went from ~95 s to ~75 s with 2 vCPUs.
- VyOS executors renamed by transport, `vyos_ssh_cli`/`vyos_ssh_apply` (rescue) and `vyos_api`/`vyos_api_apply` (hot path), and the executor package is now organized per platform.
- Removed the `MOVE_POD_IPS_TO_GUEST` and `IFACE_SETTLE_SLEEP` env vars from the VyOS image. Moving IPs to the guest is now always on, and the settle fallback is fixed at 5 s.
- License declarations unified to AGPL-3.0-or-later (README, `CITATION.cff`, `.zenodo.json` and frontend package metadata previously said AGPL-3.0-only), and the LICENSE text now matches the canonical gnu.org copy byte for byte (https URLs).
- All Markdown docs now use single-line paragraphs, so they render correctly when pasted into GitHub releases and PRs. Enforced by the root `.prettierrc` (`proseWrap: never`).
- Traceroute now works from VyOS routers. Guest-VM drivers run the probe inside the guest through a new optional `GuestProbeProvider` driver interface, using the guest routing table, instead of a debug container in a pod netns that has no connectivity. Guest drivers without probe support get a clear error.
- The capture and traceroute panels now share a tokenized dark palette (`--tool-*` design tokens), collapsing the near-duplicate colors that had drifted between them. Component-specific semantic colors (protocol rows, hop kinds) stay local.
- The interactive shell palette moved to `--term-*` design tokens, and xterm's canvas theme now reads them so CSS and terminal colors cannot drift apart.
- The Swagger UI now has a working search box that filters endpoints by path, summary or tag (so "deploy" finds `POST /network/deploy-network`), and drops the "Explore" spec-URL bar, which was not a search. The Bearer token also persists across page refreshes.
- Nodes added through a topology modify now settle into the organic force layout next to the neighbours they connect to without overlapping existing nodes, instead of stacking in a fixed vertical grid. Existing nodes keep their positions, and the resulting layout is saved so a reload shows the same arrangement instead of relaying everything out.
- The File Manager export and delete-all controls are disabled when there are no files, the File Manager warns before you reload or close the tab with unsaved edits.
- Importing an archive into a File Manager namespace that already has files now asks for confirmation first, since it can overwrite same-path files.
- Destructive confirmations (clear topology, delete namespace, delete history, delete file or folder, delete all files) now share one modal with a consistent look: warning icon, a red confirm button, an "action cannot be undone" note, and Esc-to-close.
- Traffic control (tc/qdisc) is applied and read on any pod, using the pod's own `tc` when present and falling back to an ephemeral toolbox container for node images that ship none. Shaping no longer depends on the node image bundling `tc`.
- Traffic control now lives in its own floating panel, a peer of the packet capture and traceroute windows, instead of an inline editor in the node panel. Can be opened by right-clicking a link, from the link info panel, or from a node's Links tab, which now shows the shaping status and an Open button.
- Traffic control is no longer a driver capability. The `TCCapable` interface is gone and the driver capabilities API no longer lists it, since shaping now works the same on every node.

### Fixed

- Long Kubernetes node names no longer widen their card into a horizontal scroll on the Home cluster status. The node name now fits wrapping to at most two lines with the full name on hover.
- Actions on the protected eth0 interface (everything except SNAT) are now rejected for VyOS and XRd too. Drivers with a custom execution planner used to bypass the guard entirely.
- Interface renames inside the VyOS guest no longer race the stock config.boot, whose install-time hw-id entry could hijack eth0 and shift every name at coldplug. hw-id lines are stripped from the image at build time.
- Traceroute hops through the Kubernetes fabric (pod-network gateways, node IPs) are now tagged as `cluster` hops, with their own icon in the trace panel, and drawn as the way out to the internet instead of being misattributed to the topology's external network node when a router exits through its cluster interface.
- The interactive shell no longer clips its last terminal row. Its padding sat on an inner xterm element that the fit addon does not measure, so the rows overflowed the window by a few pixels and cut a row on displays whose cell height crossed the rounding threshold. The terminal also re-fits on zoom and display-scaling changes, not only on window resizes.
- The Swagger spec no longer pins `host` or `schemes`, so "Try it out" follows the page's own origin and protocol and works on any host and on `https` deployments behind a reverse proxy.
- Reading a netem qdisc no longer mistakes the internal seed value for the interface jitter when a delay was set without one.
- Applying a `tbf` qdisc no longer fails after editing the burst. The value was only accepted with a capital `Kb` suffix, so other forms were dropped and `tc` rejected the command for a missing burst.

## [1.2.0] - 2026-07-30

### Added

- Meshnet CNI health awareness. The Home dashboard shows whether the Meshnet dataplane is running, both cluster-wide (a badge next to the node count) and per node (on each node card and in the node detail panel), so a missing or partial install is visible instead of failing silently.
- New `meshnet` field on the cluster status and node detail API responses reporting the dataplane state.
- Mounted files whose source no longer exists in the namespace file manager are flagged in the pod detail panel with a warning and a disabled link, instead of silently linking to a missing file. The mount API carries a matching `missing` field.
- Optional node repulsion on the graph: dropping a node too close to another bounces it to the nearest free spot. Toggle it from the graph controls (off by default. Hold Ctrl to place nodes close), next to a new lock toggle. Both preferences persist across sessions.
- Enable or disable a pod interface from the Links tab of the node panel by right-clicking it, the same action already available on the graph.

### Changed

- Replaced UI emojis with a consistent SVG icon set that inherits text color, and reorganized image assets into `nodes/` and `icons/` subfolders.
- Unified the UI styling behind a set of design tokens (colors, radii, elevation) and refreshed the palette for a cleaner look.
- Topology changes now require a running Meshnet CNI. Deploying, and modifying a topology (add, delete or scale), return `412` when Meshnet is not detected, so pods are never left unwired or stuck. Clearing a topology is always allowed, and `?force=true` overrides the check.
- Polished the UI with a tonal button palette (one soft color per action, applied across the graph toolbar, the namespace and File Manager bars, and the Home dashboard), thinner graph links, interface labels that stay aligned to their cable across node types, a pulsing active-node dot, custom animated zoom/fit controls with a wider zoom range, and a cleaner minimap.
- `GET /network/get-network` now loads much faster on remote clusters. It reads every ConfigMap and Secret in the namespace in a single batch and resolves mounted-file paths from one directory walk, instead of one API request per node and one walk per mount.
- Refreshed the node, link and external info panels with consistent typography, tokenized colors, a slide-in and slide-out animation, and a cleaner driver capability view. The link panel now shows its endpoint path (`pod:iface ↔ pod:iface`) as an attribute.
- Unified the app's top bars and buttons: the graph navbar, Home header and Login now share the brand blue with a subtle gradient, the navbar is slimmer.
- The topology graph auto-fits when the topology structure changes (opening a namespace, import, modify) with a smooth animated transition.

### Fixed

- The Swagger UI version badge now reflects the running build version instead of a fixed `1.0`, so it changes across releases.
- Home dashboard no longer clips the cluster/kubeconfig panels on shorter viewports (left column fits and scrolls its node list internally, like the namespaces column).
- Mounted files stored in a subfolder now show their real path (for example `web-server/index.html`) and open the correct file, instead of a sanitized key (`web-server_index.html`) that pointed nowhere.
- Kubendt's internal interface-count ConfigMap no longer appears in a pod's Mounted Files list.
- The import and modify topology dialogs no longer clip their content on shorter viewports. They now use a fixed-height shell that adapts to the screen, with the JSON editor scrolling internally.

## [1.1.0] - 2026-07-16

### Added

- Traceroute from any L3-capable node toward an IP or hostname, with every hop resolved to a topology node so the path can be followed on the graph. The probe runs in a shared ephemeral debug container, so the source image needs no traceroute of its own.
- Two ways to run a trace. A live WebSocket stream emits each hop as it arrives (starting, resolving, tracing, done), and a REST endpoint returns the whole run as a single JSON document for scripting and automation.
- Selectable probe method (ICMP, UDP or TCP SYN to port 80) and a metrics mode built on mtr. Metrics mode runs a configurable number of cycles and reports per-hop loss, average, best, worst, last, standard deviation (jitter), geometric mean and packets sent.
- Per-hop detail beyond plain traceroute. Each hop carries its resolved node and ingress interface, a kind (resolved L3, external IP or timeout), the ICMP unreachable flag when a router drops the probe, and the pod path it crossed, marking whether a segment is a real link or an overlay tunnel such as GTP-U. Runtime-applied IPs and tunnel endpoints (interfaces like `ogstun` or `uesimtun0`) are recognized, not only addresses declared in the topology.
- A final outcome for the run (delivered, unreachable or unreached), with early stop on black holes and explicit unreachable replies.
- Traceroute control panel in the UI, opened from a node's context menu. It lets you pick the destination by typing or choosing a topology node, select method and mode, and adjust the metrics cycles. A packet animation walks the path hop by hop over the graph, drawing tunnels and external exits differently and marking where the packet is delivered or dropped. Playback controls (play, pause, step, scrub) let you replay the traced path, and the full result can be downloaded as JSON.

### Changed

- Improved the Kubernetes cluster deploy guide, clarifying when Meshnet is installed, how to bind the kind API server to a routable host IP, where metrics-server fits per option, and adding install links for Minikube, kind and kubeadm.

## [1.0.0] - 2026-07-09

Initial public release. KubeNDT deploys and operates virtual network topologies on Kubernetes, defined declaratively and materialized as Kubernetes-native resources over the Meshnet CNI.

### Added

- Declarative topologies deployed as StatefulSets over Meshnet CNI, with in-place add, remove and scaling of nodes and links and external uplinks to the host network.
- Driver and capability system covering hosts, routers (Linux, FRR, VyOS) and switches (Linux bridge, OVS), with L2/L3, DNS, traffic control, NAT and OSPF.
- Persisted driver operation history, replayed automatically on pod restart.
- Interactive network graph with status colors, drag, zoom, minimap, search and saved layouts, per-node info panel, interactive shell and metrics.
- Live packet capture on any pod interface, with BPF filter, pcap export and per-packet dissection.
- Per-namespace file manager with zip import and export, mounted into pods as ConfigMaps or Secrets.
- Kubernetes integration for kubeconfig and context selection, cluster status and per-node detail.
- Admin password login with browser sessions plus `kdt_` API tokens, and an option to disable auth for trusted networks.
- Health, readiness and version endpoints, and Swagger docs at `/swagger`.
- Container images published to GHCR and a Docker Compose deployment.

[Unreleased]: https://github.com/emigcm98/kubendt/compare/v1.24.0...HEAD
[1.24.0]: https://github.com/emigcm98/kubendt/compare/v1.23.0...v1.24.0
[1.23.0]: https://github.com/emigcm98/kubendt/compare/v1.22.0...v1.23.0
[1.22.0]: https://github.com/emigcm98/kubendt/compare/v1.21.0...v1.22.0
[1.21.0]: https://github.com/emigcm98/kubendt/compare/v1.20.0...v1.21.0
[1.20.0]: https://github.com/emigcm98/kubendt/compare/v1.19.0...v1.20.0
[1.19.0]: https://github.com/emigcm98/kubendt/compare/v1.18.0...v1.19.0
[1.18.0]: https://github.com/emigcm98/kubendt/compare/v1.17.0...v1.18.0
[1.17.0]: https://github.com/emigcm98/kubendt/compare/v1.16.0...v1.17.0
[1.16.0]: https://github.com/emigcm98/kubendt/compare/v1.15.0...v1.16.0
[1.15.0]: https://github.com/emigcm98/kubendt/compare/v1.14.0...v1.15.0
[1.14.0]: https://github.com/emigcm98/kubendt/compare/v1.13.0...v1.14.0
[1.13.0]: https://github.com/emigcm98/kubendt/compare/v1.12.0...v1.13.0
[1.12.0]: https://github.com/emigcm98/kubendt/compare/v1.11.0...v1.12.0
[1.11.0]: https://github.com/emigcm98/kubendt/compare/v1.10.0...v1.11.0
[1.10.0]: https://github.com/emigcm98/kubendt/compare/v1.9.0...v1.10.0
[1.9.0]: https://github.com/emigcm98/kubendt/compare/v1.8.0...v1.9.0
[1.8.0]: https://github.com/emigcm98/kubendt/compare/v1.7.0...v1.8.0
[1.7.0]: https://github.com/emigcm98/kubendt/compare/v1.6.0...v1.7.0
[1.6.0]: https://github.com/emigcm98/kubendt/compare/v1.5.0...v1.6.0
[1.5.0]: https://github.com/emigcm98/kubendt/compare/v1.4.0...v1.5.0
[1.4.0]: https://github.com/emigcm98/kubendt/compare/v1.3.0...v1.4.0
[1.3.0]: https://github.com/emigcm98/kubendt/compare/v1.2.0...v1.3.0
[1.2.0]: https://github.com/emigcm98/kubendt/compare/v1.1.0...v1.2.0
[1.1.0]: https://github.com/emigcm98/kubendt/compare/v1.0.0...v1.1.0
[1.0.0]: https://github.com/emigcm98/kubendt/releases/tag/v1.0.0
