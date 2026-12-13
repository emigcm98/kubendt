package helpers

import (
	"net/netip"
	"reflect"
	"strings"
	"testing"

	"kubendt/types"
)

func TestRemovedLinkEnds(t *testing.T) {
	uid := func(n int) *int { return &n }
	link := func(a, ai, aip, b, bi, bip string, u int) types.LinkSpec {
		return types.LinkSpec{Node: a, LocalIntf: ai, LocalIP: types.OneAddr(aip), PeerNode: b, PeerIntf: bi, PeerIP: types.OneAddr(bip), UID: uid(u)}
	}
	before := []types.LinkSpec{
		link("h-0", "eth1", "10.0.1.10/24", "sw-0", "eth1", "", 1),
		link("h-1", "eth1", "10.0.2.10/24", "sw-0", "eth2", "", 2),
		link("r-0", "eth3", "10.0.3.1/24", "external", "ens18", "", 3),
	}
	after := []types.LinkSpec{before[0]}
	got := RemovedLinkEnds(before, after)
	if len(got) != 3 || !got["h-1"].Ifaces["eth1"] || !got["sw-0"].Ifaces["eth2"] || !got["r-0"].Ifaces["eth3"] {
		t.Fatalf("got %v", got)
	}
	if want := []netip.Prefix{netip.MustParsePrefix("10.0.2.0/24")}; !reflect.DeepEqual(got["h-1"].Subnets, want) {
		t.Errorf("h-1 lost the subnets %v, want %v", got["h-1"].Subnets, want)
	}
	// Put back under the same names it is a new link, so the old ends are gone.
	again := []types.LinkSpec{before[0], link("h-1", "eth1", "10.0.2.10/24", "sw-0", "eth2", "", 9)}
	got = RemovedLinkEnds(before[:2], again)
	if !got["h-1"].Ifaces["eth1"] || !got["sw-0"].Ifaces["eth2"] || got["h-0"] != nil {
		t.Errorf("a link replaced by a new uid should count as removed, got %v", got)
	}
	if got := RemovedLinkEnds(before, before); len(got) != 0 {
		t.Errorf("nothing changed, got %v", got)
	}
	subnets := KeptSubnetsByPod(before, after)
	if !reflect.DeepEqual(subnets["h-0"], []netip.Prefix{netip.MustParsePrefix("10.0.1.0/24")}) || len(subnets["sw-0"]) != 0 {
		t.Errorf("subnets kept: %v", subnets)
	}
	// A link put back with a new uid keeps nothing: its subnet is that of a new interface.
	if got := KeptSubnetsByPod(before[:2], again); len(got["h-1"]) != 0 || len(got["h-0"]) != 1 {
		t.Errorf("the replaced link's subnets counted as kept: %v", got)
	}
}

func TestForgetRemoved(t *testing.T) {
	op := func(id int64, typ string, a types.ActionEntry) PersistedDriverOperation {
		a.Type = typ
		return PersistedDriverOperation{ID: id, ActionType: typ, Action: a, ExecutedAt: "2026-11-27T10:00:00Z"}
	}
	h := &PodHistory{ops: []PersistedDriverOperation{
		op(1, "setup_bridge", types.ActionEntry{Bridge: "br0", Ifaces: []string{"eth1", "eth2"}}),
		op(2, "replace_ip", types.ActionEntry{Iface: "eth2", CIDR: "10.0.2.1/24"}),
		op(3, "set_default_route", types.ActionEntry{Gateway: "10.0.1.254"}),
		op(4, "setup_bridge", types.ActionEntry{Bridge: "br1", Ifaces: []string{"eth2"}}),
		op(5, "replace_ip", types.ActionEntry{Iface: "eth1", CIDR: "10.0.1.1/24"}),
	}}
	gone := &RemovedEnds{Ifaces: map[string]bool{"eth2": true}}
	forgotten := h.ForgetRemoved(gone, nil)
	var said []string
	for _, f := range forgotten {
		said = append(said, f.String())
	}
	if want := []string{"eth2 in setup_bridge br0", "replace_ip on eth2", "eth2 in setup_bridge br1"}; !reflect.DeepEqual(said, want) {
		t.Errorf("forgot %v, want %v: both bridge lists cut and the address dropped", said, want)
	}
	if got, want := forgottenDetail(forgotten), "Went with the removed link: eth2 in setup_bridge br0, replace_ip on eth2, eth2 in setup_bridge br1. Configure it again if still wanted."; got != want {
		t.Errorf("detail %q, want %q", got, want)
	}
	var ids []int64
	for _, o := range h.Operations() {
		ids = append(ids, o.ID)
	}
	if !reflect.DeepEqual(ids, []int64{1, 3, 4, 5}) {
		t.Errorf("kept %v, want 1, 3, 4, 5 in their order", ids)
	}
	if got := h.Operations()[0].Action.Ifaces; !reflect.DeepEqual(got, []string{"eth1"}) {
		t.Errorf("the bridge keeps %v, want only eth1", got)
	}
	// A bridge with no port left is still a bridge, and what was set on it
	// still finds it at a replay.
	if got := h.Operations()[2]; got.ActionType != "setup_bridge" || len(got.Action.Ifaces) != 0 {
		t.Errorf("the bridge that lost its only port: %+v", got.Action)
	}
	if h.Operations()[0].ExecutedAt != "2026-11-27T10:00:00Z" {
		t.Error("a cut operation keeps its stamp")
	}
	// The route has no interface of its own and no subnet was lost: it stays.
	if len(h.ForgetRemoved(gone, nil)) != 0 {
		t.Error("nothing left to forget, yet something changed")
	}
}

