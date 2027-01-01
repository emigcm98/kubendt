# 3-test-modify-ospf

End-to-end scenario that exercises the full topology lifecycle of KubeNDT on a heterogeneous routed network running OSPF:

- Initial deployment with two routers of **different families**, one container-based FRR router and one VM-based VyOS router (QEMU), forming an OSPF adjacency over a transit link
- Scale-up of a host node from 1 to 3 replicas
- Addition of a new node with its link (the new host declares a `readiness` command, so the modify waits until its startup has installed what the checks use)
- Scale-down back to 1 replica
- Deletion of the added node
- A link added to the running VyOS router, and a gateway address the two routers then share over VRRP
- Replay-based recovery after a forced pod restart
- Another image for a running router and a delay on its transit link, changed in place with the configuration kept
- Several changes drawn by hand in **Edit** and applied together, after a summary of what they do

This is the reference scenario used in the KubeNDT paper for the dynamic-modification use case. It also demonstrates **driver heterogeneity**: the FRR router and the VyOS router implement the _same_ `OSPFCapable` capability interface through two completely different driver implementations (`FRRRouterDriver` via `vtysh`/`kubectl exec`, `VyOSRouterDriver` through the HTTP API of the QEMU guest), yet are configured through the identical `ospf_*` action set. See the VyOS driver details in the implementation section of the paper.

## Prerequisites

| What it needs | |
| --- | --- |
| Pods | 6, up to 9 along its steps |
| Memory | Up to about 1.2 GiB |
| CPU | Up to about 2 cores |
| Images | Public ones, and the VyOS image `localhost/vyos-router:dev`, built once and imported on the workers ([how](../../custom_images/vyos/README-vyos.md)) |
| Licences | None |
| Cluster | `/dev/kvm` on the workers |

The VyOS router is a VM-based node and therefore requires a locally built QEMU image. Unlike the container nodes (which pull public images), you must build `localhost/vyos-router:dev` yourself before deploying this scenario. Build instructions are in [`deploy/custom_images/vyos/`](../../custom_images/vyos/README-vyos.md). The worker nodes must expose `/dev/kvm` for hardware-assisted virtualization.

## Topology Overview

_Initial topology after Phase 1:_

![Initial topology](../../../doc/images/tests/3-test-modify-ospf-1.png)

_Topology after Phase 2 (scale-up) and Phase 3 (add):_

![Topology after scale-up and add](../../../doc/images/tests/3-test-modify-ospf-2.png)

Nodes deployed (initial topology):

| Node | Driver | Image | Replicas | Role |
| --- | --- | --- | --- | --- |
| `ubuntu-host` | `HostDriver` | `ubuntu:26.04` | 1 | Host on LAN A |
| `alpine-host` | `HostDriver` | `alpine:3.24.2` | 1 | Host on LAN B; scaled to 3 replicas in phase 2 |
| `switch` | `OpenVSwitchDriver` | `ghcr.io/emigcm98/kubendt-ovs:3.7.1` | 2 | Open vSwitch switches: `switch-0` for LAN A, `switch-1` for LAN B |
| `frr-router` | `FRRRouterDriver` | `quay.io/frrouting/frr:10.7.1` (container) | 1 | LAN A gateway, OSPF over the transit link |
| `vyos-router` | `VyOSRouterDriver` | `localhost/vyos-router:dev` (QEMU VM) | 1 | LAN B gateway, OSPF over the transit link |

Network segments:

| Segment | Subnet | Purpose |
| --- | --- | --- |
| LAN A | `10.0.1.0/24` | `ubuntu-host` and any host attached to `switch-0`; `frr-router eth1` (`.1`) is the LAN gateway |
| LAN B | `10.0.2.0/24` | `alpine-host` replicas attached to `switch-1`; `vyos-router eth1` (`.1`) is the LAN gateway |
| Transit | `10.0.254.0/30` | Point-to-point link between `frr-router eth2` (`.1`) and `vyos-router eth2` (`.2`); used by OSPF for inter-LAN routing |

The FRR and VyOS routers establish an OSPF adjacency over the transit link and announce their respective LANs into area 0. After convergence, hosts on LAN A and LAN B can reach each other through the routed core. Both ends of the transit link get the same MTU from the platform, so the adjacency forms with no `ospf_mtu_ignore`.

## Files In This Folder

