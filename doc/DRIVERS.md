# Writing a driver

A driver is what KubeNDT knows about one kind of node: the commands behind each action, where they run, what the pod needs and what the node offers. A folder of its own under `backend/drivers/drivers/`, a Go package with as many files as it needs, registered once in `backend/drivers/register_all.go`. Everything else asks the driver: the pod spec builder, the action pipeline, the tools, the shells, `GET /drivers` and the pod listing. The frontend knows no driver by name, it reads what the backend publishes.

## The minimum

A driver is a struct with a name and a type, the capabilities its type requires, and an executor when its commands do not run as plain argv in the pod.

```go
// backend/drivers/drivers/acme/acme.go
package acme

import (
	"kubendt/capabilities"
	drivers_meta "kubendt/drivers/meta"
)

type AcmeRouterDriver struct {
	drivers_meta.Meta
	capabilities.L2Base
	capabilities.L3Base
	capabilities.NATBase
}

func NewAcmeRouterDriver() *AcmeRouterDriver {
	return &AcmeRouterDriver{Meta: drivers_meta.NewMeta("AcmeRouterDriver", "router")}
}

var _ capabilities.L2Capable = (*AcmeRouterDriver)(nil)
var _ capabilities.L3Capable = (*AcmeRouterDriver)(nil)
var _ capabilities.NATCapable = (*AcmeRouterDriver)(nil)
```

- **Name and type.** `drivers_meta.NewMeta(name, type)`, with type `host`, `switch` or `router`. The name is what a topology's `driver` field takes, what the pod's `kubendt/driver` label carries and what the history of a node keeps, so it stays once labs use it.
- **Capabilities.** The registry enforces a minimum per type and panics at startup otherwise: every driver implements `L2Capable`, hosts and routers `L3Capable`, switches `SwitchCapable`. More is welcome, `VLANCapable`, `SubinterfaceCapable`, `LoopbackCapable`, `STPCapable`, `OpenFlowCapable`, `P4Capable`, `NATCapable`, `NAT64Capable`, `OSPFCapable`, `OSPF6Capable`, `RIPCapable`, `BGPCapable`, `ISISCapable`, `BFDCapable`, `RouterAdvertCapable`, `VRRPCapable`, `DHCPServerCapable`, `DNSServerCapable`, `DHCPClientCapable`, `WireGuardCapable`, `GRECapable`, `VXLANCapable`, `PIMCapable`, `MulticastReceiverCapable`, `FirewallCapable`, `SDNControllerCapable`, `MPLSCapable`, `StaticLabelCapable`, `LDPCapable`, `SegmentRoutingCapable`, `TrafficEngineeringCapable`, `PCECapable` and `SRPolicyCapable` exist today. Embed the bases in `backend/capabilities` (`L2Base`, `L3Base`, `SwitchBase`, `VLANBase`, `SubinterfaceBase`, `LoopbackBase`, `GREBase`, `VXLANBase`, `STPBase`, `NATBase`, `NAT64Base`, `FirewallBase`, `DHCPClientBase`, `MulticastReceiverBase`) to get the Linux commands, iproute2, iptables and bridge tools, and override the methods the node does differently, as `FRRRouterDriver` does with the routes, which go through staticd in vtysh so they are in the running-config; or implement the interfaces from scratch when the node has a CLI of its own, as `VyOSRouterDriver` does. A node that is another one underneath embeds its driver whole and writes over what differs: `OpenWrtRouterDriver` is `FRRRouterDriver` with its own start, readiness and image, and with its addresses, VLAN subinterfaces and bridges written to OpenWrt's configuration, where the FRR router sets them in the kernel. Such a driver carries every method of the one inside it, so it says which capabilities it does not offer with `actions.Decliner` (`Declines(capability)`): OpenWrt leaves out VLAN filtering and spanning tree, which its bridges cannot keep, and GRE, VXLAN and the MPLS capabilities too. A driver that offers a capability short of an action its node has no way to do names it with `actions.ActionDecliner` (`DeclinesAction(type)`, the reason a request for it is answered with): freeRtr has no route that discards, so it leaves the blackhole route out of `L3Capable`. A method returns the command rows for one action, `[][]string`; the actions themselves, their parameters, validation and the state they set or clear (what the history keeps the last word on) are declared once per capability in `backend/capabilities/*.go` and apply to every driver that satisfies the interface.
- **Executor.** By default a command row is an argv run with `kubectl exec` in the pod's main container. A node whose commands are lines of a CLI, or a batch through an API, names its executor: embed `executor.ExecutorMeta` with `executor.NewExecutorMeta(name)`. An executor is a `KubectlBase` built with `NewKubectlBase(name, prefix, dispatch)` and registered with `MustRegister` in an `init` of `backend/executor`; it may implement `CommandKinder` when it takes one line or a batch instead of argv, and join `BatchableExecutors` when consecutive actions can go in one call. `backend/executor/vyos.go` has the five of VyOS, and `backend/executor/freertr.go` the two of freeRtr, which reach the router's own HTTP API from inside the pod and read its reply for what it refused.
- **Register.** One line in `RegisterAllDrivers`: `drivers_registry.Register(acme.NewAcmeRouterDriver)`, with the import of its package. `DefaultDriverByType` names the driver a node gets when the topology sets none.
- **On its own.** A driver's package imports no other driver's, unless it is built on one whole, as OpenWrt is on FRR's. What two drivers share goes to `capabilities` or `executor`.

