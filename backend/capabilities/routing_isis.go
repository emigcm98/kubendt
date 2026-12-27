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

func isisLevel(a types.ActionEntry, allowed []string) (string, error) {
	if a.Level == "" {
		return "", nil
	}
	return isisOneOf(a, "level", a.Level, allowed)
}

// isisRedistributeLevel is the level a redistribution goes into, level-2
// unless the action says level-1; the key of the state uses it too.
func isisRedistributeLevel(a types.ActionEntry) string {
	if a.Level == "level-1" {
		return "level-1"
	}
	return "level-2"
}

// isisAuth checks a key and its kind: plain goes in the clear, md5 signs
// with it. The key is a word of the router's CLI.
func isisAuth(a types.ActionEntry) error {
	if _, err := isisOneOf(a, "auth_type", a.AuthType, OSPFAuthTypes); err != nil {
		return err
	}
	if !bgpPasswordRe.MatchString(a.AuthKey) {
		return fmt.Errorf("%s: auth_key takes up to 80 letters, digits and . _ @ %% + = , : ~ -", a.Type)
	}
	return nil
}

func isisSource(a types.ActionEntry) (string, error) {
	return isisOneOf(a, "redistribute", a.Redistribute, ISISSources)
}

func isisOneOf(a types.ActionEntry, field, value string, allowed []string) (string, error) {
	for _, s := range allowed {
		if value == s {
			return s, nil
		}
	}
	return "", fmt.Errorf("%s: %s must be one of %v, got %q", a.Type, field, allowed, value)
}

