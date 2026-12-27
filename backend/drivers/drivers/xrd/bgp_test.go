package xrd

import (
	"strings"
	"testing"

	"kubendt/capabilities"
	"kubendt/types"
)

func TestXRdBGPPlannedRows(t *testing.T) {
	d := NewXRDRouterDriver()
	const bgp = "router bgp <as> "
	const n4 = bgp + "neighbor 10.0.0.2 "
	const n4f = n4 + "address-family ipv4 unicast"
	for name, c := range map[string]struct {
		rows [][]string
		want string
	}{
		"the process, both families in it": {d.BGPSetRouter(65001, "10.0.0.1"),
			"router bgp 65001 bgp router-id 10.0.0.1 ; router bgp 65001 address-family ipv4 unicast ; router bgp 65001 address-family ipv6 unicast"},
		"with no router id":   {d.BGPSetRouter(65001, ""), "no router bgp 65001 bgp router-id ; router bgp 65001 address-family ipv4 unicast ; router bgp 65001 address-family ipv6 unicast"},
		"the process stopped": {d.BGPRemoveRouter(), "no router bgp <as>"},
		"timers":              {d.BGPSetTimers(3, 9), bgp + "timers bgp 3 9"},
		"a plain neighbour, what it does not set cleared": {d.BGPAddNeighbor(capabilities.BGPNeighbor{Address: "10.0.0.2", RemoteAS: 65002}),
			n4 + "remote-as 65002 ; " + n4f + " ; no " + n4f + " route-reflector-client ; no " + n4f + " next-hop-self ; no " + n4f + " default-originate ; no " +
				n4 + "update-source ; no " + n4 + "ebgp-multihop ; no " + n4 + "password"},
		"a reflector's client by its loopback": {d.BGPAddNeighbor(capabilities.BGPNeighbor{Address: "10.0.0.2", RemoteAS: 65001, UpdateSource: "lo", RouteReflectorClient: true, NextHopSelf: true, Password: "k", Multihop: 2, DefaultOriginate: true}),
			n4 + "remote-as 65001 ; " + n4f + " ; " + n4f + " route-reflector-client ; " + n4f + " next-hop-self ; " + n4f + " default-originate ; " +
				n4 + "update-source Loopback0 ; " + n4 + "ebgp-multihop 2 ; " + n4 + "password clear k"},
		"an IPv6 neighbour in its family": {d.BGPAddNeighbor(capabilities.BGPNeighbor{Address: "fd00::2", RemoteAS: 65002, V6: true})[:2],
			bgp + "neighbor fd00::2 remote-as 65002 ; " + bgp + "neighbor fd00::2 address-family ipv6 unicast"},
		"a neighbour out":         {d.BGPRemoveNeighbor("10.0.0.2"), "no " + n4[:len(n4)-1]},
		"a network":               {d.BGPAddNetwork("10.1.0.0/24", false), bgp + "address-family ipv4 unicast network 10.1.0.0/24"},
		"an IPv6 network out":     {d.BGPRemoveNetwork("fd00:1::/64", true), "no " + bgp + "address-family ipv6 unicast network fd00:1::/64"},
		"an aggregate alone":      {d.BGPAddAggregate("10.0.0.0/8", true, false), bgp + "address-family ipv4 unicast aggregate-address 10.0.0.0/8 summary-only"},
		"an aggregate":            {d.BGPAddAggregate("10.0.0.0/8", false, false), bgp + "address-family ipv4 unicast aggregate-address 10.0.0.0/8"},
		"what IS-IS knows":        {d.BGPRedistribute(capabilities.Redistribution{Source: "isis"}, false), bgp + "address-family ipv4 unicast redistribute isis kubendt"},
		"a redistribution out":    {d.BGPRemoveRedistribute("connected", false), "no " + bgp + "address-family ipv4 unicast redistribute connected"},
		"a policy off a neighbor": {d.BGPRemovePolicy("10.0.0.2", true, false), "no " + n4f + " route-policy kubendt-10-0-0-2-out out ; no route-policy kubendt-10-0-0-2-out"},
	} {
		if got := joined(c.rows); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", name, got, c.want)
		}
	}
}