// A subinterface goes with the interface it hangs from, the rows on it too.
func TestForgetRemovedSubinterfaces(t *testing.T) {
	op := func(id int64, typ string, a types.ActionEntry) PersistedDriverOperation {
		a.Type = typ
		return PersistedDriverOperation{ID: id, ActionType: typ, Action: a}
	}
	ops := []PersistedDriverOperation{
		op(1, "add_vlan_subinterface", types.ActionEntry{Iface: "eth1", VLAN: 10}),
		op(2, "set_ip", types.ActionEntry{Iface: "eth1.10", CIDR: "10.0.10.1/24"}),
		op(3, "ospf_set_cost", types.ActionEntry{Iface: "eth1.10", Cost: 5}),
		op(4, "setup_bridge", types.ActionEntry{Bridge: "br0", Ifaces: []string{"eth1.10", "eth2"}}),
		op(5, "set_ip", types.ActionEntry{Iface: "eth10", CIDR: "10.0.2.1/24"}),
		op(6, "set_ip", types.ActionEntry{Iface: "eth10.5", CIDR: "10.0.3.1/24"}),
		op(7, "set_ip", types.ActionEntry{Iface: "eth1.20", CIDR: "10.0.20.1/24"}),
	}
	kept := func(gone *RemovedEnds) []int64 {
		var ids []int64
		for _, o := range withoutForgotten(ops, gone, nil) {
			ids = append(ids, o.ID)
		}
		return ids
	}
	if got := kept(&RemovedEnds{Ifaces: map[string]bool{"eth1": true}}); !reflect.DeepEqual(got, []int64{4, 5, 6}) {
		t.Errorf("kept %v, want the bridge and what is on eth10", got)
	}
	// A link end the pod still has is no subinterface, whatever its name.
	if got := kept(&RemovedEnds{Ifaces: map[string]bool{"eth1": true}, Kept: map[string]bool{"eth1.20": true}}); !reflect.DeepEqual(got, []int64{4, 5, 6, 7}) {
		t.Errorf("kept %v, want the link end eth1.20 left alone", got)
	}
	uid := func(n int) *int { return &n }
	before := []types.LinkSpec{
		{Node: "r-0", LocalIntf: "eth1", PeerNode: "sw-0", PeerIntf: "eth1", UID: uid(1)},
		{Node: "r-0", LocalIntf: "eth1.20", PeerNode: "sw-0", PeerIntf: "eth2", UID: uid(2)},
	}
	if got := RemovedLinkEnds(before, before[1:])["r-0"]; got == nil || !got.Kept["eth1.20"] || got.has("eth1.20") || !got.has("eth1.10") {
		t.Errorf("r-0 lost %+v, want eth1 and its subinterfaces, not the link end eth1.20", got)
	}
}