func init() {
	// What is set on an interface in IS-IS and goes with it.
	onInterface := []string{"isis_passive", "isis_metric", "isis_network_type", "isis_timers", "isis_auth", "isis_bfd"}
	level12 := []string{"level-1", "level-2"}
	actions.Register[ISISCapable](
		actions.Capability{ID: "ISISCapable", Family: actions.FamilyRouting, Label: "IS-IS Routing", Description: "One IS-IS process per router: its NET and level, the interfaces that join it for IPv4, IPv6 or both, and what it redistributes."},
		actions.Action[ISISCapable]{Type: "isis_set_router", Label: "Run IS-IS", Params: actions.P(actions.NET, actions.Level), State: "isis_router", KeepsPlace: true,
			Run: func(c ISISCapable, a types.ActionEntry) ([][]string, error) {
				net, err := isisNET(a)
				if err != nil {
					return nil, err
				}
				level, err := isisLevel(a, ISISLevels)
				if err != nil {
					return nil, err
				}
				return c.ISISSetRouter(net, level), nil
			}},
		actions.Action[ISISCapable]{Type: "isis_remove_router", Label: "Stop IS-IS", State: "isis_router", Clears: true, ClearsAlso: append([]string{"isis_interface", "isis_redistribute", "isis_originate_default", "isis_overload", "isis_area_auth", "isis_segment_routing", "isis_node_index", "isis_traffic_engineering"}, onInterface...),
			Run: func(c ISISCapable, a types.ActionEntry) ([][]string, error) { return c.ISISRemoveRouter(), nil }},
		actions.Action[ISISCapable]{Type: "isis_add_interface", Label: "Add interface", Params: actions.P(actions.Iface, actions.Level, actions.AddressFamily), State: "isis_interface", Key: keyIface, KeepsPlace: true,
			Run: func(c ISISCapable, a types.ActionEntry) ([][]string, error) {
				level, err := isisLevel(a, ISISLevels)
				if err != nil {
					return nil, err
				}
				return c.ISISAddInterface(a.Iface, level, a.Family != "6", a.Family != "4"), nil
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
		actions.Action[ISISCapable]{Type: "isis_set_metric", Label: "Set interface metric", Params: actions.P(actions.Iface, actions.Cost), State: "isis_metric", Key: keyIface,
			Run: func(c ISISCapable, a types.ActionEntry) ([][]string, error) {
				if a.Cost < 1 || a.Cost > 16777215 {
					return nil, fmt.Errorf("%s: cost must be between 1 and 16777215, got %d", a.Type, a.Cost)
				}
				return c.ISISSetMetric(a.Iface, a.Cost), nil
			}},
		actions.Action[ISISCapable]{Type: "isis_remove_metric", Label: "Default interface metric", Params: actions.P(actions.Iface), State: "isis_metric", Key: keyIface, Clears: true,
			Run: func(c ISISCapable, a types.ActionEntry) ([][]string, error) {
				return c.ISISRemoveMetric(a.Iface), nil
			}},
		actions.Action[ISISCapable]{Type: "isis_set_network_type", Label: "Set interface network type", Params: actions.P(actions.Iface, actions.NetworkType), State: "isis_network_type", Key: keyIface,
			Run: func(c ISISCapable, a types.ActionEntry) ([][]string, error) {
				t, err := isisOneOf(a, "network_type", a.NetworkType, ISISNetworkTypes)
				if err != nil {
					return nil, err
				}
				return c.ISISSetNetworkType(a.Iface, t), nil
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
		actions.Action[ISISCapable]{Type: "isis_redistribute", Label: "Redistribute routes", Params: actions.P(actions.Redistribute, actions.AddressFamily, actions.Level, actions.Metric), State: "isis_redistribute", Key: keyRedistributeFamilyLevel,
			Run: func(c ISISCapable, a types.ActionEntry) ([][]string, error) {
				s, err := isisSource(a)
				if err != nil {
					return nil, err
				}
				if _, err := isisLevel(a, []string{"level-1", "level-2"}); err != nil {
					return nil, err
				}
				r, err := redistribution(a, s, 0, maxISISMetric, false)
				if err != nil {
					return nil, err
				}
				return c.ISISRedistribute(r, isisRedistributeLevel(a), a.Family == "6"), nil
			}},
		actions.Action[ISISCapable]{Type: "isis_remove_redistribute", Label: "Stop redistributing routes", Params: actions.P(actions.Redistribute, actions.AddressFamily, actions.Level), State: "isis_redistribute", Key: keyRedistributeFamilyLevel, Clears: true,
			Run: func(c ISISCapable, a types.ActionEntry) ([][]string, error) {
				s, err := isisSource(a)
				if err != nil {
					return nil, err
				}
				if _, err := isisLevel(a, []string{"level-1", "level-2"}); err != nil {
					return nil, err
				}
				return c.ISISRemoveRedistribute(s, isisRedistributeLevel(a), a.Family == "6"), nil
			}},
		actions.Action[ISISCapable]{Type: "isis_originate_default", Label: "Originate default route", Params: actions.P(actions.AddressFamily, actions.Level), State: "isis_originate_default", Key: keyFamilyLevel,
			Run: func(c ISISCapable, a types.ActionEntry) ([][]string, error) {
				if _, err := isisLevel(a, level12); err != nil {
					return nil, err
				}
				return c.ISISOriginateDefault(isisRedistributeLevel(a), a.Family == "6"), nil
			}},
		actions.Action[ISISCapable]{Type: "isis_remove_originate_default", Label: "Stop originating default route", Params: actions.P(actions.AddressFamily, actions.Level), State: "isis_originate_default", Key: keyFamilyLevel, Clears: true,
			Run: func(c ISISCapable, a types.ActionEntry) ([][]string, error) {
				if _, err := isisLevel(a, level12); err != nil {
					return nil, err
				}
				return c.ISISRemoveOriginateDefault(isisRedistributeLevel(a), a.Family == "6"), nil
			}},
		actions.Action[ISISCapable]{Type: "isis_set_overload_bit", Label: "Set overload bit", State: "isis_overload",
			Run: func(c ISISCapable, a types.ActionEntry) ([][]string, error) { return c.ISISSetOverloadBit(), nil }},
		actions.Action[ISISCapable]{Type: "isis_remove_overload_bit", Label: "Clear overload bit", State: "isis_overload", Clears: true,
			Run: func(c ISISCapable, a types.ActionEntry) ([][]string, error) { return c.ISISRemoveOverloadBit(), nil }},
		actions.Action[ISISCapable]{Type: "isis_set_timers", Label: "Set hello interval and multiplier", Params: actions.P(actions.Iface, actions.HelloInterval, actions.HelloMult), State: "isis_timers", Key: keyIface,
			Run: func(c ISISCapable, a types.ActionEntry) ([][]string, error) {
				if err := ospfRange(a.Type, "hello_interval", a.HelloInterval, 1, 600); err != nil {
					return nil, err
				}
				if err := ospfRange(a.Type, "hello_multiplier", a.HelloMultiplier, 2, 100); err != nil {
					return nil, err
				}
				return c.ISISSetTimers(a.Iface, a.HelloInterval, a.HelloMultiplier), nil
			}},
		actions.Action[ISISCapable]{Type: "isis_remove_timers", Label: "Default hello interval and multiplier", Params: actions.P(actions.Iface), State: "isis_timers", Key: keyIface, Clears: true,
			Run: func(c ISISCapable, a types.ActionEntry) ([][]string, error) { return c.ISISRemoveTimers(a.Iface), nil }},
		actions.Action[ISISCapable]{Type: "isis_set_authentication", Label: "Authenticate interface", Params: actions.P(actions.Iface, actions.AuthType, actions.AuthKey), State: "isis_auth", Key: keyIface,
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
		actions.Action[ISISCapable]{Type: "isis_set_area_authentication", Label: "Authenticate a level's LSPs", Params: actions.P(actions.Level, actions.AuthType, actions.AuthKey), State: "isis_area_auth", Key: keyLevel,
			Run: func(c ISISCapable, a types.ActionEntry) ([][]string, error) {
				if _, err := isisLevel(a, level12); err != nil {
					return nil, err
				}
				if err := isisAuth(a); err != nil {
					return nil, err
				}
				return c.ISISSetAreaAuthentication(isisRedistributeLevel(a), a.AuthType, a.AuthKey), nil
			}},
		actions.Action[ISISCapable]{Type: "isis_remove_area_authentication", Label: "Stop authenticating a level's LSPs", Params: actions.P(actions.Level), State: "isis_area_auth", Key: keyLevel, Clears: true,
			Run: func(c ISISCapable, a types.ActionEntry) ([][]string, error) {
				if _, err := isisLevel(a, level12); err != nil {
					return nil, err
				}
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
