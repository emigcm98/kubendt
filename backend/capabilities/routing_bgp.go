package capabilities

import (
	"fmt"
	"net"
	"regexp"
	"strings"

	"kubendt/actions"
	"kubendt/types"
)

// BGPCapable is one BGP process per router, its neighbours and what it
// announces. A neighbour or a prefix picks its address family by its
// address, redistribute takes `family` (4 by default). Only bgp_set_router
// carries the AS; the rest address the one process on the node.
type BGPCapable interface {
	BGPSetRouter(as int, routerID string) [][]string
	BGPRemoveRouter() [][]string
	BGPSetTimers(keepalive, holdtime int) [][]string
	BGPRemoveTimers() [][]string
	BGPAddNeighbor(n BGPNeighbor) [][]string
	BGPRemoveNeighbor(neighbor string) [][]string
	BGPSetPolicy(p BGPPolicy) [][]string
	BGPRemovePolicy(neighbor string, export, v6 bool) [][]string
	BGPAddNetwork(network string, v6 bool) [][]string
	BGPRemoveNetwork(network string, v6 bool) [][]string
	BGPRedistribute(r Redistribution, v6 bool) [][]string
	BGPRemoveRedistribute(source string, v6 bool) [][]string
	// An aggregate is announced while a more specific prefix is in the
	// table, alone when summaryOnly.
	BGPAddAggregate(prefix string, summaryOnly, v6 bool) [][]string
	BGPRemoveAggregate(prefix string, v6 bool) [][]string
}

// BGPNeighbor is a neighbour as bgp_add_neighbor describes it. What it does
// not set is cleared on the node, so a second add replaces the first.
type BGPNeighbor struct {
	Address              string
	RemoteAS             int
	UpdateSource         string
	Multihop             int
	Password             string
	NextHopSelf          bool
	RouteReflectorClient bool
	DefaultOriginate     bool
	BFD                  bool
	BFDProfile           string
	V6                   bool
}

// BGPPolicy is which routes cross a neighbour in one direction and what is
// set on them. A driver renders it whole, so a clause left out of a second
// call goes.
type BGPPolicy struct {
	Neighbor        string
	Export          bool
	LocalPreference *int
	MED             *int
	Prepend         []int
	Permit          []string
	Deny            []string
	// Color sends what an import policy permits into the path of that
	// colour to the route's next hop, see SRPolicyCapable. 0 for none.
	Color int
	V6    bool
}

// RouteMap is the route-map that holds the policy on the node. Its prefix
// list, when it filters, goes by the same name.
func (p BGPPolicy) RouteMap() string { return BGPRouteMap(p.Neighbor, p.Export) }

// PrefixRule is one line of a policy's prefix list. Le is the longest
// prefix inside it that still matches, 0 for the prefix alone.
type PrefixRule struct {
	Permit bool
	Prefix string
	Le     int
}

// PrefixRules is the policy's filter as a prefix list: what it denies, then
// what it permits, then everything else when it permits nothing by name. A
// prefix stands for the more specific ones too, the default route only for
// itself. Empty when the policy does not filter.
func (p BGPPolicy) PrefixRules() []PrefixRule {
	if len(p.Permit)+len(p.Deny) == 0 {
		return nil
	}
	bits, all := 32, "0.0.0.0/0"
	if p.V6 {
		bits, all = 128, "::/0"
	}
	var rules []PrefixRule
	add := func(permit bool, prefixes []string) {
		for _, prefix := range prefixes {
			r := PrefixRule{Permit: permit, Prefix: prefix, Le: bits}
			if strings.HasSuffix(prefix, "/0") {
				r.Le = 0
			}
			rules = append(rules, r)
		}
	}
	add(false, p.Deny)
	add(true, p.Permit)
	if len(p.Permit) == 0 {
		rules = append(rules, PrefixRule{Permit: true, Prefix: all, Le: bits})
	}
	return rules
}

var notAlnum = regexp.MustCompile(`[^A-Za-z0-9]`)

// BGPRouteMap names the route-map of a neighbour's policy in one direction.
// Only letters, digits and hyphens: VyOS takes no colon in the name.
func BGPRouteMap(neighbor string, export bool) string {
	dir := "in"
	if export {
		dir = "out"
	}
	return "kubendt-" + notAlnum.ReplaceAllString(neighbor, "-") + "-" + dir
}

// BGPSources are the route sources a BGP process may redistribute; the
// driver names ospf and rip by family on the v6 side.
var BGPSources = []string{"connected", "static", "ospf", "rip", "isis", "kernel"}

const (
	maxAS          int64 = 1<<32 - 1
	maxBGPPrepend        = 10
	maxBGPPrefixes       = 50
)

