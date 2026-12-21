package linuxhost

import (
	"kubendt/capabilities"
	drivers_meta "kubendt/drivers/meta"
)

// HostDriver is the one host driver, L2 and L3 on any Linux image.
type HostDriver struct {
	drivers_meta.Meta
	capabilities.L2Base
	capabilities.L3Base
	capabilities.SubinterfaceBase
	capabilities.DHCPClientBase
	capabilities.MulticastReceiverBase
}

func NewHostDriver() *HostDriver {
	return &HostDriver{
		Meta: drivers_meta.NewMeta("HostDriver", "host"),
	}
}

var _ capabilities.L2Capable = (*HostDriver)(nil)
var _ capabilities.L3Capable = (*HostDriver)(nil)
var _ capabilities.SubinterfaceCapable = (*HostDriver)(nil)
var _ capabilities.DHCPClientCapable = (*HostDriver)(nil)
var _ capabilities.DHCPClientInspector = (*HostDriver)(nil)
var _ capabilities.MulticastReceiverCapable = (*HostDriver)(nil)
var _ capabilities.MulticastReceiverInspector = (*HostDriver)(nil)
var _ drivers_meta.InterfaceReleaser = (*HostDriver)(nil)

// ReleaseInterface is for an interface that went, by its link or by an
// action: its DHCP client and the receivers that listened on it go first.
func (d HostDriver) ReleaseInterface(iface string) [][]string {
	return append(d.DHCPClientBase.ReleaseInterface(iface), d.ReleaseReceivers(iface)...)
}

// What a host is told lives in the kernel of its pod.
func (HostDriver) KeepsStateOnRestart() bool { return true }

// A subinterface an action deletes may have a DHCP client on it, which goes
// first, while it can still give its address back. An action runs in one
// place, the client's, so a receiver in the toolbox is left to the next join
// or to the pod's end, and is not read meanwhile.
func (d HostDriver) RemoveVLANSubinterface(parent string, vlan int) [][]string {
	return append(d.DHCPClientBase.ReleaseInterface(capabilities.SubinterfaceName(parent, vlan)), d.SubinterfaceBase.RemoveVLANSubinterface(parent, vlan)...)
}
