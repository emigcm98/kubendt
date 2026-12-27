package freertr

import (
	"strconv"
	"strings"
	"testing"

	"kubendt/capabilities"
	"kubendt/types"
)

// ethernet1 takes labels already and ethernet2 does not, eth0 is the pod's own. One
// route to 10.0.0.9 carries a label and one entry takes 2003 in.
const freertrMPLSSample = "hostname r1\r\n!\r\n" +
	"interface ethernet0\r\n vrf forwarding v1\r\n ipv4 address 10.244.1.7 255.255.255.0\r\n no shutdown\r\n exit\r\n!\r\n" +
	"interface ethernet1\r\n vrf forwarding v1\r\n ipv4 address 10.0.1.1 255.255.255.252\r\n mpls enable\r\n no shutdown\r\n exit\r\n!\r\n" +
	"interface ethernet2\r\n vrf forwarding v1\r\n ipv4 address 10.0.2.1 255.255.255.252\r\n no shutdown\r\n exit\r\n!\r\n" +
	"interface loopback1\r\n vrf forwarding v1\r\n ipv4 address 10.0.0.1 255.255.255.255\r\n exit\r\n!\r\n" +
	"ipv4 route v1 10.0.0.9 255.255.255.255 10.0.1.2 id 807089473 mplsval 4003\r\n" +
	"mpls route 2003 ethernet1 10.0.1.2 2004\r\n!\r\nend\r\n"

func freertrLabelLines(t *testing.T, cfg freertrConfig, a types.ActionEntry) (string, error) {
	t.Helper()
	rows, err := freertrFromConfig(cfg, a)
	var out []string
	for _, r := range rows {
		out = append(out, strings.Join(r, " "))
	}
	return strings.Join(out, " ; "), err
}

