package capabilities

import (
	"regexp"
	"strconv"

	"kubendt/actions"
	"kubendt/types"
)

// Only bridge operations. No L2 here. A bridge set up again adds its ports to
// the ones it has, on every driver, so the history keeps each call: the
// first stays ahead of what is set on the bridge and a replay makes the
// bridge before it. Tearing it down takes what hung from it, and a port that
// leaves it what it held as one.
type SwitchCapable interface {
	SetupBridge(bridge string, ifaces []string) [][]string
	TeardownBridge(bridge string) [][]string
	AddInterfaceToBridge(iface, bridge string) [][]string
	RemoveInterfaceFromBridge(iface, bridge string) [][]string
}

func init() {
	actions.Register[SwitchCapable](
		actions.Capability{ID: "SwitchCapable", Family: actions.FamilySwitching, Label: "Switching", Description: "Management of switching functions."},
		actions.Action[SwitchCapable]{Type: "setup_bridge", Label: "Create bridge", Params: actions.P(actions.Bridge, actions.Ifaces.Optional()), State: "bridge", Key: keyBridge, Accumulates: true,
			Run: func(c SwitchCapable, a types.ActionEntry) ([][]string, error) {
				return c.SetupBridge(a.Bridge, a.Ifaces), nil
			}},
		actions.Action[SwitchCapable]{Type: "teardown_bridge", Label: "Delete bridge", Params: actions.P(actions.Bridge), State: "bridge", Key: keyBridge, Clears: true, RemovesIface: true,
			Run: func(c SwitchCapable, a types.ActionEntry) ([][]string, error) { return c.TeardownBridge(a.Bridge), nil }},
		actions.Action[SwitchCapable]{Type: "add_interface_to_bridge", Label: "Add interface to bridge", Params: actions.P(actions.Iface, actions.Bridge), State: "bridge_member", Key: keyBridgeMember,
			Run: func(c SwitchCapable, a types.ActionEntry) ([][]string, error) {
				return c.AddInterfaceToBridge(a.Iface, a.Bridge), nil
			}},
		actions.Action[SwitchCapable]{Type: "remove_interface_from_bridge", Label: "Remove interface from bridge", Params: actions.P(actions.Iface, actions.Bridge), State: "bridge_member", Key: keyBridgeMember, Clears: true, LeavesBridge: true,
			Run: func(c SwitchCapable, a types.ActionEntry) ([][]string, error) {
				return c.RemoveInterfaceFromBridge(a.Iface, a.Bridge), nil
			}},
	)
}

var portNumberRe = regexp.MustCompile(`([0-9]+)$`)

// PortNumberFromName is the trailing number of the interface name, eth3 is
// 3, within what OVS and BMv2 accept as a port number, or empty.
func PortNumberFromName(iface string) string {
	m := portNumberRe.FindStringSubmatch(iface)
	if m == nil {
		return ""
	}
	n, err := strconv.Atoi(m[1])
	if err != nil || n < 1 || n > 65279 {
		return ""
	}
	return strconv.Itoa(n)
}
