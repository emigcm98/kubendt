package capabilities

import (
	"fmt"

	"kubendt/actions"
	"kubendt/types"
)

// OSPF6Capable is OSPFv3, its own capability because the protocol is
// configured per interface (an interface joins an area) rather than with
// network statements, and FRR runs it in another daemon.
type OSPF6Capable interface {
	OSPF6SetRouterID(routerID string) [][]string
	OSPF6RemoveRouterID() [][]string
	OSPF6AddInterface(iface, area string) [][]string
	OSPF6RemoveInterface(iface, area string) [][]string
	OSPF6PassiveInterface(iface string) [][]string
	OSPF6RemovePassiveInterface(iface string) [][]string
	OSPF6Redistribute(r Redistribution) [][]string
	OSPF6SetBFD(iface, profile string) [][]string
	OSPF6RemoveBFD(iface string) [][]string
	OSPF6RemoveRedistribute(source string) [][]string
	OSPF6OriginateDefault() [][]string
	OSPF6RemoveOriginateDefault() [][]string
	OSPF6MTUIgnore(iface string) [][]string
	OSPF6RemoveMTUIgnore(iface string) [][]string
	OSPF6SetCost(iface string, cost int) [][]string
	OSPF6RemoveCost(iface string) [][]string
	OSPF6SetPriority(iface string, priority int) [][]string
	OSPF6RemovePriority(iface string) [][]string
	OSPF6SetTimers(iface string, hello, dead int) [][]string
	OSPF6RemoveTimers(iface string) [][]string
	OSPF6SetNetworkType(iface, networkType string) [][]string
	OSPF6RemoveNetworkType(iface string) [][]string
	OSPF6SetAreaType(area, areaType string) [][]string
	OSPF6RemoveAreaType(area, areaType string) [][]string
	OSPF6AddAreaRange(area, cidr string) [][]string
	OSPF6RemoveAreaRange(area, cidr string) [][]string
}

// OSPF6NetworkTypes are the interface network types both FRR and VyOS take
// for OSPFv3, fewer than OSPF's.
var OSPF6NetworkTypes = []string{"broadcast", "point-to-point"}

func ospf6Range(a types.ActionEntry) error {
	if !IsIPv6(a.CIDR) {
		return fmt.Errorf("%s: cidr must be an IPv6 prefix, got %q", a.Type, a.CIDR)
	}
	return nil
}

// OSPF6Sources are the route sources an OSPFv3 process may redistribute.
var OSPF6Sources = []string{"connected", "static", "ripng", "bgp", "kernel"}

func ospf6Source(a types.ActionEntry) (string, error) {
	for _, s := range OSPF6Sources {
		if a.Redistribute == s {
			return s, nil
		}
	}
	return "", fmt.Errorf("%s: redistribute must be one of %v, got %q", a.Type, OSPF6Sources, a.Redistribute)
}