func TestFreeRtrLabelsByHandFromItsConfig(t *testing.T) {
	cfg := parseFreertrConfig(freertrMPLSSample)
	// What makes the link that lacks it take labels goes ahead of the rest.
	const on = "interface ethernet2 / mpls enable"
	id := func(gateway string) string { return "id " + strconv.Itoa(freertrRouteID(gateway, "")) }
	if got := id("10.0.1.2"); got != "id 807089473" {
		t.Fatalf("the sample's route id is not this gateway's: %s", got)
	}
	for name, c := range map[string]struct {
		a    types.ActionEntry
		want string
		fail string
	}{
		"an entry toward the second link, which is told to take labels": {
			types.ActionEntry{Type: "mpls_add_label_swap", Label: 3003, Gateway: "10.0.2.2", OutLabel: 3004}, on + " ; mpls route 3003 ethernet2 10.0.2.2 3004", ""},
		"one that takes the label off": {
			types.ActionEntry{Type: "mpls_add_label_swap", Label: 3003, Gateway: "10.0.1.2"}, on + " ; mpls route 3003 ethernet1 10.0.1.2 3", ""},
		"the entry it has, another label out: the line again": {
			types.ActionEntry{Type: "mpls_add_label_swap", Label: 2003, Gateway: "10.0.1.2", OutLabel: 2009}, on + " ; mpls route 2003 ethernet1 10.0.1.2 2009", ""},
		"the entry it has as it is: only the link": {
			types.ActionEntry{Type: "mpls_add_label_swap", Label: 2003, Gateway: "10.0.1.2", OutLabel: 2004}, on, ""},
		"a next router on none of its links": {
			types.ActionEntry{Type: "mpls_add_label_swap", Label: 3003, Gateway: "192.0.2.9"}, "", "no link of this router is on the network of 192.0.2.9"},
		"the pod's own interface is no link": {
			types.ActionEntry{Type: "mpls_add_label_swap", Label: 3003, Gateway: "10.244.1.1"}, "", "no link of this router"},
		"an entry removed, by its whole line": {
			types.ActionEntry{Type: "mpls_remove_label_swap", Label: 2003}, "no mpls route 2003 ethernet1 10.0.1.2 2004", ""},
		"one that is not there": {
			types.ActionEntry{Type: "mpls_remove_label_swap", Label: 7777}, "", ""},
		"a route with a label": {
			types.ActionEntry{Type: "add_static_route", DstCIDR: "10.0.0.8/32", Gateway: "10.0.2.2", Labels: []int{5003}},
			on + " ; ipv4 route v1 10.0.0.8 255.255.255.255 10.0.2.2 " + id("10.0.2.2") + " mplsval 5003", ""},
		"the route it has, another label": {
			types.ActionEntry{Type: "add_static_route", DstCIDR: "10.0.0.9/32", Gateway: "10.0.1.2", Labels: []int{4009}},
			on + " ; ipv4 route v1 10.0.0.9 255.255.255.255 10.0.1.2 id 807089473 mplsval 4009", ""},
		"the route it has, the same label: only the link": {
			types.ActionEntry{Type: "add_static_route", DstCIDR: "10.0.0.9/32", Gateway: "10.0.1.2", Labels: []int{4003}}, on, ""},
		"the route it has with no label: the label goes, the links stay": {
			types.ActionEntry{Type: "add_static_route", DstCIDR: "10.0.0.9/32", Gateway: "10.0.1.2"}, "ipv4 route v1 10.0.0.9 255.255.255.255 10.0.1.2 id 807089473", ""},
		"the route removed, label and all": {
			types.ActionEntry{Type: "remove_static_route", DstCIDR: "10.0.0.9/32", Gateway: "10.0.1.2"}, "no ipv4 route v1 10.0.0.9 255.255.255.255 10.0.1.2 id 807089473 mplsval 4003", ""},
	} {
		got, err := freertrLabelLines(t, cfg, c.a)
		if c.fail != "" {
			if err == nil || !strings.Contains(err.Error(), c.fail) {
				t.Errorf("%s: got %v %q, want an error with %q", name, err, got, c.fail)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Errorf("%s:\n got  %q %v\n want %q", name, got, err, c.want)
		}
	}
	d := NewFreeRtrRouterDriver()
	for _, typ := range []string{"mpls_add_label_swap", "mpls_remove_label_swap", "add_static_route"} {
		if !d.ReadsNode(types.ActionEntry{Type: typ}) {
			t.Errorf("%s is built without the node", typ)
		}
	}
}

// The table lists the router's own labels too, which leave by no interface
// and are left out.
func TestFreeRtrLabelTable(t *testing.T) {
	const out = "label;vrf;iface;hop;label;targets;bytes\r\n" +
		"2003;v1:4;ethernet2;10.81.2.2;2004;;252\r\n" +
		"4003;v1:4;ethernet1;10.81.1.1;3;;0\r\n" +
		"92519;v1:4;ethernet2;10.81.2.2;unlabelled;;0\r\n" +
		"130326;mgmt:6;null;null;unlabelled;local;0\r\n" +
		"16006;null;null;null;unlabelled;;0\r\n"
	rows := freertrLabelRows(out)
	want := []map[string]string{
		{"label": "2003", "out_label": "2004", "gateway": "10.81.2.2", "interface": "ethernet2"},
		{"label": "4003", "out_label": "none", "gateway": "10.81.1.1", "interface": "ethernet1"},
		{"label": "92519", "out_label": "none", "gateway": "10.81.2.2", "interface": "ethernet2"},
	}
	if len(rows) != len(want) {
		t.Fatalf("rows: %v", rows)
	}
	for i := range want {
		for k, v := range want[i] {
			if rows[i][k] != v {
				t.Errorf("row %d %s: got %q, want %q", i, k, rows[i][k], v)
			}
		}
	}
}

// The router keeps one label on a route whatever is typed, so a route with
// more is refused before anything is read.
func TestFreeRtrRouteTakesOneLabel(t *testing.T) {
	d := NewFreeRtrRouterDriver()
	two := types.ActionEntry{Type: "add_static_route", DstCIDR: "10.0.2.0/24", Gateway: "10.0.1.2", Labels: []int{16005, 16004}}
	if !d.ReadsNode(two) {
		t.Fatal("a static route is built from the node")
	}
	if err := freertrRefusal(two); err == nil || !strings.Contains(err.Error(), "freeRtr puts one label on a route and 2 were given") {
		t.Errorf("two labels: %v", err)
	}
	two.Labels = two.Labels[:1]
	if err := freertrRefusal(two); err != nil {
		t.Errorf("one label: %v", err)
	}
}

func TestFreeRtrLabelsPlanned(t *testing.T) {
	d := NewFreeRtrRouterDriver()
	got := d.MPLSAddLabelSwap(capabilities.LabelSwap{Label: 2003, Gateway: "10.0.0.2"})
	if len(got) != 2 || got[1][0] != "mpls route 2003 ethernet1 10.0.0.2 3" {
		t.Errorf("an entry planned without the node: %v", got)
	}
	if got := d.AddLabelledStaticRoute("10.0.0.4/32", "10.0.0.2", "", 0, []int{2003}); len(got) != 1 || !strings.HasSuffix(got[0][0], " mplsval 2003") {
		t.Errorf("a route with a label, planned: %v", got)
	}
}
