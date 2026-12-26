package openwrt

import (
	"kubendt/actions"
	"kubendt/capabilities"
	"kubendt/drivers/drivers/frr"
	drivers_meta "kubendt/drivers/meta"
)

// OpenWrtRouterDriver is OpenWrt as a router node: its own init, netifd and
// UCI configuration in a container, with FRR from OpenWrt's packages for the
// routing protocols. The routing is the FRR router's, daemons and vtysh
// alike, so that driver is embedded whole and what the node does its own way
// is written over it.
type OpenWrtRouterDriver struct {
	drivers_meta.Meta
	frr.FRRRouterDriver
}

func NewOpenWrtRouterDriver() *OpenWrtRouterDriver {
	return &OpenWrtRouterDriver{
		Meta: drivers_meta.NewMeta("OpenWrtRouterDriver", "router"),
	}
}

var _ capabilities.L2Capable = (*OpenWrtRouterDriver)(nil)
var _ capabilities.L3Capable = (*OpenWrtRouterDriver)(nil)
var _ capabilities.OSPFCapable = (*OpenWrtRouterDriver)(nil)
var _ capabilities.BGPCapable = (*OpenWrtRouterDriver)(nil)
var _ drivers_meta.ReadinessProbeProvider = (*OpenWrtRouterDriver)(nil)
var _ drivers_meta.StartupCommandsProvider = (*OpenWrtRouterDriver)(nil)
var _ drivers_meta.KnownImagesProvider = (*OpenWrtRouterDriver)(nil)
var _ actions.Decliner = (*OpenWrtRouterDriver)(nil)

// StartupCommands is OpenWrt's init and nothing else: the image carries FRR
// with its daemons enabled and a configuration that leaves the pod's own
// interface alone, which a stock OpenWrt does not.
func (OpenWrtRouterDriver) StartupCommands() []string {
	return []string{"/sbin/init"}
}

// ReadinessProbeCommands waits for OpenWrt's own bus, which netifd and the
// firewall answer on, and then for FRR's daemons as the FRR router does.
func (d OpenWrtRouterDriver) ReadinessProbeCommands() drivers_meta.ReadinessProbeSpec {
	spec := d.FRRRouterDriver.ReadinessProbeCommands()
	spec.Command = []string{"sh", "-c", "ubus call network.interface.loopback status >/dev/null 2>&1 && " + spec.Command[2]}
	return spec
}

// Declines leaves out VLAN filtering and spanning tree on a bridge, which
// the FRR router does with the Linux tools. A bridge here is netifd's, which
// makes it again from its configuration and drops what those tools set; and
// in that configuration a port outside every VLAN carries none and the
// bridge's own address is cut off, where a Linux bridge keeps both on VLAN 1.
// A VLAN on this router is a subinterface. GRE and VXLAN tunnels are left
// out too: netifd has no protocol for either in the image, and one made
// with ip would be none of its interfaces. MPLS is not offered on this
// router, labels by hand included.
func (OpenWrtRouterDriver) Declines(capability string) bool {
	switch capability {
	case "VLANCapable", "STPCapable", "GRECapable", "VXLANCapable", "MPLSCapable", "StaticLabelCapable", "LDPCapable", "SegmentRoutingCapable", "TrafficEngineeringCapable", "SRPolicyCapable":
		return true
	}
	return false
}

func (OpenWrtRouterDriver) KnownImages() []string {
	return []string{"ghcr.io/emigcm98/kubendt-openwrt:25.12.6"}
}
