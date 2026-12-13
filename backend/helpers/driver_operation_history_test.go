package helpers

import (
	"kubendt/types"
	"testing"
	"time"
)

func TestParseExecutedAt(t *testing.T) {
	cases := []struct {
		in   string
		ok   bool
		want time.Time
	}{
		{"2026-07-29T17:22:59.067761927Z", true, time.Date(2026, 7, 29, 17, 22, 59, 67761927, time.UTC)},
		{"2026-09-20T21:29:14Z", true, time.Date(2026, 9, 20, 21, 29, 14, 0, time.UTC)},
		{"2026-01-05 10:11:12", true, time.Date(2026, 1, 5, 10, 11, 12, 0, time.UTC)},
		{"not a date", false, time.Time{}},
	}
	for _, tc := range cases {
		got, ok := parseExecutedAt(tc.in)
		if ok != tc.ok || (ok && !got.Equal(tc.want)) {
			t.Fatalf("parseExecutedAt(%q) = %v, %v; want %v, %v", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

// Every pair meets on the same state and key, and the undo keeps or cancels
// as declared: kept where the platform or the cluster would put the state
// back by itself, cancelled where only the history ever set it.
func TestStatePairs(t *testing.T) {
	type pair struct {
		set, clear   types.ActionEntry
		state        string
		undoPersists bool
	}
	pairs := []pair{
		{types.ActionEntry{Type: "link_up", Iface: "eth1"}, types.ActionEntry{Type: "link_down", Iface: "eth1"}, "link", true},
		{types.ActionEntry{Type: "set_ip", Iface: "eth1", CIDR: "10.0.0.9/24"}, types.ActionEntry{Type: "remove_ip", Iface: "eth1", CIDR: "10.0.0.9/24"}, "address", true},
		{types.ActionEntry{Type: "replace_ip", Iface: "eth1", CIDR: "10.0.0.9/24"}, types.ActionEntry{Type: "remove_ip", Iface: "eth1", CIDR: "10.0.0.9/24"}, "address", true},
		{types.ActionEntry{Type: "set_default_route", Gateway: "10.0.0.1"}, types.ActionEntry{Type: "remove_default_route"}, "default_route", true},
		{types.ActionEntry{Type: "set_default_route", Gateway: "fd00::1"}, types.ActionEntry{Type: "remove_default_route", Family: "6"}, "default_route", true},
		{types.ActionEntry{Type: "add_static_route", DstCIDR: "10.1.0.0/16", Gateway: "10.0.0.254"}, types.ActionEntry{Type: "remove_static_route", DstCIDR: "10.1.0.0/16", Gateway: "10.0.0.254"}, "static_route", false},
		{types.ActionEntry{Type: "add_dns_nameserver", DNSServer: "8.8.8.8"}, types.ActionEntry{Type: "remove_dns_nameserver", DNSServer: "8.8.8.8"}, "dns_nameserver", false},
		{types.ActionEntry{Type: "add_dns_search", DNSDomain: "lab"}, types.ActionEntry{Type: "remove_dns_search", DNSDomain: "lab"}, "dns_search", false},
		{types.ActionEntry{Type: "setup_bridge", Bridge: "br0"}, types.ActionEntry{Type: "teardown_bridge", Bridge: "br0"}, "bridge", false},
		{types.ActionEntry{Type: "add_interface_to_bridge", Iface: "eth1", Bridge: "br0"}, types.ActionEntry{Type: "remove_interface_from_bridge", Iface: "eth1", Bridge: "br0"}, "bridge_member", false},
		{types.ActionEntry{Type: "enable_snat", Iface: "eth0"}, types.ActionEntry{Type: "disable_snat", Iface: "eth0"}, "snat", false},
		{types.ActionEntry{Type: "enable_dnat", Iface: "eth4", Protocol: "tcp", ExternalPort: 80, InternalIP: "10.0.4.10", InternalPort: 80}, types.ActionEntry{Type: "disable_dnat", Iface: "eth4", Protocol: "tcp", ExternalPort: 80, InternalIP: "10.0.4.10", InternalPort: 80}, "dnat", false},
		{types.ActionEntry{Type: "ospf_add_network", CIDR: "10.0.0.0/30", OSPFArea: "0"}, types.ActionEntry{Type: "ospf_remove_network", CIDR: "10.0.0.0/30", OSPFArea: "0"}, "ospf_network", false},
		{types.ActionEntry{Type: "ospf_set_router_id", RouterID: "1.1.1.1"}, types.ActionEntry{Type: "ospf_remove_router_id"}, "ospf_router_id", false},
		{types.ActionEntry{Type: "ospf_passive_default"}, types.ActionEntry{Type: "ospf_remove_passive_default"}, "ospf_passive_default", false},
		{types.ActionEntry{Type: "ospf_no_passive", Iface: "eth1"}, types.ActionEntry{Type: "ospf_remove_no_passive", Iface: "eth1"}, "ospf_no_passive", false},
		{types.ActionEntry{Type: "ospf_originate_default"}, types.ActionEntry{Type: "ospf_remove_originate_default"}, "ospf_originate_default", false},
		{types.ActionEntry{Type: "ospf_mtu_ignore", Iface: "eth1"}, types.ActionEntry{Type: "ospf_remove_mtu_ignore", Iface: "eth1"}, "ospf_mtu_ignore", false},
		{types.ActionEntry{Type: "add_qdisc", Iface: "eth1"}, types.ActionEntry{Type: "del_qdisc", Iface: "eth1"}, "qdisc", false},
		{types.ActionEntry{Type: "bgp_set_router", AS: 65001}, types.ActionEntry{Type: "bgp_remove_router"}, "bgp_router", false},
		{types.ActionEntry{Type: "bgp_add_neighbor", Neighbor: "10.0.0.2", RemoteAS: 65002}, types.ActionEntry{Type: "bgp_remove_neighbor", Neighbor: "10.0.0.2"}, "bgp_neighbor", false},
		{types.ActionEntry{Type: "bgp_add_network", CIDR: "10.1.0.0/24"}, types.ActionEntry{Type: "bgp_remove_network", CIDR: "10.1.0.0/24"}, "bgp_network", false},
		{types.ActionEntry{Type: "bgp_redistribute", Redistribute: "connected", Family: "6"}, types.ActionEntry{Type: "bgp_remove_redistribute", Redistribute: "connected", Family: "6"}, "bgp_redistribute", false},
		{types.ActionEntry{Type: "isis_set_router", NET: "49.0001.0000.0000.0001.00"}, types.ActionEntry{Type: "isis_remove_router"}, "isis_router", false},
		{types.ActionEntry{Type: "isis_add_interface", Iface: "eth1", Family: "6"}, types.ActionEntry{Type: "isis_remove_interface", Iface: "eth1"}, "isis_interface", false},
		{types.ActionEntry{Type: "isis_passive_interface", Iface: "eth1"}, types.ActionEntry{Type: "isis_remove_passive_interface", Iface: "eth1"}, "isis_passive", false},
		{types.ActionEntry{Type: "isis_set_metric", Iface: "eth1", Cost: 50}, types.ActionEntry{Type: "isis_remove_metric", Iface: "eth1"}, "isis_metric", false},
		{types.ActionEntry{Type: "isis_set_network_type", Iface: "eth1", NetworkType: "point-to-point"}, types.ActionEntry{Type: "isis_remove_network_type", Iface: "eth1"}, "isis_network_type", false},
		{types.ActionEntry{Type: "isis_redistribute", Redistribute: "connected", Level: "level-1"}, types.ActionEntry{Type: "isis_remove_redistribute", Redistribute: "connected", Level: "level-1"}, "isis_redistribute", false},
		{types.ActionEntry{Type: "nat64_enable", Pool: "172.22.19.0/24"}, types.ActionEntry{Type: "nat64_disable"}, "nat64", false},
		{types.ActionEntry{Type: "firewall_add_rule", Chain: "forward", Rule: 10, Action: "drop", Protocol: "tcp", DstPort: 22}, types.ActionEntry{Type: "firewall_remove_rule", Chain: "forward", Rule: 10}, "firewall_rule", false},
		{types.ActionEntry{Type: "firewall_add_rule", Chain: "input", Rule: 5, Action: "accept", SrcCIDR: "fd00::/64"}, types.ActionEntry{Type: "firewall_remove_rule", Chain: "input", Rule: 5, Family: "6"}, "firewall_rule", false},
	}
	for _, p := range pairs {
		s1, k1, c1, u1 := stateOf(p.set)
		s2, k2, c2, u2 := stateOf(p.clear)
		if s1 != p.state || s2 != p.state || k1 != k2 {
			t.Errorf("%s / %s: states %q %q keys %q %q", p.set.Type, p.clear.Type, s1, s2, k1, k2)
		}
		if c1 || !c2 || u1 || u2 != p.undoPersists {
			t.Errorf("%s / %s: flags set(%v,%v) clear(%v,%v), want undoPersists=%v", p.set.Type, p.clear.Type, c1, u1, c2, u2, p.undoPersists)
		}
	}
	for _, free := range []string{"custom", "nope"} {
		if s, _, _, _ := stateOf(types.ActionEntry{Type: free}); s != "" {
			t.Errorf("%s should carry no state, got %q", free, s)
		}
	}
	if _, k, _, _ := stateOf(types.ActionEntry{Type: "remove_default_route"}); k != "4" {
		t.Errorf("a default route removal without family is IPv4, got key %q", k)
	}
	if _, k1, _, _ := stateOf(types.ActionEntry{Type: "set_ip", Iface: "eth1", CIDR: "a"}); k1 == stateKeyOf("set_ip", "eth2", "a") {
		t.Error("the same address on another interface is another state")
	}
}

func stateKeyOf(typ, iface, cidr string) string {
	_, k, _, _ := stateOf(types.ActionEntry{Type: typ, Iface: iface, CIDR: cidr})
	return k
}

func TestRowsOnStateAndSuperseded(t *testing.T) {
	op := func(id int64, typ, iface, cidr, at string) PersistedDriverOperation {
		return PersistedDriverOperation{ID: id, ActionType: typ, Action: types.ActionEntry{Type: typ, Iface: iface, CIDR: cidr}, ExecutedAt: at}
	}
	ops := []PersistedDriverOperation{
		op(1, "set_ip", "eth2", "10.0.1.9/24", "2026-10-21T11:36:55.100Z"),
		op(2, "remove_ip", "eth2", "10.0.1.9/24", "2026-10-21T11:36:55.200Z"),
		op(3, "remove_ip", "eth2", "10.0.1.77/24", "2026-10-21T11:36:55.300Z"),
		op(4, "link_down", "eth2", "", "2026-10-21T11:36:55.400Z"),
		{ID: 5, ActionType: "set_ip", Action: types.ActionEntry{Iface: "eth3", CIDR: "10.0.1.9/24"}, ExecutedAt: "2026-10-21T11:36:55.500Z"}, // an old row without a type
	}
	ids := func(rows []PersistedDriverOperation) []int64 {
		var out []int64
		for _, r := range rows {
			out = append(out, r.ID)
		}
		return out
	}
	if got := ids(rowsOnState(ops, "address", "eth2 10.0.1.9/24")); len(got) != 2 || got[0] != 1 || got[1] != 2 {
		t.Errorf("rows on the address: %v", got)
	}
	if got := ids(rowsOnState(ops, "address", "eth3 10.0.1.9/24")); len(got) != 1 || got[0] != 5 {
		t.Errorf("a row without a type still has its state: %v", got)
	}
	if got := rowsOnState(ops, "link", "eth1"); len(got) != 0 {
		t.Errorf("another interface's link state: %v", ids(got))
	}

	setJSON := `{"type":"set_ip","iface":"eth2","cidr":"10.0.1.9/24"}`
	setAt, _ := parseExecutedAt("2026-10-21T11:36:55.100Z")
	if !supersededAfter(ops, "address", "eth2 10.0.1.9/24", setJSON, setAt) {
		t.Error("the remove after the set supersedes it")
	}
	removeJSON := `{"type":"remove_ip","iface":"eth2","cidr":"10.0.1.9/24"}`
	removeAt, _ := parseExecutedAt("2026-10-21T11:36:55.200Z")
	if supersededAfter(ops, "address", "eth2 10.0.1.9/24", removeJSON, removeAt) {
		t.Error("nothing touches the address after its remove")
	}
	if supersededAfter(ops, "address", "eth2 10.0.1.50/24", setJSON, setAt) {
		t.Error("another address does not count")
	}
}

// Stopping BGP takes its neighbours, networks and redistributions with it,
// whatever their keys, and nothing else.
func TestRowsOnStatesClearedWith(t *testing.T) {
	ops := []PersistedDriverOperation{
		{ID: 1, ActionType: "bgp_set_router", Action: types.ActionEntry{Type: "bgp_set_router", AS: 65002}},
		{ID: 2, ActionType: "bgp_add_neighbor", Action: types.ActionEntry{Type: "bgp_add_neighbor", Neighbor: "10.0.0.1", RemoteAS: 65001}},
		{ID: 3, ActionType: "bgp_add_neighbor", Action: types.ActionEntry{Type: "bgp_add_neighbor", Neighbor: "fd00::1", RemoteAS: 65003}},
		{ID: 4, ActionType: "bgp_redistribute", Action: types.ActionEntry{Type: "bgp_redistribute", Redistribute: "connected"}},
		{ID: 5, ActionType: "bgp_add_network", Action: types.ActionEntry{Type: "bgp_add_network", CIDR: "10.2.0.0/24"}},
		{ID: 6, ActionType: "set_ip", Action: types.ActionEntry{Type: "set_ip", Iface: "eth1", CIDR: "10.0.0.2/30"}},
		{ID: 7, ActionType: "ospf_add_network", Action: types.ActionEntry{Type: "ospf_add_network", CIDR: "10.2.0.0/24", OSPFArea: "0"}},
	}
	states, keyed := clearedWith(types.ActionEntry{Type: "bgp_remove_router"})
	if len(states) != 7 || keyed {
		t.Fatalf("bgp_remove_router clears %v keyed=%v", states, keyed)
	}
	ids := func(rows []PersistedDriverOperation) []int64 {
		var out []int64
		for _, r := range rows {
			out = append(out, r.ID)
		}
		return out
	}
	if got := ids(rowsOnStates(ops, states, "", false)); len(got) != 4 || got[0] != 2 || got[1] != 3 || got[2] != 4 || got[3] != 5 {
		t.Errorf("rows taken down with BGP: %v", got)
	}
	states, keyed = clearedWith(types.ActionEntry{Type: "bgp_remove_neighbor", Neighbor: "10.0.0.1"})
	if rows := rowsOnStates(ops, states, "10.0.0.1", keyed); len(rows) != 0 {
		t.Errorf("removing one neighbour clears nothing else, got %d rows", len(rows))
	}

	// An interface leaving IS-IS takes its own passive flag and metric, not
	// another interface's.
	isis := []PersistedDriverOperation{
		{ID: 1, ActionType: "isis_add_interface", Action: types.ActionEntry{Type: "isis_add_interface", Iface: "eth1"}},
		{ID: 2, ActionType: "isis_passive_interface", Action: types.ActionEntry{Type: "isis_passive_interface", Iface: "eth1"}},
		{ID: 3, ActionType: "isis_set_metric", Action: types.ActionEntry{Type: "isis_set_metric", Iface: "eth1", Cost: 50}},
		{ID: 4, ActionType: "isis_passive_interface", Action: types.ActionEntry{Type: "isis_passive_interface", Iface: "eth2"}},
		{ID: 5, ActionType: "isis_redistribute", Action: types.ActionEntry{Type: "isis_redistribute", Redistribute: "connected"}},
	}
	states, keyed = clearedWith(types.ActionEntry{Type: "isis_remove_interface", Iface: "eth1"})
	if got := ids(rowsOnStates(isis, states, "eth1", keyed)); !keyed || len(got) != 2 || got[0] != 2 || got[1] != 3 {
		t.Errorf("rows taken down with eth1 leaving IS-IS: %v keyed=%v", got, keyed)
	}
	states, keyed = clearedWith(types.ActionEntry{Type: "isis_remove_router"})
	if got := ids(rowsOnStates(isis, states, "", keyed)); keyed || len(got) != 5 {
		t.Errorf("rows taken down with IS-IS stopping: %v keyed=%v", got, keyed)
	}
}

func TestClearsStateOf(t *testing.T) {
	entry := types.ActionEntry{Type: "table_add", Table: "MyIngress.ipv4_lpm", Action: "MyIngress.ipv4_forward", Match: "10.0.1.1/32", Params: "08:00:00:00:01:11 1"}
	neighbor := types.ActionEntry{Type: "add_static_neighbor", Iface: "eth1", Neighbor: "10.0.1.10", MAC: "08:00:00:00:01:00"}
	cases := []struct {
		name          string
		prior, action types.ActionEntry
		want          bool
	}{
		{"a program load takes the entries with it", types.ActionEntry{Type: "load_program", File: "ecmp.json"}, entry, true},
		{"and the table defaults", types.ActionEntry{Type: "load_program", File: "ecmp.json"}, types.ActionEntry{Type: "table_set_default", Table: "MyIngress.ipv4_lpm", Action: "MyIngress.drop"}, true},
		{"an undo on the same key", types.ActionEntry{Type: "remove_static_neighbor", Iface: "eth1", Neighbor: "10.0.1.10"}, neighbor, true},
		{"an undo on another key", types.ActionEntry{Type: "remove_static_neighbor", Iface: "eth1", Neighbor: "10.0.1.11"}, neighbor, false},
		{"a set clears nothing", entry, entry, false},
		{"clear_dns takes the nameservers", types.ActionEntry{Type: "clear_dns"}, types.ActionEntry{Type: "add_dns_nameserver", DNSServer: "8.8.8.8"}, true},
		{"an action without state", types.ActionEntry{Type: "load_program", File: "ecmp.json"}, types.ActionEntry{Type: "custom"}, false},
		{"a loopback removed takes its addresses", types.ActionEntry{Type: "remove_loopback", Iface: "dum0"}, types.ActionEntry{Type: "set_ip", Iface: "dum0", CIDR: "10.0.50.1/24"}, true},
		{"and what a protocol was told about it", types.ActionEntry{Type: "remove_loopback", Iface: "dum0"}, types.ActionEntry{Type: "ospf_set_cost", Iface: "dum0", Cost: 5}, true},
		{"and its place in a list", types.ActionEntry{Type: "remove_loopback", Iface: "dum0"}, types.ActionEntry{Type: "setup_bridge", Bridge: "br0", Ifaces: []string{"dum0", "eth1"}}, true},
		{"not another interface's", types.ActionEntry{Type: "remove_loopback", Iface: "dum0"}, types.ActionEntry{Type: "set_ip", Iface: "dum1", CIDR: "10.0.51.1/24"}, false},
		{"nor what only mentions it", types.ActionEntry{Type: "remove_loopback", Iface: "dum0"}, types.ActionEntry{Type: "bgp_add_neighbor", Neighbor: "10.0.0.2", RemoteAS: 65002, UpdateSource: "dum0"}, false},
		{"nor dum10 with dum1", types.ActionEntry{Type: "remove_loopback", Iface: "dum1"}, types.ActionEntry{Type: "set_ip", Iface: "dum10", CIDR: "10.0.51.1/24"}, false},
		{"a subinterface removed takes its addresses", types.ActionEntry{Type: "remove_vlan_subinterface", Iface: "eth1", VLAN: 10}, types.ActionEntry{Type: "set_ip", Iface: "eth1.10", CIDR: "10.0.10.1/24"}, true},
		{"and the row that added it", types.ActionEntry{Type: "remove_vlan_subinterface", Iface: "eth1", VLAN: 10}, types.ActionEntry{Type: "add_vlan_subinterface", Iface: "eth1", VLAN: 10}, true},
		{"not its parent's", types.ActionEntry{Type: "remove_vlan_subinterface", Iface: "eth1", VLAN: 10}, types.ActionEntry{Type: "set_ip", Iface: "eth1", CIDR: "10.0.1.1/24"}, false},
		{"nor another VLAN of it", types.ActionEntry{Type: "remove_vlan_subinterface", Iface: "eth1", VLAN: 10}, types.ActionEntry{Type: "add_vlan_subinterface", Iface: "eth1", VLAN: 20}, false},
	}
	for _, c := range cases {
		if got := ClearsStateOf(c.prior, c.action, nil); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

// What goes with a bridge, with a port that leaves it and with the subnets
// of a deleted interface is read from the pod's history.
func TestClearsStateOfReadsTheHistory(t *testing.T) {
	op := func(a types.ActionEntry) PersistedDriverOperation {
		return PersistedDriverOperation{ActionType: a.Type, Action: a}
	}
	ops := []PersistedDriverOperation{
		op(types.ActionEntry{Type: "setup_bridge", Bridge: "br0", Ifaces: []string{"eth1", "eth2"}}),
		op(types.ActionEntry{Type: "add_interface_to_bridge", Iface: "eth3", Bridge: "br0"}),
		op(types.ActionEntry{Type: "setup_bridge", Bridge: "br1", Ifaces: []string{"eth4"}}),
		op(types.ActionEntry{Type: "add_vlan_subinterface", Iface: "eth5", VLAN: 30, CIDR: "10.80.30.1/29"}),
		op(types.ActionEntry{Type: "set_ip", Iface: "eth6", CIDR: "10.80.40.1/29"}),
	}
	down := types.ActionEntry{Type: "teardown_bridge", Bridge: "br0"}
	out := types.ActionEntry{Type: "remove_interface_from_bridge", Iface: "eth1", Bridge: "br0"}
	sub := types.ActionEntry{Type: "remove_vlan_subinterface", Iface: "eth5", VLAN: 30}
	route := func(gw string) types.ActionEntry {
		return types.ActionEntry{Type: "add_static_route", DstCIDR: "10.9.0.0/16", Gateway: gw}
	}
	cases := []struct {
		name          string
		prior, action types.ActionEntry
		want          bool
	}{
		{"a bridge torn down takes its spanning tree", down, types.ActionEntry{Type: "stp_enable", Bridge: "br0", Mode: "stp"}, true},
		{"its flows", down, types.ActionEntry{Type: "add_flow", Bridge: "br0", Flow: "priority=1,actions=normal"}, true},
		{"the address on it", down, types.ActionEntry{Type: "set_ip", Iface: "br0", CIDR: "10.0.0.254/24"}, true},
		{"what sits on its VLAN interface", down, types.ActionEntry{Type: "add_vlan_subinterface", Iface: "br0", VLAN: 10}, true},
		{"the VLAN of a port its row lists", down, types.ActionEntry{Type: "vlan_set_access", Iface: "eth2", VLAN: 10}, true},
		{"the cost of one added later", down, types.ActionEntry{Type: "stp_set_port", Iface: "eth3", Cost: 50}, true},
		{"not the address of a port, which stays an interface", down, types.ActionEntry{Type: "set_ip", Iface: "eth1", CIDR: "10.0.0.1/24"}, false},
		{"not another bridge's", down, types.ActionEntry{Type: "stp_enable", Bridge: "br1", Mode: "stp"}, false},
		{"nor its port's", down, types.ActionEntry{Type: "vlan_set_access", Iface: "eth4", VLAN: 10}, false},
		{"a port taken out loses what it held as one", out, types.ActionEntry{Type: "vlan_set_access", Iface: "eth1", VLAN: 10}, true},
		{"and its place in the bridge's list", out, types.ActionEntry{Type: "setup_bridge", Bridge: "br0", Ifaces: []string{"eth1", "eth2"}}, true},
		{"not its address", out, types.ActionEntry{Type: "set_ip", Iface: "eth1", CIDR: "10.0.0.1/24"}, false},
		{"nor another port's VLAN", out, types.ActionEntry{Type: "vlan_set_access", Iface: "eth2", VLAN: 10}, false},
		{"nor a list of another bridge", out, types.ActionEntry{Type: "setup_bridge", Bridge: "br1", Ifaces: []string{"eth1"}}, false},
		{"a subinterface removed takes the routes through its subnet", sub, route("10.80.30.2"), true},
		{"not one through a subnet that stays", sub, route("10.80.40.2"), false},
	}
	for _, c := range cases {
		if got := ClearsStateOf(c.prior, c.action, ops); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}
