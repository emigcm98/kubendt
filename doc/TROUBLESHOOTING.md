# Troubleshooting

For what the platform recovers from on its own and what needs a hand, see [FAILURE_MODEL.md](FAILURE_MODEL.md).

## Pods missing network interfaces

This is usually Meshnet not running. Without its per-node dataplane the Topology CRDs are still created and the pods start, but their extra interfaces never get wired, so nothing errors out.

KubeNDT surfaces this so you don't have to guess:

- The cluster card of the Home and the cluster page, both for admins, show one count of the nodes that work, those that are Ready and have their Meshnet pod. It is green when all do, amber when a node is not Ready, red when a node lacks its pod, and it reads `No Meshnet` when no meshnet DaemonSet is found, and the cluster page says which node and why.
- Each node card shows whether a meshnet pod is running on it. Opening a node shows that pod (its state, restarts and image) and flags one that still runs the old image in the middle of an upgrade.
- Under the title is the CNI that runs: `Meshnet (networkop)` for the stock one, `KubeNDT Meshnet` (the fork at [emigcm98/meshnet-cni](https://github.com/emigcm98/meshnet-cni)) with its release or the commit of a development build, or `Meshnet (not recognised)`. It links to its source, and a hover gives the image and, during an upgrade, how many nodes run each. The cluster page adds a line when the daemon and the Topology CRD are not of the same Meshnet, or when the version is one this KubeNDT does not work with.
- The control plane and the workers are set apart, and a node where the scheduler places no lab pods, cordoned or tainted as a control plane usually is, says `no labs`. A topology node pinned to it with `nodeName` still runs there.
- Any topology change (deploy, add, delete or scale) is blocked with a `412` when meshnet is missing, since it would leave pods unwired or stuck. Pass `?force=true` to proceed anyway. Clearing a topology and deleting the namespace are always allowed, so a full teardown never gets blocked.

To check by hand:

- Verify Meshnet is installed:

```bash
kubectl get daemonset -n meshnet
```

- Verify Topology CRDs in namespace:

```bash
kubectl get topologies -n <namespace>
```

- Inspect pod events:

```bash
kubectl describe pod -n <namespace> <pod-name>
```

## A node never becomes Ready

The deploy ends with `timeout waiting for pods to be Ready: <pod> (running-not-ready, readiness probe failed: ...)`. A plain node has no probe and is Ready when its container runs, so this comes from a driver's probe, or from the node's own `readiness`, and its output says what is missing. Every driver but the plain Linux ones has a probe (FRR and OpenWrt the vty sockets, Open vSwitch `ovs-vsctl`, VyOS SSH into the guest and its API, EXOS, freeRtr and XRd the switch or the router answering, a P4 switch and Faucet the port they listen on), so for them the message points at what is not up yet. `kubectl describe pod -n <namespace> <pod>` shows the same events.

The deploy is rolled back, so the pod is gone by the time one looks. The response carries the end of its log in `pod_logs`, with the run before its last restart when it restarted, and the error dialog shows it under the message: a startup command that could not download a package, for instance.

## A node exits and the deploy is rolled back

The deploy fails with `pod <name> exited (Completed, exit code 0); a node's process has to keep running...` and `rolledBack: true`; a modify that recreates or adds such a node answers with the same message. The node's main process finished, so Kubernetes restarts it forever: `commands` that end (an install with nothing after it) or an image whose entrypoint runs once and exits. A node without `commands` runs its image with a tty and an open stdin, so a shell entrypoint (alpine, ubuntu) stays up by itself; with `commands` the last one has to stay in the foreground (`sleep infinity`, the daemon itself), and a one-shot image needs `commands` that do. The response's `pod_logs` has the end of what the node printed before it went.

A process that exits with an error instead is a `node_crashed` warning in the response (`exited (Error, exit code 255) and restarted`), not a failure: an application may fail until what it depends on is up (the Open5GS functions exit until the NRF answers) and start fine on a later restart. If RESTARTS keeps climbing in `kubectl get pods -n <namespace>`, the node's logs say why it does not start.


## The cluster refuses part of a deploy

The deploy fails with the cluster's own words, `error creating StatefulSet <node>: ... is forbidden: exceeded quota ...` for a ResourceQuota of the namespace, and `rolledBack: true`. An admission policy or a missing permission of the backend read the same way. What the deploy had made by then is taken back, so the namespace is empty again and the same topology can be sent once the cause is gone.

## OSPF routes go missing after a router is recreated a second time

The router has no router id of its own, so FRR takes one of its addresses, the pod's, and that is another one each time the pod is made. The neighbor keeps the network the old router announced for up to an hour next to the new one's, and may route by it. Give every OSPF router its id with `ospf_set_router_id`, as the examples do.

## An OSPF area range on FRR shows an odd Link State ID

`show ip ospf database summary` on FRR routers lists the summary of an `ospf_add_area_range` with the last address of the block as Link State ID (`172.22.16.127` for `172.22.16.64/26`), while `show running-config` shows the range as written. The driver sets the range with its host bits on purpose: ospfd crashes when a range summary takes the Link State ID of a more specific summary the router already announced (RFC 2328 E.3, FRR 9.1 to 10.7.1), and an ID with the host bits set is what appendix E assigns to a colliding summary anyway. Receivers mask it, so the route is the block itself. The host bits protect the ABR that sets the range, not another ABR that already announced the covered subnets and has to re-summarize them when the aggregate arrives, so on FRR set the ranges in the same configuration as the network statements and never on a converged network with several ABRs.

## A burst of identical packets across workers loses its first ones

A link between two workers carries the lab's packets inside a VXLAN flow that leaves the pod through its cluster interface, so the worker's own conntrack (kube-proxy, the CNI) tracks it. The outer flow is keyed by the inner one, and when several identical packets of a new flow arrive within microseconds (a traceroute firing its probes at once, a ping flood's first packets), conntrack's clash resolution drops the simultaneous ones; everything after the first is fine. The trace tool spaces its probes for this reason. A shell traceroute from the toolbox wants `-N 1` or `-z 0.01`; the pod's own BusyBox traceroute probes one hop at a time and is unaffected.

## Router and switch pods stay in SysctlForbidden

`kubectl get pods` shows every router and switch of the namespace at `0/1 SysctlForbidden` and the deploy times out. Those pods set `net.ipv4.ip_forward` and `net.ipv6.conf.all.forwarding` through the pod security context, and the kubelet only applies sysctls it has been told to allow. Add both to `allowedUnsafeSysctls` on every node, as the [cluster guide](How-to-deploy-a-K8s-cluster.md) does for minikube, kind, kubeadm and k3s; its troubleshooting section shows how to add them to a cluster that is already running. An allowlist with only `net.ipv4.ip_forward` ran every version before 1.6.0, which added the IPv6 sysctl, so an older cluster needs the second entry.

## The deploy fails naming a link's MTU

On the stock Meshnet only; KubeNDT Meshnet refuses no MTU and warns `link_mtu_fragments` instead (below). The response says `KUBENDT_LINK_MTU=N does not fit link a:eth1 ↔ b:eth1: worker X carries at most M over VXLAN`, or the same for a link that declares its own `mtu`, and a deploy rolls back. The two pods landed on different workers, so the link is a VXLAN tunnel, and the value asked for is more than the worker's NIC carries minus the 50 bytes of the encapsulation. Lower the variable or the link's `mtu` to what the message names, or raise the underlay: section 12 of the [cluster guide](How-to-deploy-a-K8s-cluster.md) explains the default of 1450 and the jumbo path. When the default itself does not fit, the backend lowers it with a warning in the response instead of failing, so this only happens with a value you set.

## An action fails with "'X' is not in the pod's image"

The command behind the action needs a program the image does not ship and the toolbox does not carry, `vtysh` on an image that is not FRR for instance. The netns tools (`ip`, `bridge`, `tc`, `iptables`) never give this: when the image lacks them the action runs from the pod's toolbox. For anything else, add the program to the image or install it at startup through the node's `commands`.

## An action on a freeRtr router fails with "freeRtr refused"

The router's API takes a request line by line and answers which lines it did not take, with its own reason. The action fails with them and the lines before and after the refused one stay applied, since the router has no commit to take back. The node's CLI shell shows what it holds: every interface is in the vrf `v1` (`show ipv4 route v1`, `show running-config`), a link's interface has the name it has in the topology, `ethernet1`, `lo` is its `loopback0` and an added loopback `dum0` its `loopback1`. The pod's own interface is its `ethernet0`, in the same vrf: what leaves by it, the pod's network and its default route, stays out of a redistribution of connected or static routes, through the route-map `kubendt-lab` the driver writes.

## A freeRtr interface is out of OSPF or IS-IS, or lost its VRRP group, after its address was removed

freeRtr takes what runs on an interface away with the interface's own address of that family: OSPF, IS-IS and a VRRP group go with the IPv4 one, OSPFv3 with the IPv6 one. An address that gets another mask keeps them, the driver puts them back behind it. One that is removed does not, and the history still holds them, so the same action sent again is taken as applied. Once the interface has an address again, remove each and add it again: `ospf_remove_interface` then `ospf_add_interface`, the same for IS-IS, `vrrp_remove_group` then `vrrp_add_group`, and the settings the interface had after them.

## OSPF on a freeRtr router

freeRtr runs OSPF, for IPv4 and OSPFv3, interface by interface. It has no network statement and no passive by default, so on it `ospf_add_network`, `ospf_passive_default` and `ospf_no_passive` are not offered: an interface joins with `ospf_add_interface` and is made passive with `ospf_passive_interface`, which FRR and VyOS take too.

An interface joins as a broadcast network with priority 1 and a hop limit of 1, what FRR and VyOS start with, and a loopback as point to point. freeRtr's own values (point to point, priority 0, a hop limit of 255) leave an FRR neighbour with no adjacency or with no routes. With no router id set the driver gives the process one, the highest IPv4 address of a loopback or else one made from an interface's MAC, since freeRtr picks none and forms no adjacency without it.

An interface needs an address of the family before it joins and takes its settings (cost, timers, passive, key) after it, and they go when it leaves. freeRtr has no area range and no way to ignore an MTU mismatch. A stub or nssa area of its own gets the default route alone from it, so the area types it takes are `totally-stub` and `totally-nssa`. A default route it originates is followed by freeRtr neighbours, and by an FRR one only while the router also redistributes something: freeRtr does not flag itself as a border router for the default alone. And a route an FRR or VyOS neighbour withdraws stays on freeRtr until it ages out on its own, up to an hour: freeRtr does not take the copy the neighbour floods to flush it. A freeRtr that borders two areas now and then does not hand a network on again after the router behind it was recreated: every neighbour is `Full` and the route is missing on the other side. A restart of the freeRtr's pod starts it afresh.

Over IPv4 a freeRtr advertises its host name in an opaque LSA, which its neighbours have to take. FRR, VyOS and OpenWrt routers announce that they do when `ospf_add_interface` or `ospf_add_network` joins them to OSPF. One configured by hand needs `capability opaque` under `router ospf`, or its adjacency with the freeRtr never gets past `Exchange`.

With an md5 key, an adjacency between a freeRtr and an FRR router stops about half the time at `Exchange` on the FRR while the freeRtr reads `full`. freeRtr numbers its packets by its clock, two made in the same millisecond carry the same number, and FRR drops the second as a replay. `clear ip ospf neighbor` on the FRR has them try again. A plain key does not show it, and neither does a VyOS neighbour, which takes equal numbers.

## IS-IS on a freeRtr router

freeRtr has an IS-IS process per address family, which may carry the other one beside it. The driver runs the IPv4 one with IPv6 on it, so an interface joins on its IPv4 address and one without is refused. IPv6 goes in with it while the interface has an IPv6 address, one given later too. `family: 4` or `6` on `isis_add_interface` keeps the other family's prefix of that interface out.

With no level `isis_set_router` leaves the process at freeRtr's own, level 2, where FRR and VyOS start as level-1-2, and an interface's level is capped by the process's when it is set. An interface joins as a broadcast network, what FRR and VyOS start with, and a loopback as point to point. Its settings (metric, timers, type, key, passive) come after it joins and go when it leaves. A redistribution goes into every level the process runs, so it is refused into one level of a level-1-2 process, and freeRtr has no kernel routes to redistribute. Only an interface's own network is advertised, not a second address on it.

Two things do not work, both freeRtr's own. An FRR or a VyOS neighbour takes no IPv6 route through a freeRtr, whose hello carries the interface's own IPv6 address where they want a link-local one: IPv6 by IS-IS works between freeRtr routers only. And an md5 key on a broadcast link is not taken, between two freeRtr either: it holds on a point to point link (`isis_set_network_type`), and a plain key holds on both.

## RIP on a freeRtr router

freeRtr runs RIP and RIPng interface by interface, a process for each. It has no network statement, so `rip_add_network` is not offered: an interface joins with `rip_add_interface`, which FRR and VyOS take too, and needs an address of the family first. `rip_passive_interface` leaves it hearing its neighbours and sending them nothing.

The timers and the default route are settings of each interface in freeRtr, not of the process, so `rip_set_timers` and `rip_originate_default` are not offered. It has no kernel routes to redistribute.

Two things differ against FRR and VyOS, both freeRtr's own. They take no RIPng route from a freeRtr, which sends its updates from the interface's own IPv6 address where they want a link-local one: RIPng works between freeRtr routers, and from the others towards freeRtr. And a route freeRtr stops redistributing is not withdrawn: its neighbours keep it until it times out there, three minutes.

## BFD on a freeRtr router

freeRtr keeps BFD timers on the interface, one set for every protocol there, and has no profiles: `bfd_set_profile` is not offered, `bfd_set_interface` sets them, and a session asked for with none gets 300 ms and three lost.

freeRtr asks for a session, and lets one go, only as an adjacency comes up. So `ospf_set_bfd`, `ospf6_set_bfd` and `isis_set_bfd`, and their removals, restart the neighbours the protocol has on that interface: the adjacency is back in a few seconds, where FRR and VyOS leave it alone.

Towards an FRR neighbour, or a VyOS one, which runs the same BFD, keep the timers at 300 ms or more. Below that the session may be lost as it comes up, once or more, and freeRtr takes the adjacency down with it each time. Two freeRtr routers hold faster ones. With IS-IS towards an FRR neighbour **BFD peers** shows a second session, over IPv4, that stays down: the FRR runs the one of IS-IS over IPv6 alone, and that one does the watching.

## VRRP on a freeRtr router

freeRtr runs a VRRP group on the interface itself, one on an interface and with one address in it, so a second group, a second address and a group on an interface with no IPv4 address are refused. The router of the highest priority always takes the address back, there is no `no_preempt`.

A freeRtr shares a group with FRR and VyOS routers, in version 2, and **VRRP groups** reads `Down` for a group whose interface is shut down. Two things differ on the wire, both freeRtr's own. Every freeRtr of a group advertises, the ones that wait too, each from its interface's own MAC. And one that takes the address back from a router still on the LAN may leave the switch sending to that router, which forwards, until an ARP moves it: for some seconds, minutes at most, a trace goes through the router that held the address before.

## A GRE tunnel is up and nothing crosses it, or a protocol across it does not come up

A tunnel is two actions, one on each router, and each names the other's address as `remote`: the two have to reach each other at those addresses outside the tunnel. A route that sends the far end's own address into the tunnel, a whole prefix that holds it for instance, leaves the tunnel with no way out: route the networks behind the far end, not the one its address is in.

Both ends take the same MTU, the platform's link MTU less 24, unless the action gives one. Over a link that declares an MTU of its own, give both actions that link's less 24. OSPF across a tunnel whose ends disagree stays in `ExStart`.

A node's first tunnel has the worker's kernel load `ip_gre`, which by the kernel's default gives every pod of that worker three interfaces of its own, `gre0`, `gretap0` and `erspan0`. They are down and carry nothing, the platform leaves them out of what it lists and no node is handed them. `net.core.fb_tunnels_only_for_init_net=1` on the worker keeps them out of the pods made from then on. When `gre_add_tunnel` fails on every FRR and Linux router of one worker, look for the module there: `modinfo ip_gre` on the worker says whether its kernel has it.

## Two hosts on a VXLAN tunnel do not reach each other, or a first large packet is lost

A tunnel is two actions, one on each router, with the same `vni` and each naming the other's address as `remote`, and the two routers have to reach each other at those addresses. **VXLAN tunnels** reads `UP` whether the far end answers or not. The tunnel carries a LAN only as a port of a bridge with the LAN's port, `setup_bridge` on each router.

A tunnel takes the links' MTU, as the other ports of its bridge have, unless the action gives one. A packet of that size does not fit with the tunnel's 50 bytes around it: the tunnel answers the first with the size that does and the host sends the next ones smaller, so the first large packet to a host is lost and no other. With an MTU below the links', the bridge drops what does not fit and tells nobody.

On an FRR or a Linux router a tunnel sent again takes another far end or MTU, not another `vni` (`Cannot change VNI`): remove it and add it again. It also goes on sending to the hosts it knew through the old far end for some minutes.

## A bridge on a VyOS router is refused

VyOS names its bridges `br<N>` (`br0`, `br1`) and takes no other name, and a port belongs to one bridge at a time. The action fails with VyOS's own reason and leaves nothing behind. An address for the LAN goes on the bridge with `set_ip`, not on a port.

## A redistribution leaves the pod's network out, or IS-IS sends it

A router's pod has an interface of its own to the cluster, `eth0`, with the pod's network on it and the cluster's routes or a default route through it. To FRR, VyOS and OpenWrt those are connected, kernel and static routes like the lab's. So a redistribution of `connected`, `static` or `kernel` routes into OSPF, OSPFv3, RIP, RIPng or BGP goes through a route-map the driver writes, `kubendt-lab`, which leaves out what leaves by `eth0`. A default route for the lab comes from the protocol's own action (`ospf_originate_default` and the like).

IS-IS is the exception on these three routers: its daemon cannot match a route by its interface, so `isis_redistribute` of those sources sends the pod's network and the cluster's routes with the lab's.

## An OSPF action fails with "Please remove all network commands first"

FRR and VyOS take OSPF by network statement (`ospf_add_network`) or interface by interface (`ospf_add_interface`), one way at a time in a router: the second is refused in the router's own words, the other way round too ("Please remove all ip ospf area x.x.x.x commands first" on FRR, "Cannot use OSPF interface area and area network configuration at the same time" on VyOS). Remove the ones of the first way and send the others. `ospf_passive_default` and `ospf_passive_interface` go with both.

## An action fails with "the worker's kernel has no MPLS", or "FRR started before the worker's kernel had MPLS"

An FRR router hands its labels to the pod's kernel, which is the worker's, and that kernel has MPLS only with the modules `mpls_router` and `mpls_iptunnel` loaded. It does not load them when asked for a label, so the backend looks before an action that needs MPLS and fails it naming them. Load both on every worker, `modprobe -a mpls_router mpls_iptunnel` (without `-a` the second name is taken for an option of the first), and keep them with a file under `/etc/modules-load.d/`.

FRR looks for MPLS once, as it starts. A node that was running when the modules were loaded goes on without it and gets the second message: restart it from its menu, which brings its configuration back. A freeRtr, a VyOS or an XRd router has a dataplane of its own and is never refused for either.

## LDP on a VyOS router is refused with "An LDP interface is mandatory" or "An LDP router id is mandatory"

VyOS commits LDP only with its id and one interface or more together. Send `ldp_set_router` and the first `ldp_add_interface` in the same configure, and take the last interface out by stopping LDP, with `ldp_remove_router`. An FRR router takes them in either order.

## One loopback does not reach another across routers that run LDP

LDP gives labels to the routers' loopbacks and to nothing else, so the hosts' networks cross as plain IP and keep answering whatever LDP does. For the loopbacks, LDP has to run on every router between the two, at both ends of each link: a router that runs it and whose next router gave it no label for a loopback drops what comes in with the label it handed out itself. Read it on each router of the path. **LDP neighbors** lists the next router as `operational` on the link between them: one that reads `found`, or `opening` on a freeRtr router, says hello on the link and no session comes up, which is an id that is not an address of that router or one the routing protocol does not carry, since the sessions run between the ids. **LDP labels** then marks **In use** the neighbor the routing table goes through, and the **Label table** holds an entry from `ldp` for each loopback behind the router.

## LDP on a freeRtr router

freeRtr runs LDP by interface and has no id for the router as a whole, so `ldp_set_router` is declined there and `ldp_add_interface` on each link is all it takes. Each link speaks from its own address: an FRR or a VyOS neighbor lists a freeRtr router under the address of its end of the link, and the freeRtr lists them under their ids. freeRtr can be told another interface to speak from, but an FRR or a VyOS neighbor refuses the session it opens then.

## One loopback does not reach another across routers that run segment routing

Segment routing gives a label to each address that has an index and to nothing else, so the hosts' networks cross as plain IP, and so does what goes to a loopback with no index. Read **Segment routing nodes** on a router of the path: it lists every router that runs it with its block and, for each address it gave one, the index and the label that makes. A router missing from it has no `isis_set_segment_routing`, and one listed with no index has no `isis_set_node_index`. The **Label table** of each router then holds an entry from `sr (is-is)` for every other, `installed`.

Segment routing has to run on every router between the two. One that runs it and whose next router does not has no way on for the label, and drops what comes in with it.

An index is a number under the size of the block, and a router refuses any other in its own words. Leave the block out and every router keeps 16000 to 23999. A router with a block of its own still works, its neighbors use its labels, but the label for a loopback is then not the same on the whole path.

A VyOS router runs segment routing from the first of the two actions it is given, an FRR router from `isis_set_segment_routing`, and an XRd router refuses an index until that action has run. A router that left IS-IS stays in the list until what it told the others ages out, some twenty minutes.

LDP and segment routing are two ways to give the same loopbacks a label. Run one of them in a core.

## Segment routing on a freeRtr router

freeRtr keeps an index only while segment routing runs, so `isis_set_node_index` is refused there until `isis_set_segment_routing` has been sent, where an FRR or a VyOS router takes them in either order. The index goes on the interface whose own address is the one given, which has to be in IS-IS, and one that does not fit the block is refused by KubeNDT, since the router would take it and announce it.

The index is the interface's on freeRtr. When the loopback's address changes it goes with the new one, where an FRR or a VyOS router keeps it on the address it was given for.

**Segment routing nodes** on a freeRtr router shows its own block and, for every other router, the index and the label it sends with. It does not tell another router's block, nor list one that runs segment routing with no index.

A freeRtr router does not always keep its block where it is asked. It picks the labels it needs for itself anywhere, and when one of them is inside the block asked, about one start in ten, it keeps a block of that size somewhere else and says nothing, its own configuration still naming the one asked. **Segment routing nodes** shows the block it really keeps, on the router and on its neighbors. Packets still cross, each neighbor using the block it was told, but the label for a router is then not the same on the whole path. Restart the node to have it pick again.

After segment routing stops on a freeRtr router, its **Label table** may keep one entry toward each neighbor, which freeRtr made for the adjacency, until the router restarts. No link takes labelled packets by then.

## A policy gets no path from its PCE

Read **PCE session** on the edge and **PCE clients** on the PCE: the session runs between the two loopbacks, so IS-IS has to carry both, and an XRd PCE takes its first clients some forty seconds after it starts. With the session up and the policy down, the PCE has no way to the far edge in its map. Its map is what the routers told in IS-IS: every router of the core needs `isis_set_traffic_engineering`, the far edge and the ones in between too, and one that lacks it is there with no link. The far edge's loopback needs its segment routing index like any other.

Traffic goes into a policy by its colour: `color` in `bgp_set_import_policy` gives it to what a neighbor tells, and a route goes into the policy of that colour whose far edge is the route's next hop. So the far edge tells its networks with itself as the next hop, its loopback, the same address the policy names. With no policy of that colour to that next hop the route goes the shortest way.

A second metric counts only for a policy whose `minimize` is `te`, and it has to be set at both ends of a link.

A policy that is up with labels nobody set, from 15000 or from 24000 up, has a path of the links' own labels: the PCE names a router by its label only when the router marks the index as its own, and an FRR router does that for an address on `lo`, not for one on a `dumN` loopback. Everything else works with either, so in a domain with a PCE give the routers their address on `lo`. On an FRR edge a policy's labels are in the label table under its binding label, a number the router keeps for the policy.

## A path of labels written by hand carries nothing

A path is one action on each router it crosses, and a missing one drops the packets with nothing said: the first router's `add_static_route` with its `labels`, then on each router after it a `mpls_add_label_swap` whose `label` is the one the router before hands on. The last entry of a path leaves `out_label` out, so the packet reaches the router of the destination as plain IP. The Label table of each node says what it does with each label, and the gateway of every step is the next router's address on the link between the two. The way back is a path of its own. On a VyOS, an OpenWrt or a Linux router there are no labels by hand, so a path cannot cross one: it can end at one, with the label taken off before it. An XRd router hands a label on and takes it off, and puts none on a route, so a path crosses it or ends at it and starts at another router.

Labels by hand share the node's label table with what a protocol writes there. Pick them away from the ones a protocol uses, between 1000 and 9999 for instance.

## A route with more than one label does not get there

On an FRR router `labels` takes several, to send traffic through a router that is no neighbor: where segment routing runs, a router's label is its block's first plus its index, and the route lists the ones to go through, the last being the router the traffic is for. The first label is the outermost, the one the gateway reads, and each one after it is read by the router the label before led to. In the other order the packets are lost. A freeRtr router keeps one label on a route and refuses more, an XRd router refuses a label on a route, and a VyOS, an OpenWrt or a Linux router writes none.

Every label is four bytes more on the links of the core. The links toward the hosts declare a lower `mtu` in the topology to leave room for them.

## An action fails with "ospfd is not running"

The capability behind the action needs a daemon the FRR image starts only when its line in `/etc/frr/daemons` says `yes`, and the node was started without it (`ospfd=no` is the file's default). FRR does not start daemons on the fly, so the backend checks the daemon's vty socket before the actions of that capability and fails them with this message instead of a vtysh error. It happens on a node that sets its own `commands` without enabling the daemon: when a node sets none, `FRRRouterDriver` enables every daemon behind its capabilities at startup. Enable it in those `commands` (`sed -i 's/^ospfd=no/ospfd=yes/' /etc/frr/daemons` before FRR starts) or drop them, and restart or redeploy the node. `bfdd`, `vrrpd`, `pimd` and `ldpd` are one more case: the driver starts them since KubeNDT has BFD, VRRP, PIM and LDP, and a node keeps the startup command it was deployed with, so on a lab deployed before that their actions fail with "bfdd is not running", or "vrrpd is not running", until the node is deployed again.

## A host that joined a group gets nothing, or a ping to a group loses every echo

Read it from the receiver back to the source. **Group members** on the host's router lists the group on the interface of the host's LAN: if not, that interface has no `pim_add_interface`, which is also what runs IGMP on it. **Rendezvous points** reads the same address on every router, with an **Interface**: an empty one is a router with no route to it, and one router reads `yes` under **This router**, the one that holds the address on an interface that runs PIM. **PIM neighbors** on each router lists the next one on the way, both ends of a link with `pim_add_interface`.

What is sent has to carry a TTL of its own: a packet for a group leaves a host with 1 and stops at the first router, so `iperf -c <group> -u -T 8` and `ping -t 8 <group>`. The first datagrams of a first stream may be lost while the routers make its tree. A ping to a group reads every echo lost even when it arrives, since a host does not answer an echo sent to a group: **Multicast routes** on the routers counts its packets.

`multicast_join` that fails with `the receiver of ... did not start` is a toolbox image without iperf 2, an older one or one named in `KUBENDT_TOOLBOX_IMAGE`. A PIM action that fails with `pimd is not running` is a router deployed before KubeNDT had PIM, or an OpenWrt image pulled before then: deploy the node again, with the image pulled anew for OpenWrt.

A VyOS router lists `224.0.1.40` among the members its neighbours hear: it is the router itself, listening for a rendezvous point that announces itself.

## Two routers hold the address of a VRRP group at once

Each reads `Master` in its **VRRP groups** because it does not hear the other. Either the advertisements do not cross, the switch between them has no bridge with both ports, one of its ports is down or the link is shaped to a loss of 100%, or they are not taken: the routers of a group need the same `vrid` and the same `interval`, since version 2, the one FRR, VyOS and freeRtr routers speak here, drops an advertisement sent at another interval. A group made by hand in the router's own CLI in version 3 does not agree with one made by `vrrp_add_group` either.

`vrrp_add_group` on an FRR router fails with "no interface for the group could be made" when the worker's kernel has no `macvlan` module to load: the group answers from a macvlan on its interface, with the group's MAC. `modprobe macvlan` on the worker, and send the action again.

## `dhcp_client_enable` answers "no answer yet, still asking"

No DHCP server heard the host. The client stays and gets its address by itself once one answers, so look at the way to the server: the router has a pool for the subnet of the interface that faces the host (`dhcp_add_pool`, its **DHCP leases** list who holds what), a switch between them has a bridge with both ports, and no link on the way is down or shaped to a loss of 100%. The host's **DHCP client** shows `asking` until then and `bound` with what the lease brought after.

## A deploy, a modify or a configure is refused with `LINK_KIND_UNSUPPORTED`

A link of the request names a `kind` and this cluster cannot give a link a speed of its own. That needs KubeNDT Meshnet keeping the links (not the stock Meshnet, nor `KUBENDT_MESHNET_PATH=stock`) with a CRD whose link ends take that speed, which `GET /network/link-kinds` reports as `supported`. The answer names the links: take the `kind` out of them.

## An operation warns `link_kind_not_applied`, `shaping_above_link` or `link_bandwidth_not_set`

`link_kind_not_applied` means the link's kind is declared and the daemon had not shown its speed in place after five seconds, on the `peer_line_rate` of the other end's row; it is read like `shaping_not_applied` below. `shaping_above_link` is not a failure: the shaping on that end asks for more than its link's kind carries, so the link's speed is what the traffic gets. Lower the shaping's rate, or change the link's kind.

`link_bandwidth_not_set` means a router could not be told the speed of its links (on FRR, `vtysh` did not take the interface's `bandwidth`): the link carries its speed all the same, only the routing cost does not follow it. The next deploy, modify, restart or change of kind in the namespace tells it again. After a pod recovered with nobody asking there is no response to carry the warning: the backend's log has it (`Link bandwidth in <namespace>`).

## An operation warns `link_mtu_fragments`

A link between two workers has an MTU above what one of them carries without fragmenting. With KubeNDT Meshnet the link works all the same, the node splitting the tunnel's packets, at a cost in throughput and with losses on a network that drops fragments. The warning names each link, its MTU and the worker's value, which is the node's VXLAN source interface MTU minus 50 (70 over IPv6) and shows in the node's panel on the cluster page. Lower `KUBENDT_LINK_MTU` to the smallest of the workers' values, or the link's own `mtu` when it has one. Section 12 of the cluster guide has the jumbo case.

## A deploy or a modify warns `links_not_wired`

On the stock Meshnet a link has its two interfaces only once the plugin of one of its ends has run, so KubeNDT recreates an end of every link added between running pods and then checks, at most twice, that each interface is there. The warning says a link still lacks one after that: the change is applied and the lab is not whole. The backend's log names the links (`Heal: links with issues`); a Restart of one of their nodes runs the plugin again. A pod deployed with no link is one the stock Meshnet does not hold as alive, and KubeNDT recreates that end for its first link, since recreating the other would wire nothing.

## An operation warns `links_not_adopted`

An OpenWrt router keeps its interfaces in its own configuration, `/etc/config/network`, and takes in the ones of its links after every pass over them: a deploy, a modify, a restart. The warning says that step failed on the node it names, with what the node answered. Its links work, since their addresses are in the kernel, but `uci show network` may not list them, and an action on one of those interfaces takes it in then. The next operation on the namespace tries again.

## A deploy or a modify warns `meshnet_links_unsettled`

On a cluster running KubeNDT Meshnet the daemon wires and removes links live, and the deploy or the modify waits up to 20 seconds for the status of each Topology it touched to show them. The warning names the pod and what the daemon says, a plumbing error, a link in `failed`, a declared MTU not applied yet or, after a deploy, a link still waiting for its peer. The heal pass runs in its place unless the daemon named the cause, a failure it keeps trying on its own. `kubectl get topology -n <namespace> <pod> -o yaml` shows the same under `status`. `KUBENDT_MESHNET_PATH=stock` on the backend goes back to recreating pods to wire links.

## An operation warns `shaping_not_declared`, `shaping_not_applied` or `shaping_still_declared`, or a shaping reads back with an `error`

On a cluster running KubeNDT Meshnet the shaping of a link end goes into its Topology for the daemon to apply. `shaping_not_declared` (or the same text in a configure's errors) means the backend could not write it: the history holds it, the link is not shaped, and the next deploy, configure, modify or restart writes it again. An `error` in the readback of `GET /pods/tc` is the daemon's, when it could not apply what was declared; it keeps the last shaping it applied, and `kubectl get topology -n <namespace> <peer> -o yaml` shows the same under `status.links`.

`shaping_not_applied` (a warning of a deploy, a modify or a configure) means the shaping is declared and the daemon had not reported it in place after five seconds, on the `peer_shaping` of the other end's row. It usually lands later by itself: read it back, `applied` says when. If it never does, the Meshnet daemon on the other end's worker is not passing, or it is older than the installed CRD and does not report it (`GET /cluster/status` names the image each node runs).

`shaping_still_declared` (a warning of a configure) means an `add_qdisc` or a `del_qdisc` sent with `persist_history: false` acted in the pod while the end keeps the shaping its link declares, so both shape the traffic. An action that is not persisted never changes the declaration: send the `del_qdisc` without that option to take the declared shaping away.

## A modify warns `operations_forgotten`

Not a failure. A pod had operations configured on a link the modify removed (an address, a bridge port, a route through one of its subnets or that named its interface) and they went with the interface, so they are out of its history too. A router that holds its routes beyond the kernel, FRR in staticd and VyOS in its config, is told to let those go as well when it keeps running. A link added back, even with the same name, is a new interface: send the configure again for what is still wanted.

## A modify answers `did not come up as updated`

A node of its `update.nodes` did not become Ready with what the request gave it, so it is back as it was, with its configuration, and the rest of the request is applied (`not_updated` names the node). The message says why: an image the workers cannot pull, a command that ended, or a probe that did not pass in the driver's time. `pod_logs` has the end of what the node printed. Send the `update` again with the cause fixed, the other sections are already in.

## A modify warns `configuration_dropped`, `configuration_not_dropped` or `configuration_incomplete`

`configuration_dropped` is not a failure: the node has another driver, and what was configured with the old one went with it. The shaping of its links stays. Send the new driver's configuration. With `configuration_not_dropped` the cluster did not let the history go, so the operations of the old driver are still in it and fail at the next Restart, which drops them.

`configuration_incomplete` names an operation that worked before the `update` and fails after it, usually something the new image does not have. The rest of the configuration is on the node and the operation stays in its history, so going back to the image it had restores it. A Restart of the node drops it.

## A lab routes nothing for a while after a link's MTU changed

FRR starts an OSPF adjacency again when the MTU of its interface changes, so after a modify or a configure that changes it the routes through that link are gone until both ends are `Full` again, up to about 40 seconds. Nothing has to be sent again. A delay, a loss or a bandwidth changes no adjacency.

## A request answers 409 with the code `BEING_EDITED` or `EDIT_LOST`

`BEING_EDITED` means someone has the lab open to edit it, named in `edited_by`, and what changes it waits. It ends when they do, three minutes after their browser is gone, or when the namespace's owner or an admin ends it with **End the edit** under the bar of the lab, `DELETE /namespaces/edit/{namespace}` in the API. `EDIT_LOST` is for the edit itself: it went three minutes without being kept, or someone ended it. Open another and look at the lab before sending the change again, others may have changed it.

## A node shows a red dot though its pod runs, or an operation answers 409 naming a recovery

The pod was recreated by Kubernetes on its own and KubeNDT is putting its configuration back, or could not. While it does, a deploy, a modify or a clear of the namespace and a configure or a Restart of that pod answer 409 with `current_operation: recovery`; it ends in seconds, a VM node takes as long as its replay. A pod is also recreated when its container restarted in place and lost what it was told (FRR, Open vSwitch, a P4 switch, a VM), or when one of its interfaces was deleted inside it and made again by KubeNDT Meshnet, bare (its events say `its interface eth1 was made anew`), and after three such recreations in ten minutes it is left failed with `its container keeps restarting` or `its interfaces keep being made anew`: the node's logs say why the process dies. A red dot with `recovery failed` in the node's Status otherwise means it gave up after three tries: the tooltip, `recoveryError` in `GET /pods/{namespace}` and the pod's `RecoveryFailed` event say which operation could not be applied on a new pod, usually one that depended on something done in the pod by hand. A Restart of the node tries again and drops what still cannot be applied. `doc/FAILURE_MODEL.md` has the whole behaviour.

## A modify warns `interface_not_released` or `interface_not_attached`

On a cluster running KubeNDT Meshnet a modify that removes a link leaves its pods running, and a node that holds something of the interface beyond it lets it go then: a P4 switch its port and the veth pair behind it, an Open vSwitch switch its port, an FRR router what its daemons were told of the interface, a VyOS router the guest's NIC and its interface config, with the OSPF, OSPFv3, IS-IS and VRRP settings its config held for that interface. `interface_not_released` names the interfaces where that failed: the switch still lists the port (`p4_ports` reads it as `gone`), an Open vSwitch one attaches again an interface that comes back with that name, an FRR router gives it the settings of the one that went or still holds the routes the warning names, as a VyOS one may, and a VyOS guest still shows the interface, or its config still names it, in which case every later action of that protocol on the router fails with `Interface "ethN" does not exist`. That is what happens when the link carried the router's only IS-IS interface: VyOS does not let it go while IS-IS stays, the warning says so, and IS-IS takes no change there until it is removed (`isis_remove_router`) and set up again. A Restart of the node clears it too.

`interface_not_attached` is the other way round: a link added to a running VyOS router whose guest did not get a NIC for it. The backend's log has what `kubendt-hotplug` said in the pod. The pod's interface keeps its address and the rest of the node is untouched; a Restart of the node boots the guest with every link. What else in the guest's config names an interface that went, an OSPF network or a NAT rule, stays there as it does in an FRR router's.

## A `link_up` warns `interface_not_restored` or `link_address_not_set`

The interface is up. An interface set down loses its IPv6 addresses, its static neighbours and the routes through it, and `link_up` puts them back from the topology and the node's history; the warning names the one it could not, with what the node answered. The usual cause is a route whose gateway is on a network the interface no longer has, an address replaced or removed since. Send the action again, or remove it.

## A deploy warns `meshnet_unsupported`

The cluster runs a Meshnet this KubeNDT was not made for: KubeNDT Meshnet older than 1.0.0, a newer major of it, or an image that is neither the stock Meshnet (`networkop/meshnet`) nor KubeNDT Meshnet (`emigcm98/meshnet`). The deploy goes on. The cluster page names what runs. A mirror keeps its name as long as the image keeps the repository's path.

## A deploy or a modify warns `image_untested`

The node's image is not one its driver was tried with (`GET /drivers` lists them as `knownImages`). The operation goes on: the warning says the platform checked nothing on that image, not that it fails. Use the image the driver names, or try the node and, if it works, add the reference to the driver's list in `backend/drivers/drivers/`. An image each site builds (VyOS, EXOS, XRd, listed under `localhost/`) is known by its last name and its tag, so it may sit in a registry of your own.

## A deploy or a modify warns `image_not_on_workers`

The node's image is one each site builds (`localhost/...`), and a worker the node may land on does not report having it. No registry carries such an image: build it from the folder the warning names, under `deploy/custom_images/`, and import it on every worker, or push it to a [private registry](USERS.md#private-registries) and name it from there. The operation goes on, since a worker lists only its largest images and may have one it does not list. A pod that lands on a worker without it stays in `ErrImagePull`.

## A deploy or a modify is refused with `REGISTRY_REFUSED`

The image is of a private registry the namespace may not use. An admin gives access to the namespace, or to the account that owns it, under **Private registries** in the Settings page. An account uses a registry in the namespaces it owns, so a guest who deploys in someone else's counts as its owner. See [USERS.md](USERS.md#private-registries).

## A deploy or a modify is refused with `EXTERNAL_REFUSED`

The topology links a node to the external network, which is turned off in this namespace. An admin turns it on in the namespace's **Options**, or the link comes out of the topology. See [USERS.md](USERS.md#the-external-network).

## A configure warns `configuration_not_tidied`

The actions ran and what they took away is gone. What did not go is the second step on a VyOS node, the commit that deletes the config nodes those actions left empty, such as a static route with no next hop. They change nothing of how the router forwards. The detail carries VyOS's own words, and the next configure that takes something back tries again.

## A configure is refused with `CONFIGURATION_OFF`

The owner of the namespace turned configuring through KubeNDT off, so a driver's action or a custom command is refused to everybody, and the whole request with it. The nodes are configured on their own command lines, or the owner turns it on in the namespace's **Options**. See [USERS.md](USERS.md#configuring-through-kubendt).

## A deploy fails with `ErrImagePull` or `ImagePullBackOff`

The worker could not get the image, and the message is the registry's. `not found` is a wrong name or tag. `unauthorized`, `denied` or `insufficient_scope` is a credential: the image is of a private registry nobody added, or of one whose token expired or does not cover that path, which **Check** on its row says. `x509` is a certificate the worker's containerd does not trust. An image imported on the workers by hand (`localhost/...`) has to be on the one the pod runs on.

An imported image that is on the worker and still fails, with `https://localhost/...` in the message, was pulled there from a private registry as well. Since Kubernetes 1.35 the kubelet asks for the credential of whatever it pulled with one, and it goes by the image and not by its name. Use the registry's name in the topology.

## Reading the backend's log

Admins read it in the cluster page's Logs tab, which follows it, filters it by level and searches it. It is the last 5000 lines the backend kept in memory since it started, so what came before a restart is in the container's own log (`kubectl logs`, `docker logs`). `KUBENDT_LOG_LEVEL=debug`, also in the settings, adds every request and a line per link and per operation.

## Backend changes not reflected during development

- Make sure you are running `go run .` directly and not a stale binary.
- If you are using a file watcher (e.g. `air`), ensure `.air.toml` points to the correct entry point.
- After adding or changing routes, regenerate Swagger docs:

```bash
go run github.com/swaggo/swag/cmd/swag@v1.16.6 init -g main.go
```

## The UI says KubeNDT or the cluster is not answering

"KubeNDT is not answering" is the UI not getting an answer from the backend: its container or pod is stopped or starting, or `BACKEND_HOST` names nothing the UI's DNS server knows (`/api/healthz` then answers 502 from nginx). "The cluster is not answering" is the backend up and the Kubernetes API silent: `/api/readyz` says `checks.kubernetes: unreachable` and the backend's log has the error of its last try, as a rule a kubeconfig whose server address the backend's container cannot reach. Both pages ask again by themselves. While the backend waits for a cluster that has not answered since it started nobody can sign in, the accounts live there.

## A deploy or a modify answers 504, `Backend error (504)` in the UI

A proxy between the browser and the backend gave up before the operation ended. A deploy, a modify and a Restart answer when their pods are Ready, which takes minutes with VMs or with images still to be pulled. The operation goes on in the backend and only its answer is lost: the pods show how it goes, and another deploy or modify of that namespace is a 409 until it ends.

Give your proxy a read timeout longer than your slowest lab, `proxy_read_timeout 1800s;` in nginx, whose own default is 60 seconds. The nginx of the UI's image waits that long since 1.23.0 and five minutes before it.

## The admin password from the environment is refused

`KUBENDT_ADMIN_PASSWORD` only sets the owner's password on a cluster with no owner yet, so on one where KubeNDT has run the owner's own password stands, and the backend's log says the variable was ignored. Sign in with that password, or reset it: delete the Secret `kubendt-user-admin` of the system namespace and restart the backend, which then takes the variable.

## A sign-in with the provider does not get in

The login page says why when the browser comes back to it, and the backend's log has the provider's own words.

- The provider shows a redirect error and the browser stays there: the redirect address registered in it is not `KUBENDT_OIDC_REDIRECT_URL` to the letter.
- "The provider did not sign you in", before its login shows: it refused the request. Its client for KubeNDT does not allow the authorization code flow, which in authentik is one of the provider's grant types.
- "The sign-in did not go through": the backend could not finish it with the provider. The issuer address does not serve `/.well-known/openid-configuration` to the backend, the client secret is not the provider's, or the provider signs its tokens with the secret because it has no signing key.
- "Your username at the provider is not one KubeNDT can use": it has capitals, dots or an `@`. Name another claim with `KUBENDT_OIDC_USERNAME_CLAIM`, or have the provider send a name that fits.
- "An account with your username signs in with a password here": an admin moves it to the provider from its card on the Accounts page.
- "The account with your username belongs to another identity of the provider": it was first used by another of the provider's users, or the provider changed. Moved to a password and back to the provider, the account goes to whoever signs in next under its name.
- "Your account is not in the group that may use KubeNDT", for someone who is: the backend's log lists the groups the provider sent. With none, the provider does not send them in the claim `KUBENDT_OIDC_GROUPS_CLAIM` names, which authentik does with the `profile` scope. With others, the group's name in the settings is not the provider's to the letter.

## CORS issues from frontend

- Check `CORS_ALLOWED_ORIGINS` matches frontend origin.
- In reverse-proxy same-origin deployments, CORS is usually unnecessary.

## Heal pass loops or failed pods

- Check pod logs:

```bash
kubectl logs -n <namespace> <pod-name>
```

- Verify driver registry endpoint:

```bash
curl -H "Authorization: Bearer <token>" http://localhost:8080/drivers
```

- Check Meshnet controller logs:

```bash
kubectl -n meshnet logs ds/meshnet
```

## QEMU-based nodes fail to start

- Verify KVM modules:

```bash
lsmod | grep kvm
```

- Verify device availability:

```bash
ls -la /dev/kvm /dev/net/tun
```

- Ensure privileged/security settings required by the image are present.
- Review platform-specific image docs under `deploy/custom_images/`.

## "exec timeout after Xs" during network-configure or modify

Symptom: backend logs show `WARN  Exec TIMEOUT executor='...' pod='...' ns='...' after 30s cmd=...` and one or more actions (`replace_ip`, `enable_snat`, `ospf_*`, etc.) are reported as failed in the result dialog. Frequently the changes are visible inside the pod afterwards, the command just took longer than the deadline.

This is the global in-pod exec deadline. It bounds every single `kubectl exec` and every `ssh_qemu` into a QEMU guest. Since the consecutive Linux actions of a pod in a configure or a replay run as one exec, the deadline covers that whole script, not each action on its own. For QEMU-based pods, a single batched VyOS commit can legitimately take 10-20s the first time after the guest boots, when configd caches are cold.

- Default is **30 seconds**, dimensioned for first-boot VyOS commits with many subsystems touched (interfaces, NAT, OSPF, DNS, firewall).
- If your cluster is slow, the K8s API server is under pressure, or your guest images take longer to apply config, raise it via the `KUBECTL_EXEC_TIMEOUT_SECONDS` env var on the backend. Values of 45-60s are reasonable on shared lab clusters.
- The backend also logs `WARN  Slow exec ...` when a command succeeds but eats more than 70% of the deadline. Watch those: if you see them frequently, raise the timeout before they start tripping.
- The SSH layer used by `ssh_qemu` detects dead sessions independently within ~14s (ConnectTimeout 5 + ServerAliveInterval 3 × ServerAliveCountMax 3), so raising this deadline does not delay real failure detection. It only gives more room to genuinely-long commands. Note that `ssh_qemu` multiplexes connections (ControlMaster/ControlPersist), so only the first command after a quiet period pays the SSH handshake.