// A policy is one block: what it denies dropped, what it permits (all of it
// when it names nothing) given the values and passed. The prepends are
// written from the last AS back, since each goes ahead of the path.
func TestXRdPolicyBlock(t *testing.T) {
	pref, med := 200, 50
	for name, c := range map[string]struct {
		p    capabilities.BGPPolicy
		want string
	}{
		"values alone": {capabilities.BGPPolicy{Neighbor: "10.0.0.2", LocalPreference: &pref},
			"route-policy kubendt-10-0-0-2-in\n  set local-preference 200\n  pass\nend-policy"},
		"a filter and values, outwards": {capabilities.BGPPolicy{Neighbor: "10.0.0.2", Export: true, MED: &med, Prepend: []int{65001, 65001, 65009}, Deny: []string{"10.66.0.0/16"}, Permit: []string{"10.0.0.0/8", "0.0.0.0/0"}},
			"route-policy kubendt-10-0-0-2-out\n  if destination in (10.66.0.0/16 le 32) then\n    drop\n  endif\n  if destination in (10.0.0.0/8 le 32, 0.0.0.0/0) then\n" +
				"    set med 50\n    prepend as-path 65009 1\n    prepend as-path 65001 2\n    pass\n  endif\nend-policy"},
		"a denial alone lets the rest through": {capabilities.BGPPolicy{Neighbor: "fd00::2", V6: true, Deny: []string{"fd00:9::/64"}},
			"route-policy kubendt-fd00--2-in\n  if destination in (fd00:9::/64 le 128) then\n    drop\n  endif\n  pass\nend-policy"},
	} {
		if got := xrdPolicyBlock(c.p); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", name, got, c.want)
		}
	}
}

func TestXRdBGPAsItShowsIt(t *testing.T) {
	summary := xrdBGPSummaryRows(sample(t, "show-bgp-ipv4-unicast-summary.txt"), "4")
	if len(summary) != 4 {
		t.Fatalf("neighbours: %v", summary)
	}
	want := map[string]string{"family": "4", "neighbor": "10.96.13.2", "remote_as": "65002", "state": "Established", "prefixes_received": "1", "uptime": "00:02:24"}
	for k, v := range want {
		if summary[3][k] != v {
			t.Errorf("the border neighbour, %s: got %q, want %q", k, summary[3][k], v)
		}
	}
	// A session that is not up says its state where the count would be, and
	// a long address has its line to itself.
	down := xrdBGPSummaryRows("Neighbor        Spk    AS MsgRcvd MsgSent       TblVer  InQ OutQ  Up/Down  St/PfxRcd\n"+
		"10.9.0.9          0 65001       0       0            0    0    0 00:00:00 Idle\n"+
		"2001:db8:1234:5678::2\n                  0 65002       7       8            5    0    0 00:02:24          3\n", "6")
	if len(down) != 2 || down[0]["state"] != "Idle" || down[0]["prefixes_received"] != "" || down[1]["neighbor"] != "2001:db8:1234:5678::2" || down[1]["prefixes_received"] != "3" {
		t.Errorf("sessions: %v", down)
	}

	routes := xrdBGPRouteRows(sample(t, "show-bgp-ipv4-unicast.txt"), "4")
	if len(routes) != 3 {
		t.Fatalf("routes: %v", routes)
	}
	for name, c := range map[string]struct {
		row  map[string]string
		want map[string]string
	}{
		"one of its own system": {routes[0], map[string]string{"prefix": "10.95.1.0/24", "next_hop": "10.95.0.1", "med": "0", "local_pref": "100", "as_path": "", "best": "yes", "family": "4"}},
		"one from the border":   {routes[2], map[string]string{"prefix": "10.96.3.0/24", "next_hop": "10.96.13.2", "med": "0", "local_pref": "", "as_path": "65002", "best": "yes"}},
	} {
		for k, v := range c.want {
			if c.row[k] != v {
				t.Errorf("%s, %s: got %q, want %q", name, k, c.row[k], v)
			}
		}
	}
	// A second path of a prefix leaves the prefix out, and the best goes first.
	two := xrdBGPRouteRows("   Network            Next Hop            Metric LocPrf Weight Path\n"+
		"* i10.96.3.0/24       10.95.0.12               0    100      0 65002 65003 ?\n"+
		"*>i                   10.95.0.11               0    200      0 65002 i\n"+
		"*> 2001:db8:1234:5678::/64\n"+
		"                      fd96:13::2               0             0 65002 i\n", "4")
	if len(two) != 3 || two[0]["next_hop"] != "10.95.0.11" || two[0]["best"] != "yes" || two[1]["as_path"] != "65002 65003" || two[1]["prefix"] != "10.96.3.0/24" ||
		two[2]["prefix"] != "2001:db8:1234:5678::/64" || two[2]["next_hop"] != "fd96:13::2" {
		t.Errorf("paths: %v", two)
	}
	if rows := xrdBGPRouteRows("% BGP instance 'default' not active\n", "4"); len(rows) != 0 {
		t.Errorf("no BGP, no rows: %v", rows)
	}
}

