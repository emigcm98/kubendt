package capabilities

import (
	"fmt"
	"net"
	"strings"

	"kubendt/actions"
	"kubendt/types"
)

// VRRPCapable is a router that shares a gateway address with others on a
// LAN: the one with the highest priority answers for it, and another takes
// it over when that one goes quiet for three advertisements. The hosts keep
// one gateway and one MAC for it whoever holds it. A group is written
// whole, so what a second call leaves out is gone.
type VRRPCapable interface {
	VRRPAddGroup(g VRRPGroup) [][]string
	VRRPRemoveGroup(iface string, vrid int) [][]string
}

// VRRPGroup is what vrrp_add_group describes, 0 for the router's own
// priority (100) and seconds between advertisements (1). The routers of a
// group speak version 2, where one with another interval is not heard and
// two of them hold the address.
type VRRPGroup struct {
	Iface     string
	VRID      int
	Addresses []string
	Priority  int
	Interval  int
	NoPreempt bool
}

// The values FRR and VyOS both take. Priority 255 is the address's owner,
// which no router here is.
const (
	maxVRID                          = 255
	minVRRPPriority, maxVRRPPriority = 1, 254
	maxVRRPInterval                  = 40
	maxIfaceName                     = 15
)

// VRRPInterfaceName is the interface a group answers from, a macvlan on its
// own with the group's MAC. VyOS names it so, and FRR's is made to match.
func VRRPInterfaceName(iface string, vrid int) string {
	return fmt.Sprintf("%sv%dv4", iface, vrid)
}

// VRRPGroupKeeper is a router that answers for a group from the interface
// itself, with none of the group's own in the pod, so the group's name has
// no length to keep to.
type VRRPGroupKeeper interface {
	KeepsVRRPGroups() bool
}

func vrrpInterfaceFits(c VRRPCapable, a types.ActionEntry) error {
	if k, ok := c.(VRRPGroupKeeper); ok && k.KeepsVRRPGroups() {
		return nil
	}
	if name := VRRPInterfaceName(a.Iface, a.VRID); len(name) > maxIfaceName {
		return fmt.Errorf("%s: the group answers from an interface of its own, %s, and a name takes %d characters at most", a.Type, name, maxIfaceName)
	}
	return nil
}

// VRRPVirtualMAC is the MAC every router of an IPv4 group answers with.
func VRRPVirtualMAC(vrid int) string {
	return fmt.Sprintf("00:00:5e:00:01:%02x", vrid)
}

func vrrpID(a types.ActionEntry) error {
	if a.VRID < 1 || a.VRID > maxVRID {
		return fmt.Errorf("%s: vrid must be between 1 and %d, got %d", a.Type, maxVRID, a.VRID)
	}
	return nil
}

func vrrpGroup(a types.ActionEntry) (VRRPGroup, error) {
	if err := vrrpID(a); err != nil {
		return VRRPGroup{}, err
	}
	seen := map[string]bool{}
	for _, addr := range a.Addresses {
		// Version 2 carries no other family.
		ip := net.ParseIP(addr)
		if ip == nil || ip.To4() == nil {
			return VRRPGroup{}, fmt.Errorf("%s: addresses are IPv4 ones with no prefix length, got %q", a.Type, addr)
		}
		if seen[ip.String()] {
			return VRRPGroup{}, fmt.Errorf("%s: address %s is there twice", a.Type, addr)
		}
		seen[ip.String()] = true
	}
	g := VRRPGroup{Iface: a.Iface, VRID: a.VRID, Addresses: a.Addresses, Interval: a.Interval, NoPreempt: a.NoPreempt}
	if a.Priority != nil {
		if *a.Priority < minVRRPPriority || *a.Priority > maxVRRPPriority {
			return VRRPGroup{}, fmt.Errorf("%s: priority must be between %d and %d, got %d", a.Type, minVRRPPriority, maxVRRPPriority, *a.Priority)
		}
		g.Priority = *a.Priority
	}
	if a.Interval > maxVRRPInterval {
		return VRRPGroup{}, fmt.Errorf("%s: interval must be between 1 and %d seconds, got %d", a.Type, maxVRRPInterval, a.Interval)
	}
	return g, nil
}

func keyVRRPGroup(a types.ActionEntry) string { return fmt.Sprintf("%s/%d", a.Iface, a.VRID) }

func init() {
	actions.Register[VRRPCapable](
		actions.Capability{ID: "VRRPCapable", Family: actions.FamilyServices, Label: "VRRP", Description: "Routers that share a gateway address on a LAN: the one with the highest priority answers for it and another takes it over when it stops, with the hosts none the wiser."},
		actions.Action[VRRPCapable]{Type: "vrrp_add_group", Label: "Add group", Params: actions.P(actions.Iface, actions.VRID, actions.Addresses, actions.Priority.Optional(), actions.Interval, actions.NoPreempt), State: "vrrp_group", Key: keyVRRPGroup,
			Run: func(c VRRPCapable, a types.ActionEntry) ([][]string, error) {
				g, err := vrrpGroup(a)
				if err != nil {
					return nil, err
				}
				if err := vrrpInterfaceFits(c, a); err != nil {
					return nil, err
				}
				return c.VRRPAddGroup(g), nil
			}},
		actions.Action[VRRPCapable]{Type: "vrrp_remove_group", Label: "Remove group", Params: actions.P(actions.Iface, actions.VRID), State: "vrrp_group", Key: keyVRRPGroup, Clears: true,
			Run: func(c VRRPCapable, a types.ActionEntry) ([][]string, error) {
				if err := vrrpID(a); err != nil {
					return nil, err
				}
				return c.VRRPRemoveGroup(a.Iface, a.VRID), nil
			}},
	)
}

// VRRPGroupRow is a row of the vrrp_groups read: a group with the state the
// router is in and the values it runs on, the router's own where its
// configuration gives none.
func VRRPGroupRow(iface, vrid, state, priority string, addresses []string, interval string, preempt bool) map[string]string {
	row := map[string]string{"interface": iface, "vrid": vrid, "state": state, "priority": priority, "addresses": strings.Join(addresses, ", "), "interval": interval, "preempt": "yes"}
	if !preempt {
		row["preempt"] = "no"
	}
	return row
}