## What the platform asks a driver

Everything beyond the minimum is an optional interface, in `backend/drivers/meta` but for the few named after the table. Implement what the node has, say nothing about the rest, and add a `var _ Interface = (*Driver)(nil)` line per interface so the compiler keeps it true.

| Interface | Method | When it is missing | Today |
| --- | --- | --- | --- |
| `RuntimeProvider` | `Runtime() string` | A container node | VyOS, EXOS |
| `GuestDataplaneProvider` | `GuestDataplane() bool` | A container's interfaces and addresses are the ones in its pod's kernel | freeRtr, XRd |
| `DeviceProvider` | `Devices() []string` | No host devices | VyOS, EXOS |
| `ShellProvider` | `Shells() []ShellSpec` | The pod shell, plus the toolbox shell on a container and the serial console on a VM | FRR, VyOS, freeRtr, XRd |
| `ConsoleProvider` | `Console() bool` | A container has no console to attach to | XRd |
| `GuestToolProvider` | `GuestWrapper() []string`, `GuestTools() []string` | A container runs every tool in its toolbox; a VM offers none | VyOS |
| `InterfaceNameConstrainer` | `InterfaceNameConstraints()` | The kernel's rules only | VyOS, EXOS, freeRtr, XRd |
| `ReadinessProbeProvider` | `ReadinessProbeCommands()` | No probe, a plain node is Ready when its container runs | FRR, OpenWrt, OVS, VyOS, EXOS, Faucet, P4, freeRtr, XRd |
| `EffectiveInterfaceInspector`, `EffectiveSingleInterfaceInspector`, `EffectiveInterfaceStateInspector` | `GetEffectiveInterfaces`, `GetEffectiveInterface`, `GetEffectiveInterfaceStates` | The pod's own `ip a` and link states | VyOS, freeRtr, XRd, EXOS (the list and the states) |
| `SNATInterfaceInspector` | `GetSNATInterfaces(ns, pod)` | The namespace summary marks no way out on the node | VyOS, OpenWrt, and the Linux and FRR routers through `NATBase` |
| `GuestInterfaceMapper` | `GuestInterface(ns, pod, iface)` | Interface names reach the actions as the pod names them | EXOS, freeRtr |
| `KnownImagesProvider` | `KnownImages()` | Any image deploys quietly | FRR, OpenWrt, VyOS, OVS, EXOS, Faucet, P4, freeRtr, XRd, Linux switch and router |
| `ImageSourceProvider` | `ImageSource()` | The image comes from a registry and nothing more is said of it | VyOS, EXOS, XRd |
| `LinkAdopter` | `AdoptLinks(ifaces)` | The links' addresses live in the pod's interfaces and nowhere else | OpenWrt |
| `NodeReader` | `ReadsNode(action)`, `CommandsFromNode(ns, pod, action)` | An action's commands are the ones its capability method returns | freeRtr, XRd |
| `StartupCommandsProvider` | `StartupCommands() []string` | The node runs its image's entrypoint | FRR, OpenWrt |
| `CapabilityPrecondition` | `CapabilityPrecondition(capability, action)` | An action runs with no check before it | FRR |
| `GuestMTUSetter` | `GuestMTUCommands(iface, mtu)` | The MTU pass writes the pod's interfaces and nothing inside the node | VyOS, EXOS, freeRtr, XRd |
| `LiveLinksProvider`, `LiveLinksProber` | `TakesLinksLive() bool`, `LiveLinksProbe() []string` | A container takes a link while it runs, a guest is recreated | VyOS |
| `InterfaceAttacher` | `AttachInterface(iface)` | Nothing to do for an interface that appears on a running node | FRR, VyOS |
| `InterfaceReleaser` | `ReleaseInterface(iface)` | Nothing to let go when a link leaves a running node | Host, FRR, OpenWrt, OVS, P4, VyOS |
| `InterfaceForgetter` | `ForgetInterfaceCommands(ns, pod, ifaces)` | No setting names an interface from outside it | VyOS |
| `StaticRouteKeeper` | `KeepsStaticRoutes() bool` | Static routes go with their interface | FRR, VyOS, freeRtr |
| `PortSettingsKeeper` | `KeepsPortSettings() bool` | A port's VLAN and spanning tree settings go with its bridge | EXOS |
| `LeftoverSweeper` | `LeavesLeftovers(action)`, `LeftoverCommands(ns, pod, action)` | An action leaves nothing its own commands cannot name | VyOS |
| `Tidier` | `TidyCommands(ns, pod)` | The node keeps nothing of what was taken away from it | VyOS |
| `RestartKeeper` | `KeepsStateOnRestart() bool` | A container restarted in place lost what was applied | Host, Linux switch and router |
| `LinkBandwidthSetter` | `LinkBandwidthCommands(kbit)` | The node is not told the speed of its links | FRR |
| `PodBoundPlanner` | `PlansFromPod() bool` | The driver plans without a pod and has expected plans | None |

