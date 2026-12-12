package capabilities

import (
	"fmt"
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
	BGPRedistribute(source string, v6 bool) [][]string
	BGPRemoveRedistribute(source string, v6 bool) [][]string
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
	V6                   bool
}

// BGPPolicy is what a neighbour's import or export policy sets on every
// route that crosses it. A driver renders it whole, so a clause left out of
// a second call goes.
type BGPPolicy struct {
	Neighbor        string
	Export          bool
	LocalPreference *int
	MED             *int
	Prepend         []int
	V6              bool
}

// RouteMap is the route-map that holds the policy on the node.
func (p BGPPolicy) RouteMap() string { return BGPRouteMap(p.Neighbor, p.Export) }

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
	maxAS         int64 = 1<<32 - 1
	maxBGPPrepend       = 10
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
	return BGPNeighbor{
		Address: a.Neighbor, RemoteAS: a.RemoteAS, UpdateSource: a.UpdateSource, Multihop: a.Multihop, Password: a.Password,
		NextHopSelf: a.NextHopSelf, RouteReflectorClient: a.RouteReflectorClient, DefaultOriginate: a.DefaultOriginate, V6: IsIPv6(a.Neighbor),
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
	if a.LocalPreference == nil && a.MED == nil && len(a.Prepend) == 0 {
		return BGPPolicy{}, fmt.Errorf("%s: needs one of local_preference, med, prepend", a.Type)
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
	return BGPPolicy{Neighbor: a.Neighbor, Export: export, LocalPreference: a.LocalPreference, MED: a.MED, Prepend: a.Prepend, V6: IsIPv6(a.Neighbor)}, nil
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
	policyParams := actions.P(actions.Neighbor, actions.LocalPref, actions.MED, actions.Prepend)
	// A policy lives under its neighbour, and both under the process.
	policies := []string{"bgp_import_policy", "bgp_export_policy"}
	setPolicy := func(export bool) func(c BGPCapable, a types.ActionEntry) ([][]string, error) {
		return func(c BGPCapable, a types.ActionEntry) ([][]string, error) {
			p, err := bgpPolicy(a, export)
			if err != nil {
				return nil, err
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
		actions.Capability{ID: "BGPCapable", Label: "BGP Routing", Description: "One BGP process per router: its AS, its neighbours with their policy and the prefixes it announces, IPv4 and IPv6 by the address."},
		actions.Action[BGPCapable]{Type: "bgp_set_router", Label: "Run BGP in an AS", Params: actions.P(actions.AS, actions.RouterID.Optional()), State: "bgp_router", KeepsPlace: true,
			Run: func(c BGPCapable, a types.ActionEntry) ([][]string, error) {
				if err := bgpAS(a, "as", a.AS); err != nil {
					return nil, err
				}
				return c.BGPSetRouter(a.AS, a.RouterID), nil
			}},
		actions.Action[BGPCapable]{Type: "bgp_remove_router", Label: "Stop BGP", State: "bgp_router", Clears: true, ClearsAlso: append([]string{"bgp_neighbor", "bgp_network", "bgp_redistribute", "bgp_timers"}, policies...),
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
			Params: actions.P(actions.Neighbor, actions.RemoteAS, actions.UpdateSource, actions.Multihop, actions.Password, actions.NextHopSelf, actions.RRClient, actions.DefaultOrig),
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
		actions.Action[BGPCapable]{Type: "bgp_set_import_policy", Label: "Set import policy", Params: policyParams, State: "bgp_import_policy", Key: keyNeighbor, Run: setPolicy(false)},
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
		actions.Action[BGPCapable]{Type: "bgp_redistribute", Label: "Redistribute routes", Params: actions.P(actions.Redistribute, actions.Family), State: "bgp_redistribute", Key: keyRedistributeFamily,
			Run: func(c BGPCapable, a types.ActionEntry) ([][]string, error) {
				s, err := bgpSource(a)
				if err != nil {
					return nil, err
				}
				return c.BGPRedistribute(s, a.Family == "6"), nil
			}},
		actions.Action[BGPCapable]{Type: "bgp_remove_redistribute", Label: "Stop redistributing routes", Params: actions.P(actions.Redistribute, actions.Family), State: "bgp_redistribute", Key: keyRedistributeFamily, Clears: true,
			Run: func(c BGPCapable, a types.ActionEntry) ([][]string, error) {
				s, err := bgpSource(a)
				if err != nil {
					return nil, err
				}
				return c.BGPRemoveRedistribute(s, a.Family == "6"), nil
			}},
	)
}
