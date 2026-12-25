package xrd

import (
	"strings"
	"testing"

	"kubendt/types"
)

func TestXRdSegmentRoutingPlanned(t *testing.T) {
	d := NewXRDRouterDriver()
	const sw = "router isis kubendt address-family ipv4 unicast segment-routing mpls"
	const lo = "router isis kubendt interface Loopback0 address-family ipv4 unicast prefix-sid"
	for name, c := range map[string]struct {
		rows [][]string
		want string
	}{
		"the block and the switch": {d.ISISSetSegmentRouting(16000, 23999), "segment-routing global-block 16000 23999 ; " + sw},
		"both off":                 {d.ISISRemoveSegmentRouting(), "no " + sw + " ; no segment-routing global-block"},
		"an index":                 {d.ISISSetNodeIndex("10.95.0.11/32", 11), lo + " index 11"},
		"an index out":             {d.ISISRemoveNodeIndex("10.95.0.11/32"), "no " + lo},
	} {
		if got := joined(c.rows); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", name, got, c.want)
		}
	}
	for _, a := range []string{"isis_set_segment_routing", "isis_remove_segment_routing", "isis_set_node_index", "isis_remove_node_index"} {
		if !d.ReadsNode(types.ActionEntry{Type: a}) {
			t.Errorf("%s depends on what the router holds", a)
		}
	}
}