func TestForgetRemovedRoutes(t *testing.T) {
	route := func(id int64, typ, gw string) PersistedDriverOperation {
		return PersistedDriverOperation{ID: id, ActionType: typ, Action: types.ActionEntry{Type: typ, Gateway: gw}}
	}
	ops := func() *PodHistory {
		return &PodHistory{ops: []PersistedDriverOperation{
			route(1, "set_default_route", "192.168.1.1"),
			route(2, "add_static_route", "10.9.0.1"),
			route(3, "set_default_route", "fd00:a::1"),
			route(4, "set_default_route", "not-an-address"),
		}}
	}
	gone := &RemovedEnds{Ifaces: map[string]bool{"eth1": true}, Subnets: []netip.Prefix{netip.MustParsePrefix("192.168.1.0/24"), netip.MustParsePrefix("fd00:a::/64")}}

	// The host lost its only link: both default routes that sat on it go, the
	// one on a subnet it never lost and the unreadable one stay.
	h := ops()
	forgotten := h.ForgetRemoved(gone, nil)
	if len(forgotten) != 2 || forgotten[0].String() != "set_default_route via 192.168.1.1" {
		t.Errorf("forgot %v, want the IPv4 and the IPv6 default route", forgotten)
	}
	var ids []int64
	for _, o := range h.Operations() {
		ids = append(ids, o.ID)
	}
	if !reflect.DeepEqual(ids, []int64{2, 4}) {
		t.Errorf("kept %v, want 2 and 4", ids)
	}

	// Still a link on the same subnet: the route may well be there through it.
	h = ops()
	if n := len(h.ForgetRemoved(gone, []netip.Prefix{netip.MustParsePrefix("192.168.1.0/24")})); n != 1 {
		t.Errorf("forgot %d, want only the IPv6 one, the IPv4 gateway is still reachable", n)
	}
}

func TestForgottenDetailCaps(t *testing.T) {
	var list []Forgotten
	for _, i := range []string{"eth1", "eth2", "eth3", "eth4", "eth5", "eth6"} {
		list = append(list, Forgotten{Action: types.ActionEntry{Type: "replace_ip", Iface: i}})
	}
	list = append(list, Forgotten{Action: types.ActionEntry{Type: "add_static_route", DstCIDR: "10.0.0.0/8", Gateway: "10.1.0.1"}})
	got := forgottenDetail(list)
	if !strings.Contains(got, "replace_ip on eth4 and 3 more.") || strings.Contains(got, "eth5") {
		t.Errorf("detail not capped at %d: %q", forgottenShown, got)
	}
	if s := list[6].String(); s != "add_static_route 10.0.0.0/8 via 10.1.0.1" {
		t.Errorf("a static route reads %q", s)
	}
}

func TestAddedLinkEnds(t *testing.T) {
	uid := func(n int) *int { return &n }
	kept := types.LinkSpec{UID: uid(1), Node: "h-0", LocalIntf: "eth1", PeerNode: "r-0", PeerIntf: "eth1"}
	before := []types.LinkSpec{kept, {UID: uid(2), Node: "h-1", LocalIntf: "eth1", PeerNode: "r-0", PeerIntf: "eth2"}}
	after := []types.LinkSpec{kept,
		// The same interface under a new uid: the daemon makes it again, so it is added (and removed).
		{UID: uid(3), Node: "h-1", LocalIntf: "eth1", PeerNode: "r-0", PeerIntf: "eth2"},
		{UID: uid(4), Node: "r-0", LocalIntf: "eth3", PeerNode: "external", PeerIntf: "ens18"},
	}
	added := AddedLinkEnds(before, after)
	if got := added["r-0"]; len(got) != 2 || got[0] != "eth2" || got[1] != "eth3" {
		t.Errorf("r-0 got %v, want eth2 and eth3", got)
	}
	if got := added["h-1"]; len(got) != 1 || got[0] != "eth1" {
		t.Errorf("h-1 got %v, want eth1", got)
	}
	if _, touched := added["h-0"]; touched {
		t.Errorf("h-0 kept its link and is listed: %v", added["h-0"])
	}
	if _, listed := added["external"]; listed {
		t.Error("the host side of an uplink is no pod")
	}
	if removed := RemovedLinkEnds(before, after); removed["r-0"] == nil || !removed["r-0"].Ifaces["eth2"] {
		t.Errorf("the redone link is also a removed one for r-0: %v", removed["r-0"])
	}
}