func bgpAS(a types.ActionEntry, field string, n int) error {
	if int64(n) < 1 || int64(n) > maxAS {
		return fmt.Errorf("%s: %s must be between 1 and %d, got %d", a.Type, field, maxAS, n)
	}
	return nil
}

func bgpSource(a types.ActionEntry) (string, error) {
	for _, s := range BGPSources {
		if a.Redistribute == s {
			return s, nil
		}
	}
	return "", fmt.Errorf("%s: redistribute must be one of %v, got %q", a.Type, BGPSources, a.Redistribute)
}

// A password ends up in a line of the router's CLI, so nothing a shell or
// the CLI would read as more than a word. IS-IS keys go by the same rule.
var bgpPasswordRe = regexp.MustCompile(`^[A-Za-z0-9._@%+=,:~-]{1,80}$`)

func bgpNeighbor(a types.ActionEntry) (BGPNeighbor, error) {
	if err := bgpAS(a, "remote_as", a.RemoteAS); err != nil {
		return BGPNeighbor{}, err
	}
	if a.Multihop < 0 || a.Multihop > 255 {
		return BGPNeighbor{}, fmt.Errorf("%s: multihop must be between 1 and 255, got %d", a.Type, a.Multihop)
	}
	if a.Password != "" && !bgpPasswordRe.MatchString(a.Password) {
		return BGPNeighbor{}, fmt.Errorf("%s: password takes up to 80 letters, digits and . _ @ %% + = , : ~ -", a.Type)
	}
	profile, err := bfdOption(a)
	if err != nil {
		return BGPNeighbor{}, err
	}
	return BGPNeighbor{
		Address: a.Neighbor, RemoteAS: a.RemoteAS, UpdateSource: a.UpdateSource, Multihop: a.Multihop, Password: a.Password,
		NextHopSelf: a.NextHopSelf, RouteReflectorClient: a.RouteReflectorClient, DefaultOriginate: a.DefaultOriginate,
		BFD: a.BFD, BFDProfile: profile, V6: IsIPv6(a.Neighbor),
	}, nil
}

// The keepalive may not pass a third of the holdtime: a router lowers it to
// that by itself, and what runs would not be what was asked.
func bgpTimers(a types.ActionEntry) error {
	if a.Holdtime < 3 || a.Holdtime > 65535 {
		return fmt.Errorf("%s: holdtime must be between 3 and 65535 seconds, got %d", a.Type, a.Holdtime)
	}
	if a.Keepalive < 1 || a.Keepalive > a.Holdtime/3 {
		return fmt.Errorf("%s: keepalive must be between 1 and a third of the holdtime (%d), got %d", a.Type, a.Holdtime/3, a.Keepalive)
	}
	return nil
}

func bgpPolicy(a types.ActionEntry, export bool) (BGPPolicy, error) {
	if a.LocalPreference == nil && a.MED == nil && len(a.Prepend) == 0 && len(a.Permit)+len(a.Deny) == 0 && a.Color == 0 {
		fields := "local_preference, med, prepend, permit, deny"
		if !export {
			fields += ", color"
		}
		return BGPPolicy{}, fmt.Errorf("%s: needs one of %s", a.Type, fields)
	}
	v6 := IsIPv6(a.Neighbor)
	// A colour goes on what the router learns, and a path ends at an IPv4
	// address.
	switch {
	case a.Color == 0:
	case export:
		return BGPPolicy{}, fmt.Errorf("%s: color goes on what the router learns, with bgp_set_import_policy", a.Type)
	case v6:
		return BGPPolicy{}, fmt.Errorf("%s: color goes with an IPv4 neighbor, a path ends at an IPv4 address", a.Type)
	case a.Color < 1 || a.Color > MaxColor:
		return BGPPolicy{}, fmt.Errorf("%s: color is between 1 and %d, got %d", a.Type, MaxColor, a.Color)
	}
	if n := len(a.Permit) + len(a.Deny); n > maxBGPPrefixes {
		return BGPPolicy{}, fmt.Errorf("%s: permit and deny take up to %d prefixes together, got %d", a.Type, maxBGPPrefixes, n)
	}
	for _, prefix := range append(append([]string{}, a.Permit...), a.Deny...) {
		if IsIPv6(prefix) != v6 {
			return BGPPolicy{}, fmt.Errorf("%s: prefix %s is not of the family of neighbor %s", a.Type, prefix, a.Neighbor)
		}
	}
	for field, v := range map[string]*int{"local_preference": a.LocalPreference, "med": a.MED} {
		if v != nil && int64(*v) > maxAS {
			return BGPPolicy{}, fmt.Errorf("%s: %s must be between 0 and %d, got %d", a.Type, field, maxAS, *v)
		}
	}
	if len(a.Prepend) > maxBGPPrepend {
		return BGPPolicy{}, fmt.Errorf("%s: prepend takes up to %d AS numbers, got %d", a.Type, maxBGPPrepend, len(a.Prepend))
	}
	for _, as := range a.Prepend {
		if err := bgpAS(a, "prepend", as); err != nil {
			return BGPPolicy{}, err
		}
	}
	return BGPPolicy{Neighbor: a.Neighbor, Export: export, LocalPreference: a.LocalPreference, MED: a.MED, Prepend: a.Prepend, Permit: a.Permit, Deny: a.Deny, Color: a.Color, V6: v6}, nil
}

