package capabilities

import (
	"fmt"
	"regexp"

	"kubendt/actions"
	"kubendt/types"
)

// ISISCapable is one IS-IS process per router, the interfaces that join it
// and what it redistributes. IS-IS carries IPv4 and IPv6 in one protocol,
// so an interface joins for both families unless `family` says one, and
// redistribute takes `family` (4 by default) and the level routes go into.
// A password is the area's for level-1 and the domain's for level-2.
type ISISCapable interface {
	ISISSetRouter(net, level string) [][]string
	ISISRemoveRouter() [][]string
	ISISAddInterface(iface, level string, v4, v6 bool) [][]string
	ISISRemoveInterface(iface string) [][]string
	ISISPassiveInterface(iface string) [][]string
	ISISRemovePassiveInterface(iface string) [][]string
	ISISSetMetric(iface string, metric int) [][]string
	ISISRemoveMetric(iface string) [][]string
	ISISSetNetworkType(iface, networkType string) [][]string
	ISISRemoveNetworkType(iface string) [][]string
	ISISRedistribute(r Redistribution, level string, v6 bool) [][]string
	ISISSetBFD(iface string) [][]string
	ISISRemoveBFD(iface string) [][]string
	ISISRemoveRedistribute(source, level string, v6 bool) [][]string
	ISISOriginateDefault(level string, v6 bool) [][]string
	ISISRemoveOriginateDefault(level string, v6 bool) [][]string
	ISISSetOverloadBit() [][]string
	ISISRemoveOverloadBit() [][]string
	ISISSetTimers(iface string, hello, multiplier int) [][]string
	ISISRemoveTimers(iface string) [][]string
	ISISSetAuthentication(iface, authType, key string) [][]string
	ISISRemoveAuthentication(iface string) [][]string
	ISISSetAreaAuthentication(level, authType, key string) [][]string
	ISISRemoveAreaAuthentication(level string) [][]string
}

// ISISSources are the route sources an IS-IS process may redistribute; the
// driver names ospf and rip by family on the v6 side.
var ISISSources = []string{"connected", "static", "ospf", "rip", "bgp", "kernel"}

// ISISLevels are the process and circuit types; a redistribution goes into
// one level only.
var ISISLevels = []string{"level-1", "level-2", "level-1-2"}

var ISISNetworkTypes = []string{"broadcast", "point-to-point"}

// ISISLSPMTU is the LSP size every KubeNDT router uses, 3 bytes under the
// 1280 of the smallest link the platform allows, so LSPs cross any link
// and routers of different drivers agree on it.
const ISISLSPMTU = 1277

// A NET is an AFI, an area of whole 16-bit groups, a six-byte system id and
// the 00 selector, 8 to 20 bytes in all.
var isisNETRe = regexp.MustCompile(`^[0-9a-fA-F]{2}(\.[0-9a-fA-F]{4}){3,9}\.00$`)

func isisNET(a types.ActionEntry) (string, error) {
	if !isisNETRe.MatchString(a.NET) {
		return "", fmt.Errorf("%s: net must be an IS-IS NET such as 49.0001.0000.0000.0001.00, got %q", a.Type, a.NET)
	}
	return a.NET, nil
}

// isisRedistributeLevel is the level a redistribution goes into, level-2
// unless the action says level-1; the key of the state uses it too.
func isisRedistributeLevel(a types.ActionEntry) string {
	if a.Level == "level-1" {
		return "level-1"
	}
	return "level-2"
}

// isisAuth checks a key, a word of the router's CLI. Its kind is plain, in
// the clear, or md5, which signs with it.
func isisAuth(a types.ActionEntry) error {
	if !bgpPasswordRe.MatchString(a.AuthKey) {
		return fmt.Errorf("%s: auth_key takes up to 80 letters, digits and . _ @ %% + = , : ~ -", a.Type)
	}
	return nil
}

// The values the fields of IS-IS's actions take. A redistribution, a default
// route and an area's key go into one level, not both.
var (
	isisLevel    = actions.Level.OneOf(ISISLevels...)
	isisOneLevel = actions.Level.OneOf("level-1", "level-2")
	isisSources  = actions.Redistribute.OneOf(ISISSources...)
	isisAuthType = actions.AuthType.OneOf(OSPFAuthTypes...)
)