What each one feeds:

- **Runtime** is the one declaration that turns a node into a VM: the pod gets `/dev/kvm` through `Devices`, privileged mode, stdin and a TTY, the interface-count ConfigMap and the `kubendt/runtime: qemu` label, and from then on the shells, the tools and the summary treat it as a guest. The backend reads that label in one place, `helpers.RuntimeOf`.
- **GuestDataplane** is for a container that forwards in a system of its own, a router process that reads the pod's interfaces for itself, so the pod's kernel holds none of its addresses. Such a node is a guest as a VM is, without being one: its entrypoint gets the links' MTU and extra addresses in `KUBENDT_LINK_MTU` and `KUBENDT_LINK_ADDRESSES` and the number of interfaces to wait for under `/etc/kubendt/iface-counts/`, the MTU and address pass goes through its `GuestMTUSetter`, its tools are the ones its `GuestToolProvider` declares, it has no toolbox shell, and it is recreated on a link change unless it says it takes links live. It keeps a container's runtime, with no `/dev/kvm` and no serial console. A VM is a guest by its runtime and does not implement this.
- **Devices** are host paths added to every pod of the driver unless the topology lists them already.
- **Shells** are what the node menu offers under Shell besides the pod shell (a container's toolbox shell is listed with them and shown among the Tools): a mode, a label, the argv exec'd with a TTY and, for a console a plain `exit` does not leave (VyOS in configure mode), what is typed before it when the window closes. The pod listing publishes them as `shells` and `GET /shell/ws?mode=` takes any of them.
- **Console** is for a container whose terminal is its node's own console, with the node's login, as a VM's serial port is: its pods carry `kubendt/shell-mode: serial`, the menu offers the serial console and `mode=auto` opens it. A topology asks the same of any node with `shellMode: serial`.
- **GuestTools** says which of the platform's tools the guest image ships, `trace` and `iperf`, and `GuestWrapper` how an argv gets into the guest (`ssh_qemu sudo` on VyOS, a script the image's entrypoint creates). The pod listing and `GET /drivers` publish `tools`; the menus show a missing one dimmed with the reason.
- **InterfaceNameConstraints** are checked at deploy and modify, so a name the node's configuration schema would reject fails before anything is wired. A node that names its interfaces its own way gives a `Template` and its first number too, `Gi0-0-0-%d` from 0 on XRd, `ethernet%d` from 1 on freeRtr and `port%d` from 1 to 12 on EXOS, whose link ends carry the node's own names: `GET /drivers` and the pod listing publish them, the editor gives a new link the next free one from them, and the action samples of the catalogue and of the expected plans take them where they say `ethN`.
- **ReadinessProbeCommands** is what Ready means for the node: a VM is Ready when the backend can reach the guest, a router when its daemons answer. The wait for Ready covers the probe's own budget (initial delay plus period times failure threshold, with a margin) when it is longer than the platform's default, so a slow guest declares its boot time here.
- **StartupCommands** is what the node runs when its spec names no `commands`, for a driver tied to an image that needs preparing before the actions work: FRR enables the daemons behind its capabilities, creates the two files vtysh expects and execs the image's own start, so a router on the stock image is four lines of topology. A node with `commands` keeps them, and drivers for images that work as they come declare nothing: such a node runs its image's entrypoint with a tty and an open stdin, which is what keeps an interactive shell up.
- **CapabilityPrecondition** is what a capability needs on the pod before its actions run, a daemon up for instance: a command that exits 0 when the need is met and the message the actions fail with otherwise, checked inside the pod's batch at no extra exec. FRR asks for `ospfd.vty` before any OSPF action, so a router started with `ospfd=no` says what to enable instead of failing in vtysh.
- **The inspectors** replace the pod-side reads where the dataplane lives elsewhere: the interface list and states of the node panel, the NAT interface of the summary.
- **GuestInterface** renames interface parameters before an action runs, for a dataplane that calls the pod's interface something else (`port3` is port `3` on EXOS), or refuses a name the node does not take. What runs in the pod whatever the driver, traffic control and `custom`, keeps the pod's names.
- **KnownImages** are the references, by tag or digest, the driver was tried with: a node on any other deploys with an `image_untested` warning that names them, never a refusal, since another image may well work. An image each site builds for itself is declared under `localhost/` and is known by its last name and its tag wherever the site keeps it, a registry of its own included. A host declares none.
- **ImageSource** is for a driver whose image each site builds: `Built`, the folder of `deploy/custom_images/` it is built from, and `Terms`, a line on whose software it is when it is not KubeNDT's to hand out. `GET /drivers` lists both, a node on such an image that a worker does not report having deploys with an `image_not_on_workers` warning that names the folder, and the editor shows the terms where the image is chosen. A test holds every driver with a `localhost/` image to it.
- **NodeReader** is for a node that keeps one value where an action names one of several: freeRtr gives an interface one address of its own per family and hangs the rest from it, tells a static route apart by more than its gateway and writes its name servers as one list. `ReadsNode` says which actions depend on what the node holds, without touching it, and `CommandsFromNode` builds their commands from a read of the node when the action's turn comes, so what ran ahead of it in the same request is in what it sees. They replace the planned ones, which stand for a node that holds nothing and are what the catalogue shows. No command means the node already holds what was asked, and an error refuses that action alone.
- **AdoptLinks** is run after the link pass on a container whose node keeps its interfaces in a configuration of its own, with the pod's link interfaces: the commands that take them into that configuration as the kernel holds them, the addresses the links declare included. OpenWrt writes a section of `/etc/config/network` for each one that is not the port of a bridge. A failure is a `links_not_adopted` warning.

