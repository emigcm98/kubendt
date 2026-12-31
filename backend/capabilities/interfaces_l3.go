package capabilities

import (
	"fmt"
	"net/netip"
	"strings"

	"kubendt/actions"
	"kubendt/types"
)

// DefaultRoute6Remover is the IPv6 side of remove_default_route. Optional,
// so a driver written for IPv4 keeps its L3Capable as it is; without it the
// action fails instead of deleting the v4 route.
type DefaultRoute6Remover interface {
	RemoveDefaultRoute6() [][]string
}

type L3Capable interface {
	SetIP(iface, cidr string) [][]string
	ReplaceIP(iface, cidr string) [][]string
	RemoveIP(iface, cidr string) [][]string
	SetDefaultRoute(gateway string) [][]string
	RemoveDefaultRoute() [][]string
	// Routes to one prefix on different distances stand side by side, the
	// lowest in use, so a backup takes a higher one. 0 is the node's default.
	AddStaticRoute(dstCIDR, via, dev string, distance int) [][]string
	RemoveStaticRoute(dstCIDR, via, dev string) [][]string
	// A blackhole route drops what it matches.
	AddBlackholeRoute(dstCIDR string, distance int) [][]string
	RemoveBlackholeRoute(dstCIDR string) [][]string
	// A static neighbor maps an address on the interface to a MAC, for a
	// next hop that answers no ARP or NDP.
	AddStaticNeighbor(iface, address, mac string) [][]string
	RemoveStaticNeighbor(iface, address string) [][]string
	AddDNSNameserver(server string) [][]string
	RemoveDNSNameserver(server string) [][]string
	AddDNSSearch(domain string) [][]string
	RemoveDNSSearch(domain string) [][]string
	// SetDNS replaces the resolver with these nameservers and search domains;
	// ClearDNS puts back what the node started with.
	SetDNS(servers, search []string) [][]string
	ClearDNS() [][]string
}

// routeDistance is the distance of a route, the node's own when left out.
var routeDistance = actions.Distance.Between(1, 255)

// A route to everything on the default distance sits where the default route
// does, and two actions would own one place: set_default_route sets that
// one, and a backup of it stands apart by its distance.
func notTheDefaultRoute(a types.ActionEntry) error {
	p, err := netip.ParsePrefix(strings.TrimSpace(a.DstCIDR))
	if err != nil || p.Bits() != 0 || a.Distance > 1 {
		return nil
	}
	return fmt.Errorf("%s: a route to %s with no distance is the default route, which set_default_route sets; with a distance of 2 or more it is a backup of it", a.Type, a.DstCIDR)
}

