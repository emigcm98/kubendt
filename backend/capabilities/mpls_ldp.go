package capabilities

import (
	"fmt"
	"net"

	"kubendt/actions"
	"kubendt/types"
)

// LDPCapable is a node that hands out its labels with LDP, over IPv4. The
// id is also the address its sessions run from, so it is one of the node's
// own, a loopback's, that the routing protocol carries. An interface that
// joins takes labelled packets from then on.
type LDPCapable interface {
	LDPSetRouter(routerID string) [][]string
	LDPRemoveRouter() [][]string
	LDPAddInterface(iface string) [][]string
	LDPRemoveInterface(iface string) [][]string
}

func ldpRouterID(a types.ActionEntry) (string, error) {
	if ip := net.ParseIP(a.RouterID); ip == nil || ip.To4() == nil {
		return "", fmt.Errorf("%s: router_id is the IPv4 address of one of the node's loopbacks, got %q", a.Type, a.RouterID)
	}
	return a.RouterID, nil
}

func init() {
	actions.Register[LDPCapable](
		actions.Capability{ID: "LDPCapable", Family: actions.FamilyMPLS, Label: "LDP", Description: "A node that hands out its MPLS labels with LDP, over IPv4. It runs under an id, the address of one of the node's loopbacks, which the routing protocol has to carry since the sessions run between those addresses, and on the links toward the routers that run it too. Each router gives a label to the loopbacks it knows a way to, and what goes to one of them crosses by labels. Any other network crosses as plain IP."},
		actions.Action[LDPCapable]{Type: "ldp_set_router", Label: "Run LDP", Params: actions.P(actions.RouterID), State: "ldp_router", KeepsPlace: true,
			Run: func(c LDPCapable, a types.ActionEntry) ([][]string, error) {
				id, err := ldpRouterID(a)
				if err != nil {
					return nil, err
				}
				return c.LDPSetRouter(id), nil
			}},
		actions.Action[LDPCapable]{Type: "ldp_remove_router", Label: "Stop LDP", State: "ldp_router", Clears: true, ClearsAlso: []string{"ldp_interface"},
			Run: func(c LDPCapable, a types.ActionEntry) ([][]string, error) { return c.LDPRemoveRouter(), nil }},
		actions.Action[LDPCapable]{Type: "ldp_add_interface", Label: "Add interface", Params: actions.P(actions.Iface), State: "ldp_interface", Key: keyIface,
			Run: func(c LDPCapable, a types.ActionEntry) ([][]string, error) { return c.LDPAddInterface(a.Iface), nil }},
		actions.Action[LDPCapable]{Type: "ldp_remove_interface", Label: "Remove interface", Params: actions.P(actions.Iface), State: "ldp_interface", Key: keyIface, Clears: true,
			Run: func(c LDPCapable, a types.ActionEntry) ([][]string, error) { return c.LDPRemoveInterface(a.Iface), nil }},
	)
}