Some sit next to a capability rather than in `drivers/meta`: `DefaultRoute6Remover` (`RemoveDefaultRoute6()`), which `remove_default_route` with `family: 6` needs, `MACSetter` (`SetMAC(iface, mac)`), which `set_mac` needs, `VRRPGroupKeeper` (`KeepsVRRPGroups()`), for a router that answers for a VRRP group from the interface itself, as freeRtr does, and `StaticRouteMonitor` and `DefaultRouteMonitor`, the BFD side of a static and a default route. `L3Base` has the first and `L2Base` the second, so a driver embedding them gets them for free, and a driver without one fails the action with a message instead of leaving it out (EXOS has no MAC per port).

## Inspections

An inspection is a live read of a node, rows with declared columns, never written to the history: the interfaces with their addresses, bridge and VLAN parent, the routing table, the neighbour table, NAT rules, a switch's MAC table, its port to VLAN table, its spanning tree bridges and ports and, on Open vSwitch, its OpenFlow bridges and flows, OSPF and OSPFv3 neighbours and interfaces, RIP routes, the BGP summary and table, IS-IS neighbours, BFD peers, the router advertisements of each interface, the VRRP groups. They are declared once in `backend/capabilities/inspect.go` with `actions.RegisterInspections`, listed under the capability they belong to, and a driver offers one by implementing its inspector interface (`InterfaceInspector`, `RouteInspector`, `OSPFInspector`, `BGPInspector`, ...), which need not be the capability's own. `interfaces` sits under `L2Capable`, so every driver on the Linux bases offers it. The bases give the Linux reads, parsed from the text of `ip`, `bridge` and `iptables` so BusyBox and iproute2 both do, through the toolbox when the image lacks the tool. FRR reads vtysh in JSON, and VyOS runs the same vtysh inside its guest, so a driver on FRR implements `VtyshRunner` (one method, how to run a vtysh command on the node) and delegates to the shared `capabilities.FRR*` reads. `GET /drivers` publishes the inspections of every capability with their columns, and `GET /pods/inspect/{namespace}/{pod}?what=<id>` runs one; without `what` it lists what the pod's driver offers.

