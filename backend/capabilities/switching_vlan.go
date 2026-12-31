package capabilities

import (
	"kubendt/actions"
	"kubendt/types"
)

// VLANCapable puts the ports of a bridge into VLANs: an access port carries
// one VLAN untagged, a trunk a list tagged with an optional native VLAN
// untagged, and a cleared port goes back to the plain bridging of
// SwitchCapable. A port has one VLAN setting, so the last set wins.
type VLANCapable interface {
	VLANSetAccess(port string, vlan int) [][]string
	VLANSetTrunk(port string, vlans []int, native int) [][]string
	VLANClearPort(port string) [][]string
}

// vlanID is a VLAN's number on a port or a subinterface.
var vlanID = actions.VLAN.Between(1, 4094)

func init() {
	actions.Register[VLANCapable](
		actions.Capability{ID: "VLANCapable", Family: actions.FamilySwitching, Label: "VLANs", Description: "Access and trunk ports on a bridge."},
		actions.Action[VLANCapable]{Type: "vlan_set_access", Label: "Set access port", Params: actions.P(actions.Iface, vlanID), State: "vlan_port", Key: keyIface, BridgePort: true,
			Run: func(c VLANCapable, a types.ActionEntry) ([][]string, error) {
				return c.VLANSetAccess(a.Iface, a.VLAN), nil
			}},
		actions.Action[VLANCapable]{Type: "vlan_set_trunk", Label: "Set trunk port", Params: actions.P(actions.Iface, actions.VLANs.Between(1, 4094), actions.NativeVLAN.Between(1, 4094)), State: "vlan_port", Key: keyIface, BridgePort: true,
			Run: func(c VLANCapable, a types.ActionEntry) ([][]string, error) {
				return c.VLANSetTrunk(a.Iface, a.VLANs, a.NativeVLAN), nil
			}},
		actions.Action[VLANCapable]{Type: "vlan_clear_port", Label: "Clear port VLANs", Params: actions.P(actions.Iface), State: "vlan_port", Key: keyIface, Clears: true,
			Run: func(c VLANCapable, a types.ActionEntry) ([][]string, error) { return c.VLANClearPort(a.Iface), nil }},
	)
}
