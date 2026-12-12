package capabilities

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"kubendt/actions"
	"kubendt/types"

	"k8s.io/utils/ptr"
)

// bgpStub answers every BGP method, so only the action's own checks decide.
type bgpStub struct{ BGPCapable }

func (bgpStub) BGPSetTimers(int, int) [][]string      { return [][]string{{"timers"}} }
func (bgpStub) BGPAddNeighbor(BGPNeighbor) [][]string { return [][]string{{"neighbor"}} }
func (bgpStub) BGPSetPolicy(p BGPPolicy) [][]string   { return [][]string{{p.RouteMap()}} }
func (bgpStub) BGPAddAggregate(prefix string, _, _ bool) [][]string {
	return [][]string{{prefix}}
}
func (bgpStub) BGPRedistribute(r Redistribution, _ bool) [][]string {
	return [][]string{{r.Source}}
}
func (bgpStub) BGPRemovePolicy(n string, export, _ bool) [][]string {
	return [][]string{{BGPRouteMap(n, export)}}
}

func TestBGPActionChecks(t *testing.T) {
	for name, tc := range map[string]struct {
		action types.ActionEntry
		want   string // a word of the error, "" when it goes through
	}{
		"timers":                        {types.ActionEntry{Type: "bgp_set_timers", Keepalive: 3, Holdtime: 9}, ""},
		"a keepalive above a third":     {types.ActionEntry{Type: "bgp_set_timers", Keepalive: 4, Holdtime: 9}, "a third of the holdtime"},
		"a holdtime under three":        {types.ActionEntry{Type: "bgp_set_timers", Keepalive: 1, Holdtime: 2}, "holdtime must be"},
		"a preference of 0":             {types.ActionEntry{Type: "bgp_set_import_policy", Neighbor: "10.0.0.2", LocalPreference: ptr.To(0)}, ""},
		"a med of 0":                    {types.ActionEntry{Type: "bgp_set_export_policy", Neighbor: "10.0.0.2", MED: ptr.To(0)}, ""},
		"a prepend":                     {types.ActionEntry{Type: "bgp_set_export_policy", Neighbor: "fd00::2", Prepend: []int{65001, 65001}}, ""},
		"a policy that sets nothing":    {types.ActionEntry{Type: "bgp_set_import_policy", Neighbor: "10.0.0.2"}, "needs one of"},
		"a prepend of AS 0":             {types.ActionEntry{Type: "bgp_set_export_policy", Neighbor: "10.0.0.2", Prepend: []int{0}}, "prepend must be"},
		"a prepend too long":            {types.ActionEntry{Type: "bgp_set_export_policy", Neighbor: "10.0.0.2", Prepend: make([]int, 11)}, "up to 10"},
		"a preference past 32 bits":     {types.ActionEntry{Type: "bgp_set_import_policy", Neighbor: "10.0.0.2", LocalPreference: ptr.To(1 << 32)}, "local_preference must be"},
		"a neighbour with every option": {types.ActionEntry{Type: "bgp_add_neighbor", Neighbor: "10.0.0.2", RemoteAS: 65001, Password: "s3cret-1", NextHopSelf: true, RouteReflectorClient: true, DefaultOriginate: true}, ""},
		"a password with a space":       {types.ActionEntry{Type: "bgp_add_neighbor", Neighbor: "10.0.0.2", RemoteAS: 65001, Password: "two words"}, "password takes"},
		"a password with a quote":       {types.ActionEntry{Type: "bgp_add_neighbor", Neighbor: "10.0.0.2", RemoteAS: 65001, Password: `a"b`}, "password takes"},
		"a filter alone":                {types.ActionEntry{Type: "bgp_set_import_policy", Neighbor: "10.0.0.2", Deny: []string{"10.9.0.0/16"}}, ""},
		"a v6 filter on a v6 neighbour": {types.ActionEntry{Type: "bgp_set_export_policy", Neighbor: "fd00::2", Permit: []string{"fd00:1::/32"}}, ""},
		"a prefix of the other family":  {types.ActionEntry{Type: "bgp_set_import_policy", Neighbor: "10.0.0.2", Permit: []string{"fd00:1::/32"}}, "not of the family"},
		"an address inside a network":   {types.ActionEntry{Type: "bgp_set_import_policy", Neighbor: "10.0.0.2", Deny: []string{"10.9.0.1/16"}}, "network prefixes"},
		"a bare address as a prefix":    {types.ActionEntry{Type: "bgp_set_import_policy", Neighbor: "10.0.0.2", Deny: []string{"10.9.0.1"}}, "network prefixes"},
		"too many prefixes":             {types.ActionEntry{Type: "bgp_set_import_policy", Neighbor: "10.0.0.2", Deny: make51()}, "up to 50"},
		"an aggregate":                  {types.ActionEntry{Type: "bgp_add_aggregate", CIDR: "10.1.0.0/16", SummaryOnly: true}, ""},
		"an aggregate with host bits":   {types.ActionEntry{Type: "bgp_add_aggregate", CIDR: "10.1.2.3/16"}, "network prefix"},
		"an aggregate with no length":   {types.ActionEntry{Type: "bgp_add_aggregate", CIDR: "10.1.0.0"}, "network prefix"},
		"a metric of 0":                 {types.ActionEntry{Type: "bgp_redistribute", Redistribute: "connected", Metric: ptr.To(0)}, ""},
		"a metric past 32 bits":         {types.ActionEntry{Type: "bgp_redistribute", Redistribute: "connected", Metric: ptr.To(1 << 32)}, "metric must be"},
	} {
		d, ok := actions.Lookup(tc.action.Type)
		if !ok {
			t.Fatalf("%s: %s is not registered", name, tc.action.Type)
		}
		err := d.Validate(tc.action)
		if err == nil {
			_, err = d.Run(bgpStub{}, tc.action)
		}
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("%s: %v", name, err)
		case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
			t.Errorf("%s: got %v, want an error with %q", name, err, tc.want)
		}
	}
}