## Where a tool runs

Capture, interface counters and traffic control watch the wire: they run in the pod on the link's interface, or on its `tapN` for a VM, whatever the driver. The Linux actions of the base capabilities (`ip`, `bridge`, `iptables`, `conntrack`, `tayga`, the DHCP client `udhcpc`, a multicast receiver's `iperf`) and the platform's own reads run in the pod's main container when the image ships the tool and in the toolbox when it does not (`bridge`, and an `ip` call with bridge options or one that makes a GRE or a VXLAN device, are decided on their own, since busybox ships an `ip` that has none of them), so a driver that embeds the bases works on any image that stays running; what touches the node's own filesystem (the DNS actions on its resolv.conf) or runs through the driver's CLI (`vtysh`) is the image's. The trace and the throughput test send traffic from the node's addresses, so they need its IP stack: a container node runs them in its toolbox, the ephemeral container the backend injects, and a VM node runs them inside the guest through `GuestToolProvider`. A VM driver that declares nothing offers neither, nor does a container that forwards for itself, as freeRtr or XRd, and the menus say so instead of failing. `helpers.ToolRunner` is the one place that decides.

A guest that declares `trace` ships `traceroute`, `tcptraceroute` for the tcp method and `mtr` with `--json`. One that declares `iperf` ships iperf3 3.17 or later, for `--json-stream`. The toolbox images already do; a guest image is the driver author's to build. The VyOS build shows the pattern: a static iperf3 built in a stage of `Dockerfile.kubendt` and uploaded into the guest's overlay by `customize-qcow2.sh`, since the version VyOS ships is too old; see `deploy/custom_images/vyos/README-vyos.md`.

## A new capability or action