- `topology-network-test-modify-ospf.json`: initial topology inventory and links.
- `network_conf.json`: initial network configuration. Sets up OVS bridges, announces OSPF networks on both routers, and assigns default routes to the initial hosts.
- `modify-phase2-scaleup.json`: scales `alpine-host` from 1 to 3 replicas and declares the new links for `alpine-host-1` and `alpine-host-2`. The modify steps also carry the graph's side of each change, the positions of the pods they add and the annotations they touch, so the picture follows the phases.
- `network_conf-phase2.json`: post-scale-up configuration. Adds the new interfaces to `switch-1` bridge and sets the default route on the new replicas.
- `modify-phase3-add.json`: adds a new `debian-host` node attached to `switch-0`.
- `network_conf-phase3.json`: post-add configuration. Adds the new interface to `switch-0` bridge and sets the default route on `debian-host-0`.
- `modify-phase4-scaledown.json`: scales `alpine-host` back from 3 to 1 replica.
- `modify-phase5-delete.json`: deletes `debian-host` and its associated link.
- `modify-phase6-gateway.json`: adds a link from `vyos-router` to `switch-0`, a second router on LAN A.
- `network_conf-phase6.json`: post-add configuration. Adds the new port to `switch-0`'s bridge, makes a VRRP group for `10.0.1.254` on both routers and sets it as the default route of `ubuntu-host-0`.
- `modify-phase8-update.json`: gives `frr-router` the image of another FRR release and its transit link a delay.
- `network_conf-phase9.json`: configuration after the changes made by hand. Adds the new host's port to `switch-0`'s bridge and sets its default route.
- `network_conf-phase10.json`: puts back the OSPF network that phase 10 takes away from `frr-router-0`.

## Lifecycle Phases

The scenario is organized as ten sequential phases. Each phase has a clear KubeNDT mechanism under test:

| Phase | Action | Mechanism exercised |
| --- | --- | --- |
| 1 | Deploy initial topology + apply `network_conf.json` | Driver/capability dispatch (HostDriver, OpenVSwitchDriver, FRRRouterDriver, VyOSRouterDriver), OSPF capability across container and VM drivers, bridge setup |
| 2 | Apply `modify-phase2-scaleup.json` + `network_conf-phase2.json` | Scale-up of an existing StatefulSet without redeployment, peer-side link upsert, post-scale configuration on new replicas |
| 3 | Apply `modify-phase3-add.json` + `network_conf-phase3.json` | Add phase of dynamic modification (new node + new link) |
| 4 | Apply `modify-phase4-scaledown.json` | Scale-down of an existing StatefulSet, automatic peer cleanup and operation-history pruning |
| 5 | Apply `modify-phase5-delete.json` | Delete phase of dynamic modification |
| 6 | Apply `modify-phase6-gateway.json` + `network_conf-phase6.json` | A link added to a running VM router, and the `VRRPCapable` capability across the container and VM drivers: one gateway address for LAN A, held by one router and taken over by the other |
| 7 | Force `vyos-router-0` (or `frr-router-0`) pod restart | Replay-based recovery: OSPF, IPs, routes and the VRRP group restored automatically from per-pod operation history |
| 8 | Apply `modify-phase8-update.json` | Update phase of dynamic modification: a node changed in place, its links and its configuration kept |
| 9 | Draw the changes in **Edit** + apply `network_conf-phase9.json` | The editor on a running lab: an add, a delete and an update in one modify that nobody writes |
| 10 | Take an OSPF network away in **Edit** + apply `network_conf-phase10.json` | Applied configuration as the history keeps it: a row taken away from a running node with the action that undoes it, and put back |

## Notable Characteristics

- The scenario combines **four different drivers** in a single topology: `HostDriver`, `OpenVSwitchDriver`, `FRRRouterDriver`, and the VM-based `VyOSRouterDriver`. Each modify phase exercises capability dispatch through the resolved driver of the target pod.
- The FRR and VyOS routers are configured through the **same** `ospf_*` action set, even though one is a container reached via `kubectl exec` and the other is a QEMU guest reached over SSH. This is the clearest demonstration of the driver/capability separation: a single `OSPFCapable` interface, two driver realizations.
- OSPF networks are announced via the `ospf_add_network` action, dispatched through each router's OSPF capability rather than via raw shell commands.
- The transit link (`10.0.254.0/30`) is announced into OSPF so that the routers learn each other's LAN prefixes dynamically. No static routes are configured between routers.
- Each modify phase that introduces new pods is paired with a small post-modify configuration file (`network_conf-phase2.json`, `network_conf-phase3.json`). The original `network_conf.json` is not re-applied; only the deltas required for the new pods are issued.
- The replay step does not use a dedicated configuration file. It relies entirely on the operation history persisted by KubeNDT during the phases before it.
- FRR routers run `quay.io/frrouting/frr:10.7.1` with no startup command: the `FRRRouterDriver` enables the routing daemons and creates the files vtysh expects before the image's own init (`watchfrr` under `tini`) starts FRR, and `iptables`, which the NAT actions need and the image does not ship, runs from the pod's toolbox. A router is Ready only when zebra and the enabled daemons answer on their vty socket.