func TestXRdSegmentRoutingAgainstTheNode(t *testing.T) {
	cfg := labelled(t)
	const sw = "router isis kubendt address-family ipv4 unicast segment-routing mpls"
	const lo = "router isis kubendt interface Loopback0 address-family ipv4 unicast prefix-sid"
	// The same router with a second loopback in IS-IS and a third outside.
	more := parseXRDConfig(strings.NewReplacer(
		"interface MgmtEth0/RP0/CPU0/0\n", "interface Loopback1\n ipv4 address 10.95.100.1 255.255.255.255\n!\ninterface Loopback2\n ipv4 address 10.95.100.2 255.255.255.255\n!\ninterface MgmtEth0/RP0/CPU0/0\n",
		" interface GigabitEthernet0/0/0/0\n  point-to-point\n", " interface Loopback1\n  address-family ipv4 unicast\n  !\n !\n interface GigabitEthernet0/0/0/0\n  point-to-point\n",
	).Replace(sample(t, "running-config-labels.txt")))
	for name, c := range map[string]struct {
		cfg  xrdConfig
		a    types.ActionEntry
		want string
	}{
		"a block of its own":                         {cfg, types.ActionEntry{Type: "isis_set_segment_routing", FirstLabel: 17000, LastLabel: 17999}, "segment-routing global-block 17000 17999 ; " + sw},
		"none named, the catalogue's":                {cfg, types.ActionEntry{Type: "isis_set_segment_routing"}, "segment-routing global-block 16000 23999 ; " + sw},
		"another index for the loopback":             {cfg, types.ActionEntry{Type: "isis_set_node_index", CIDR: "10.95.0.11/32", Index: 21}, lo + " index 21"},
		"an index for a loopback an action added":    {more, types.ActionEntry{Type: "isis_set_node_index", CIDR: "10.95.100.1", Index: 101}, "router isis kubendt interface Loopback1 address-family ipv4 unicast prefix-sid index 101"},
		"the index out, by the address it is on":     {cfg, types.ActionEntry{Type: "isis_remove_node_index", CIDR: "10.95.0.11/32"}, "no " + lo},
		"one out of an address that holds none":      {more, types.ActionEntry{Type: "isis_remove_node_index", CIDR: "10.95.100.1/32"}, ""},
		"one out of an address the router has not":   {cfg, types.ActionEntry{Type: "isis_remove_node_index", CIDR: "10.95.0.99/32"}, ""},
		"segment routing off, its indexes with it":   {cfg, types.ActionEntry{Type: "isis_remove_segment_routing"}, "no " + lo + " ; no " + sw},
		"off on a router that keeps a block written": {parseXRDConfig("router isis kubendt\n net 49.0001.0000.0000.0011.00\nsegment-routing\n global-block 17000 17999\n"), types.ActionEntry{Type: "isis_remove_segment_routing"}, "no segment-routing global-block"},
	} {
		if got := fromNode(t, c.cfg, c.a); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", name, got, c.want)
		}
	}
	off := parseXRDConfig(strings.Replace(sample(t, "running-config-labels.txt"), "  segment-routing mpls\n", "", 1))
	for name, c := range map[string]struct {
		cfg  xrdConfig
		a    types.ActionEntry
		word string
	}{
		"an index with no switch":                      {off, types.ActionEntry{Type: "isis_set_node_index", CIDR: "10.95.0.11/32", Index: 11}, "only while segment routing runs"},
		"an index past the block":                      {cfg, types.ActionEntry{Type: "isis_set_node_index", CIDR: "10.95.0.11/32", Index: 8000}, "does not fit the router's block of 8000 labels"},
		"an index for an address the router has not":   {cfg, types.ActionEntry{Type: "isis_set_node_index", CIDR: "10.95.0.99/32", Index: 5}, "holds 10.95.0.99/32"},
		"an index for a link's address, no host one":   {cfg, types.ActionEntry{Type: "isis_set_node_index", CIDR: "10.95.12.1/32", Index: 5}, "holds 10.95.12.1/32"},
		"an index for a loopback outside IS-IS":        {more, types.ActionEntry{Type: "isis_set_node_index", CIDR: "10.95.100.2/32", Index: 5}, "dum1 is not in IS-IS"},
		"a block the index held does not fit":          {cfg, types.ActionEntry{Type: "isis_set_segment_routing", FirstLabel: 17000, LastLabel: 17009}, "the index 11 of lo does not fit a block of 10 labels"},
		"a block that holds a label written by hand":   {cfg, types.ActionEntry{Type: "isis_set_segment_routing", FirstLabel: 900, LastLabel: 1900}, "the label 1000, written by hand"},
		"segment routing on a router with no IS-IS":    {held(t), types.ActionEntry{Type: "isis_set_segment_routing"}, "IS-IS is not running"},
		"an index on a router with no IS-IS, likewise": {held(t), types.ActionEntry{Type: "isis_set_node_index", CIDR: "10.95.0.11/32", Index: 1}, "IS-IS is not running"},
	} {
		if _, err := xrdFromConfig(c.cfg, c.a); err == nil || !strings.Contains(err.Error(), c.word) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestXRdSegmentRoutingNodesAsItShowsThem(t *testing.T) {
	rows := xrdSRNodeRows(sample(t, "show-isis-database-verbose.txt"))
	if len(rows) != 3 {
		t.Fatalf("nodes: %v", rows)
	}
	for i, want := range []map[string]string{
		{"node": "f1-0", "prefix": "10.95.0.1/32", "index": "1", "label": "16001", "block": "16000-23999"},
		{"node": "x1-0", "prefix": "10.95.0.11/32", "index": "11", "label": "16011", "block": "16000-23999"},
		{"node": "x2-0", "prefix": "10.95.0.12/32", "index": "12", "label": "16012", "block": "16000-23999"},
	} {
		for k, v := range want {
			if rows[i][k] != v {
				t.Errorf("row %d, %s: got %q, want %q", i, k, rows[i][k], v)
			}
		}
	}
	// A router with a block and no index, one known by its id alone, and
	// one of both levels, which is in both databases.
	rows = xrdSRNodeRows("IS-IS kubendt (Level-1) Link State Database\n" +
		"a1.00-00              0x00000004   0xe4c2        753  /1156         0/0/0\n  Hostname:       a1\n    Segment Routing: I:1 V:0, SRGB Base: 17000 Range: 100\n  Metric: 10         IP-Extended 10.0.0.1/32\n    Prefix-SID Index: 7, Algorithm:0, R:0 N:1 P:0 E:0 V:0 L:0\n" +
		"0000.0000.0002.00-00  0x00000004   0xe4c2        753  /1156         0/0/0\n    Segment Routing: I:1 V:0, SRGB Base: 16000 Range: 8000\n  Metric: 10         IP-Extended 10.0.0.2/32\n" +
		"IS-IS kubendt (Level-2) Link State Database\n" +
		"a1.00-00            * 0x00000004   0xe4c2        753  /*            0/0/0\n  Hostname:       a1\n    Segment Routing: I:1 V:0, SRGB Base: 17000 Range: 100\n  Metric: 10         IP-Extended 10.0.0.1/32\n    Prefix-SID Index: 7, Algorithm:0, R:0 N:1 P:0 E:0 V:0 L:0\n" +
		"a3.00-00              0x00000004   0xe4c2        753  /1156         0/0/0\n  Hostname:       a3\n  Metric: 10         IP-Extended 10.0.0.3/32\n")
	if len(rows) != 2 || rows[0]["node"] != "0000.0000.0002" || rows[0]["block"] != "16000-23999" || rows[0]["index"] != "" ||
		rows[1]["node"] != "a1" || rows[1]["label"] != "17007" || rows[1]["block"] != "17000-17099" {
		t.Errorf("odd databases: %v", rows)
	}
}