// A dual stack end keeps its second address in the link's attributes: with
// them merged in, the routes of both families go with the link.
func TestRoutesOfBothFamiliesGoWithADualStackLink(t *testing.T) {
	uid := func(n int) *int { return &n }
	links := func() []types.LinkSpec {
		return []types.LinkSpec{
			{Node: "r-0", LocalIntf: "eth1", LocalIP: types.OneAddr("10.0.1.1/30"), PeerNode: "r-1", PeerIntf: "eth1", PeerIP: types.OneAddr("10.0.1.2/30"), UID: uid(1)},
			{Node: "r-0", LocalIntf: "eth2", LocalIP: types.OneAddr("10.0.2.1/30"), PeerNode: "r-2", PeerIntf: "eth1", PeerIP: types.OneAddr("10.0.2.2/30"), UID: uid(2)},
		}
	}
	attrs := map[string]LinkAttrs{
		"r-0/eth1": {LocalAddrs: []string{"fd00:1::1/64"}, PeerAddrs: []string{"fd00:1::2/64"}},
		// Known from the far end only, as when the far end's topology named the link.
		"r-2/eth1": {LocalAddrs: []string{"fd00:2::2/64"}, PeerAddrs: []string{"fd00:2::1/64"}},
	}
	before := withExtraAddresses(links(), attrs)
	if got := before[0].LocalIP.String() + " | " + before[0].PeerIP.String() + " | " + before[1].LocalIP.String(); got != "10.0.1.1/30, fd00:1::1/64 | 10.0.1.2/30, fd00:1::2/64 | 10.0.2.1/30, fd00:2::1/64" {
		t.Fatalf("every address of each end: %s", got)
	}
	after := before[1:]
	gone, kept := RemovedLinkEnds(before, after), KeptSubnetsByPod(before, after)
	if n := len(gone["r-0"].Subnets); n != 2 || len(kept["r-0"]) != 2 {
		t.Fatalf("r-0 lost %v and keeps %v, want two subnets each", gone["r-0"].Subnets, kept["r-0"])
	}

	route := func(id int64, typ string, a types.ActionEntry) PersistedDriverOperation {
		a.Type = typ
		return PersistedDriverOperation{ID: id, ActionType: typ, Action: a}
	}
	h := &PodHistory{ops: []PersistedDriverOperation{
		route(1, "add_static_route", types.ActionEntry{DstCIDR: "10.9.0.0/16", Gateway: "10.0.1.2"}),
		route(2, "add_static_route", types.ActionEntry{DstCIDR: "fd00:9::/64", Gateway: "fd00:1::2"}),
		route(3, "set_default_route", types.ActionEntry{Gateway: "fd00:1::2"}),
		// A backup through the link that stays, and a route that names the
		// interface that went with a gateway on no subnet of it.
		route(4, "add_static_route", types.ActionEntry{DstCIDR: "::/0", Gateway: "fd00:2::2", Distance: 200}),
		route(5, "add_static_route", types.ActionEntry{DstCIDR: "fd00:8::/64", Gateway: "fe80::1", Device: "eth1"}),
		route(6, "add_static_route", types.ActionEntry{DstCIDR: "fd00:7::/64", Gateway: "fe80::1", Device: "eth2"}),
	}}
	forgotten := h.ForgetRemoved(gone["r-0"], kept["r-0"])
	var ids []int64
	for _, o := range h.Operations() {
		ids = append(ids, o.ID)
	}
	if len(forgotten) != 4 || !reflect.DeepEqual(ids, []int64{4, 6}) {
		t.Errorf("forgot %v and kept %v, want the routes through eth1 gone in both families and 4 and 6 kept", forgotten, ids)
	}

	// What takes them out of a node that keeps its routes: each by its
	// gateway, the default route as the route to everything.
	want := []types.ActionEntry{
		{Type: "remove_static_route", DstCIDR: "10.9.0.0/16", Gateway: "10.0.1.2"},
		{Type: "remove_static_route", DstCIDR: "fd00:9::/64", Gateway: "fd00:1::2"},
		{Type: "remove_static_route", DstCIDR: "::/0", Gateway: "fd00:1::2"},
		{Type: "remove_static_route", DstCIDR: "fd00:8::/64", Gateway: "fe80::1", Device: "eth1"},
	}
	if got := routeUndos(forgotten); !reflect.DeepEqual(got, want) {
		t.Errorf("undos:\n got  %+v\n want %+v", got, want)
	}
	// An IPv4 default route, and what is not a route or was only cut.
	others := []Forgotten{
		{Action: types.ActionEntry{Type: "set_default_route", Gateway: "10.0.1.2"}},
		{Action: types.ActionEntry{Type: "replace_ip", Iface: "eth1", CIDR: "10.0.1.1/30"}},
		{Action: types.ActionEntry{Type: "setup_bridge", Bridge: "br0", Ifaces: []string{"eth1", "eth2"}}, Cut: []string{"eth1"}},
	}
	if got := routeUndos(others); !reflect.DeepEqual(got, []types.ActionEntry{{Type: "remove_static_route", DstCIDR: "0.0.0.0/0", Gateway: "10.0.1.2"}}) {
		t.Errorf("undos of the others: %+v", got)
	}
}
