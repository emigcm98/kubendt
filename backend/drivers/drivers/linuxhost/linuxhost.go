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
var _ drivers_meta.InterfaceReleaser = (*HostDriver)(nil)

// What a host is told lives in the kernel of its pod.
func (HostDriver) KeepsStateOnRestart() bool { return true }

// A subinterface an action deletes may have a DHCP client on it, which goes
// first, while it can still give its address back.
func (d HostDriver) RemoveVLANSubinterface(parent string, vlan int) [][]string {
	return append(d.ReleaseInterface(capabilities.SubinterfaceName(parent, vlan)), d.SubinterfaceBase.RemoveVLANSubinterface(parent, vlan)...)
}
