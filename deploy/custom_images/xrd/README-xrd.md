# Cisco XRd router node

Cisco's XRd control plane, IOS XR in a container, as a KubeNDT router node: a vendor router with IOS XR's own configuration next to the open ones. XRd forwards for itself and reads nothing from the pod, so the image this folder builds adds what a pod needs and nothing else: an entrypoint that hands the pod's interfaces to the router and gives it a login, a gNMI client the platform configures it through, a way into its CLI and a readiness check.

> Last reviewed: 28 Dec 2026

## What the image is

- **Cisco's own image with six files on top**: `kubendt-entrypoint`, `kubendt-ready`, `kubendt-apply`, `kubendt-cli`, `kubendt-rewire-tc` and `gnmic`, OpenConfig's gNMI client (Apache 2.0), as its project releases it. Nothing of Cisco's is changed or removed.
- **Cisco's image is not included, and this one is not published.** XRd is Cisco's software under Cisco's terms. This repository holds the Dockerfile and its scripts alone, no registry of KubeNDT's carries either image and none will. Each site gets XRd from Cisco under its own agreement, builds the node image on it and keeps it where only that site reaches it: its workers or a private registry.
- **The licence is yours to settle with Cisco.** KubeNDT configures none, the router runs as it comes.
- **The driver was written against XRd control plane 24.4.2**, and the image's tag says so: `xrd-router:24.4.2-4` is that XRd release and the fourth revision of what this folder adds. The driver knows exactly that image, and a change to the entrypoint raises the revision in the Dockerfile and in the driver together.
- **What a router needs**: about 2 GiB of memory, up to three and a half cores while it boots and a fraction of one after, a privileged pod (every KubeNDT router is one) and a terminal, which KubeNDT gives a node that has no `commands` of its own. It is ready about half a minute after its pod starts.
- **What it does not have**: IP tunnels (GRE, IP in IP, VXLAN and IPsec are in none of this image's packages), static IPv6 neighbours, any interface type but GigabitEthernet for a pod's link, BFD, which takes the lines and whose sessions never come up, and a label on a static route.

## What the workers need

Cisco lists what an XRd host needs in its [`host-check`](https://github.com/ios-xr/xrd-tools) script, which runs on a worker as on any host (`host-check -p xrd-control-plane`). A default Ubuntu worker fails one of its checks, the inotify instances a user may hold: 128, where each router wants 4000. It also warns of the socket buffer sizes Cisco asks of a production host and names them.

```bash
echo 'fs.inotify.max_user_instances = 64000' | sudo tee /etc/sysctl.d/99-xrd.conf
sudo sysctl --system
```

## Build

On any host with podman or docker that reaches GitHub, where the gNMI client is downloaded from and checked against its sum. The build copies files, it runs nothing inside Cisco's image.

### 1. Cisco's image

Load the archive Cisco gave you and name it as the Dockerfile expects. An archive may carry no name, and then the load prints an id to tag:

```bash
podman load -i xrd-control-plane.tar       # prints the image's name or its id
podman tag <name or id> localhost/xrd-control-plane:24.4.2
```

### 2. The node image

```bash
./build.sh                                                        # builds localhost/xrd-router:24.4.2-4
BASE=registry.lab.example/xrd-control-plane:24.4.2 ./build.sh     # Cisco's image under another name
```

`build.sh` takes the XRd version and the revision from the Dockerfile, so the tag is the one the driver names.

### 3. To the workers

Import it on every worker:

```bash
podman save -o xrd-router.tar localhost/xrd-router:24.4.2-4
scp xrd-router.tar user@worker:~
sudo ctr -n k8s.io images import xrd-router.tar     # lands as localhost/xrd-router:24.4.2-4
```

or push it to a registry of your own that only your cluster reaches, never a public one:

```bash
podman tag localhost/xrd-router:24.4.2-4 registry.lab.example/net/xrd-router:24.4.2-4
podman push registry.lab.example/net/xrd-router:24.4.2-4
```

An admin adds that registry to KubeNDT with its credential and says who may use it ([Private registries](../../../doc/USERS.md#private-registries)), and the workers need nothing.

The driver knows the image by its name and its tag wherever it is kept, so both references deploy with no warning. Another tag works and deploys with an `image_untested` warning.

## Interface names

A link's end on an XRd node is named as the router's interface, with dashes where IOS XR writes slashes, which a Linux name cannot hold: `Gi0-0-0-0` is `GigabitEthernet0/0/0/0` and `Gi0-0-0-12` is `GigabitEthernet0/0/0/12`. Any number from 0 to 999 and gaps between them are fine. A deploy or a modify that names one otherwise is refused, and the graph's add link dialog proposes the next free one. Actions and reads use the same names, and `lo` is the router's `Loopback0`.

```json
{ "node": "x1", "localIntf": "Gi0-0-0-1", "peerNode": "x2", "peerIntf": "Gi0-0-0-0", "localIp": "10.0.12.1/30", "peerIp": "10.0.12.2/30" }
```

## How a pod runs it

`entrypoint.sh` does, in order:

1. Waits for the pod's link interfaces, as many as the backend wrote in the `kubendt-internal-iface-counts` ConfigMap, since XRd takes its interfaces when it starts and never again.
2. Writes the router's first configuration (`XR_FIRST_BOOT_CONFIG`): its hostname after the pod, its logins, SSH and gNMI, and for each interface the addresses the topology gives the link, the link's MTU and `no shutdown`. XRd reads no address from the pod and starts every interface shut down. The router's MTU counts the 14 bytes of the Ethernet header and a link's does not, so a 1450 link is `mtu 1464`.
3. Takes those addresses off the pod's interfaces, so the router alone answers for them.
4. Puts a veth pair behind a bridge in front of each link, with the offloads off, and gives the router the pair's far end (`Gi0-0-0-N` and `xk-N` in the bridge `xb-N`, `xr-N` the router's). The router reads raw frames, and a pod's kernel leaves on a veth what a NIC would do, the TCP and UDP checksums and segments merged into one frame: through the pair the kernel sends every frame on whole. The router's end carries the link's MAC and the pod's interface takes another, since a bridge keeps for itself a frame for the MAC of one of its ports. A host uplink goes to the router as it is.
5. Names the interfaces to the router in `XR_INTERFACES` and `XR_MGMT_INTERFACES`, Cisco's own mechanism, each with `chksum`, which finishes the checksum of plain IP where there is no pair, on the management interface and on a host uplink.
6. Leaves two helpers behind and becomes Cisco's own init. One returns to its MTU each interface the router took itself, which XRd raises to 9000. The other gives the user its ssh key once the router answers.

A modify that adds or removes a link of the node makes its pod again, a router cannot take an interface afterwards, and KubeNDT puts its configuration back.

`rewire.sh` is for the stock Meshnet, which makes a pod's interface anew when the neighbour at the other end of the link restarts. The backend runs it then, as `kubendt-rewire-tc`, and it puts the new interface back behind its bridge and takes the link's address off it. KubeNDT Meshnet keeps the interface, and the script finds nothing to do.

`ready.sh` is the pod's readiness check: the router's running configuration answers, with the pod's name as its hostname and every interface the pod gave it, and its gNMI service takes the platform's login.

## The pod's network is the router's management interface

The pod's `eth0` goes to the router as `MgmtEth0/RP0/CPU0/0`, with the pod's address and a default route to the pod's gateway in the router's own table, as a VyOS or an FRR node has them. So the router is reached at the pod's address from the cluster, and a port of it can be opened on the workers with the node's `expose`:

```json
{ "name": "x1", "type": "router", "driver": "XRDRouterDriver", "image": "localhost/xrd-router:24.4.2-4", "expose": [{ "port": 22 }] }
```

- **SSH** is on, with the login below.
- **gNMI** is on at port 57400, without TLS: `gnmic -a <pod address>:57400 --insecure -u kubendt -p kubendt capabilities`.
- A default route the lab sets takes the place of the cluster's, as on any node, and the router is then reached from its own worker's pods alone.
- It is no way out for the lab: XRd has no NAT and forwards nothing through its management interface.
- A program run on the router's Linux side (`ip netns exec global-vrf ...` in the pod) speaks from the address of `Loopback0` once it has one, as IOS XR sets it up: it reaches the lab, and of the cluster only the pods of its own worker. The router's own traffic, a `ping` from its CLI for one, leaves from the interface it goes out by.
- The pod's kernel keeps no address, so the pod's shell reaches nothing. `kubectl exec` is not affected.

## Logins and consoles

| Variable | Default | |
| --- | --- | --- |
| `USERNAME` | `kubendt` | The router's user, with every right on it |
| `PASSWORD` | `kubendt` | Its password, written in the node's `env` in the clear. No spaces or quotes |

The node panel offers two ways in besides the pod's shell:

- **Serial console (attach)**: the pod's terminal is the router's own console line, `con0`, and asks for the user and the password. One line, shared by whoever attaches.
- **XR CLI (ssh)**: a session of its own, `kubendt-cli`, an ssh from the pod into the router with a key the entrypoint made for the user, so it asks for nothing.

The entrypoint also makes a second user, `kubendt-platform`, with a password of its own kept in the pod, which KubeNDT configures the router with. Changing the first user's password in the router therefore locks nothing out.

From the pod's shell, `/pkg/bin/xr_cli "show ipv4 interface brief"` runs one command of the router's CLI with no login.

## Driver integration

`XRDRouterDriver` (type `router`) declares the readiness check above, the interface names, the image, the console and the CLI session, and the `xr_apply` executor: every action is lines of IOS XR configuration written whole from the top, and consecutive actions go in one commit through the router's gNMI service (`kubendt-apply`, from inside the pod), which takes a little over a second. A commit is all or nothing: a line the router refuses fails every action in it and none is kept. One it cannot read comes back with the line, one it reads and rejects with the router's reason.

| Capability | How XRd does it |
| --- | --- |
| `L2Capable` | `shutdown` and `no shutdown` on the interface, `mac-address` for its MAC |
| `L3Capable` | `ipv4 address` (the first one primary, the next ones `secondary`) and `ipv6 address`, static routes under `router static` with their distance, `Null0` for a route to nowhere, static ARP entries, `domain name-server` and `domain list` |
| `LoopbackCapable` | `dum0` is the router's `Loopback1`, `dum1` its `Loopback2`, `lo` being `Loopback0` |
| `ISISCapable` | One process, `router isis kubendt`, with wide metrics, one topology for both families and the platform's LSP size, which is what FRR and VyOS speak. An interface joins with its hellos unpadded and, for IPv6, with `ipv6 enable`. A redistribution of connected or static routes goes through `route-policy kubendt-lab`, which leaves the pod's own network out. A default route goes into level 2, or into level 1 through a policy that sets the level. Passwords are `hello-password` on a link and `lsp-password` for a level, the LSP lists taken unsigned as FRR sends them |
| `BGPCapable` | One process. A neighbour's options are written whole, the ones not given cleared. An eBGP neighbour with no policy of the lab's is bound to `route-policy kubendt-pass` both ways, since the router drops every eBGP route no policy allows. A policy of the lab's is one `route-policy` block: what it denies is dropped, what it permits takes the local preference, the MED and the prepends and passes. A colour is an `extcommunity-set opaque kubendt-color-N` the block sets on what it permits, kept while a policy names it |
| `StaticLabelCapable` | An entry is a cross-connect of `mpls static`, by the link its gateway is on, and every link is named there with the first one. A label inside the block segment routing keeps, or inside the router's own (15000 to 15999), is refused: the router takes it and installs nothing. A static route takes no label |
| `LDPCapable` | `mpls ldp` with its `router-id`, the same address as its transport address, labels for host routes alone as on FRR and VyOS, and an `interface` line per link |
| `SegmentRoutingCapable` | `segment-routing global-block`, `segment-routing mpls` under the process's IPv4 family and `prefix-sid index` on the interface that holds the address. An index with no switch, one past the block, and one for an interface outside IS-IS are refused |
| `TrafficEngineeringCapable` | `mpls traffic-eng` under the process's IPv4 family, at the level the process runs, with the router's id. A link's second metric is `segment-routing traffic-eng interface X metric N` |
| `PCECapable` | `pce address ipv4` and `distribute link-state` under the process, so the router computes from its own IS-IS |
| `SRPolicyCapable` | `segment-routing traffic-eng pcc` with its source address and its PCE, one at a time, and a policy `kubendt-<colour>-<far edge>` whose path is `dynamic pcep` with `metric type igp` or `te` |

An address, a default route and the resolver depend on what the router already holds, so the driver reads its running configuration before it writes them. So does every BGP action, since each line of the router's BGP starts with its AS, and the IS-IS ones the router keeps as one line where the catalogue has two: a metric, which it holds per family, and a redistribution or a default route, which name their levels on one line. So do a label entry, which names the link its gateway is on, and segment routing's actions, whose index goes on the interface that holds the address. Telling the links, the PCE and an edge's PCE read it too, for the level the process runs and the PCE already held. A static IPv6 neighbour is declined, this image has none, and so are watching a neighbour with BFD and a label on a static route.

The inspections read `show interfaces`, `show route ipv4` and `ipv6`, `show arp` and `show ipv6 neighbors`, `show isis neighbors`, `show bgp ipv4` and `ipv6 unicast` with their `summary`, `show mpls forwarding` with `show mpls label table` for who gave each label, `show mpls ldp neighbor`, `discovery`, `bindings` and `forwarding`, `show isis database verbose` for the routers that run segment routing, `show pce ipv4 peer` and `show pce lsp detail` on a PCE, and `show segment-routing traffic-eng pcc ipv4 peer` and `policy` on an edge, and give the rows with the node's interface names.

## Troubleshooting

- **The pod never gets Ready.** `kubectl logs` shows the router's boot. Run Cisco's `host-check` on the worker, a default one fails its inotify check.
- **A node with `commands` in the topology has no interfaces.** They replace the entrypoint, and with it everything above. An XRd node takes none.
- **A deploy warns `meshnet_links_unsettled` with an interface at MTU 9000.** The image was built from an older copy of this folder, build it again.
- **A transfer through the router crawls, or TCP gets no answer where a ping does.** The image is older than revision 3, which reads each link through a pair so that frames reach the router whole. Build it again. A link that is a host uplink has no pair: what comes in by it merged by the worker's NIC is the router's to take or drop.
- **On the stock Meshnet, the router no longer reaches a neighbour that restarted.** The image is older than revision 4, which brings `kubendt-rewire-tc`. Build it again.
- **The router goes on showing an interface up with the other end of the link down.** It reads its end of the pair, which stays up, and its protocols notice by their own timers.
- **The XR CLI session says `Permission denied`.** The user's key goes in a moment after the router is Ready, try again. If the user was removed from the router, the key went with it.
- **An ssh to the router is closed at once.** The router lets in ten new sessions a second (`ssh server rate-limit 600`), and its default of one when that line is taken out.