func TestXRdBGPReadsItsNode(t *testing.T) {
	d := NewXRDRouterDriver()
	for _, a := range []string{"bgp_set_router", "bgp_add_neighbor", "bgp_add_network", "bgp_set_import_policy", "bgp_remove_router", "bgp_set_timers"} {
		if !d.ReadsNode(types.ActionEntry{Type: a}) {
			t.Errorf("%s needs the AS the router runs in", a)
		}
	}
	bfd := types.ActionEntry{Type: "bgp_add_neighbor", Neighbor: "10.0.0.2", RemoteAS: 65002, BFD: true}
	if err := xrdRefusal(bfd); err == nil || !strings.Contains(err.Error(), "no BFD session") {
		t.Errorf("a neighbour watched with BFD: %v", err)
	}
}

// The router of running-config-routing.txt runs BGP in AS 65001 with three
// neighbours of its own AS and two across a border, the IPv4 one with a
// policy of the lab's inwards.
func TestXRdBGPAgainstTheNode(t *testing.T) {
	cfg := routed(t)
	const bgp = "router bgp 65001 "
	const pass = "route-policy kubendt-pass\n  pass\nend-policy"
	border := bgp + "neighbor 10.96.13.2 address-family ipv4 unicast route-policy "
	for name, c := range map[string]struct {
		a    types.ActionEntry
		want string
	}{
		"a network, in the AS the router runs":   {types.ActionEntry{Type: "bgp_add_network", CIDR: "10.1.0.0/24"}, bgp + "address-family ipv4 unicast network 10.1.0.0/24"},
		"the same AS again":                      {types.ActionEntry{Type: "bgp_set_router", AS: 65001}, "no " + bgp + "bgp router-id ; " + bgp + "address-family ipv4 unicast ; " + bgp + "address-family ipv6 unicast"},
		"a neighbour out, its policy with it":    {types.ActionEntry{Type: "bgp_remove_neighbor", Neighbor: "10.96.13.2"}, "no " + bgp + "neighbor 10.96.13.2 ; no route-policy kubendt-10-96-13-2-in"},
		"a border policy off, the pass one back": {types.ActionEntry{Type: "bgp_remove_import_policy", Neighbor: "10.96.13.2"}, pass + " ; " + border + "kubendt-pass in ; no route-policy kubendt-10-96-13-2-in"},
		"a policy that is not there":             {types.ActionEntry{Type: "bgp_remove_export_policy", Neighbor: "10.96.13.2"}, ""},
		"static routes, through the lab's policy": {types.ActionEntry{Type: "bgp_redistribute", Redistribute: "static"},
			"route-policy kubendt-lab\n  if destination in (10.244.1.0/24 le 32) then\n    drop\n  endif\n  pass\nend-policy ; " + bgp + "address-family ipv4 unicast redistribute static route-policy kubendt-lab"},
		"what IS-IS knows, with a metric off": {types.ActionEntry{Type: "bgp_remove_redistribute", Redistribute: "isis"}, "no " + bgp + "address-family ipv4 unicast redistribute isis kubendt"},
	} {
		if got := fromNode(t, cfg, c.a); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", name, got, c.want)
		}
	}
	// BGP stops with its policies, once IS-IS redistributes nothing of it.
	alone := parseXRDConfig(strings.Replace(sample(t, "running-config-routing.txt"), "  redistribute bgp 65001 level-2\n", "", 1))
	if got := fromNode(t, alone, types.ActionEntry{Type: "bgp_remove_router"}); got != "no router bgp 65001 ; no route-policy kubendt-pass ; no route-policy kubendt-10-96-13-2-in" {
		t.Errorf("BGP stopped, its policies with it: %q", got)
	}
	// A neighbour across a border is bound to the pass policy where the lab
	// set none, and one of the router's own AS is not.
	ends := func(a types.ActionEntry) string {
		got := fromNode(t, cfg, a)
		return got[strings.Index(got, "password")+len("password"):]
	}
	if got := ends(types.ActionEntry{Type: "bgp_add_neighbor", Neighbor: "10.96.14.2", RemoteAS: 65003}); got != " ; "+pass+" ; "+bgp+"neighbor 10.96.14.2 address-family ipv4 unicast route-policy kubendt-pass in ; "+bgp+"neighbor 10.96.14.2 address-family ipv4 unicast route-policy kubendt-pass out" {
		t.Errorf("a new neighbour across a border: %q", got)
	}
	if got := ends(types.ActionEntry{Type: "bgp_add_neighbor", Neighbor: "10.96.13.2", RemoteAS: 65002}); got != "" {
		t.Errorf("one bound both ways already: %q", got)
	}
	if got := ends(types.ActionEntry{Type: "bgp_add_neighbor", Neighbor: "10.95.0.9", RemoteAS: 65001}); got != "" {
		t.Errorf("one of its own AS: %q", got)
	}
	if got := ends(types.ActionEntry{Type: "bgp_add_neighbor", Neighbor: "fd96:13::2", RemoteAS: 65001}); !strings.Contains(got, "no "+bgp+"neighbor fd96:13::2 address-family ipv6 unicast route-policy kubendt-pass in") {
		t.Errorf("a border neighbour that joins the AS: %q", got)
	}
	for name, c := range map[string]struct {
		a    types.ActionEntry
		word string
	}{
		"another AS":                 {types.ActionEntry{Type: "bgp_set_router", AS: 65009}, "runs BGP in AS 65001"},
		"a policy for no neighbour":  {types.ActionEntry{Type: "bgp_set_import_policy", Neighbor: "10.9.9.9", Deny: []string{"10.0.0.0/8"}}, "is no neighbor"},
		"kernel routes":              {types.ActionEntry{Type: "bgp_redistribute", Redistribute: "kernel"}, "no kernel routes"},
		"its own routes into itself": {types.ActionEntry{Type: "bgp_redistribute", Redistribute: "bgp"}, "cannot redistribute bgp into bgp"},
	} {
		if _, err := xrdFromConfig(cfg, c.a); err == nil || !strings.Contains(err.Error(), c.word) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A router with no BGP: nothing to remove, and nothing to add to.
	none := parseXRDConfig("hostname x9-0\nend\n")
	if got := fromNode(t, none, types.ActionEntry{Type: "bgp_remove_neighbor", Neighbor: "10.0.0.2"}); got != "" {
		t.Errorf("a removal with no BGP: %q", got)
	}
	if _, err := xrdFromConfig(none, types.ActionEntry{Type: "bgp_add_network", CIDR: "10.1.0.0/24"}); err == nil || !strings.Contains(err.Error(), "runs no BGP") {
		t.Errorf("a network with no BGP: %v", err)
	}
}