func TestBGPRouteMapNames(t *testing.T) {
	for neighbor, want := range map[string]string{"10.0.0.2": "kubendt-10-0-0-2-in", "fd00:23::2": "kubendt-fd00-23--2-in"} {
		if got := BGPRouteMap(neighbor, false); got != want {
			t.Errorf("%s: got %s, want %s", neighbor, got, want)
		}
	}
	if got := BGPRouteMap("10.0.0.2", true); got != "kubendt-10-0-0-2-out" {
		t.Errorf("export: %s", got)
	}
}

func make51() []string {
	out := make([]string, 51)
	for i := range out {
		out[i] = fmt.Sprintf("10.%d.0.0/16", i)
	}
	return out
}

// What is denied goes first, a prefix covers what is inside it, the default
// route only itself, and without a permit the rest passes.
func TestBGPPrefixRules(t *testing.T) {
	for name, tc := range map[string]struct {
		policy BGPPolicy
		want   []PrefixRule
	}{
		"no filter": {BGPPolicy{LocalPreference: ptr.To(200)}, nil},
		"deny alone lets the rest through": {BGPPolicy{Deny: []string{"10.9.0.0/16", "0.0.0.0/0"}},
			[]PrefixRule{{false, "10.9.0.0/16", 32}, {false, "0.0.0.0/0", 0}, {true, "0.0.0.0/0", 32}}},
		"permit closes the list": {BGPPolicy{Permit: []string{"10.1.0.0/16"}, Deny: []string{"10.1.9.0/24"}},
			[]PrefixRule{{false, "10.1.9.0/24", 32}, {true, "10.1.0.0/16", 32}}},
		"v6": {BGPPolicy{Deny: []string{"fd00:9::/48"}, V6: true},
			[]PrefixRule{{false, "fd00:9::/48", 128}, {true, "::/0", 128}}},
		"the v6 default alone": {BGPPolicy{Permit: []string{"::/0"}, V6: true}, []PrefixRule{{true, "::/0", 0}}},
	} {
		if got := tc.policy.PrefixRules(); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: got %+v, want %+v", name, got, tc.want)
		}
	}
}
