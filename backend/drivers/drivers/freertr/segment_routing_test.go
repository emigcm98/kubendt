package freertr

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"kubendt/capabilities"
	"kubendt/types"
)

// A router with two links, a loopback in IS-IS and one that is not, as its
// running config reads. Each case puts on the process's lines, the first
// loopback's and the links'.
func freertrSRSample(process, loopback, ethernet1, ethernet2 []string, top ...string) freertrConfig {
	block := func(head string, lines ...string) string {
		out := []string{head}
		for _, l := range lines {
			out = append(out, " "+l)
		}
		return strings.Join(append(out, " exit", "!"), "\r\n") + "\r\n"
	}
	iface := func(name, address string, more ...string) string {
		return block("interface "+name, append(append([]string{"vrf forwarding v1", "ipv4 address " + address}, more...), "no shutdown")...)
	}
	isis := ""
	if process != nil {
		isis = block("router isis4 1", append([]string{"vrf v1", "net-id 49.0001.0000.0000.0002.00", "is-type level2"}, process...)...)
	}
	in := []string{"router isis4 1 enable", "router isis4 1 passive", "router isis4 1 circuit level2"}
	return parseFreertrConfig("hostname r1-0\r\n!\r\n" + block("vrf definition v1", "rd 1:1") + isis +
		iface("loopback1", "10.90.0.2 255.255.255.255", append(in, loopback...)...) +
		iface("loopback2", "10.90.0.12 255.255.255.255") +
		iface("ethernet0", "10.244.1.131 255.255.255.0") +
		iface("ethernet1", "10.90.1.2 255.255.255.252", ethernet1...) +
		iface("ethernet2", "10.90.2.1 255.255.255.252", ethernet2...) +
		strings.Join(top, "\r\n") + "\r\n!\r\nend\r\n")
}

