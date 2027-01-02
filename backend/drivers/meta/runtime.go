package drivers_meta

import "kubendt/types"

// Runtime constants identify the execution model a driver expects for its
// pods. Drivers that don't implement RuntimeProvider are assumed to run as
// regular Linux processes inside the container.
const (
	RuntimeNative = "native"
	RuntimeQEMU   = "qemu"
)

// RuntimeProvider is implemented by drivers whose pods run on something other
// than a plain Linux container. VyOS for example boots a full guest VM via
// QEMU/KVM. The runtime declared here is the source of truth used by the
// scheduler and pod-spec builder, so users no longer need to flag pods as
// qemu in their topology JSON.
type RuntimeProvider interface {
	Runtime() string
}

// GuestDataplaneProvider is implemented by a driver whose node forwards in a
// system of its own while it runs as a plain container, a router process
// that reads the pod's interfaces for itself. The pod's kernel then holds
// none of the node's addresses, as with a guest VM, which need not say so.
type GuestDataplaneProvider interface {
	GuestDataplane() bool
}

// IsGuestVM says whether a node of the driver is a guest VM.
func IsGuestVM(driver any) bool {
	rp, ok := driver.(RuntimeProvider)
	return ok && rp.Runtime() == RuntimeQEMU
}

// IsGuest says whether a node of the driver has a dataplane of its own: a
// guest VM, or a container that declares one.
func IsGuest(driver any) bool {
	if IsGuestVM(driver) {
		return true
	}
	p, ok := driver.(GuestDataplaneProvider)
	return ok && p.GuestDataplane()
}

// LiveLinksProvider is implemented by a driver that says for itself whether
// its nodes work with a link added or removed while they run: a container
// that binds its interfaces when it starts does not, and a guest does only
// when its image can give the running guest the interface.
type LiveLinksProvider interface {
	TakesLinksLive() bool
}

// LiveLinksProber is implemented by a driver whose nodes take links live
// only on an image that can: the command, run in the pod, that succeeds
// when this one does. An older image fails it and the node is recreated.
type LiveLinksProber interface {
	LiveLinksProbe() []string
}

// InterfaceAttacher is implemented by a driver that has something to do for
// an interface that appears while its node runs, as a guest VM does to get a
// NIC for it.
type InterfaceAttacher interface {
	AttachInterface(iface string) [][]string
}

// TakesLinksLive says whether a node of the driver works with a link added or
// removed while it runs.
func TakesLinksLive(driver any) bool {
	if p, ok := driver.(LiveLinksProvider); ok {
		return p.TakesLinksLive()
	}
	return !IsGuest(driver)
}

// LinkAdopter is implemented by a driver whose node keeps its interfaces in a
// configuration of its own while they live in the pod, as a container with
// a config system does: once the link pass has set what the links declare on
// the pod's interfaces, the node takes them in as they stand.
type LinkAdopter interface {
	AdoptLinks(ifaces []string) [][]string
}

// InterfaceReleaser is implemented by a driver that holds something of an
// interface beyond it, a P4 switch's port or a guest VM's NIC, which it has
// to let go when the interface's link is removed from a running node.
type InterfaceReleaser interface {
	ReleaseInterface(iface string) [][]string
}

// StaticRouteKeeper is implemented by a driver whose node holds its static
// routes beyond the kernel's table, in a routing daemon or a guest's config,
// where they outlive the link they went through. A route the history forgets
// with a removed link is then taken out of a node that keeps running.
type StaticRouteKeeper interface {
	KeepsStaticRoutes() bool
}

// KeepsStaticRoutes says whether a node of the driver holds static routes
// that do not go with their interface.
func KeepsStaticRoutes(driver any) bool {
	k, ok := driver.(StaticRouteKeeper)
	return ok && k.KeepsStaticRoutes()
}

// PortSettingsKeeper is implemented by a driver whose ports hold their VLANs
// and spanning tree settings themselves, not as ports of a bridge. They stay
// when the port leaves a bridge or the bridge goes, and the history with them.
type PortSettingsKeeper interface {
	KeepsPortSettings() bool
}

// KeepsPortSettings says whether a port of the driver keeps its settings out
// of a bridge.
func KeepsPortSettings(driver any) bool {
	k, ok := driver.(PortSettingsKeeper)
	return ok && k.KeepsPortSettings()
}

// LeftoverSweeper is implemented by a driver whose node keeps, past an
// action, what the action's own commands cannot name and only the node
// can tell: a guest's config with the policies of the neighbours a BGP
// process had when it stops. The commands go after the action's, through its
// executor, and the node is read when the action's turn comes, so what ran
// ahead of it in the same request or replay is in what they see: the action
// starts a batch of its own. LeavesLeftovers says which actions do, without
// touching the node. Nothing for one that leaves nothing, or when the node
// cannot be read.
type LeftoverSweeper interface {
	LeavesLeftovers(a types.ActionEntry) bool
	LeftoverCommands(namespace, pod string, a types.ActionEntry) [][]string
}

// Tidier is implemented by a driver whose node keeps, once configuration was
// taken away from it, what no action names and only the node can tell: a
// guest that leaves in its config the node a delete emptied. The commands go
// once, through the driver's executor, after the last action of a request
// that cleared something. Nothing when the node holds nothing of the kind or
// cannot be read.
type Tidier interface {
	TidyCommands(namespace, pod string) [][]string
}

// NodeReader is implemented by a driver whose node keeps one value where an
// action names one of several, an interface's own address or a list written
// whole: what such an action sends depends on what the node holds. Its
// commands are built when its turn comes, as a sweeper's are, in place of
// the planned ones, which stand for a node that holds nothing. No command is
// nothing to do, and an error refuses the action. ReadsNode says which
// actions do, without touching the node.
type NodeReader interface {
	ReadsNode(a types.ActionEntry) bool
	CommandsFromNode(namespace, pod string, a types.ActionEntry) ([][]string, error)
}

// InterfaceForgetter is implemented by a driver whose node keeps settings that
// name an interface outside the interface itself, as a guest's config does a
// protocol's per-interface ones. They are taken out before the interface goes,
// with its link or by an action that deletes it, or they are left naming
// nothing. Run through its executor. It may hand back both, what takes out
// the rest and an error for what cannot go.
type InterfaceForgetter interface {
	ForgetInterfaceCommands(namespace, pod string, ifaces []string) ([][]string, error)
}

// RestartKeeper is implemented by a driver whose nodes lose nothing KubeNDT
// applied when their process restarts in place: all of it lives in the pod's
// network namespace, the kernel's, which outlasts the container. A routing
// daemon, a switch with a database of its own or a guest VM do not: what
// they were told is gone with the process.
type RestartKeeper interface {
	KeepsStateOnRestart() bool
}

// KeepsStateOnRestart says whether a node of the driver still carries its
// configuration after its container restarted in the same pod.
func KeepsStateOnRestart(driver any) bool {
	if k, ok := driver.(RestartKeeper); ok {
		return k.KeepsStateOnRestart()
	}
	return false
}