// A colour is a set of its own that the policy's block names, written with
// it, and one no policy names any more goes.
func TestXRdColourOnWhatBGPLearns(t *testing.T) {
	d := NewXRDRouterDriver()
	const set = "extcommunity-set opaque kubendt-color-10\n  10\nend-set"
	got := joined(d.BGPSetPolicy(capabilities.BGPPolicy{Neighbor: "10.95.0.2", Color: 10}))
	want := set + " ; route-policy kubendt-10-95-0-2-in\n  set extcommunity color kubendt-color-10\n  pass\nend-policy ; router bgp <as> neighbor 10.95.0.2 address-family ipv4 unicast route-policy kubendt-10-95-0-2-in in"
	if got != want {
		t.Errorf("a colour planned:\n got %q\nwant %q", got, want)
	}
	if block := xrdPolicyBlock(capabilities.BGPPolicy{Neighbor: "10.95.0.2", Permit: []string{"10.95.2.0/24"}, Color: 10}); !strings.Contains(block, "  if destination in (10.95.2.0/24 le 32) then\n    set extcommunity color kubendt-color-10\n    pass\n  endif") {
		t.Errorf("a colour for what the policy permits alone: %q", block)
	}
	// A router with two neighbours whose import policies give colour 10,
	// and a set for colour 20 nobody names.
	cfg := parseXRDConfig("router bgp 65001\n neighbor 10.95.0.2\n  remote-as 65001\n  address-family ipv4 unicast\n   route-policy kubendt-10-95-0-2-in in\n  !\n !\n neighbor 10.95.0.3\n  remote-as 65001\n" +
		"  address-family ipv4 unicast\n   route-policy kubendt-10-95-0-3-in in\n  !\n !\n!\nextcommunity-set opaque kubendt-color-10\n  10\nend-set\n!\nextcommunity-set opaque kubendt-color-20\n  20\nend-set\n!\n" +
		"route-policy kubendt-10-95-0-2-in\n  set extcommunity color kubendt-color-10\n  pass\nend-policy\n!\nroute-policy kubendt-10-95-0-3-in\n  set extcommunity color kubendt-color-10\n  pass\nend-policy\n!\n")
	for name, c := range map[string]struct {
		a    types.ActionEntry
		with []string
		none []string
	}{
		"another colour for one neighbour: the old set stays for the other, the unused one goes": {types.ActionEntry{Type: "bgp_set_import_policy", Neighbor: "10.95.0.2", Color: 30},
			[]string{"extcommunity-set opaque kubendt-color-30\n  30\nend-set", "set extcommunity color kubendt-color-30", "no extcommunity-set opaque kubendt-color-20"}, []string{"no extcommunity-set opaque kubendt-color-10"}},
		"the policy with no colour any more": {types.ActionEntry{Type: "bgp_set_import_policy", Neighbor: "10.95.0.2", LocalPreference: ptrInt(200)},
			[]string{"set local-preference 200"}, []string{"set extcommunity", "no extcommunity-set opaque kubendt-color-10"}},
		"an import policy out":           {types.ActionEntry{Type: "bgp_remove_import_policy", Neighbor: "10.95.0.2"}, []string{"no route-policy kubendt-10-95-0-2-in"}, []string{"no extcommunity-set opaque kubendt-color-10"}},
		"a neighbour out":                {types.ActionEntry{Type: "bgp_remove_neighbor", Neighbor: "10.95.0.3"}, []string{"no route-policy kubendt-10-95-0-3-in"}, []string{"no extcommunity-set opaque kubendt-color-10"}},
		"BGP stopped, every set with it": {types.ActionEntry{Type: "bgp_remove_router"}, []string{"no extcommunity-set opaque kubendt-color-10", "no extcommunity-set opaque kubendt-color-20", "no route-policy kubendt-10-95-0-2-in"}, nil},
	} {
		got := fromNode(t, cfg, c.a)
		for _, w := range c.with {
			if !strings.Contains(got, w) {
				t.Errorf("%s: no %q in %q", name, w, got)
			}
		}
		for _, w := range c.none {
			if strings.Contains(got, w) {
				t.Errorf("%s: %q in %q", name, w, got)
			}
		}
	}
	// A colour beside other settings of the policy is found the same.
	mixed := parseXRDConfig("router bgp 65001\n neighbor 10.95.0.2\n  remote-as 65001\n  address-family ipv4 unicast\n   route-policy kubendt-10-95-0-2-in in\n  !\n !\n!\nextcommunity-set opaque kubendt-color-10\n  10\nend-set\n!\n" +
		"route-policy kubendt-10-95-0-2-in\n  set local-preference 200\n  set extcommunity color kubendt-color-10\n  pass\nend-policy\n!\n")
	if got := fromNode(t, mixed, types.ActionEntry{Type: "bgp_remove_import_policy", Neighbor: "10.95.0.2"}); !strings.Contains(got, "no extcommunity-set opaque kubendt-color-10") {
		t.Errorf("a colour after a local preference, its policy out: %q", got)
	}
	if got := fromNode(t, mixed, types.ActionEntry{Type: "bgp_set_export_policy", Neighbor: "10.95.0.2", MED: ptrInt(5)}); strings.Contains(got, "no extcommunity-set") {
		t.Errorf("a colour after a local preference, another policy set: %q", got)
	}
	// The last policy that names a set takes it along.
	one := parseXRDConfig("router bgp 65001\n neighbor 10.95.0.2\n  remote-as 65001\n  address-family ipv4 unicast\n   route-policy kubendt-10-95-0-2-in in\n  !\n !\n!\nextcommunity-set opaque kubendt-color-10\n  10\nend-set\n!\n" +
		"route-policy kubendt-10-95-0-2-in\n  set extcommunity color kubendt-color-10\n  pass\nend-policy\n!\n")
	if got := fromNode(t, one, types.ActionEntry{Type: "bgp_remove_import_policy", Neighbor: "10.95.0.2"}); !strings.Contains(got, "no extcommunity-set opaque kubendt-color-10") {
		t.Errorf("the last policy of a colour out: %q", got)
	}
}