For a VyOS-focused scenario that exercises the VM driver's full capability surface (SNAT/DNAT, DNS, external/physical uplink, multiple VyOS routers), see [`6-test-vyos`](../6-test-vyos/README.md).

## Step-By-Step (UI)

### 1. Create namespace and deploy

- Create a namespace (e.g. `modify-ospf`).
- Open the namespace graph view, click **Import topology**, and select `topology-network-test-modify-ospf.json`.
- Wait until all six pods are Ready. `vyos-router-0` is `Running` long before it is Ready: the guest has to boot and apply its boot-time interface configuration, and its readiness probe waits until the guest's SSH and HTTP API answer.
- Click **Load network conf** and select `network_conf.json`.

### 2. Validate initial deployment and OSPF convergence

Open a shell on `frr-router-0` and inspect the OSPF state:

```bash
vtysh -c "show ip ospf neighbor"
vtysh -c "show ip ospf route"
```

The neighbor table must show `vyos-router` (router-id `10.0.254.2`) in the `Full` state. The OSPF route table must include a route to `10.0.2.0/24` learned via the transit link.

The same can be checked from the VyOS side through its console (operational mode):

```bash
show ip ospf neighbor
show ip route ospf
```

Validate end-to-end reachability between LANs:

```bash
# From ubuntu-host-0
ping -c 3 10.0.2.11
```

### 3. Phase 2: scale-up

- Click **Modify** and select `modify-phase2-scaleup.json`. Confirm that `alpine-host-1` and `alpine-host-2` appear in the graph.
- Click **Load network conf** and select `network_conf-phase2.json`. Confirm successful actions in the result dialog.

Validate from `alpine-host-1`:

```bash
ip a show eth1            # should show 10.0.2.12/24
ip route                  # default route via 10.0.2.1
ping -c 3 10.0.1.11       # cross-LAN reachability through OSPF
```

The same validations apply to `alpine-host-2`. Note that scaling hosts on LAN B requires no reconfiguration on either router: `vyos-router` already announces `10.0.2.0/24` into OSPF.

### 4. Phase 3: add new node

- Click **Modify** and select `modify-phase3-add.json`. Confirm that `debian-host-0` appears in the graph attached to `switch-0`.
- Click **Load network conf** and select `network_conf-phase3.json`.

Validate from `debian-host-0`:

```bash
ip a show eth1            # should show 10.0.1.12/24
ip route                  # default route via 10.0.1.1
ping -c 3 10.0.2.11       # reachability to LAN B through OSPF
```

### 5. Phase 4: scale-down

- Click **Modify** and select `modify-phase4-scaledown.json`. Confirm that `alpine-host-1` and `alpine-host-2` disappear from the graph.
- `alpine-host-0` must remain reachable and operational.

### 6. Phase 5: delete added node

- Click **Modify** and select `modify-phase5-delete.json`. Confirm that `debian-host-0` disappears from the graph.

The topology returns to its original 6-pod base deployment (`ubuntu-host-0`, `alpine-host-0`, `switch-0`, `switch-1`, `frr-router-0`, `vyos-router-0`).

### 7. Phase 6: a second gateway for LAN A

LAN A has one way out, `frr-router`. This phase gives it a second one and an address the two share, so the hosts keep their gateway when either router goes.

- Click **Modify** and select `modify-phase6-gateway.json`. A link appears from `vyos-router-0` (`eth3`, `10.0.1.2/24`) to `switch-0`, on the port `debian-host` left. The VyOS guest gets the NIC while it runs.
- Click **Load network conf** and select `network_conf-phase6.json`. It adds the new port to `switch-0`'s bridge, makes a VRRP group for `10.0.1.254` on both routers (`vrrp_add_group`, group 1, `frr-router` at priority 200 and `vyos-router` at the default 100) and points `ubuntu-host-0` at that address.

Validate:

- Panel of `frr-router-0`, **State**, **VRRP groups**: `eth1`, group 1, `Master`. On `vyos-router-0`: `eth3`, group 1, `Backup`.
- From `ubuntu-host-0`:

```bash
ip route                      # default via 10.0.1.254
ping -c 3 10.0.2.11           # LAN B through the shared gateway
ip neigh show 10.0.1.254      # 00:00:5e:00:01:01, the group's MAC, whichever router holds the address
```

- Take `frr-router` off the LAN (`link_down` on `frr-router-0 eth1`) while that ping runs: in a few seconds `vyos-router-0` reads `Master` and the ping goes on, with the same gateway and the same MAC. Bring the interface back up (`link_up`) and `frr-router`, with the higher priority, takes the address again.

`vrrp_add_group` takes the interface, the group's number (`vrid`), its `addresses`, and optionally a `priority` (100 by default, the highest holds the address), an `interval` in seconds between advertisements (1 by default) and `no_preempt`, which leaves the address where it is when a router of a higher priority returns. Both routers speak VRRP version 2, so the group forms between a container and a VM with nothing else set. The `interval` has to be the same on every router of a group: in version 2 a router does not hear one with another interval, and both end up holding the address.

### 8. Phase 7: forced pod restart and replay

Force a restart of a router to exercise the replay-based recovery mechanism. Use the **Restart** action on the node (or `PATCH /pods/restart/modify-ospf/vyos-router-0`). A raw `kubectl delete pod` ends the same way a few seconds later: the backend notices the pod Kubernetes made anew and replays its history with nobody asking, unless it runs with `KUBENDT_RECOVERY=off`. Restarting the **VyOS** router is the more demanding case, since the whole guest reboots and KubeNDT replays the recorded actions through the VyOS HTTP API executor.

Wait for the restart to complete (the guest takes over a minute to boot). Then verify, from the VyOS console, that the interface addresses and the OSPF configuration were restored automatically from the per-pod operation history:

```bash
# from inside the new vyos-router guest (operational mode)
show interfaces
show ip ospf neighbor      # frr-router must be Full again
show vrrp                  # the group of phase 6 is back, BACKUP
```

The same recovery applies to the FRR router (replayed via `kubectl exec`). Restart it from the UI or with `PATCH /pods/restart/modify-ospf/frr-router-0`, then:

```bash
# inside the new frr-router-0:
ip a show eth1             # 10.0.1.1/24 must be present
ip a show eth2             # 10.0.254.1/30 must be present
vtysh -c "show ip ospf neighbor"   # vyos-router must be Full again
vtysh -c "show vrrp"               # the group of phase 6 is back, Master
```

No manual reconfiguration is required in either case. The switch ports facing the restarted router are re-attached to their bridges as part of the same replay, and cross-LAN reachability between hosts on LAN A and LAN B is restored as soon as the OSPF adjacency comes back up.

### 9. Phase 8: another image and a slower transit link

- Click **Modify** and select `modify-phase8-update.json`. Under `update` it names `frr-router` with its new image, FRR 10.6.1, and the transit link with a delay of 20 ms. Every field it leaves out stays as it is.
- The router's pod is made again on the new image and its operation history is replayed on it, so the addresses, OSPF and the VRRP group are back with no configuration file. No other node is recreated, and the link keeps its interfaces and addresses.

The answer warns `image_untested`: KubeNDT's FRR driver was tried with the image of the topology, not with this one. If the new image did not start, the router would go back to the one it had and the answer would say why.

```bash
# inside the new frr-router-0:
vtysh -c "show version"            # FRRouting 10.6.1
vtysh -c "show ip ospf neighbor"   # vyos-router must be Full again
vtysh -c "show vrrp"               # the group of phase 6 is back, Master
ping -c 3 10.0.254.2               # about 40 ms, the delay is on each end of the link
```

An entry of `update.nodes` takes the same fields a node of the topology has (`env`, `mounts`, `commands`, `driver` and the rest), except the number of replicas, which is `scale`'s. A field it gives replaces the whole of what the node had, so an `env` carries every variable the node is to keep. A node that gets another driver starts with no configuration, since what was sent to the old one was made for it.

An entry of `update.links` names a link by one of its ends and takes the fields that can change on it: `name`, `mtu`, `kind` and the shaping (`delay`, `jitter`, `loss`, `bandwidth`). For other interfaces or addresses, delete the link and add it as it should be.

