package capabilities

import (
	"fmt"
	"net"

	"kubendt/actions"
	"kubendt/types"
)

// PIMCapable is a router that forwards multicast: PIM in sparse mode on the
// interfaces named, with IGMP on them for the hosts that join a group, and a
// rendezvous point every router of the lab is told. IPv4.
type PIMCapable interface {
	PIMAddInterface(iface string) [][]string
	PIMRemoveInterface(iface string) [][]string
	PIMSetRP(rp, groups string) [][]string
	PIMRemoveRP(rp, groups string) [][]string
}

// AllGroups is the whole multicast range, what a rendezvous point serves
// when no range is given.
const AllGroups = "224.0.0.0/4"

// IsLoopback says whether iface is lo or a loopback an action added: PIM
// runs on one for a rendezvous point's address, and no host is behind it.
func IsLoopback(iface string) bool { return iface == "lo" || IsLoopbackName(iface) }

// PIMRendezvousPoint is the point and the range of groups an action names,
// the range as a network and the whole of them when none is given.
func PIMRendezvousPoint(a types.ActionEntry) (rp, groups string, err error) {
	ip := net.ParseIP(a.RP)
	if ip == nil || ip.To4() == nil || ip.IsMulticast() {
		return "", "", fmt.Errorf("%s: rp is the rendezvous point, an IPv4 address of one of the routers, got %q", a.Type, a.RP)
	}
	groups = a.GroupRange
	if groups == "" {
		groups = AllGroups
	}
	_, network, perr := net.ParseCIDR(groups)
	if perr != nil || network.IP.To4() == nil || !network.IP.IsMulticast() {
		return "", "", fmt.Errorf("%s: group_range is a prefix of multicast groups inside %s, like 239.0.0.0/8, got %q", a.Type, AllGroups, a.GroupRange)
	}
	return ip.String(), network.String(), nil
}

func keyPIMRP(a types.ActionEntry) string {
	if a.GroupRange == "" {
		return a.RP + " " + AllGroups
	}
	return a.RP + " " + a.GroupRange
}

func init() {
	actions.Register[PIMCapable](
		actions.Capability{ID: "PIMCapable", Family: actions.FamilyRouting, Label: "PIM multicast routing", Description: "Multicast routing over IPv4: PIM in sparse mode on the interfaces named, IGMP on them for the hosts that join a group, and a rendezvous point told to every router. It follows the routes the unicast protocols bring, whichever they are."},
		actions.Action[PIMCapable]{Type: "pim_add_interface", Label: "Run PIM on interface", Params: actions.P(actions.Iface), State: "pim_interface", Key: keyIface, KeepsPlace: true,
			Run: func(c PIMCapable, a types.ActionEntry) ([][]string, error) { return c.PIMAddInterface(a.Iface), nil }},
		actions.Action[PIMCapable]{Type: "pim_remove_interface", Label: "Stop PIM on interface", Params: actions.P(actions.Iface), State: "pim_interface", Key: keyIface, Clears: true,
			Run: func(c PIMCapable, a types.ActionEntry) ([][]string, error) { return c.PIMRemoveInterface(a.Iface), nil }},
		actions.Action[PIMCapable]{Type: "pim_set_rp", Label: "Set rendezvous point", Params: actions.P(actions.RP, actions.GroupRange), State: "pim_rp", Key: keyPIMRP,
			Run: func(c PIMCapable, a types.ActionEntry) ([][]string, error) {
				rp, groups, err := PIMRendezvousPoint(a)
				if err != nil {
					return nil, err
				}
				return c.PIMSetRP(rp, groups), nil
			}},
		actions.Action[PIMCapable]{Type: "pim_remove_rp", Label: "Remove rendezvous point", Params: actions.P(actions.RP, actions.GroupRange), State: "pim_rp", Key: keyPIMRP, Clears: true,
			Run: func(c PIMCapable, a types.ActionEntry) ([][]string, error) {
				rp, groups, err := PIMRendezvousPoint(a)
				if err != nil {
					return nil, err
				}
				return c.PIMRemoveRP(rp, groups), nil
			}},
	)
}
