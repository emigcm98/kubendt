package helpers

import (
	"reflect"
	"testing"

	"kubendt/types"
)

func restoreOps(acts ...types.ActionEntry) []PersistedDriverOperation {
	ops := make([]PersistedDriverOperation, len(acts))
	for i, a := range acts {
		ops[i] = PersistedDriverOperation{ID: int64(i + 1), ActionType: a.Type, Action: a}
	}
	return ops
}

func typesOf(acts []types.ActionEntry) []string {
	out := make([]string, len(acts))
	for i, a := range acts {
		out[i] = a.Type + " " + a.Iface + a.DstCIDR + a.Gateway
	}
	return out
}

func TestRestoreOfPicksWhatTheKernelDropped(t *testing.T) {
	ops := restoreOps(
		types.ActionEntry{Type: "add_static_route", DstCIDR: "10.9.2.0/24", Gateway: "10.9.13.2"},
		types.ActionEntry{Type: "add_static_route", DstCIDR: "10.8.0.0/16", Gateway: "10.9.1.254"},
		types.ActionEntry{Type: "add_static_route", DstCIDR: "fd00:9:2::/64", Gateway: "fd00:9:c::2"},
		types.ActionEntry{Type: "add_static_route", DstCIDR: "10.7.0.0/16", Gateway: "192.0.2.1", Device: "eth3.20"},
		types.ActionEntry{Type: "add_static_route", DstCIDR: "10.6.0.0/16", Gateway: "10.9.13.2", Device: "eth1"},
		types.ActionEntry{Type: "set_default_route", Gateway: "10.9.13.2"},
		types.ActionEntry{Type: "add_static_neighbor", Iface: "eth3", Neighbor: "10.9.13.9", MAC: "02:00:00:00:00:09"},
		types.ActionEntry{Type: "add_static_neighbor", Iface: "eth1", Neighbor: "10.9.1.9", MAC: "02:00:00:00:00:09"},
		types.ActionEntry{Type: "set_ip", Iface: "eth3", CIDR: "fd00:9:c::1/64"},
		types.ActionEntry{Type: "set_ip", Iface: "eth1", CIDR: "fd00:9:e::1/64"},
		types.ActionEntry{Type: "add_vlan_subinterface", Iface: "eth3", VLAN: 20, CIDR: "fd00:9:b::1/64"},
		types.ActionEntry{Type: "set_ip", Iface: "eth3.20", CIDR: "10.9.20.1/24"},
		types.ActionEntry{Type: "add_qdisc", Iface: "eth3", TCParams: &types.TCParamEntry{Delay: "10ms"}},
		types.ActionEntry{Type: "ospf6_add_interface", Iface: "eth3", OSPFArea: "0"},
		types.ActionEntry{Type: "add_blackhole_route", DstCIDR: "10.9.0.0/16"},
		types.ActionEntry{Type: "remove_default_route", Family: "6"},
		types.ActionEntry{Type: "link_up", Iface: "eth3"},
	)
	todo, acts, ids := restoreOf(ops, "eth3", "10.9.13.1/30", []string{"fd00:9:13::1/64"}, true)
	if want := []setItem{{Name: "eth3", Addr: "fd00:9:13::1/64"}}; !reflect.DeepEqual(todo, want) {
		t.Errorf("declared addresses: got %+v, want %+v", todo, want)
	}
	want := []string{
		"set_ip eth3", "add_vlan_subinterface eth3", "set_ip eth3.20",
		"add_static_neighbor eth3",
		"add_static_route 10.9.2.0/2410.9.13.2", "add_static_route fd00:9:2::/64fd00:9:c::2", "add_static_route 10.7.0.0/16192.0.2.1", "set_default_route 10.9.13.2",
	}
	if got := typesOf(acts); !reflect.DeepEqual(got, want) {
		t.Errorf("rows:\n got  %q\n want %q", got, want)
	}
	if want := []int64{9, 11, 12, 7, 1, 3, 4, 6}; !reflect.DeepEqual(ids, want) {
		t.Errorf("ids: got %v, want %v", ids, want)
	}
}