Instead of writing this file by hand, `POST /network/diff-network/{namespace}` takes the topology you want, whole, and answers the modify that leads to it and the pods it would recreate. It changes nothing. The next phase does the same from the UI.

### 10. Phase 9: changes drawn by hand

The phases before send files. This one takes the second gateway and the changes of phase 8 back and puts a new host in LAN A, all drawn in **Edit**.

- Click **Edit** at the top left. The lab opens as it runs, with **Nothing to apply** at the foot of the panel on the right.
- Click the link between the two routers, open **Shaping and MTU** and empty **Delay**.
- Click `frr-router-0`, then its image, write `quay.io/frrouting/frr:10.7.1` and press Enter. The foot now says that `frr-router-0` starts again.
- Click the link from `vyos-router-0` to `switch-0` and press Del.
- Drag a **Linux** host from the left into LAN A and name it `client`. Double click it, click `switch-0` and press Enter: the link takes `eth3` on the switch, the port just left free. Give the client's end the address `10.0.1.13/24`.
- Click **Apply**. The summary lists what is new, changed and deleted, that only `frr-router-0` starts again, and the configuration that goes with the deleted link: its port in `switch-0`'s bridge and the VRRP group on `vyos-router-0`. Apply it.
- Back in **Operate**, click **Load network conf** and select `network_conf-phase9.json`.

```bash
# From client-0
ping -c 3 10.0.2.11                # LAN B, through 10.0.1.254, which frr-router still holds

# inside the new frr-router-0:
vtysh -c "show version"            # FRRouting 10.7.1
ping -c 3 10.0.254.2               # under a few ms, the delay is gone
```

Going back to **Operate** before applying leaves the lab as it is and keeps the changes in the browser, with a red dot on **Edit**.

### 11. Phase 10: configuration taken away

What the phases applied is kept per pod, and **Edit** takes it away from the node as well as from that record. Here LAN A leaves OSPF on `frr-router-0`.

- Click **Edit**, then `frr-router-0`, and open **Configuration** at the bottom of its panel. It lists what is applied on the pod by capability: its OSPF networks, its router id, the VRRP group of phase 6.
- On `Advertise network 10.0.1.0/24 · ospf area 0`, the eye shows the command that set it and the action that takes it away. Click its bin: the row is struck through and says **Goes on Apply**.
- Click **Apply**. The summary has one line, the row that goes, and no pod starts again. Apply it.

```bash
# From alpine-host-0, in LAN B
ping -c 3 10.0.1.11                # no answer: vyos-router lost its route to LAN A

# inside frr-router-0
vtysh -c "show running-config"     # router ospf keeps 10.0.254.0/30 alone
```

- Back in **Operate**, click **Load network conf** and select `network_conf-phase10.json`. The ping answers again once OSPF has the network back.

A row with no action to undo it, a MAC or a custom command, says that taking it away starts its pod again: the pod is made anew and everything but that row is put back. The same goes through the API with `POST /network/undo-conf/{namespace}`, which answers the configure request to send.

## Troubleshooting

- If `frr-router` and `vyos-router` never reach the `Full` OSPF state, verify that the transit link is up on both ends (`ip a show eth2` on FRR; `show interfaces` on VyOS) and that the `ospf_add_network` actions were applied successfully on both routers. On FRR, `vtysh -c "show running-config"` should show the `network` statements under `router ospf`; on VyOS, `show configuration commands | match ospf`. Both ends of the link get the same MTU from the platform, so an adjacency stuck in `ExStart` or `Exchange` points at the configuration, not at an MTU mismatch.
- If the VyOS guest does not pick up its interface addresses, check that the boot-time configuration was generated (the entrypoint builds a seed ISO from the topology) and that the pod has `/dev/kvm` access; without KVM the guest may fail to boot or boot too slowly for the readiness probe.
- If a freshly scaled or added host has no default route, confirm that the corresponding `network_conf-phaseN.json` was applied AFTER the modify request. An action on a pod that does not exist yet fails with `pod '...' not found in namespace '...'`.
- If `alpine-host-1` or `alpine-host-2` does not get an IP on `eth1`, verify that the corresponding link entry exists in `modify-phase2-scaleup.json` and that `switch-1` bridge includes the new interface.
- If after deleting a router pod the OSPF neighbor never returns to `Full`, check the KubeNDT backend logs for replay results. The expected sequence after restart is: IP assignment on `eth1` and `eth2`, then the `ospf_*` actions on both LAN and transit subnets.

> Last reviewed: 1 Jan 2027