func TestFreeRtrSegmentRoutingFromItsConfig(t *testing.T) {
	// The router keeps the levels' word by level, whatever was typed.
	on := []string{"segrout 8000 base 16000", "level2 segrout", "level1 segrout"}
	index := []string{"router isis4 1 segrout index 2", "router isis4 1 segrout node"}
	mpls := []string{"mpls enable"}
	ldp := []string{"mpls enable", "mpls ldp4"}
	sw := func(first, last int) types.ActionEntry {
		return types.ActionEntry{Type: "isis_set_segment_routing", FirstLabel: first, LastLabel: last}
	}
	idx := func(cidr string, n int) types.ActionEntry {
		return types.ActionEntry{Type: "isis_set_node_index", CIDR: cidr, Index: n}
	}
	const off = "interface loopback1 / no router isis4 1 segrout index / no router isis4 1 segrout node"
	for name, c := range map[string]struct {
		cfg  freertrConfig
		a    types.ActionEntry
		want string
		fail string
	}{
		"the switch: MPLS on every link, then the block and the levels": {
			freertrSRSample([]string{}, nil, nil, nil), sw(0, 0),
			"interface ethernet1 / mpls enable ; interface ethernet2 / mpls enable ; router isis4 1 / segrout 8000 base 16000 / both segrout", ""},
		"beside LDP only the link that lacks MPLS": {
			freertrSRSample([]string{}, nil, ldp, nil), sw(0, 0),
			"interface ethernet2 / mpls enable ; router isis4 1 / segrout 8000 base 16000 / both segrout", ""},
		"sent again": {freertrSRSample(on, index, mpls, mpls), sw(0, 0), "", ""},
		"a block of its own over the common one": {
			freertrSRSample(on, index, mpls, mpls), sw(17000, 17999), "router isis4 1 / segrout 1000 base 17000", ""},
		"a block an index it holds does not fit": {
			freertrSRSample(on, index, mpls, mpls), sw(17000, 17001), "", "the index 2 of dum0 does not fit a block of 2 labels"},
		"with no IS-IS": {
			freertrSRSample(nil, nil, nil, nil), sw(0, 0), "", "IS-IS is not running on the router, isis_set_router starts it"},
		"an index, on the interface that holds the address, with the node's flag": {
			freertrSRSample(on, nil, mpls, mpls), idx("10.90.0.2/32", 2), "interface loopback1 / router isis4 1 segrout index 2 / router isis4 1 segrout node", ""},
		"the address with no length": {
			freertrSRSample(on, nil, mpls, mpls), idx("10.90.0.2", 2), "interface loopback1 / router isis4 1 segrout index 2 / router isis4 1 segrout node", ""},
		"the same index again": {freertrSRSample(on, index, mpls, mpls), idx("10.90.0.2/32", 2), "", ""},
		"another number": {
			freertrSRSample(on, index, mpls, mpls), idx("10.90.0.2/32", 22), "interface loopback1 / router isis4 1 segrout index 22", ""},
		"before the switch, which the router would take and lose": {
			freertrSRSample([]string{}, nil, nil, nil), idx("10.90.0.2/32", 2), "", "freeRtr keeps an index only while segment routing runs, isis_set_segment_routing starts it"},
		"past the block, which the router would announce": {
			freertrSRSample(on, nil, mpls, mpls), idx("10.90.0.2/32", 8000), "", "the index 8000 does not fit the router's block of 8000 labels"},
		"an address no interface holds": {
			freertrSRSample(on, nil, mpls, mpls), idx("10.90.0.99/32", 9), "", "no interface of the router holds 10.90.0.99/32 as its own address"},
		"a link's address is no host address": {
			freertrSRSample(on, nil, mpls, mpls), idx("10.90.1.2/32", 9), "", "no interface of the router holds 10.90.1.2/32"},
		"a loopback that is not in IS-IS": {
			freertrSRSample(on, nil, mpls, mpls), idx("10.90.0.12/32", 12), "", "dum1 is not in IS-IS, isis_add_interface joins it"},
		"an index out": {
			freertrSRSample(on, index, mpls, mpls), types.ActionEntry{Type: "isis_remove_node_index", CIDR: "10.90.0.2/32"}, off, ""},
		"one that is not there": {
			freertrSRSample(on, nil, mpls, mpls), types.ActionEntry{Type: "isis_remove_node_index", CIDR: "10.90.0.2/32"}, "", ""},
		"one on an address nobody holds": {
			freertrSRSample(on, index, mpls, mpls), types.ActionEntry{Type: "isis_remove_node_index", CIDR: "10.90.0.99/32"}, "", ""},
		"stopping takes the indexes, the block and MPLS off the links": {
			freertrSRSample(on, index, mpls, mpls), types.ActionEntry{Type: "isis_remove_segment_routing"},
			off + " ; router isis4 1 / no both segrout / no segrout ; interface ethernet1 / no mpls enable ; interface ethernet2 / no mpls enable", ""},
		"stopping beside LDP leaves its link alone": {
			freertrSRSample(on, nil, ldp, mpls), types.ActionEntry{Type: "isis_remove_segment_routing"},
			"router isis4 1 / no both segrout / no segrout ; interface ethernet2 / no mpls enable", ""},
		"stopping with a label by hand leaves MPLS on every link": {
			freertrSRSample(on, nil, mpls, mpls, "mpls route 2003 ethernet1 10.90.1.1 2004"), types.ActionEntry{Type: "isis_remove_segment_routing"},
			"router isis4 1 / no both segrout / no segrout", ""},
		"stopping what does not run": {
			freertrSRSample([]string{}, nil, nil, nil), types.ActionEntry{Type: "isis_remove_segment_routing"}, "", ""},
		"IS-IS stopped with it on: MPLS off the links too": {
			freertrSRSample(on, index, mpls, mpls), types.ActionEntry{Type: "isis_remove_router"},
			"no router isis4 1 ; interface ethernet1 / no mpls enable ; interface ethernet2 / no mpls enable", ""},
		"IS-IS stopped with none: LDP's MPLS is not its own": {
			freertrSRSample([]string{}, nil, ldp, nil), types.ActionEntry{Type: "isis_remove_router"}, "no router isis4 1", ""},
		"LDP off a link beside it: MPLS stays": {
			freertrSRSample(on, nil, ldp, mpls), types.ActionEntry{Type: "ldp_remove_interface", Iface: "ethernet1"}, "interface ethernet1 / no mpls ldp4", ""},
	} {
		if !(FreeRtrRouterDriver{}).ReadsNode(c.a) {
			t.Errorf("%s: %s is not built from the node", name, c.a.Type)
		}
		got, err := freertrLabelLines(t, c.cfg, c.a)
		if c.fail != "" {
			if err == nil || !strings.Contains(err.Error(), c.fail) {
				t.Errorf("%s: got %q %v, want %q", name, got, err, c.fail)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Errorf("%s:\n got  %q %v\n want %q", name, got, err, c.want)
		}
	}
}

// An address written again takes the interface out of the process, so its
// index comes back behind the address with the rest of its lines.
func TestFreeRtrSegmentRoutingFollowsAnAddress(t *testing.T) {
	cfg := freertrSRSample([]string{"segrout 8000 base 16000", "level2 segrout"}, []string{"router isis4 1 segrout index 2", "router isis4 1 segrout node"}, nil, nil)
	got, err := freertrLabelLines(t, cfg, types.ActionEntry{Type: "replace_ip", Iface: "dum0", CIDR: "10.90.0.22/32"})
	want := "interface loopback1 / ipv4 address 10.90.0.22 255.255.255.255 / router isis4 1 enable / router isis4 1 passive / router isis4 1 circuit level2 / router isis4 1 segrout index 2 / router isis4 1 segrout node"
	if err != nil || got != want {
		t.Errorf("got  %q %v\nwant %q", got, err, want)
	}
}

// The router itself from its config, the others from IS-IS's topology and
// the segment routing table, as r1 printed them between two FRR, a VyOS and
// a freeRtr with no segment routing.
func TestFreeRtrSRNodes(t *testing.T) {
	const table = "prefix;index;base;oldbase;srv6;behav\r\n0.0.0.0/0;0;0;0;null;0\r\n10.90.0.1/32;1;16000;16000;null;0\r\n10.90.0.2/32;0;0;0;null;0\r\n" +
		"10.90.0.3/32;3;17000;17000;null;0\r\n10.90.0.4/32;4;17000;17000;null;0\r\n10.90.0.5/32;0;17000;0;null;0\r\n10.90.1.0/30;0;0;0;null;0\r\n10.90.3.0/30;0;17000;17000;null;0\r\n"
	const topology = "node;category;value;addition\r\n0000.0000.0000.00;reach;true;0\r\n0000.0000.0000.00;segrou;0;\r\n" +
		"f1-0;reach;true;1\r\nf1-0;segrou;1;\r\nf1-0;neigh;r1-0;10\r\nf1-0;prefix;10.90.0.1/32;10\r\nf1-0;prefix;10.90.1.0/30;10\r\n" +
		"r1-0;reach;true;2\r\nr1-0;segrou;2;\r\nr1-0;prefix;10.90.0.2/32;10\r\nr1-0;prefix;10.90.1.0/30;10\r\n" +
		"v1-0;reach;true;2\r\nv1-0;segrou;3;\r\nv1-0;prefix;10.90.0.3/32;10\r\nv1-0;prefix;10.90.3.0/30;10\r\n" +
		"f2-0;reach;true;2\r\nf2-0;segrou;4;\r\nf2-0;prefix;10.90.0.4/32;10\r\nf2-0;prefix;10.90.3.0/30;10\r\n" +
		"r2-0;reach;true;2\r\nr2-0;segrou;0;\r\nr2-0;prefix;10.90.0.5/32;10\r\n"
	// The label table: the router's own labels, an entry learned, its own
	// index's and the labels of the block nothing uses.
	labels := func(base int) string {
		return fmt.Sprintf("label;vrf;iface;hop;label;targets;bytes\r\n22077;v1:6;null;null;unlabelled;local;0\r\n%d;null;null;null;unlabelled;;0\r\n%d;v1:4;ethernet1;10.90.1.1;3;;0\r\n"+
			"%d;v1:4;null;null;unlabelled;local;0\r\n%d;null;null;null;unlabelled;;0\r\n%d;null;null;null;unlabelled;;0\r\n2003;null;ethernet1;10.90.1.1;2004;;0\r\n",
			base, base+1, base+2, base+3, base+7999)
	}
	asked, base := []string{}, 16000
	read := func(command string) (string, error) {
		asked = append(asked, command)
		switch command {
		case "show mpls forwarding":
			return labels(base), nil
		case "show ipv4 segrout v1":
			return table, nil
		case "show ipv4 isis 1 topology 2":
			return topology, nil
		}
		return "", fmt.Errorf("not asked for: %s", command)
	}
	cfg := freertrSRSample([]string{"segrout 8000 base 16000", "level2 segrout", "level1 segrout"}, []string{"router isis4 1 segrout index 2", "router isis4 1 segrout node"}, nil, nil)
	rows, err := freertrSRNodeRows(cfg, read)
	if err != nil {
		t.Fatal(err)
	}
	// Its own block whole, the label of another as the next router's block makes it.
	want := capabilities.Rows{
		{"node": "f1-0", "prefix": "10.90.0.1/32", "index": "1", "label": "16001", "block": ""},
		{"node": "f2-0", "prefix": "10.90.0.4/32", "index": "4", "label": "17004", "block": ""},
		{"node": "r1-0", "prefix": "10.90.0.2/32", "index": "2", "label": "16002", "block": "16000-23999"},
		{"node": "v1-0", "prefix": "10.90.0.3/32", "index": "3", "label": "17003", "block": ""},
	}
	if !reflect.DeepEqual(rows, want) {
		t.Errorf("got  %v\nwant %v", rows, want)
	}
	// A label of the block asked was taken and the router keeps it elsewhere:
	// the read tells where, the config still says 16000.
	base = 734376
	rows, err = freertrSRNodeRows(cfg, read)
	if err != nil || len(rows) != 4 || !reflect.DeepEqual(rows[2], map[string]string{"node": "r1-0", "prefix": "10.90.0.2/32", "index": "2", "label": "734378", "block": "734376-742375"}) {
		t.Errorf("a block kept elsewhere: %v %v", rows, err)
	}
	// Running it with no index, the router lists itself with its block alone.
	rows, err = freertrSRNodeRows(freertrSRSample([]string{"segrout 1000 base 17000", "level2 segrout"}, nil, nil, nil), func(string) (string, error) { return "", nil })
	if err != nil || !reflect.DeepEqual(rows, capabilities.Rows{{"node": "r1-0", "prefix": "", "index": "", "label": "", "block": "17000-17999"}}) {
		t.Errorf("no index: %v %v", rows, err)
	}
	// With no IS-IS nothing is asked of the router.
	asked = nil
	if rows, err := freertrSRNodeRows(freertrSRSample(nil, nil, nil, nil), read); err != nil || len(rows) != 0 || len(asked) != 0 {
		t.Errorf("no IS-IS: %v %v, asked %v", rows, err, asked)
	}
}