func ptrInt(n int) *int { return &n }

// What an edge of example 14 printed with colour 10 on what its neighbour
// tells: the colour sits between the next hop and the metric.
func TestXRdBGPRoutesWithAColour(t *testing.T) {
	shown := "   Network            Next Hop            Metric LocPrf Weight Path\n" +
		"*> 192.168.11.0/24    0.0.0.0                  0         32768 i\n" +
		"*>i192.168.12.0/24    10.1.255.4 C:10          0    100      0 i\n" +
		"*>i192.168.21.0/24    10.1.255.4 C:10          0    100      0 65002 i\n" +
		"*>i192.168.22.0/24    10.1.255.4 C:10               100      0 65002 i\n\nProcessed 4 prefixes, 4 paths\n"
	rows := xrdBGPRouteRows(shown, "4")
	if len(rows) != 4 {
		t.Fatalf("routes: %v", rows)
	}
	for i, want := range []map[string]string{
		{"prefix": "192.168.11.0/24", "next_hop": "0.0.0.0", "med": "0", "local_pref": "", "as_path": ""},
		{"prefix": "192.168.12.0/24", "next_hop": "10.1.255.4", "med": "0", "local_pref": "100", "as_path": ""},
		{"prefix": "192.168.21.0/24", "next_hop": "10.1.255.4", "med": "0", "local_pref": "100", "as_path": "65002"},
		{"prefix": "192.168.22.0/24", "next_hop": "10.1.255.4", "med": "", "local_pref": "100", "as_path": "65002"},
	} {
		for k, v := range want {
			if rows[i][k] != v {
				t.Errorf("row %d, %s: got %q, want %q", i, k, rows[i][k], v)
			}
		}
	}
}