A driver may need something the catalogue lacks. A capability is an interface in `backend/capabilities` with one method per action, a base with the Linux commands when Linux has them, and its declaration next to it in an `init` with `actions.Register`: the capability's id, family, label and description, then its actions. Dispatch, validation, `GET /drivers` and the Catalog come from that declaration.

An action's parameters are fields of `types.ActionEntry` with their JSON names, each with a `Param` in `backend/actions/params.go`. Its `actions.Action` entry names the type, the label, the parameters, the state it sets or clears with the key that tells two pieces of it apart, and the method that builds its commands. It needs a sample in `backend/helpers/action_samples.json`, which the Catalog shows and the expected plans run.

A parameter that takes one of a few words or a number in a range says so where the action is declared, `actions.NetworkType.OneOf(OSPFNetworkTypes...)` or `actions.Cost.Between(1, 65535)`, and `Hinted` adds a line on what the value means. Validation holds requests to it and `GET /drivers` gives it with the parameter, so the action's code only checks what relates two fields. A set the driver decides, as a bridge's spanning tree modes, is `OneOfDriver`.

An action that writes a state is taken back by the one that clears it: the registry pairs them by the state and the key both name and builds the undo from the action's own fields, which `GET /drivers` gives as `undo`. When those fields do not say it, as the family of a default route that is in its gateway, the action builds it itself with `Undo`. A test holds every setter to an undo that validates, names the same piece of state and plans on each driver that takes it, or to the short list of what is replaced and never removed.

An undo takes back every line its action wrote: a profile line set beside a switch goes with the switch, and so does a setting that action alone writes, as the protocols of a controller. What an action turns on so that the node takes it, and others of its kind share, is left on: the process a first network starts, VLAN filtering on a bridge, MPLS in the kernel. A node with nothing left in its history may so hold an empty `router ospf` until its pod starts again.

`Tidier` is for a node that keeps what only it can tell once an undo ran: VyOS leaves in its config the node a delete emptied, `protocols static route 10.1.0.0/16` with no next hop. Its commands go once, through the driver's executor, after the last action of a configure that took something back. The VyOS driver lists the nodes that say nothing when empty and deletes the ones it finds, a protocol with them when only what the driver itself wrote is left, and leaves the ones an action makes empty on purpose.

## Tests and the rest

- `go test ./drivers/...` runs the contract test: the registry refuses a driver that lacks the capabilities of its type.
- The expected plans pin what every driver sends for every action. Add the driver to `plannedDrivers` in `backend/helpers/action_plan_test.go`, run `go test ./helpers -run TestActionPlans -update`, and review the new `backend/helpers/testdata/plans/<Driver>.json` before committing it: those rows are what the pods will receive. A driver whose plan needs the cluster says so with `PodBoundPlanner` and stays out of that list. None does today.
- `GET /drivers` shows the result, and the Catalog of the UI (from the Home header) reads it two ways. By driver (`/drivers/<name>`): capabilities with their actions, parameters and reads, each action with the commands it runs for the sample parameters of `action_samples.json`, the executor, the naming rules, the images tried, the tools and the shells. By capability (`/drivers/capabilities/<id>`): the drivers that implement it and what each one runs for the same sample, and a table of every capability against every driver. Both list capabilities under their family (interfaces and addressing, switching, routing protocols, MPLS and segment routing, LAN services, NAT and firewall, VPN and tunnels, SDN and programmable, and what runs on every node), which `GET /drivers` gives with each capability and as a list in that order. A new driver or capability shows up in both with nothing to add in the frontend.
- A driver that ships with an image gets an example under `deploy/examples/`, or extends one, and a block in `experiments/regression.py`, which is the release gate.
- A line in `CHANGELOG.md` under `Added`.

## Checklist

1. Struct with `Meta`, the bases or the capability interfaces of its type, `ExecutorMeta` when needed.
2. The optional interfaces the node really has, each with its compile-time assertion.
3. Registered in `RegisterAllDrivers`.
4. Expected plans generated and reviewed.
5. Example, regression block and CHANGELOG line.
