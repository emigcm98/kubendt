package capabilities

import (
	"strings"
	"testing"

	"kubendt/actions"
	"kubendt/types"

	"k8s.io/utils/ptr"
)

// ospf6Stub answers the OSPFv3 methods the checks let through.
type ospf6Stub struct{ OSPF6Capable }

func (ospf6Stub) OSPF6SetCost(string, int) [][]string            { return [][]string{{"cost"}} }
func (ospf6Stub) OSPF6SetPriority(string, int) [][]string        { return [][]string{{"priority"}} }
func (ospf6Stub) OSPF6SetTimers(string, int, int) [][]string     { return [][]string{{"timers"}} }
func (ospf6Stub) OSPF6SetNetworkType(string, string) [][]string  { return [][]string{{"network"}} }
func (ospf6Stub) OSPF6SetAreaType(string, string) [][]string     { return [][]string{{"area"}} }
func (ospf6Stub) OSPF6AddAreaRange(string, string) [][]string    { return [][]string{{"range"}} }
func (ospf6Stub) OSPF6RemoveAreaRange(string, string) [][]string { return [][]string{{"range"}} }

func TestOSPF6ActionChecks(t *testing.T) {
	for name, tc := range map[string]struct {
		action types.ActionEntry
		want   string // a word of the error, "" when it goes through
	}{
		"a cost":                     {types.ActionEntry{Type: "ospf6_set_cost", Iface: "eth1", Cost: 50}, ""},
		"a cost past 16 bits":        {types.ActionEntry{Type: "ospf6_set_cost", Iface: "eth1", Cost: 70000}, "cost must be"},
		"a priority of 0":            {types.ActionEntry{Type: "ospf6_set_priority", Iface: "eth1", Priority: ptr.To(0)}, ""},
		"a priority of 256":          {types.ActionEntry{Type: "ospf6_set_priority", Iface: "eth1", Priority: ptr.To(256)}, "priority must be"},
		"timers":                     {types.ActionEntry{Type: "ospf6_set_timers", Iface: "eth1", HelloInterval: 5, DeadInterval: 20}, ""},
		"a dead interval not longer": {types.ActionEntry{Type: "ospf6_set_timers", Iface: "eth1", HelloInterval: 5, DeadInterval: 5}, "longer than hello_interval"},
		"point-to-point":             {types.ActionEntry{Type: "ospf6_set_network_type", Iface: "eth1", NetworkType: "point-to-point"}, ""},
		"a type only OSPF has":       {types.ActionEntry{Type: "ospf6_set_network_type", Iface: "eth1", NetworkType: "non-broadcast"}, "network_type must be one of"},
		"totally-nssa":               {types.ActionEntry{Type: "ospf6_set_area_type", OSPFArea: "1", AreaType: "totally-nssa"}, ""},
		"an area type that is none":  {types.ActionEntry{Type: "ospf6_set_area_type", OSPFArea: "1", AreaType: "normal"}, "area_type must be one of"},
		"a range":                    {types.ActionEntry{Type: "ospf6_add_area_range", OSPFArea: "1", CIDR: "fd00:1::/32"}, ""},
		"an IPv4 range":              {types.ActionEntry{Type: "ospf6_add_area_range", OSPFArea: "1", CIDR: "10.1.0.0/16"}, "must be an IPv6 prefix"},
		"an IPv4 range to take away": {types.ActionEntry{Type: "ospf6_remove_area_range", OSPFArea: "1", CIDR: "10.1.0.0/16"}, "must be an IPv6 prefix"},
	} {
		d, ok := actions.Lookup(tc.action.Type)
		if !ok {
			t.Fatalf("%s: %s is not registered", name, tc.action.Type)
		}
		err := d.Validate(tc.action)
		if err == nil {
			_, err = d.Run(ospf6Stub{}, tc.action)
		}
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("%s: %v", name, err)
		case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
			t.Errorf("%s: got %v, want an error with %q", name, err, tc.want)
		}
	}
}
