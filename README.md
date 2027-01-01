# KubeNDT

<p align="center">
   <img src="doc/images/kubendt-logo-full.svg" alt="KubeNDT full logo" width="360" />
</p>

<p align="center">
   <a href="https://doi.org/10.5281/zenodo.21276320"><img src="https://zenodo.org/badge/DOI/10.5281/zenodo.21276320.svg" alt="DOI" /></a>
</p>

> Last reviewed: 1 Jan 2027

**KubeNDT** is a platform for deploying and operating virtual network topologies on Kubernetes.

You define your topology as a JSON file (nodes, links, images, replicas) and KubeNDT deploys it into your cluster and shows it as a live graph in the dashboard. From there you can apply a network configuration (IP addresses, routes, NAT, OSPF, bridging…) across all nodes at once, open a shell into any of them, add or remove nodes on the fly, and monitor interface states in real time. Any container image that stays running works as a node (see Requirements).

Network configuration is abstracted through a **driver and capability system**: regardless of what image a node runs, the same declarative actions apply. The driver takes care of translating them into the right commands for that node type.

![KubeNDT topology overview](doc/images/kubendt-overview.png)

## License

Copyright (C) 2026 Emilio García de la Calera Molina

**KubeNDT** is licensed under the GNU Affero General Public License v3.0 or later (AGPL-3.0-or-later).

You may use, modify, and distribute this software under the terms of the AGPL-3.0-or-later license.

Commercial licensing may be available in the future.

For inquiries, contact: er.garciadelacalera@gmail.com

See the LICENSE file for full details.

### Third-party assets

KubeNDT bundles a small set of third-party SVG icons in its frontend. See [ATTRIBUTION.md](./ATTRIBUTION.md) for the full list of authors, collections and licenses (CC BY 4.0).

## Key Features

### Core Capabilities