func init() {
	// What is set on an interface in IS-IS and goes with it.
	onInterface := []string{"isis_passive", "isis_metric", "isis_network_type", "isis_timers", "isis_auth", "isis_bfd"}
	actions.Register[ISISCapable](
		actions.Capability{ID: "ISISCapable", Family: actions.FamilyRouting, Label: "IS-IS Routing", Description: "One IS-IS process per router: its NET and level, the interfaces that join it for IPv4, IPv6 or both, and what it redistributes."},
		actions.Action[ISISCapable]{Type: "isis_set_router", Label: "Run IS-IS", Params: actions.P(actions.NET, isisLevel), State: "isis_router", KeepsPlace: true,
			Run: func(c ISISCapable, a types.ActionEntry) ([][]string, error) {
				net, err := isisNET(a)
				if err != nil {
					return nil, err
				}
				return c.ISISSetRouter(net, a.Level), nil
			}},
		actions.Action[ISISCapable]{Type: "isis_remove_router", Label: "Stop IS-IS", State: "isis_router", Clears: true, ClearsAlso: append([]string{"isis_interface", "isis_redistribute", "isis_originate_default", "isis_overload", "isis_area_auth", "isis_segment_routing", "isis_node_index", "isis_traffic_engineering"}, onInterface...),
			Run: func(c ISISCapable, a types.ActionEntry) ([][]string, error) { return c.ISISRemoveRouter(), nil }},
		actions.Action[ISISCapable]{Type: "isis_add_interface", Label: "Add interface", Params: actions.P(actions.Iface, isisLevel, actions.AddressFamily), State: "isis_interface", Key: keyIface, KeepsPlace: true,
			Run: func(c ISISCapable, a types.ActionEntry) ([][]string, error) {
				return c.ISISAddInterface(a.Iface, a.Level, a.Family != "6", a.Family != "4"), nil
			}},
		actions.Action[ISISCapable]{Type: "isis_remove_interface", Label: "Remove interface", Params: actions.P(actions.Iface), State: "isis_interface", Key: keyIface, Clears: true, ClearsAlso: onInterface,
			Run: func(c ISISCapable, a types.ActionEntry) ([][]string, error) {
				return c.ISISRemoveInterface(a.Iface), nil
			}},
		actions.Action[ISISCapable]{Type: "isis_passive_interface", Label: "Make interface passive", Params: actions.P(actions.Iface), State: "isis_passive", Key: keyIface,
			Run: func(c ISISCapable, a types.ActionEntry) ([][]string, error) {
				return c.ISISPassiveInterface(a.Iface), nil
			}},
		actions.Action[ISISCapable]{Type: "isis_remove_passive_interface", Label: "Make interface active", Params: actions.P(actions.Iface), State: "isis_passive", Key: keyIface, Clears: true,
			Run: func(c ISISCapable, a types.ActionEntry) ([][]string, error) {
				return c.ISISRemovePassiveInterface(a.Iface), nil
			}},
		actions.Action[ISISCapable]{Type: "isis_set_metric", Label: "Set interface metric", Params: actions.P(actions.Iface, actions.Cost.Between(1, int(maxISISMetric))), State: "isis_metric", Key: keyIface,
			Run: func(c ISISCapable, a types.ActionEntry) ([][]string, error) {
				return c.ISISSetMetric(a.Iface, a.Cost), nil
			}},
		actions.Action[ISISCapable]{Type: "isis_remove_metric", Label: "Default interface metric", Params: actions.P(actions.Iface), State: "isis_metric", Key: keyIface, Clears: true,
			Run: func(c ISISCapable, a types.ActionEntry) ([][]string, error) {
				return c.ISISRemoveMetric(a.Iface), nil
			}},
		actions.Action[ISISCapable]{Type: "isis_set_network_type", Label: "Set interface network type", Params: actions.P(actions.Iface, actions.NetworkType.OneOf(ISISNetworkTypes...)), State: "isis_network_type", Key: keyIface,
			Run: func(c ISISCapable, a types.ActionEntry) ([][]string, error) {
				return c.ISISSetNetworkType(a.Iface, a.NetworkType), nil
			}},
		actions.Action[ISISCapable]{Type: "isis_remove_network_type", Label: "Default interface network type", Params: actions.P(actions.Iface), State: "isis_network_type", Key: keyIface, Clears: true,
			Run: func(c ISISCapable, a types.ActionEntry) ([][]string, error) {
				return c.ISISRemoveNetworkType(a.Iface), nil
			}},
		actions.Action[ISISCapable]{Type: "isis_set_bfd", Label: "Watch neighbors with BFD", Params: actions.P(actions.Iface), State: "isis_bfd", Key: keyIface,
			Run: func(c ISISCapable, a types.ActionEntry) ([][]string, error) {
				if err := bfdOnInterface(a); err != nil {
					return nil, err
				}
				return c.ISISSetBFD(a.Iface), nil
			}},
		actions.Action[ISISCapable]{Type: "isis_remove_bfd", Label: "Stop watching with BFD", Params: actions.P(actions.Iface), State: "isis_bfd", Key: keyIface, Clears: true,
			Run: func(c ISISCapable, a types.ActionEntry) ([][]string, error) { return c.ISISRemoveBFD(a.Iface), nil }},
		actions.Action[ISISCapable]{Type: "isis_redistribute", Label: "Redistribute routes", Params: actions.P(isisSources, actions.AddressFamily, isisOneLevel, actions.Metric.Between(0, int(maxISISMetric))), State: "isis_redistribute", Key: keyRedistributeFamilyLevel,
			Run: func(c ISISCapable, a types.ActionEntry) ([][]string, error) {
				return c.ISISRedistribute(redistribution(a, false), isisRedistributeLevel(a), a.Family == "6"), nil
			}},
		actions.Action[ISISCapable]{Type: "isis_remove_redistribute", Label: "Stop redistributing routes", Params: actions.P(isisSources, actions.AddressFamily, isisOneLevel), State: "isis_redistribute", Key: keyRedistributeFamilyLevel, Clears: true,
			Run: func(c ISISCapable, a types.ActionEntry) ([][]string, error) {
				return c.ISISRemoveRedistribute(a.Redistribute, isisRedistributeLevel(a), a.Family == "6"), nil
			}},
		actions.Action[ISISCapable]{Type: "isis_originate_default", Label: "Originate default route", Params: actions.P(actions.AddressFamily, isisOneLevel), State: "isis_originate_default", Key: keyFamilyLevel,
			Run: func(c ISISCapable, a types.ActionEntry) ([][]string, error) {
				return c.ISISOriginateDefault(isisRedistributeLevel(a), a.Family == "6"), nil
			}},
		actions.Action[ISISCapable]{Type: "isis_remove_originate_default", Label: "Stop originating default route", Params: actions.P(actions.AddressFamily, isisOneLevel), State: "isis_originate_default", Key: keyFamilyLevel, Clears: true,
			Run: func(c ISISCapable, a types.ActionEntry) ([][]string, error) {
				return c.ISISRemoveOriginateDefault(isisRedistributeLevel(a), a.Family == "6"), nil
			}},
		actions.Action[ISISCapable]{Type: "isis_set_overload_bit", Label: "Set overload bit", State: "isis_overload",
			Run: func(c ISISCapable, a types.ActionEntry) ([][]string, error) { return c.ISISSetOverloadBit(), nil }},
		actions.Action[ISISCapable]{Type: "isis_remove_overload_bit", Label: "Clear overload bit", State: "isis_overload", Clears: true,
			Run: func(c ISISCapable, a types.ActionEntry) ([][]string, error) { return c.ISISRemoveOverloadBit(), nil }},
		actions.Action[ISISCapable]{Type: "isis_set_timers", Label: "Set hello interval and multiplier", Params: actions.P(actions.Iface, actions.HelloInterval.Between(1, 600), actions.HelloMult.Between(2, 100)), State: "isis_timers", Key: keyIface,
			Run: func(c ISISCapable, a types.ActionEntry) ([][]string, error) {
				return c.ISISSetTimers(a.Iface, a.HelloInterval, a.HelloMultiplier), nil
			}},
		actions.Action[ISISCapable]{Type: "isis_remove_timers", Label: "Default hello interval and multiplier", Params: actions.P(actions.Iface), State: "isis_timers", Key: keyIface, Clears: true,
			Run: func(c ISISCapable, a types.ActionEntry) ([][]string, error) { return c.ISISRemoveTimers(a.Iface), nil }},
		actions.Action[ISISCapable]{Type: "isis_set_authentication", Label: "Authenticate interface", Params: actions.P(actions.Iface, isisAuthType, actions.AuthKey), State: "isis_auth", Key: keyIface,
			Run: func(c ISISCapable, a types.ActionEntry) ([][]string, error) {
				if err := isisAuth(a); err != nil {
					return nil, err
				}
				return c.ISISSetAuthentication(a.Iface, a.AuthType, a.AuthKey), nil
			}},
		actions.Action[ISISCapable]{Type: "isis_remove_authentication", Label: "Stop authenticating interface", Params: actions.P(actions.Iface), State: "isis_auth", Key: keyIface, Clears: true,
			Run: func(c ISISCapable, a types.ActionEntry) ([][]string, error) {
				return c.ISISRemoveAuthentication(a.Iface), nil
			}},
		actions.Action[ISISCapable]{Type: "isis_set_area_authentication", Label: "Authenticate a level's LSPs", Params: actions.P(isisOneLevel, isisAuthType, actions.AuthKey), State: "isis_area_auth", Key: keyLevel,
			Run: func(c ISISCapable, a types.ActionEntry) ([][]string, error) {
				if err := isisAuth(a); err != nil {
					return nil, err
				}
				return c.ISISSetAreaAuthentication(isisRedistributeLevel(a), a.AuthType, a.AuthKey), nil
			}},
		actions.Action[ISISCapable]{Type: "isis_remove_area_authentication", Label: "Stop authenticating a level's LSPs", Params: actions.P(isisOneLevel), State: "isis_area_auth", Key: keyLevel, Clears: true,
			Run: func(c ISISCapable, a types.ActionEntry) ([][]string, error) {
				return c.ISISRemoveAreaAuthentication(isisRedistributeLevel(a)), nil
			}},
	)
}

// ISISAreaPassword is the word FRR's syntax has for a level's password:
// level-1 LSPs carry the area's and level-2 ones the domain's.
func ISISAreaPassword(level string) string {
	if level == "level-1" {
		return "area-password"
	}
	return "domain-password"
}
