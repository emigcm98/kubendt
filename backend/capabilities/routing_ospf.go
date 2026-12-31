package capabilities

import (
	"fmt"

	"kubendt/actions"
	"kubendt/types"
)

type OSPFCapable interface {
	// A network statement puts in an area every interface with an address
	// inside it, as classic IOS and FRR have it. The other way is by
	// interface, below, the only one some routers have, and a router that
	// has both takes one of them at a time.
	OSPFAddNetwork(network, area string) [][]string
	OSPFRemoveNetwork(network, area string) [][]string
	OSPFAddInterface(iface, area string) [][]string
	OSPFRemoveInterface(iface, area string) [][]string
	// One interface made passive, whatever the default is.
	OSPFPassiveInterface(iface string) [][]string
	OSPFRemovePassiveInterface(iface string) [][]string
	OSPFSetRouterID(routerID string) [][]string
	OSPFRemoveRouterID() [][]string
	OSPFPassiveDefault() [][]string
	OSPFRemovePassiveDefault() [][]string
	OSPFNoPassive(iface string) [][]string
	OSPFRemoveNoPassive(iface string) [][]string
	OSPFOriginateDefault() [][]string
	OSPFRemoveOriginateDefault() [][]string
	OSPFMTUIgnore(iface string) [][]string
	OSPFRemoveMTUIgnore(iface string) [][]string
	OSPFRedistribute(r Redistribution) [][]string
	// BFD for the neighbours of an interface, on the timers of a profile
	// or, with none, the router's own.
	OSPFSetBFD(iface string) [][]string
	OSPFRemoveBFD(iface string) [][]string
	OSPFRemoveRedistribute(source string) [][]string
	OSPFSetCost(iface string, cost int) [][]string
	OSPFRemoveCost(iface string) [][]string
	OSPFSetPriority(iface string, priority int) [][]string
	OSPFRemovePriority(iface string) [][]string
	OSPFSetTimers(iface string, hello, dead int) [][]string
	OSPFRemoveTimers(iface string) [][]string
	OSPFSetNetworkType(iface, networkType string) [][]string
	OSPFRemoveNetworkType(iface string) [][]string
	OSPFSetAreaType(area, areaType string) [][]string
	OSPFRemoveAreaType(area, areaType string) [][]string
	OSPFAddAreaRange(area, cidr string) [][]string
	OSPFRemoveAreaRange(area, cidr string) [][]string
	OSPFSetAuthentication(iface, authType, key string, keyID int) [][]string
	OSPFRemoveAuthentication(iface, authType string, keyID int) [][]string
}

// OSPFAreaTypes are the area types an ABR and its area's routers may set,
// by their Cisco names: totally-stub is stub with no-summary on the ABR.
var OSPFAreaTypes = []string{"stub", "totally-stub", "nssa", "totally-nssa"}

// OSPFAuthTypes are the interface authentication modes: a plain key of up
// to 8 characters, or MD5 with a key id and a key of up to 16.
var OSPFAuthTypes = []string{"plain", "md5"}

// ospfAuth fills the key id default and holds the key to the length its
// type takes.
func ospfAuth(a types.ActionEntry, withKey bool) (keyID int, err error) {
	keyID = a.AuthKeyID
	if keyID == 0 {
		keyID = 1
	}
	if !withKey {
		return keyID, nil
	}
	limit := 8
	if a.AuthType == "md5" {
		limit = 16
	}
	if len(a.AuthKey) > limit {
		return 0, fmt.Errorf("%s: auth_key must be at most %d characters for %s, got %d", a.Type, limit, a.AuthType, len(a.AuthKey))
	}
	return keyID, nil
}

// OSPFNetworkTypes are the interface network types OSPF accepts; point-to-point
// on a /30 skips the DR election, as a serial line would.
var OSPFNetworkTypes = []string{"broadcast", "non-broadcast", "point-to-multipoint", "point-to-point"}

// OSPFSources are the route sources an OSPF process may redistribute.
var OSPFSources = []string{"connected", "static", "rip", "bgp", "kernel"}

// The values the fields of OSPF's actions take, the same for OSPFv3.
var (
	ospfCost       = actions.Cost.Between(1, 65535)
	ospfPriority   = actions.Priority.Between(0, 255)
	ospfHello      = actions.HelloInterval.Between(1, 65535)
	ospfDead       = actions.DeadInterval.Between(1, 65535)
	ospfAreaType   = actions.AreaType.OneOf(OSPFAreaTypes...)
	ospfAuthType   = actions.AuthType.OneOf(OSPFAuthTypes...)
	ospfAuthKeyID  = actions.AuthKeyID.Between(1, 255)
	ospfMetric     = actions.Metric.Between(0, int(maxOSPFMetric))
	ospfMetricType = actions.MetricType.Between(1, 2)
)