func TestRestoreOfDeclaredAddresses(t *testing.T) {
	for name, tc := range map[string]struct {
		ops   []PersistedDriverOperation
		first string
		extra []string
		want  []setItem
	}{
		"an IPv6-only end gets its first address back": {nil, "fd00:9:12::1/64", nil, []setItem{{Name: "eth2", Addr: "fd00:9:12::1/64"}}},
		"an IPv4 address was never dropped":            {nil, "10.9.13.1/30", []string{"10.9.14.1/30"}, nil},
		"a removed extra stays off": {restoreOps(types.ActionEntry{Type: "remove_ip", Iface: "eth2", CIDR: "fd00:9:a::1/64"}),
			"10.9.13.1/30", []string{"fd00:9:a::1/64", "fd00:9:b::1/64"}, []setItem{{Name: "eth2", Addr: "fd00:9:b::1/64"}}},
		"a removed one set again comes back": {restoreOps(types.ActionEntry{Type: "remove_ip", Iface: "eth2", CIDR: "fd00:9:a::1/64"}, types.ActionEntry{Type: "set_ip", Iface: "eth2", CIDR: "fd00:9:a::1/64"}),
			"10.9.13.1/30", []string{"fd00:9:a::1/64"}, []setItem{{Name: "eth2", Addr: "fd00:9:a::1/64"}}},
		"a first address a replace_ip took the place of stays off, the extras come back": {restoreOps(types.ActionEntry{Type: "replace_ip", Iface: "eth2", CIDR: "fd00:9:f::1/64"}),
			"fd00:9:12::1/64", []string{"fd00:9:a::1/64"}, []setItem{{Name: "eth2", Addr: "fd00:9:a::1/64"}}},
		"a replace_ip on another interface changes nothing": {restoreOps(types.ActionEntry{Type: "replace_ip", Iface: "eth5", CIDR: "fd00:9:f::1/64"}),
			"fd00:9:12::1/64", nil, []setItem{{Name: "eth2", Addr: "fd00:9:12::1/64"}}},
	} {
		todo, _, _ := restoreOf(tc.ops, "eth2", tc.first, tc.extra, true)
		if !reflect.DeepEqual(todo, tc.want) {
			t.Errorf("%s: got %+v, want %+v", name, todo, tc.want)
		}
	}
}

// An interface with no network carries no route by its gateway. With the
// topology unread every such route is sent again: it changes nothing when
// the route is there.
func TestRestoreOfRoutesAndWhatIsKnown(t *testing.T) {
	ops := restoreOps(types.ActionEntry{Type: "add_static_route", DstCIDR: "10.9.2.0/24", Gateway: "10.9.13.2"})
	for name, tc := range map[string]struct {
		first string
		known bool
		want  int
	}{
		"the topology unread":                     {"", false, 1},
		"an interface with no address":            {"", true, 0},
		"the gateway on a network of it":          {"10.9.13.1/30", true, 1},
		"the gateway on no network of it":         {"10.50.0.1/24", true, 0},
		"on no network of it, the topology aside": {"10.50.0.1/24", false, 1},
	} {
		if _, acts, _ := restoreOf(ops, "eth3", tc.first, nil, tc.known); len(acts) != tc.want {
			t.Errorf("%s: got %v, want %d route(s)", name, typesOf(acts), tc.want)
		}
	}
}

// A VLAN subinterface set down by its own name gets back its address, what
// was set on it and the routes through it; an added loopback, its addresses.
func TestRestoreOfSubinterfaceAndLoopbackThemselves(t *testing.T) {
	ops := restoreOps(
		types.ActionEntry{Type: "add_vlan_subinterface", Iface: "eth1", VLAN: 10, CIDR: "fd00:9:b::1/64"},
		types.ActionEntry{Type: "add_vlan_subinterface", Iface: "eth1", VLAN: 100, CIDR: "fd00:9:bb::1/64"},
		types.ActionEntry{Type: "set_ip", Iface: "eth1.10", CIDR: "fd00:9:e::1/64"},
		types.ActionEntry{Type: "set_ip", Iface: "eth1", CIDR: "fd00:9:a::1/64"},
		types.ActionEntry{Type: "add_static_route", DstCIDR: "fd00:9:ee::/64", Gateway: "fd00:9:e::2"},
		types.ActionEntry{Type: "add_static_route", DstCIDR: "fd00:9:aa::/64", Gateway: "fd00:9:a::2"},
		types.ActionEntry{Type: "add_loopback", Iface: "dum0", CIDR: "fd00:9:d0::1/64"},
		types.ActionEntry{Type: "add_loopback", Iface: "dum1", CIDR: "fd00:9:d1::1/64"},
	)
	_, acts, _ := restoreOf(ops, "eth1.10", "", nil, true)
	if got, want := typesOf(acts), []string{"add_vlan_subinterface eth1", "set_ip eth1.10", "add_static_route fd00:9:ee::/64fd00:9:e::2"}; !reflect.DeepEqual(got, want) {
		t.Errorf("eth1.10:\n got  %q\n want %q", got, want)
	}
	if len(acts) > 0 && acts[0].VLAN != 10 {
		t.Errorf("eth1.10: the row of vlan %d came back, want 10", acts[0].VLAN)
	}
	_, acts, _ = restoreOf(ops, "dum0", "", nil, true)
	if got, want := typesOf(acts), []string{"add_loopback dum0"}; !reflect.DeepEqual(got, want) {
		t.Errorf("dum0: got %q, want %q", got, want)
	}
}

func TestRestoreScriptTriesNodadFirst(t *testing.T) {
	got := restoreScript([]setItem{{Name: "eth2", Addr: "fd00:9:12::1/64"}})
	want := "ip addr replace fd00:9:12::1/64 dev eth2 nodad 2>/dev/null || ip addr replace fd00:9:12::1/64 dev eth2 2>/dev/null || echo FAIL eth2 fd00:9:12::1/64"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