func init() {
	actions.Register[OSPF6Capable](
		actions.Capability{ID: "OSPF6Capable", Family: actions.FamilyRouting, Label: "OSPFv3 Routing", Description: "OSPF for IPv6, configured per interface, with its areas."},
		actions.Action[OSPF6Capable]{Type: "ospf6_set_router_id", Label: "Set router ID", Params: actions.P(actions.RouterID), State: "ospf6_router_id",
			Run: func(c OSPF6Capable, a types.ActionEntry) ([][]string, error) {
				return c.OSPF6SetRouterID(a.RouterID), nil
			}},
		actions.Action[OSPF6Capable]{Type: "ospf6_remove_router_id", Label: "Remove router ID", State: "ospf6_router_id", Clears: true,
			Run: func(c OSPF6Capable, a types.ActionEntry) ([][]string, error) { return c.OSPF6RemoveRouterID(), nil }},
		actions.Action[OSPF6Capable]{Type: "ospf6_add_interface", Label: "Run OSPFv3 on interface", Params: actions.P(actions.Iface, actions.OSPFArea), State: "ospf6_interface", Key: keyIface, KeepsPlace: true,
			Run: func(c OSPF6Capable, a types.ActionEntry) ([][]string, error) {
				return c.OSPF6AddInterface(a.Iface, a.OSPFArea), nil
			}},
		actions.Action[OSPF6Capable]{Type: "ospf6_remove_interface", Label: "Stop OSPFv3 on interface", Params: actions.P(actions.Iface, actions.OSPFArea), State: "ospf6_interface", Key: keyIface, Clears: true,
			Run: func(c OSPF6Capable, a types.ActionEntry) ([][]string, error) {
				return c.OSPF6RemoveInterface(a.Iface, a.OSPFArea), nil
			}},
		actions.Action[OSPF6Capable]{Type: "ospf6_passive_interface", Label: "Make interface passive", Params: actions.P(actions.Iface), State: "ospf6_passive", Key: keyIface,
			Run: func(c OSPF6Capable, a types.ActionEntry) ([][]string, error) {
				return c.OSPF6PassiveInterface(a.Iface), nil
			}},
		actions.Action[OSPF6Capable]{Type: "ospf6_remove_passive_interface", Label: "Make interface active", Params: actions.P(actions.Iface), State: "ospf6_passive", Key: keyIface, Clears: true,
			Run: func(c OSPF6Capable, a types.ActionEntry) ([][]string, error) {
				return c.OSPF6RemovePassiveInterface(a.Iface), nil
			}},
		actions.Action[OSPF6Capable]{Type: "ospf6_redistribute", Label: "Redistribute routes", Params: actions.P(actions.Redistribute, actions.Metric, actions.MetricType), State: "ospf6_redistribute", Key: keyRedistribute,
			Run: func(c OSPF6Capable, a types.ActionEntry) ([][]string, error) {
				s, err := ospf6Source(a)
				if err != nil {
					return nil, err
				}
				r, err := redistribution(a, s, 0, maxOSPFMetric, true)
				if err != nil {
					return nil, err
				}
				return c.OSPF6Redistribute(r), nil
			}},
		actions.Action[OSPF6Capable]{Type: "ospf6_remove_redistribute", Label: "Stop redistributing routes", Params: actions.P(actions.Redistribute), State: "ospf6_redistribute", Key: keyRedistribute, Clears: true,
			Run: func(c OSPF6Capable, a types.ActionEntry) ([][]string, error) {
				s, err := ospf6Source(a)
				if err != nil {
					return nil, err
				}
				return c.OSPF6RemoveRedistribute(s), nil
			}},
		actions.Action[OSPF6Capable]{Type: "ospf6_originate_default", Label: "Originate default route", State: "ospf6_originate_default",
			Run: func(c OSPF6Capable, a types.ActionEntry) ([][]string, error) { return c.OSPF6OriginateDefault(), nil }},
		actions.Action[OSPF6Capable]{Type: "ospf6_remove_originate_default", Label: "Stop originating default route", State: "ospf6_originate_default", Clears: true,
			Run: func(c OSPF6Capable, a types.ActionEntry) ([][]string, error) {
				return c.OSPF6RemoveOriginateDefault(), nil
			}},
		actions.Action[OSPF6Capable]{Type: "ospf6_mtu_ignore", Label: "Ignore MTU mismatch", Params: actions.P(actions.Iface), State: "ospf6_mtu_ignore", Key: keyIface,
			Run: func(c OSPF6Capable, a types.ActionEntry) ([][]string, error) { return c.OSPF6MTUIgnore(a.Iface), nil }},
		actions.Action[OSPF6Capable]{Type: "ospf6_remove_mtu_ignore", Label: "Check MTU again", Params: actions.P(actions.Iface), State: "ospf6_mtu_ignore", Key: keyIface, Clears: true,
			Run: func(c OSPF6Capable, a types.ActionEntry) ([][]string, error) {
				return c.OSPF6RemoveMTUIgnore(a.Iface), nil
			}},
		actions.Action[OSPF6Capable]{Type: "ospf6_set_bfd", Label: "Watch neighbors with BFD", Params: actions.P(actions.Iface, actions.BFDProfile.Optional()), State: "ospf6_bfd", Key: keyIface,
			Run: func(c OSPF6Capable, a types.ActionEntry) ([][]string, error) {
				profile, err := bfdProfileName(a)
				if err != nil {
					return nil, err
				}
				return c.OSPF6SetBFD(a.Iface, profile), nil
			}},
		actions.Action[OSPF6Capable]{Type: "ospf6_remove_bfd", Label: "Stop watching with BFD", Params: actions.P(actions.Iface), State: "ospf6_bfd", Key: keyIface, Clears: true,
			Run: func(c OSPF6Capable, a types.ActionEntry) ([][]string, error) { return c.OSPF6RemoveBFD(a.Iface), nil }},
		actions.Action[OSPF6Capable]{Type: "ospf6_set_cost", Label: "Set interface cost", Params: actions.P(actions.Iface, actions.Cost), State: "ospf6_cost", Key: keyIface,
			Run: func(c OSPF6Capable, a types.ActionEntry) ([][]string, error) {
				if err := ospfRange(a.Type, "cost", a.Cost, 1, 65535); err != nil {
					return nil, err
				}
				return c.OSPF6SetCost(a.Iface, a.Cost), nil
			}},
		actions.Action[OSPF6Capable]{Type: "ospf6_remove_cost", Label: "Reset interface cost", Params: actions.P(actions.Iface), State: "ospf6_cost", Key: keyIface, Clears: true,
			Run: func(c OSPF6Capable, a types.ActionEntry) ([][]string, error) { return c.OSPF6RemoveCost(a.Iface), nil }},
		actions.Action[OSPF6Capable]{Type: "ospf6_set_priority", Label: "Set interface priority", Params: actions.P(actions.Iface, actions.Priority), State: "ospf6_priority", Key: keyIface,
			Run: func(c OSPF6Capable, a types.ActionEntry) ([][]string, error) {
				if err := ospfRange(a.Type, "priority", *a.Priority, 0, 255); err != nil {
					return nil, err
				}
				return c.OSPF6SetPriority(a.Iface, *a.Priority), nil
			}},
		actions.Action[OSPF6Capable]{Type: "ospf6_remove_priority", Label: "Reset interface priority", Params: actions.P(actions.Iface), State: "ospf6_priority", Key: keyIface, Clears: true,
			Run: func(c OSPF6Capable, a types.ActionEntry) ([][]string, error) {
				return c.OSPF6RemovePriority(a.Iface), nil
			}},
		actions.Action[OSPF6Capable]{Type: "ospf6_set_timers", Label: "Set hello and dead intervals", Params: actions.P(actions.Iface, actions.HelloInterval, actions.DeadInterval), State: "ospf6_timers", Key: keyIface,
			Run: func(c OSPF6Capable, a types.ActionEntry) ([][]string, error) {
				if err := ospfRange(a.Type, "hello_interval", a.HelloInterval, 1, 65535); err != nil {
					return nil, err
				}
				if err := ospfRange(a.Type, "dead_interval", a.DeadInterval, 1, 65535); err != nil {
					return nil, err
				}
				if a.DeadInterval <= a.HelloInterval {
					return nil, fmt.Errorf("%s: dead_interval must be longer than hello_interval, got %d and %d", a.Type, a.DeadInterval, a.HelloInterval)
				}
				return c.OSPF6SetTimers(a.Iface, a.HelloInterval, a.DeadInterval), nil
			}},
		actions.Action[OSPF6Capable]{Type: "ospf6_remove_timers", Label: "Reset hello and dead intervals", Params: actions.P(actions.Iface), State: "ospf6_timers", Key: keyIface, Clears: true,
			Run: func(c OSPF6Capable, a types.ActionEntry) ([][]string, error) {
				return c.OSPF6RemoveTimers(a.Iface), nil
			}},
		actions.Action[OSPF6Capable]{Type: "ospf6_set_network_type", Label: "Set interface network type", Params: actions.P(actions.Iface, actions.NetworkType), State: "ospf6_network_type", Key: keyIface,
			Run: func(c OSPF6Capable, a types.ActionEntry) ([][]string, error) {
				if err := ospfOneOf(a, "network_type", a.NetworkType, OSPF6NetworkTypes); err != nil {
					return nil, err
				}
				return c.OSPF6SetNetworkType(a.Iface, a.NetworkType), nil
			}},
		actions.Action[OSPF6Capable]{Type: "ospf6_remove_network_type", Label: "Reset interface network type", Params: actions.P(actions.Iface), State: "ospf6_network_type", Key: keyIface, Clears: true,
			Run: func(c OSPF6Capable, a types.ActionEntry) ([][]string, error) {
				return c.OSPF6RemoveNetworkType(a.Iface), nil
			}},
		actions.Action[OSPF6Capable]{Type: "ospf6_set_area_type", Label: "Set area type", Params: actions.P(actions.OSPFArea, actions.AreaType), State: "ospf6_area_type", Key: keyArea,
			Run: func(c OSPF6Capable, a types.ActionEntry) ([][]string, error) {
				if err := ospfOneOf(a, "area_type", a.AreaType, OSPFAreaTypes); err != nil {
					return nil, err
				}
				return c.OSPF6SetAreaType(a.OSPFArea, a.AreaType), nil
			}},
		actions.Action[OSPF6Capable]{Type: "ospf6_remove_area_type", Label: "Make area normal again", Params: actions.P(actions.OSPFArea, actions.AreaType), State: "ospf6_area_type", Key: keyArea, Clears: true,
			Run: func(c OSPF6Capable, a types.ActionEntry) ([][]string, error) {
				if err := ospfOneOf(a, "area_type", a.AreaType, OSPFAreaTypes); err != nil {
					return nil, err
				}
				return c.OSPF6RemoveAreaType(a.OSPFArea, a.AreaType), nil
			}},
		actions.Action[OSPF6Capable]{Type: "ospf6_add_area_range", Label: "Summarize area", Params: actions.P(actions.OSPFArea, actions.CIDR), State: "ospf6_area_range", Key: keyNetworkArea,
			Run: func(c OSPF6Capable, a types.ActionEntry) ([][]string, error) {
				if err := ospf6Range(a); err != nil {
					return nil, err
				}
				return c.OSPF6AddAreaRange(a.OSPFArea, a.CIDR), nil
			}},
		actions.Action[OSPF6Capable]{Type: "ospf6_remove_area_range", Label: "Stop summarizing area", Params: actions.P(actions.OSPFArea, actions.CIDR), State: "ospf6_area_range", Key: keyNetworkArea, Clears: true,
			Run: func(c OSPF6Capable, a types.ActionEntry) ([][]string, error) {
				if err := ospf6Range(a); err != nil {
					return nil, err
				}
				return c.OSPF6RemoveAreaRange(a.OSPFArea, a.CIDR), nil
			}},
	)
}
