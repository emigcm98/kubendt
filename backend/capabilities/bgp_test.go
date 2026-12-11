package capabilities

import (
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