- **Real-time topology visualization** using React Flow with drag-and-drop node positioning
- **Topology editor** - switch a namespace to Edit to draw a lab from nothing or change the one that runs: nodes, links, their settings and notes, with what the backend would refuse said as it is drawn. A running lab gets all the changes at once, after a summary of what they do to each pod, and the configuration applied on a node is taken away there too
- **Multi-instance nodes** via StatefulSets with configurable replicas (e.g., 3 routers running simultaneously)
- **Virtual networking overlays** powered by Meshnet CNI for custom L2/L3 connectivity
- **Meshnet health awareness** - the dashboard shows whether the Meshnet dataplane is running (per cluster and per node) and which Meshnet it is, the stock one or KubeNDT Meshnet (our fork, [emigcm98/meshnet-cni](https://github.com/emigcm98/meshnet-cni)) with its version, and blocks a deploy when it is missing so topologies don't come up with unwired links
- **Link realization** - the link panel shows whether Meshnet wired a link as a veth pair (both ends on one worker) or a VXLAN tunnel (across workers) and which worker each end runs on, also available through `GET /network/links/{namespace}` for scripts
- **Several addresses per link end** - `localIp` and `peerIp` take one address or an array (dual stack, a second IPv4): the first is wired with the link, the rest are set by the platform after wiring and on every recreation, and the panels list every address of an interface
- **Link MTU** - every link gets the same MTU once it is wired, 1450 by default and `KUBENDT_LINK_MTU` to change it. A link can declare its own `mtu` in the topology or through the `links` section of a configure request
- **Modular driver architecture** supporting different node types (hosts, routers, switches) with extensible capabilities
- **Interactive terminal shell** with WebSocket for real-time pod access
- **Dynamic network modification** - add, change and delete nodes and links without redeploying the entire topology, drawn in Edit or sent as a modify JSON
- **Configuration management** - mount configuration files, environment variables, and dynamic daemon setup
- **Persistent topology state** - save/export topologies as JSON for reproducible deployments, the export carrying the graph's layout (positions and annotations) so a deploy of it brings the picture back and leaving link uids out unless asked, and the graph itself exported as a PNG, SVG or PDF picture

### Advanced Networking Features

- **Layer 2 operations**: Interface management and MAC addresses, bridge creation, VLAN access and trunk ports, VLAN subinterfaces and SVIs, spanning tree (STP on a Linux bridge, STP or RSTP on Open vSwitch)
- **Layer 3 operations**: IP address assignment, loopbacks, static routing, default gateway configuration, static ARP and NDP entries, DNS resolver, IPv4 and IPv6 alike (a link carries one family on both ends), IPv6 router advertisements from FRR and VyOS routers, for hosts that find their gateway and make their address by themselves, and VRRP between those routers, for a gateway address that outlives the router holding it
- **Routing protocols**: OSPFv2 and RIP (RIPv2 and RIPng) by network statement or interface by interface, OSPFv3, BGP and IS-IS as driver actions on FRR and VyOS routers, with BFD to notice a neighbour that stopped answering, the rest of FRRouting reachable through its console
- **Multicast**: PIM in sparse mode with a rendezvous point, and IGMP, on FRR, VyOS and OpenWrt routers, over whatever routes the unicast protocols brought, and hosts that join a group with a receiver that counts what each stream brings
- **Traffic control (QoS)**: Rate limiting, traffic shaping, netem (network emulation)
- **OpenWrt routers**: OpenWrt in a container as a router node, with its own init and web interface, its interfaces, their addresses, its bridges and its VLAN subinterfaces kept in its own configuration (UCI), its firewall rules, source NAT and port forwards kept in its own firewall (nftables), its DHCP and DNS servers its own dnsmasq, WireGuard tunnels as interfaces of that configuration, and FRR from its packages behind the same routing actions as an FRR router. A VLAN on it is a subinterface: its bridges take no VLAN filtering or spanning tree
- **freeRtr routers**: freeRtr in a container as a router node, a router process that forwards for itself and keeps its own configuration, told through its own API. Its link ends carry the router's own interface names (`ethernetN`), and its addresses, static routes, loopbacks, VLAN subinterfaces, OSPF, OSPFv3, IS-IS, RIP, BFD, VRRP, MPLS labels, LDP and segment routing as actions, its CLI as a shell, and any other line of its configuration as a `custom` action with `"executor": "freertr_config"`
- **Cisco XRd routers**: Cisco's XRd control plane, IOS XR in a container, as a router node on an image each site builds on the one it has from Cisco. Its link ends carry the router's own interface names (`Gi0-0-0-N`), and its addresses, static routes, static neighbours, resolver, loopbacks, IS-IS, BGP, LDP, segment routing, label entries and paths from a PCE are actions committed to its configuration over gNMI, each commit whole or not at all. Its console and its CLI are shells of the node, and the pod's network is its management interface, with SSH and gNMI on it
- **OpenFlow and SDN**: an Open vSwitch under a controller (`set_controller`, fail mode, datapath id, static flows) and a Faucet controller as a node, its configuration applied from the file manager and reloaded live
- **P4 switches**: BMv2's `simple_switch` as a switch node, the compiled program loaded from the file manager and swapped live, its table entries, defaults and multicast groups as actions kept in the history and replayed after a restart
- **Live reads per node**: routing table, ARP and NDP, NAT rules, MAC tables, VLAN ports, spanning tree, OpenFlow flows, OSPF, OSPFv3, RIP, BGP, IS-IS and BFD state, PIM neighbours, group members and multicast routes, the groups a host joined, what a router advertises, its VRRP groups, its DHCP leases, its WireGuard peers, its GRE and VXLAN tunnels, the lease a host's client holds, a controller's datapaths and learned hosts, and a P4 switch's ports, tables, entries, multicast groups, counters and registers, through one endpoint for every driver
- **NAT/Port forwarding**: Source NAT (SNAT) and Destination NAT (DNAT) for both families, and NAT64 for IPv6-only hosts reaching IPv4
- **Ports opened to the browser**: a port of a node opened on the cluster's workers, on a port the cluster picks, from the node's panel, the API or the topology, so a router's web interface or a server behind it opens in a browser
- **DHCP and DNS**: servers on VyOS and OpenWrt routers, pools with their range, the gateway and resolvers their hosts are told and the addresses kept for known MACs, and a DNS server for the LAN that answers the names it is given and those of the leases; and a DHCP client on hosts, whose interface takes its address, gateway and resolver from a server
- **WireGuard**: tunnels that end on an OpenWrt router, an interface with its key and its peers, with what is behind each routed through it and the peers' handshakes and traffic as a read; a host joins as a client with its own tools
- **GRE tunnels**: an interface between two routers across the networks in between, on FRR, Linux and VyOS routers, which static routes and routing protocols use like any other, with both ends on the same MTU
- **VXLAN tunnels**: a LAN stretched between two routers across the networks in between, on FRR, Linux and VyOS routers, the tunnel a port of a bridge at each end
- **MPLS**: labels handed out by LDP on FRR, VyOS, freeRtr and XRd routers, over the routes an interior protocol brought, taken from each router's index with segment routing over IS-IS on the same routers, or written by hand on FRR, freeRtr and XRd routers, with the label table, the LDP sessions, the labels learned and the segment routing nodes as reads. An XRd router computes paths for the others, a PCE: XRd and FRR edges ask it for the way to another edge, by the metric IS-IS routes by or by a second one each link carries, and a colour in a BGP import policy sends what a neighbour tells into the path of that colour
- **Network diagnostics**: Real-time interface status, IP address tracking, traffic analysis
- **Live packet capture**: Wireshark-like per-interface capture streamed to the dashboard, with `.pcap` export, stopping by itself at a size cap so a capture left running cannot fill a worker
- **Packet-path visualization**: run a traceroute from any node and watch the packet hop across the graph, with tunnel and drop/delivery detection and optional per-hop latency stats. Also available as a REST endpoint
- **Throughput tests**: iperf3 between two nodes from the dashboard or the API, TCP or UDP, with the server started by the platform on the destination node and one bar per second while it runs

### Enterprise Features

- **Multi-namespace support** - a lab per namespace, each with its own files, history, layout and access
- **Authentication** - password login, optional sign-in with an OpenID Connect provider, browser sessions and revocable API tokens
- **Users and workspaces** - accounts with a role, namespaces owned and shared by level (viewer, operator, editor), quotas per account, and options of each namespace (configuring through KubeNDT turned off, the external network)
- **Private registries** - images that need a credential, given to some accounts or namespaces, with nothing to set on the workers
- **State browser** - every Kubernetes object KubeNDT keeps in the cluster, told for what it is, per namespace or cluster-wide, with the orphans marked
- **Horizontal scaling** - support for large clusters with many pods
- **RESTful API** - Swagger-documented API for programmatic topology management
- **File management** - upload, organize, and mount configuration files into pods

---

## Quick Start

### Requirements

- **Kubernetes 1.25+** (the toolbox is an ephemeral container, GA since 1.25; everything else the backend asks of the API, StatefulSets, CRDs, Leases for the operation lock, pod affinity and sysctls, is older, see [doc/DEPLOYMENT.md](doc/DEPLOYMENT.md)). **1.30 or newer is recommended**: pod execs go over WebSocket there, as kubectl does, and an older API server falls back to SPDY, about a third slower per exec. The kubelet of every worker must allow the `net.ipv4.ip_forward` and `net.ipv6.conf.all.forwarding` sysctls, which router and switch pods set. You can follow the [Kubernetes Installation Guide](doc/How-to-deploy-a-K8s-cluster.md) for more information.
- **Meshnet CNI** in the cluster: [KubeNDT Meshnet](https://github.com/emigcm98/meshnet-cni) 1.x, recommended and one command from the [cluster guide](doc/How-to-deploy-a-K8s-cluster.md) (1.1 or newer for link kinds), or the stock `networkop/meshnet-cni`, which every KubeNDT 1.x keeps working with, with less (a link between running pods is wired by recreating one of them).
- To run KubeNDT outside the cluster, a kubeconfig with a context on it, and Docker with Docker Compose
- Optional: QEMU support for VM-based node types (requires `/dev/kvm`)

**Node images.** Any container image can be a node: with no `commands` it runs its entrypoint with a tty, so a plain alpine or ubuntu stays up as it is, and `commands` replaces the entrypoint and has to keep running. What the platform needs in the node's network namespace (`ip`, `tc`, `iptables`, capture) comes from the pod's toolbox when the image lacks it, `ghcr.io/emigcm98/kubendt-toolbox` unless `KUBENDT_TOOLBOX_IMAGE` says otherwise. A node whose startup installs or starts what the lab uses can declare a `readiness` command. The detail is in [doc/DRIVERS.md](doc/DRIVERS.md).

**For local development, also install:**

- Go 1.26+ with CGO enabled (requires `gcc` and `libsqlite3-dev`)
- Node.js 24 LTS

For troubleshooting steps, see [doc/TROUBLESHOOTING.md](doc/TROUBLESHOOTING.md).

### In the cluster or outside it

KubeNDT runs inside the cluster it manages or outside it, and that decides what it serves:

- **In the cluster**, installed with `kubectl apply -k`, the backend uses its own ServiceAccount and serves that cluster only. This is the install a group shares.
- **Outside it**, with Docker Compose or from source, the backend uses your kubeconfig and starts on its current context. The owner may switch to the kubeconfig's other contexts from the cluster page. It suits one person's lab, such as kind or minikube on a laptop.

Accounts, labs and settings live in the cluster either way, so a context on another cluster is another KubeNDT with its own admin. The comparison is in [doc/DEPLOYMENT.md](doc/DEPLOYMENT.md#in-the-cluster-or-outside-it).

### Run in the cluster

```bash
kubectl create namespace kubendt-system --save-config
kubectl -n kubendt-system create secret generic kubendt-backend-env --from-literal=KUBENDT_ADMIN_PASSWORD='change-me'
kubectl apply -k "https://github.com/emigcm98/kubendt/deploy/k8s?ref=v1.23.0"
kubectl -n kubendt-system port-forward svc/kubendt-frontend 8080:80
```

Then open http://localhost:8080. A NodePort, an Ingress and the backend's settings are in [doc/DEPLOYMENT.md](doc/DEPLOYMENT.md#deployment-in-the-cluster).

### Run with Docker Compose

This runs KubeNDT outside the cluster, as two containers of the published images: the `backend` (Go API) and the `frontend` (the React dashboard served by nginx, which also reverse-proxies `/api` to the backend). Make sure your kubeconfig is at `~/.kube/config`; it is mounted read-only into the backend. Grab the compose file and run:

```bash
curl -O https://raw.githubusercontent.com/emigcm98/kubendt/main/deploy/compose/compose.yaml
docker compose up -d
```

Then open http://localhost in your browser. Pin a release with `KUBENDT_TAG=1.23.0` (defaults to `latest`); image tags are plain semver without the leading `v`. The backend's container has to reach your cluster's API server at the address the kubeconfig names, which the [cluster guide](doc/How-to-deploy-a-K8s-cluster.md) sets up for kind, minikube and k3s.

**Authentication:** the dashboard and API require login. The compose file ships a default password **`admin123`**, which the owner gets at the first start on a cluster. Change `KUBENDT_ADMIN_PASSWORD` before that for any real use, or the password on the profile page after. If you unset it entirely, a random password is generated and printed once in the backend logs. For programmatic access, create an API token in the dashboard and send it as `Authorization: Bearer <token>`. That password is the `admin` account's, which creates the others: see [doc/USERS.md](doc/USERS.md) for accounts, sharing and quotas, and [doc/DEPLOYMENT.md](doc/DEPLOYMENT.md#authentication) for all auth variables.

**Common settings** (in the compose file's `environment:` block, only `KUBENDT_TAG` is read from your shell):

- `KUBENDT_ADMIN_PASSWORD`: the admin's password at the first start on a cluster (default `admin123`).
- `KUBENDT_TAG`: published image tag to run, e.g. `1.0.0` (default `latest`).
- `KUBENDT_AUTH_DISABLED=true`: run without authentication (trusted networks only).
- `KUBENDT_COOKIE_SECURE=true`: set when serving over HTTPS.
- Host port: change the `"80:8080"` mapping if port 80 is already in use.

Full reference in [doc/DEPLOYMENT.md](doc/DEPLOYMENT.md#environment-variables-reference).

### Local Development (without Docker)

For contributing or hacking on KubeNDT, run the two processes directly in two terminals. Clone the repo first:

```bash
git clone https://github.com/emigcm98/kubendt.git
cd kubendt
```

**Backend:**

```bash
cd backend
go run .
```

Runs on http://localhost:8080.

**Frontend** (new terminal):

```bash
cd frontend
npm ci
npm start
```

Runs on http://localhost:3000.

See [CONTRIBUTING.md](CONTRIBUTING.md) for the full list of required tools and versions.

---

## Technical Documentation

The full technical details were moved out of this top-level README to keep first-time onboarding concise.

- Architecture and execution model: [doc/ARCHITECTURE.md](doc/ARCHITECTURE.md)
- Writing a driver: [doc/DRIVERS.md](doc/DRIVERS.md)
- Deployment modes and environment variables: [doc/DEPLOYMENT.md](doc/DEPLOYMENT.md)
- Troubleshooting: [doc/TROUBLESHOOTING.md](doc/TROUBLESHOOTING.md)
- Capture, trace and throughput tests: [doc/TOOLS.md](doc/TOOLS.md)
- Operation timelines (per-pod lifecycle stamps in API responses): [doc/TIMING.md](doc/TIMING.md)
- Failure model (what survives, what is lost, what stays manual): [doc/FAILURE_MODEL.md](doc/FAILURE_MODEL.md)
- Users and workspaces (roles, levels, quotas, the trust model): [doc/USERS.md](doc/USERS.md)

## Use Cases & Examples

KubeNDT ships **14 reference deployments** in `deploy/examples/`, numbered in the order worth trying them. Each one has a README with the steps and the checks, and the regression in [experiments/](experiments/) runs them all end to end, with a restart in each to exercise the replay.

| Example | Guide | What it exercises | Needs beyond the cluster | Complexity |
| --- | --- | --- | --- | --- |
| [1-test-small](deploy/examples/1-test-small/) | [1-README](deploy/examples/1-test-small/README.md) | The basic workflow on five nodes: import and deploy, driver configuration of hosts, an OVS switch and an FRR router, the shell, mounted files and environment variables | Nothing | ⭐ |
| [2-test-frr-ospf-rip](deploy/examples/2-test-frr-ospf-rip/) | [2-README](deploy/examples/2-test-frr-ospf-rip/README.md) | Three replicas of one FRR router node, each with a role from its configuration: OSPF on one side, RIP on the other, the border router redistributing both ways, in three configuration files that show each step, and a multicast stream across both with PIM | Nothing | ⭐⭐ |
| [3-test-modify-ospf](deploy/examples/3-test-modify-ospf/) | [3-README](deploy/examples/3-test-modify-ospf/README.md) | The whole lifecycle on a routed lab with an FRR router and a VyOS VM in OSPF: scale, add and delete nodes and links, a second gateway shared over VRRP, restart with replay, another image and a slower link in place, and several changes drawn in Edit and applied together. The modification case of the paper | The VyOS image on the workers, KVM | ⭐⭐⭐⭐ |
| [4-test-medium-allfeatures](deploy/examples/4-test-medium-allfeatures/) | [4-README](deploy/examples/4-test-medium-allfeatures/README.md) | The common features together on 13 nodes: OSPF on three FRR routers, NAT, bridges, BIND9 DNS, mounted files, iperf3, traffic shaping, and a firewall at the edge with its DMZ and another before the services | An external uplink for the checks from outside, internet from the pods for one step | ⭐⭐⭐ |
| [5-test-full-open5gs](deploy/examples/5-test-full-open5gs/) | [5-README](deploy/examples/5-test-full-open5gs/README.md) | A full Open5GS 5G core with a UERANSIM gNB and three UEs on a wireless segment: each UE registers, gets a PDU session and reaches the internet through the routed core | `/dev/net/tun` on the worker, an external uplink for the gNB, KubeNDT Meshnet with link kinds | ⭐⭐⭐ |
| [6-test-vyos](deploy/examples/6-test-vyos/) | [6-README](deploy/examples/6-test-vyos/README.md) | VyOS VM routers in OSPF with an external uplink, SNAT and a DNAT port forward, a mounted web page, IPv6 on two links, a firewall on the edge, loopbacks, a backup route behind OSPF, a DHCP pool and a DNS server on a router, and a LAN on both routers over a VXLAN tunnel | The VyOS image, KVM, an external uplink | ⭐⭐⭐⭐ |
| [7-test-dual-stack](deploy/examples/7-test-dual-stack/) | [7-README](deploy/examples/7-test-dual-stack/README.md) | Dual stack: FRR with OSPFv2 for IPv4 and OSPFv3 for IPv6 with a stub area, a freeRtr router in both, an IPv6-only host next to dual stack ones, router advertisements, and the trace and throughput tools over IPv6 | Nothing | ⭐⭐ |
| [8-test-two-orgs-rip-ospf](deploy/examples/8-test-two-orgs-rip-ospf/) | [8-README](deploy/examples/8-test-two-orgs-rip-ospf/README.md) | Two organizations on 27 pods: A on RIPv2 over a six router mesh, B on OSPFv2 in four areas with DR and BDR, stub and totally stubby areas, summarization and MD5, and a border router redistributing between them with metrics and a summary, and BFD on the backbone | KubeNDT Meshnet with link kinds | ⭐⭐⭐ |
| [9-test-four-orgs-bgp](deploy/examples/9-test-four-orgs-bgp/) | [9-README](deploy/examples/9-test-four-orgs-bgp/README.md) | Four organizations on 32 pods joined in an eBGP ring: RIPv2, OSPFv2 in one area, IS-IS over IPv4, and an IPv6-only one on IS-IS that reaches the others through NAT64 at its border, with loopbacks in the OSPF one, a BGP policy, aggregates and prefix filters on the ring, a default route from every border and a GRE tunnel between two of them | KubeNDT Meshnet with link kinds | ⭐⭐⭐⭐ |
| [10-test-layer2-sdn](deploy/examples/10-test-layer2-sdn/) | [10-README](deploy/examples/10-test-layer2-sdn/README.md) | One site at layer 2: VLANs across OVS and Linux switches in a triangle, classic spanning tree with a chosen root, a router on a stick and an SVI, then the OVS pair handed to a Faucet controller with its VLANs from a YAML and an ACL applied live | Nothing | ⭐⭐⭐ |
| [11-test-p4](deploy/examples/11-test-p4/) | [11-README](deploy/examples/11-test-p4/README.md) | Three P4 switches (BMv2) in a triangle running the tutorials' `basic.p4` with the entries from files, a path changed by one entry, then one switch swapped live to an ECMP program that spreads flows over its two uplinks, multicast groups forming a tree over the triangle, and a program that resolves the hosts by ARP itself | Nothing | ⭐⭐⭐ |
| [12-test-openwrt-home-office](deploy/examples/12-test-openwrt-home-office/) | [12-README](deploy/examples/12-test-openwrt-home-office/README.md) | Working from home: two homes behind OpenWrt routers whose PCs join the office's WireGuard VPN, an office router with three VLANs, a public web in a DMZ and an internal one, DHCP and DNS on every site, and a firewall that lets the user into the staff network and the administrator into management too | Internet access from the pods, the `wireguard` kernel module | ⭐⭐⭐ |
| [13-test-mpls-core](deploy/examples/13-test-mpls-core/) | [13-README](deploy/examples/13-test-mpls-core/README.md) | A provider's core that knows no customer network: two sites told over BGP between the edges cross four FRR routers and a freeRtr by label, first with a path written by hand, then with LDP, then with segment routing over IS-IS, and last through a router of choice with a route of two labels | The `mpls_router` and `mpls_iptunnel` kernel modules | ⭐⭐⭐ |
| [14-test-two-domains-pce](deploy/examples/14-test-two-domains-pce/) | [14-README](deploy/examples/14-test-two-domains-pce/README.md) | Two providers on eBGP, each with its own IS-IS, segment routing and PCE: a host of one reaches a host of the other first the shortest way, then by the path each PCE computes round the links made expensive, with a colour on BGP sending the traffic into it. Four Cisco XRd routers and eight FRR through the same actions | The XRd node image built at the site, the `mpls_router` and `mpls_iptunnel` kernel modules, `fs.inotify.max_user_instances` raised on the workers | ⭐⭐⭐⭐ |

The VyOS image is built once with `build-vyos-qcow2.sh` and imported on the workers, see [deploy/custom_images/vyos/](deploy/custom_images/vyos/); the EXOS switch image the same way with `build-exos-qcow2.sh`, see [deploy/custom_images/exos/](deploy/custom_images/exos/). A Cisco XRd router runs on an image each site builds on the one it has from Cisco, see [deploy/custom_images/xrd/](deploy/custom_images/xrd/). The external uplink is a second interface of a pod on the host network the workers hang from. The examples label it "External Network" and their READMEs say which steps need it.

**Each example includes:**

- `topology-network-*.json`: Node and link definitions
- `network_conf.json`, or one `network_conf_*.json` per step: Configuration operations (IP assignment, NAT, routing, etc.)
- `README.md`: Step-by-step instructions and validation tests
- `files/` or a zip archive: content the nodes mount, in the examples that need it

**Getting started with an example:**

1. Read the example's `README.md` and follow the steps.
2. Create a namespace in the KubeNDT dashboard
3. Import the topology JSON file, or paste it in Edit to look at it before it is deployed
4. Apply the network configuration JSON
5. Open shells and test connectivity

---

Example images are pinned to version tags (FRR from `quay.io/frrouting/frr`, where the project publishes it; Open vSwitch from `ghcr.io/emigcm98/kubendt-ovs`, built in [deploy/custom_images/](deploy/custom_images/) and tagged by the Open vSwitch version, since upstream publishes no maintained image; OpenWrt from `ghcr.io/emigcm98/kubendt-openwrt`, built there too and tagged by OpenWrt's version; freeRtr from `ghcr.io/emigcm98/kubendt-freertr`, built there from a tag of its source and tagged by freeRtr's version). `networkstatic/iperf3` and `docker_open5gs` have no version tags and keep their moving tag. A driver declares the images it was tried with, the node panel lists them, and a deploy warns, never refuses, on any other.

The measurement scripts behind the published evaluation, and the regression that runs the examples end to end, live in [experiments/](experiments/). They need a cluster and are not run in CI.

## Known Limitations

KubeNDT is actively developed. The following limitations are known:

### Heal pass & Pod Rescheduling

- **Issue**: If a pod is **rescheduled to a different node** after a deployment failure and both the old and new pod instances remain running, the heal pass may struggle to clean up both instances. It can lead to orphaned pods or stuck topologies.
- **Workaround**: Manually delete the orphaned pod or clear the namespace and redeploy.

### Virtual Machine Drivers

- **Status**: Two QEMU guests have drivers, **VyOS** as a router (L2, L3, bridges, NAT and the routing protocols) and **Extreme EXOS** as a simple lab switch (L2, bridging, VLANs and spanning tree), its link ends named after its twelve ports (`port1` to `port12`). Other virtual platforms (Cisco CSR1000v, Juniper vMX, etc.) are not supported.
- **Path Forward**: If you want to try a QEMU-based image, follow the [VyOS QEMU image guide](deploy/custom_images/vyos/README-vyos.md) to create images and drivers for other platforms; the [EXOS guide](deploy/custom_images/exos/README-exos.md) is the shorter second example.

### Stateful Pod Configuration

- **Current behavior**: Operations applied through KubeNDT configuration API (`network/configure`) are persisted per pod and replayed when KubeNDT recreates the pod (the Restart action, a modify that changes the node or restarts a peer, the heal pass). Since Meshnet also recreates the interfaces of the pod's neighbours, the neighbours' persisted operations that touch those interfaces (bridge membership, addresses, qdiscs) are re-applied as well. Manual changes done directly inside pods (ad-hoc shell commands not sent through the API) are not tracked. This is deliberate, only changes made via drivers are replayed. An action sent with `options.persist_history: false` runs once and is not replayed, which is how the dashboard toggles an interface up and down; and the history keeps the last word on each piece of state, so a set, its undo and the same set again all run instead of the third being skipped as a duplicate.
- **Recreated behind KubeNDT's back**: a pod Kubernetes makes anew on its own, after a `kubectl delete pod` or an eviction, gets its history replayed too, a few seconds after it is Ready. The backend reads the lab pods every five seconds for it, `KUBENDT_RECOVERY=off` turns that off, and [doc/FAILURE_MODEL.md](doc/FAILURE_MODEL.md) says what it does when a replay fails.
- **History lifetime**: the history is dropped when KubeNDT deletes the namespace, clears the topology or deletes a node. If a namespace disappears behind KubeNDT's back and a new one takes its name, anything recorded before the new namespace was created is dropped on the next deploy, and configure only treats an action as already applied when it was applied to the pod that exists now.
- **Workaround**: Apply changes through KubeNDT API, mounted config files, or startup scripts when persistence is required.

### Pod shutdown

Nodes get a 2 s termination grace period instead of the Kubernetes default of 30 s. Emulated nodes are stateless (their configuration is replayed after a restart) and a shell or a `sleep infinity` as the main process ignores SIGTERM, so the longer wait only delayed restarts, deletions and scale-downs. If a node runs something that needs an orderly shutdown, set `terminationGracePeriodSeconds` on that node in the topology JSON.

### Pod placement

Nodes accept `nodeSelector` (labels a worker must carry, e.g. `{"kubendt/kvm": "true"}` for QEMU nodes) and `nodeName` (one worker, by name) in the topology JSON. Both are checked against the cluster before deploying, so a typo or an unlabelled cluster fails fast with a `400` instead of pods sitting Pending. Placement lives in the StatefulSet template and applies to every replica of the node: with `nodeSelector` the scheduler still spreads replicas over the matching workers, with `nodeName` all of them land on that one worker. To pin instances to different workers, declare them as separate nodes. Where the two ends of a link land decides how Meshnet realizes it, veth on the same worker or VXLAN across workers, so pinning also makes that choice part of the specification. Kubernetes does not know which workers have `/dev/kvm`, so the label has to be put there, by hand or by a labeler of your choice.

A topology can also say how the whole lab spreads with a top-level `placement`: `pack` prefers one worker for every pod of the namespace, so a lab that fits lands together with every link a veth at the full MTU and no VXLAN in the path, and `spread` prefers a different worker per pod. Both are preferences, a lab that does not fit on one worker still deploys, and a node's own `nodeName` or `nodeSelector` wins over them. `KUBENDT_PLACEMENT` on the backend is the default when the file says nothing. The placement is kept on the namespace, so nodes added later by a modify follow it and the export carries it.

### Exposed ports

A node's `expose` lists ports of its pods to open on the workers, `[{"port": 80}, {"port": 53, "protocol": "udp"}]`. Each replica gets, per port, a NodePort Service of the lab's namespace on a port the cluster picks, and any worker's address reaches it. The node's panel lists them in its **State** tab, under **Exposed ports**, with the worker's address as a link, and opens and closes ports while the lab runs; `POST /pods/expose/{namespace}/{pod}` and its `DELETE` do the same.

An open port has no login in front of it. `KUBENDT_EXPOSE_PORTS` says who may open one: `admin` (the default), `editor` for whoever may edit the namespace, or `off`. A deploy that declares ports is refused to an account that may not open them, and `KUBENDT_QUOTA_EXPOSED_PORTS` caps the open ports of a namespace (default `8`).

The port lands on the pod's own interface, `eth0`. A service of the node itself answers as it is. For a server behind a router, add a port forward on the router's `eth0` (`enable_dnat`) and expose the router's port. A node that filters its `eth0`, as OpenWrt does, needs a firewall rule that lets the port in. A node whose default route points into the lab answers through the route to the cluster's network its pod keeps, which flannel leaves in every pod.

Examples 5 and 12 declare a port in their topology, and example 4 opens one from the panel.

### Mounted files (namespace file manager)

Files mount as read-only ConfigMaps (or Secrets, when flagged as sensitive). Pods need a restart to see edits because of how Kubernetes handles `SubPath` mounts. Size cap is 1 MiB, UTF-8 text only. See [doc/FILE_MANAGER.md](doc/FILE_MANAGER.md) for the full model, the `sensitive` flag behaviour, the API surface and what to know before storing sensitive data.

---

## Security

For the security model, deployment hardening and how to report a vulnerability, see [SECURITY.md](SECURITY.md).

## How to Contribute

Please read [CONTRIBUTING.md](CONTRIBUTING.md) and [CLA.md](CLA.md) before opening a pull request.

### Swagger / API Documentation

> **Authentication required.** Every API call (except `/healthz`, `/readyz`, `/version` and `/auth/*`) needs either a browser session or an **API token**. For scripts/CI, create a token (in the dashboard or via `POST /auth/tokens` using the admin password) and send it as `Authorization: Bearer <token>`. Tokens can be given an expiry. See [doc/DEPLOYMENT.md](doc/DEPLOYMENT.md#authentication).

The API is documented with Swagger. Regenerate it after modifying endpoints:

```bash
cd backend
# Option 1: Without swag globally installed
go run github.com/swaggo/swag/cmd/swag@v1.16.6 init -g main.go

# Option 2: With swag globally installed
swag init -g main.go
```

Generated files: `backend/docs/docs.go`, `backend/docs/swagger.json` and `backend/docs/swagger.yaml`

View live at: http://localhost:8080/swagger/index.html

### Adding a Custom Driver

1. Implement the driver interface in a folder of its own, `backend/drivers/drivers/yourdriver/`
2. Register it in `backend/drivers/register_all.go`
3. Use it in topologies via the `driver` field in NodeSpec
4. Compose the driver from base capabilities or implement from scratch

### Adding a Custom Capability

1. Define the interface and declare its actions in `backend/capabilities/<family>_your_capability.go`, with the family it is listed under (`actions.FamilyRouting`, `actions.FamilySwitching`, ...): one `actions.Action` per action with its type, label, params and the method it calls
2. Create a base implementation for reuse across drivers
3. Add a sample of each action to `backend/helpers/action_samples.json` and regenerate the expected plans with `go test ./helpers -run TestActionPlans -update`
4. Use it in network configuration via POST `/network/configure`. Dispatch, validation and `GET /drivers` follow from the declaration

### QEMU Image Documentation

For complete QEMU/VyOS image creation and integration steps, go directly to: **[deploy/custom_images/vyos/README-vyos.md](deploy/custom_images/vyos/README-vyos.md)**
