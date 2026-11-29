package drivers_meta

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

// LiveLinksProvider is implemented by a container driver whose nodes bind
// their interfaces when they start, so a link added or removed while one
// runs needs it recreated. A QEMU guest never takes one, its NICs are fixed
// at boot.
type LiveLinksProvider interface {
	TakesLinksLive() bool
}

// TakesLinksLive says whether a node of the driver works with a link added or
// removed while it runs.
func TakesLinksLive(driver any) bool {
	if p, ok := driver.(LiveLinksProvider); ok {
		return p.TakesLinksLive()
	}
	if rp, ok := driver.(RuntimeProvider); ok && rp.Runtime() == RuntimeQEMU {
		return false
	}
	return true
}

// InterfaceReleaser is implemented by a driver that holds something of an
// interface beyond it, a P4 switch's port, which it has to let go when the
// interface's link is removed from a running node.
type InterfaceReleaser interface {
	ReleaseInterface(iface string) [][]string
}