func init() {
	actions.Register[OSPFCapable](
		actions.Capability{ID: "OSPFCapable", Family: actions.FamilyRouting, Label: "OSPF Routing", Description: "Management of OSPF routing protocol configuration."},
		actions.Action[OSPFCapable]{Type: "ospf_add_network", Label: "Advertise network", Params: actions.P(actions.CIDR, actions.OSPFArea), State: "ospf_network", Key: keyNetworkArea,
			Run: func(c OSPFCapable, a types.ActionEntry) ([][]string, error) {
				return c.OSPFAddNetwork(a.CIDR, a.OSPFArea), nil
			}},
		actions.Action[OSPFCapable]{Type: "ospf_remove_network", Label: "Stop advertising network", Params: actions.P(actions.CIDR, actions.OSPFArea), State: "ospf_network", Key: keyNetworkArea, Clears: true,
			Run: func(c OSPFCapable, a types.ActionEntry) ([][]string, error) {
				return c.OSPFRemoveNetwork(a.CIDR, a.OSPFArea), nil
			}},
		actions.Action[OSPFCapable]{Type: "ospf_add_interface", Label: "Run OSPF on interface", Params: actions.P(actions.Iface, actions.OSPFArea), State: "ospf_interface", Key: keyIface, KeepsPlace: true,
			Run: func(c OSPFCapable, a types.ActionEntry) ([][]string, error) {
				return c.OSPFAddInterface(a.Iface, a.OSPFArea), nil
			}},
		actions.Action[OSPFCapable]{Type: "ospf_remove_interface", Label: "Stop OSPF on interface", Params: actions.P(actions.Iface, actions.OSPFArea), State: "ospf_interface", Key: keyIface, Clears: true,
			Run: func(c OSPFCapable, a types.ActionEntry) ([][]string, error) {
				return c.OSPFRemoveInterface(a.Iface, a.OSPFArea), nil
			}},
		actions.Action[OSPFCapable]{Type: "ospf_passive_interface", Label: "Make interface passive", Params: actions.P(actions.Iface), State: "ospf_passive", Key: keyIface,
			Run: func(c OSPFCapable, a types.ActionEntry) ([][]string, error) {
				return c.OSPFPassiveInterface(a.Iface), nil
			}},
		actions.Action[OSPFCapable]{Type: "ospf_remove_passive_interface", Label: "Make interface active", Params: actions.P(actions.Iface), State: "ospf_passive", Key: keyIface, Clears: true,
			Run: func(c OSPFCapable, a types.ActionEntry) ([][]string, error) {
				return c.OSPFRemovePassiveInterface(a.Iface), nil
			}},
		actions.Action[OSPFCapable]{Type: "ospf_set_router_id", Label: "Set router ID", Params: actions.P(actions.RouterID), State: "ospf_router_id",
			Run: func(c OSPFCapable, a types.ActionEntry) ([][]string, error) {
				return c.OSPFSetRouterID(a.RouterID), nil
			}},
		actions.Action[OSPFCapable]{Type: "ospf_remove_router_id", Label: "Remove router ID", State: "ospf_router_id", Clears: true,
			Run: func(c OSPFCapable, a types.ActionEntry) ([][]string, error) { return c.OSPFRemoveRouterID(), nil }},
		actions.Action[OSPFCapable]{Type: "ospf_passive_default", Label: "Passive interfaces by default", State: "ospf_passive_default",
			Run: func(c OSPFCapable, a types.ActionEntry) ([][]string, error) { return c.OSPFPassiveDefault(), nil }},
		actions.Action[OSPFCapable]{Type: "ospf_remove_passive_default", Label: "Active interfaces by default", State: "ospf_passive_default", Clears: true,
			Run: func(c OSPFCapable, a types.ActionEntry) ([][]string, error) { return c.OSPFRemovePassiveDefault(), nil }},
		actions.Action[OSPFCapable]{Type: "ospf_no_passive", Label: "Exempt interface from passive default", Params: actions.P(actions.Iface), State: "ospf_no_passive", Key: keyIface,
			Run: func(c OSPFCapable, a types.ActionEntry) ([][]string, error) { return c.OSPFNoPassive(a.Iface), nil }},
		actions.Action[OSPFCapable]{Type: "ospf_remove_no_passive", Label: "Stop exempting interface", Params: actions.P(actions.Iface), State: "ospf_no_passive", Key: keyIface, Clears: true,
			Run: func(c OSPFCapable, a types.ActionEntry) ([][]string, error) {
				return c.OSPFRemoveNoPassive(a.Iface), nil
			}},
		actions.Action[OSPFCapable]{Type: "ospf_originate_default", Label: "Originate default route", State: "ospf_originate_default",
			Run: func(c OSPFCapable, a types.ActionEntry) ([][]string, error) { return c.OSPFOriginateDefault(), nil }},
		actions.Action[OSPFCapable]{Type: "ospf_remove_originate_default", Label: "Stop originating default route", State: "ospf_originate_default", Clears: true,
			Run: func(c OSPFCapable, a types.ActionEntry) ([][]string, error) {
				return c.OSPFRemoveOriginateDefault(), nil
			}},
		actions.Action[OSPFCapable]{Type: "ospf_mtu_ignore", Label: "Ignore MTU mismatch", Params: actions.P(actions.Iface), State: "ospf_mtu_ignore", Key: keyIface,
			Run: func(c OSPFCapable, a types.ActionEntry) ([][]string, error) { return c.OSPFMTUIgnore(a.Iface), nil }},
		actions.Action[OSPFCapable]{Type: "ospf_remove_mtu_ignore", Label: "Check MTU again", Params: actions.P(actions.Iface), State: "ospf_mtu_ignore", Key: keyIface, Clears: true,
			Run: func(c OSPFCapable, a types.ActionEntry) ([][]string, error) {
				return c.OSPFRemoveMTUIgnore(a.Iface), nil
			}},
		actions.Action[OSPFCapable]{Type: "ospf_redistribute", Label: "Redistribute routes", Params: actions.P(actions.Redistribute.OneOf(OSPFSources...), ospfMetric, ospfMetricType), State: "ospf_redistribute", Key: keyRedistribute,
			Run: func(c OSPFCapable, a types.ActionEntry) ([][]string, error) {
				return c.OSPFRedistribute(redistribution(a, true)), nil
			}},
		actions.Action[OSPFCapable]{Type: "ospf_remove_redistribute", Label: "Stop redistributing routes", Params: actions.P(actions.Redistribute.OneOf(OSPFSources...)), State: "ospf_redistribute", Key: keyRedistribute, Clears: true,
			Run: func(c OSPFCapable, a types.ActionEntry) ([][]string, error) {
				return c.OSPFRemoveRedistribute(a.Redistribute), nil
			}},
		actions.Action[OSPFCapable]{Type: "ospf_set_bfd", Label: "Watch neighbors with BFD", Params: actions.P(actions.Iface), State: "ospf_bfd", Key: keyIface,
			Run: func(c OSPFCapable, a types.ActionEntry) ([][]string, error) {
				if err := bfdOnInterface(a); err != nil {
					return nil, err
				}
				return c.OSPFSetBFD(a.Iface), nil
			}},
		actions.Action[OSPFCapable]{Type: "ospf_remove_bfd", Label: "Stop watching with BFD", Params: actions.P(actions.Iface), State: "ospf_bfd", Key: keyIface, Clears: true,
			Run: func(c OSPFCapable, a types.ActionEntry) ([][]string, error) { return c.OSPFRemoveBFD(a.Iface), nil }},
		actions.Action[OSPFCapable]{Type: "ospf_set_cost", Label: "Set interface cost", Params: actions.P(actions.Iface, ospfCost), State: "ospf_cost", Key: keyIface,
			Run: func(c OSPFCapable, a types.ActionEntry) ([][]string, error) {
				return c.OSPFSetCost(a.Iface, a.Cost), nil
			}},
		actions.Action[OSPFCapable]{Type: "ospf_remove_cost", Label: "Reset interface cost", Params: actions.P(actions.Iface), State: "ospf_cost", Key: keyIface, Clears: true,
			Run: func(c OSPFCapable, a types.ActionEntry) ([][]string, error) { return c.OSPFRemoveCost(a.Iface), nil }},
		actions.Action[OSPFCapable]{Type: "ospf_set_priority", Label: "Set interface priority", Params: actions.P(actions.Iface, ospfPriority), State: "ospf_priority", Key: keyIface,
			Run: func(c OSPFCapable, a types.ActionEntry) ([][]string, error) {
				return c.OSPFSetPriority(a.Iface, *a.Priority), nil
			}},
		actions.Action[OSPFCapable]{Type: "ospf_remove_priority", Label: "Reset interface priority", Params: actions.P(actions.Iface), State: "ospf_priority", Key: keyIface, Clears: true,
			Run: func(c OSPFCapable, a types.ActionEntry) ([][]string, error) {
				return c.OSPFRemovePriority(a.Iface), nil
			}},
		actions.Action[OSPFCapable]{Type: "ospf_set_timers", Label: "Set hello and dead intervals", Params: actions.P(actions.Iface, ospfHello, ospfDead), State: "ospf_timers", Key: keyIface,
			Run: func(c OSPFCapable, a types.ActionEntry) ([][]string, error) {
				if a.DeadInterval <= a.HelloInterval {
					return nil, fmt.Errorf("%s: dead_interval must be longer than hello_interval, got %d and %d", a.Type, a.DeadInterval, a.HelloInterval)
				}
				return c.OSPFSetTimers(a.Iface, a.HelloInterval, a.DeadInterval), nil
			}},
		actions.Action[OSPFCapable]{Type: "ospf_remove_timers", Label: "Reset hello and dead intervals", Params: actions.P(actions.Iface), State: "ospf_timers", Key: keyIface, Clears: true,
			Run: func(c OSPFCapable, a types.ActionEntry) ([][]string, error) { return c.OSPFRemoveTimers(a.Iface), nil }},
		actions.Action[OSPFCapable]{Type: "ospf_set_network_type", Label: "Set interface network type", Params: actions.P(actions.Iface, actions.NetworkType.OneOf(OSPFNetworkTypes...)), State: "ospf_network_type", Key: keyIface,
			Run: func(c OSPFCapable, a types.ActionEntry) ([][]string, error) {
				return c.OSPFSetNetworkType(a.Iface, a.NetworkType), nil
			}},
		actions.Action[OSPFCapable]{Type: "ospf_remove_network_type", Label: "Reset interface network type", Params: actions.P(actions.Iface), State: "ospf_network_type", Key: keyIface, Clears: true,
			Run: func(c OSPFCapable, a types.ActionEntry) ([][]string, error) {
				return c.OSPFRemoveNetworkType(a.Iface), nil
			}},
		actions.Action[OSPFCapable]{Type: "ospf_set_area_type", Label: "Set area type", Params: actions.P(actions.OSPFArea, ospfAreaType), State: "ospf_area_type", Key: keyArea,
			Run: func(c OSPFCapable, a types.ActionEntry) ([][]string, error) {
				return c.OSPFSetAreaType(a.OSPFArea, a.AreaType), nil
			}},
		actions.Action[OSPFCapable]{Type: "ospf_remove_area_type", Label: "Make area normal again", Params: actions.P(actions.OSPFArea, ospfAreaType), State: "ospf_area_type", Key: keyArea, Clears: true,
			Run: func(c OSPFCapable, a types.ActionEntry) ([][]string, error) {
				return c.OSPFRemoveAreaType(a.OSPFArea, a.AreaType), nil
			}},
		actions.Action[OSPFCapable]{Type: "ospf_add_area_range", Label: "Summarize area", Params: actions.P(actions.OSPFArea, actions.CIDR), State: "ospf_area_range", Key: keyNetworkArea,
			Run: func(c OSPFCapable, a types.ActionEntry) ([][]string, error) {
				return c.OSPFAddAreaRange(a.OSPFArea, a.CIDR), nil
			}},
		actions.Action[OSPFCapable]{Type: "ospf_remove_area_range", Label: "Stop summarizing area", Params: actions.P(actions.OSPFArea, actions.CIDR), State: "ospf_area_range", Key: keyNetworkArea, Clears: true,
			Run: func(c OSPFCapable, a types.ActionEntry) ([][]string, error) {
				return c.OSPFRemoveAreaRange(a.OSPFArea, a.CIDR), nil
			}},
		actions.Action[OSPFCapable]{Type: "ospf_set_authentication", Label: "Authenticate interface", Params: actions.P(actions.Iface, ospfAuthType, actions.AuthKey, ospfAuthKeyID), State: "ospf_auth", Key: keyIface,
			Run: func(c OSPFCapable, a types.ActionEntry) ([][]string, error) {
				keyID, err := ospfAuth(a, true)
				if err != nil {
					return nil, err
				}
				return c.OSPFSetAuthentication(a.Iface, a.AuthType, a.AuthKey, keyID), nil
			}},
		actions.Action[OSPFCapable]{Type: "ospf_remove_authentication", Label: "Stop authenticating interface", Params: actions.P(actions.Iface, ospfAuthType, ospfAuthKeyID), State: "ospf_auth", Key: keyIface, Clears: true,
			Run: func(c OSPFCapable, a types.ActionEntry) ([][]string, error) {
				keyID, err := ospfAuth(a, false)
				if err != nil {
					return nil, err
				}
				return c.OSPFRemoveAuthentication(a.Iface, a.AuthType, keyID), nil
			}},
	)
}