// An aggregate is a network, not an address inside one.
func bgpAggregate(a types.ActionEntry) error {
	if _, n, err := net.ParseCIDR(a.CIDR); err != nil || n.String() != a.CIDR {
		return fmt.Errorf("%s: cidr must be a network prefix like 10.1.0.0/16, got %q", a.Type, a.CIDR)
	}
	return nil
}

// ASPath is the AS numbers of a prepend as a router writes them.
func ASPath(path []int) string {
	out := make([]string, len(path))
	for i, as := range path {
		out[i] = fmt.Sprint(as)
	}
	return strings.Join(out, " ")
}

func init() {
	policyParams := actions.P(actions.Neighbor, actions.Permit, actions.Deny, actions.LocalPref, actions.MED, actions.Prepend)
	// A policy lives under its neighbour, and both under the process.
	policies := []string{"bgp_import_policy", "bgp_export_policy"}
	setPolicy := func(export bool) func(c BGPCapable, a types.ActionEntry) ([][]string, error) {
		return func(c BGPCapable, a types.ActionEntry) ([][]string, error) {
			p, err := bgpPolicy(a, export)
			if err != nil {
				return nil, err
			}
			if p.Color != 0 {
				if _, ok := actions.As[SRPolicyCapable](c, "SRPolicyCapable"); !ok {
					return nil, fmt.Errorf("%s: color sends routes into a path from a PCE, which this node has none of", a.Type)
				}
			}
			return c.BGPSetPolicy(p), nil
		}
	}
	removePolicy := func(export bool) func(c BGPCapable, a types.ActionEntry) ([][]string, error) {
		return func(c BGPCapable, a types.ActionEntry) ([][]string, error) {
			return c.BGPRemovePolicy(a.Neighbor, export, IsIPv6(a.Neighbor)), nil
		}
	}
	actions.Register[BGPCapable](
		actions.Capability{ID: "BGPCapable", Family: actions.FamilyRouting, Label: "BGP Routing", Description: "One BGP process per router: its AS, its neighbours with their policy and the prefixes it announces, IPv4 and IPv6 by the address."},
		actions.Action[BGPCapable]{Type: "bgp_set_router", Label: "Run BGP in an AS", Params: actions.P(actions.AS, actions.RouterID.Optional()), State: "bgp_router", KeepsPlace: true,
			Run: func(c BGPCapable, a types.ActionEntry) ([][]string, error) {
				if err := bgpAS(a, "as", a.AS); err != nil {
					return nil, err
				}
				return c.BGPSetRouter(a.AS, a.RouterID), nil
			}},
		actions.Action[BGPCapable]{Type: "bgp_remove_router", Label: "Stop BGP", State: "bgp_router", Clears: true, ClearsAlso: append([]string{"bgp_neighbor", "bgp_network", "bgp_aggregate", "bgp_redistribute", "bgp_timers"}, policies...),
			Run: func(c BGPCapable, a types.ActionEntry) ([][]string, error) { return c.BGPRemoveRouter(), nil }},
		actions.Action[BGPCapable]{Type: "bgp_set_timers", Label: "Set timers", Params: actions.P(actions.Keepalive, actions.Holdtime), State: "bgp_timers",
			Run: func(c BGPCapable, a types.ActionEntry) ([][]string, error) {
				if err := bgpTimers(a); err != nil {
					return nil, err
				}
				return c.BGPSetTimers(a.Keepalive, a.Holdtime), nil
			}},
		actions.Action[BGPCapable]{Type: "bgp_remove_timers", Label: "Reset timers", State: "bgp_timers", Clears: true,
			Run: func(c BGPCapable, a types.ActionEntry) ([][]string, error) { return c.BGPRemoveTimers(), nil }},
		actions.Action[BGPCapable]{Type: "bgp_add_neighbor", Label: "Add neighbor", State: "bgp_neighbor", Key: keyNeighbor, KeepsPlace: true,
			Params: actions.P(actions.Neighbor, actions.RemoteAS, actions.UpdateSource, actions.Multihop, actions.Password, actions.NextHopSelf, actions.RRClient, actions.DefaultOrig, actions.BFD, actions.BFDProfile.Optional()),
			Run: func(c BGPCapable, a types.ActionEntry) ([][]string, error) {
				n, err := bgpNeighbor(a)
				if err != nil {
					return nil, err
				}
				return c.BGPAddNeighbor(n), nil
			}},
		actions.Action[BGPCapable]{Type: "bgp_remove_neighbor", Label: "Remove neighbor", Params: actions.P(actions.Neighbor), State: "bgp_neighbor", Key: keyNeighbor, Clears: true, ClearsAlso: policies,
			Run: func(c BGPCapable, a types.ActionEntry) ([][]string, error) {
				return c.BGPRemoveNeighbor(a.Neighbor), nil
			}},
		actions.Action[BGPCapable]{Type: "bgp_set_import_policy", Label: "Set import policy", Params: append(append([]actions.Param{}, policyParams...), actions.Color.Optional()), State: "bgp_import_policy", Key: keyNeighbor, Run: setPolicy(false)},
		actions.Action[BGPCapable]{Type: "bgp_remove_import_policy", Label: "Remove import policy", Params: actions.P(actions.Neighbor), State: "bgp_import_policy", Key: keyNeighbor, Clears: true, Run: removePolicy(false)},
		actions.Action[BGPCapable]{Type: "bgp_set_export_policy", Label: "Set export policy", Params: policyParams, State: "bgp_export_policy", Key: keyNeighbor, Run: setPolicy(true)},
		actions.Action[BGPCapable]{Type: "bgp_remove_export_policy", Label: "Remove export policy", Params: actions.P(actions.Neighbor), State: "bgp_export_policy", Key: keyNeighbor, Clears: true, Run: removePolicy(true)},
		actions.Action[BGPCapable]{Type: "bgp_add_network", Label: "Announce network", Params: actions.P(actions.CIDR), State: "bgp_network", Key: keyCIDR,
			Run: func(c BGPCapable, a types.ActionEntry) ([][]string, error) {
				return c.BGPAddNetwork(a.CIDR, IsIPv6(a.CIDR)), nil
			}},
		actions.Action[BGPCapable]{Type: "bgp_remove_network", Label: "Stop announcing network", Params: actions.P(actions.CIDR), State: "bgp_network", Key: keyCIDR, Clears: true,
			Run: func(c BGPCapable, a types.ActionEntry) ([][]string, error) {
				return c.BGPRemoveNetwork(a.CIDR, IsIPv6(a.CIDR)), nil
			}},
		actions.Action[BGPCapable]{Type: "bgp_add_aggregate", Label: "Announce aggregate", Params: actions.P(actions.CIDR, actions.SummaryOnly), State: "bgp_aggregate", Key: keyCIDR,
			Run: func(c BGPCapable, a types.ActionEntry) ([][]string, error) {
				if err := bgpAggregate(a); err != nil {
					return nil, err
				}
				return c.BGPAddAggregate(a.CIDR, a.SummaryOnly, IsIPv6(a.CIDR)), nil
			}},
		actions.Action[BGPCapable]{Type: "bgp_remove_aggregate", Label: "Stop announcing aggregate", Params: actions.P(actions.CIDR), State: "bgp_aggregate", Key: keyCIDR, Clears: true,
			Run: func(c BGPCapable, a types.ActionEntry) ([][]string, error) {
				return c.BGPRemoveAggregate(a.CIDR, IsIPv6(a.CIDR)), nil
			}},
		actions.Action[BGPCapable]{Type: "bgp_redistribute", Label: "Redistribute routes", Params: actions.P(actions.Redistribute, actions.AddressFamily, actions.Metric), State: "bgp_redistribute", Key: keyRedistributeFamily,
			Run: func(c BGPCapable, a types.ActionEntry) ([][]string, error) {
				s, err := bgpSource(a)
				if err != nil {
					return nil, err
				}
				r, err := redistribution(a, s, 0, maxAS, false)
				if err != nil {
					return nil, err
				}
				return c.BGPRedistribute(r, a.Family == "6"), nil
			}},
		actions.Action[BGPCapable]{Type: "bgp_remove_redistribute", Label: "Stop redistributing routes", Params: actions.P(actions.Redistribute, actions.AddressFamily), State: "bgp_redistribute", Key: keyRedistributeFamily, Clears: true,
			Run: func(c BGPCapable, a types.ActionEntry) ([][]string, error) {
				s, err := bgpSource(a)
				if err != nil {
					return nil, err
				}
				return c.BGPRemoveRedistribute(s, a.Family == "6"), nil
			}},
	)
}