func init() {
	actions.Register[L3Capable](
		actions.Capability{ID: "L3Capable", Family: actions.FamilyInterfaces, Label: "Level 3: IP addressing", Description: "Management of addressing and routes."},
		actions.Action[L3Capable]{Type: "set_ip", Label: "Add IP address", Params: actions.P(actions.Iface, actions.CIDR), State: "address", Key: keyAddress,
			Run: func(c L3Capable, a types.ActionEntry) ([][]string, error) { return c.SetIP(a.Iface, a.CIDR), nil }},
		actions.Action[L3Capable]{Type: "replace_ip", Label: "Replace IP address", Params: actions.P(actions.Iface, actions.CIDR), State: "address", Key: keyAddress,
			Run: func(c L3Capable, a types.ActionEntry) ([][]string, error) { return c.ReplaceIP(a.Iface, a.CIDR), nil }},
		actions.Action[L3Capable]{Type: "remove_ip", Label: "Remove IP address", Params: actions.P(actions.Iface, actions.CIDR), State: "address", Key: keyAddress, Clears: true, UndoPersists: true,
			Run: func(c L3Capable, a types.ActionEntry) ([][]string, error) { return c.RemoveIP(a.Iface, a.CIDR), nil }},
		actions.Action[L3Capable]{Type: "set_default_route", Label: "Set default route", Params: actions.P(actions.Gateway, actions.BFD, actions.BFDProfile.Optional()), State: "default_route", Key: keyDefaultRouteSet,
			// The route removed is the one of the gateway's family, which the undo names.
			Undo: func(a types.ActionEntry) types.ActionEntry {
				u := types.ActionEntry{Type: "remove_default_route"}
				if IsIPv6(a.Gateway) {
					u.Family = "6"
				}
				return u
			},
			Run: func(c L3Capable, a types.ActionEntry) ([][]string, error) {
				profile, err := bfdOption(a)
				if err != nil {
					return nil, err
				}
				if !a.BFD {
					return c.SetDefaultRoute(a.Gateway), nil
				}
				m, ok := c.(DefaultRouteMonitor)
				if !ok {
					return nil, fmt.Errorf("%s: bfd needs a router that runs BFD, which this node does not", a.Type)
				}
				return m.SetMonitoredDefaultRoute(a.Gateway, profile), nil
			}},
		actions.Action[L3Capable]{Type: "remove_default_route", Label: "Remove default route", Params: actions.P(actions.AddressFamily), State: "default_route", Key: keyDefaultRouteFamily, Clears: true, UndoPersists: true,
			Run: func(c L3Capable, a types.ActionEntry) ([][]string, error) {
				if a.Family != "6" {
					return c.RemoveDefaultRoute(), nil
				}
				r, ok := c.(DefaultRoute6Remover)
				if !ok {
					return nil, fmt.Errorf("the driver cannot remove an IPv6 default route")
				}
				return r.RemoveDefaultRoute6(), nil
			}},
		actions.Action[L3Capable]{Type: "add_static_route", Label: "Add static route", Params: actions.P(actions.DstCIDR, actions.Gateway, actions.Device.Optional(), routeDistance, actions.BFD, actions.BFDProfile.Optional(), actions.Labels), State: "static_route", Key: keyStaticRoute,
			Run: func(c L3Capable, a types.ActionEntry) ([][]string, error) {
				if err := notTheDefaultRoute(a); err != nil {
					return nil, err
				}
				profile, err := bfdOption(a)
				if err != nil {
					return nil, err
				}
				// A label makes it the first step of a path written by hand, and
				// more than one names the routers it goes through.
				if len(a.Labels) > 0 {
					if err := labelledRoute(a); err != nil {
						return nil, err
					}
					m, ok := actions.As[StaticLabelCapable](c, "StaticLabelCapable")
					if !ok {
						return nil, fmt.Errorf("%s: labels need a router whose labels are written by hand, which this node is not", a.Type)
					}
					return m.AddLabelledStaticRoute(a.DstCIDR, a.Gateway, a.Device, a.Distance, a.Labels), nil
				}
				if !a.BFD {
					return c.AddStaticRoute(a.DstCIDR, a.Gateway, a.Device, a.Distance), nil
				}
				m, ok := c.(StaticRouteMonitor)
				if !ok {
					return nil, fmt.Errorf("%s: bfd needs a router that runs BFD, which this node does not", a.Type)
				}
				return m.AddMonitoredStaticRoute(a.DstCIDR, a.Gateway, a.Device, a.Distance, profile), nil
			}},
		actions.Action[L3Capable]{Type: "remove_static_route", Label: "Remove static route", Params: actions.P(actions.DstCIDR, actions.Gateway, actions.Device.Optional()), State: "static_route", Key: keyStaticRoute, Clears: true,
			Run: func(c L3Capable, a types.ActionEntry) ([][]string, error) {
				return c.RemoveStaticRoute(a.DstCIDR, a.Gateway, a.Device), nil
			}},
		actions.Action[L3Capable]{Type: "add_blackhole_route", Label: "Add blackhole route", Params: actions.P(actions.DstCIDR, routeDistance), State: "blackhole_route", Key: keyDstCIDR,
			Run: func(c L3Capable, a types.ActionEntry) ([][]string, error) {
				return c.AddBlackholeRoute(a.DstCIDR, a.Distance), nil
			}},
		actions.Action[L3Capable]{Type: "remove_blackhole_route", Label: "Remove blackhole route", Params: actions.P(actions.DstCIDR), State: "blackhole_route", Key: keyDstCIDR, Clears: true,
			Run: func(c L3Capable, a types.ActionEntry) ([][]string, error) {
				return c.RemoveBlackholeRoute(a.DstCIDR), nil
			}},
		actions.Action[L3Capable]{Type: "add_static_neighbor", Label: "Add static neighbor", Params: actions.P(actions.Iface, actions.Neighbor, actions.MAC), State: "static_neighbor", Key: keyStaticNeighbor,
			Run: func(c L3Capable, a types.ActionEntry) ([][]string, error) {
				return c.AddStaticNeighbor(a.Iface, a.Neighbor, a.MAC), nil
			}},
		actions.Action[L3Capable]{Type: "remove_static_neighbor", Label: "Remove static neighbor", Params: actions.P(actions.Iface, actions.Neighbor), State: "static_neighbor", Key: keyStaticNeighbor, Clears: true,
			Run: func(c L3Capable, a types.ActionEntry) ([][]string, error) {
				return c.RemoveStaticNeighbor(a.Iface, a.Neighbor), nil
			}},
		actions.Action[L3Capable]{Type: "add_dns_nameserver", Label: "Add DNS nameserver", Params: actions.P(actions.DNSServer), State: "dns_nameserver", Key: keyNameserver,
			Run: func(c L3Capable, a types.ActionEntry) ([][]string, error) {
				return c.AddDNSNameserver(a.DNSServer), nil
			}},
		actions.Action[L3Capable]{Type: "remove_dns_nameserver", Label: "Remove DNS nameserver", Params: actions.P(actions.DNSServer), State: "dns_nameserver", Key: keyNameserver, Clears: true,
			Run: func(c L3Capable, a types.ActionEntry) ([][]string, error) {
				return c.RemoveDNSNameserver(a.DNSServer), nil
			}},
		actions.Action[L3Capable]{Type: "add_dns_search", Label: "Add DNS search domain", Params: actions.P(actions.DNSDomain), State: "dns_search", Key: keySearch,
			Run: func(c L3Capable, a types.ActionEntry) ([][]string, error) { return c.AddDNSSearch(a.DNSDomain), nil }},
		actions.Action[L3Capable]{Type: "remove_dns_search", Label: "Remove DNS search domain", Params: actions.P(actions.DNSDomain), State: "dns_search", Key: keySearch, Clears: true,
			Run: func(c L3Capable, a types.ActionEntry) ([][]string, error) { return c.RemoveDNSSearch(a.DNSDomain), nil }},
		actions.Action[L3Capable]{Type: "set_dns", Label: "Set DNS resolver", Params: actions.P(actions.DNSServers, actions.DNSSearch), State: "dns",
			Run: func(c L3Capable, a types.ActionEntry) ([][]string, error) {
				return c.SetDNS(a.DNSServers, a.DNSSearch), nil
			}},
		actions.Action[L3Capable]{Type: "clear_dns", Label: "Clear DNS resolver", State: "dns", Clears: true, ClearsAlso: []string{"dns_nameserver", "dns_search"},
			Run: func(c L3Capable, a types.ActionEntry) ([][]string, error) { return c.ClearDNS(), nil }},
	)
}
