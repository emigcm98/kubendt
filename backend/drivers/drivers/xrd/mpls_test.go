package xrd

import (
	"strings"
	"testing"

	"kubendt/capabilities"
	"kubendt/types"
)

// The router of running-config-labels.txt: three links, IS-IS with segment
// routing on the default block and index 11 on its loopback, LDP on the
// three links, and one label by hand, 1000, with static MPLS on its second
// and third links alone.
func labelled(t *testing.T) xrdConfig {
	t.Helper()
	return parseXRDConfig(sample(t, "running-config-labels.txt"))
}

const xrdTestEntry = "mpls static address-family ipv4 unicast local-label "

func TestXRdLabelEntriesPlanned(t *testing.T) {
	d := NewXRDRouterDriver()
	for name, c := range map[string]struct {
		rows [][]string
		want string
	}{
		"an entry that hands a label on": {d.MPLSAddLabelSwap(capabilities.LabelSwap{Label: 1000, Gateway: "10.95.12.2", OutLabel: 2000}),
			"mpls static interface GigabitEthernet0/0/0/0 ; " + xrdTestEntry + "1000 allocate forward path 1 nexthop GigabitEthernet0/0/0/0 10.95.12.2 out-label 2000"},
		"one that takes it off": {d.MPLSAddLabelSwap(capabilities.LabelSwap{Label: 2000, Gateway: "10.95.22.2"}),
			"mpls static interface GigabitEthernet0/0/0/0 ; " + xrdTestEntry + "2000 allocate forward path 1 nexthop GigabitEthernet0/0/0/0 10.95.22.2 out-label pop"},
		"an entry out": {d.MPLSRemoveLabelSwap(1000), "no " + xrdTestEntry + "1000"},
	} {
		if got := joined(c.rows); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", name, got, c.want)
		}
	}
}

func TestXRdLabelEntriesAgainstTheNode(t *testing.T) {
	cfg := labelled(t)
	for name, c := range map[string]struct {
		a    types.ActionEntry
		want string
	}{
		"a new entry, by the link its gateway is on, and the link that lacked static MPLS": {types.ActionEntry{Type: "mpls_add_label_swap", Label: 1001, Gateway: "10.96.13.2", OutLabel: 3000},
			"mpls static interface GigabitEthernet0/0/0/0 ; " + xrdTestEntry + "1001 allocate forward path 1 nexthop GigabitEthernet0/0/0/2 10.96.13.2 out-label 3000"},
		"the one held, sent again": {types.ActionEntry{Type: "mpls_add_label_swap", Label: 1000, Gateway: "10.95.12.2", OutLabel: 2000}, "mpls static interface GigabitEthernet0/0/0/0"},
		"the one held, to another router": {types.ActionEntry{Type: "mpls_add_label_swap", Label: 1000, Gateway: "10.95.11.1"},
			"mpls static interface GigabitEthernet0/0/0/0 ; " + xrdTestEntry + "1000 allocate forward path 1 nexthop GigabitEthernet0/0/0/0 10.95.11.1 out-label pop"},
		"the last entry out, static MPLS with it": {types.ActionEntry{Type: "mpls_remove_label_swap", Label: 1000}, "no mpls static"},
		"one that is not there":                   {types.ActionEntry{Type: "mpls_remove_label_swap", Label: 1001}, ""},
	} {
		if got := fromNode(t, cfg, c.a); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", name, got, c.want)
		}
	}
	// With a second entry, the first leaves alone.
	two := parseXRDConfig(strings.Replace(sample(t, "running-config-labels.txt"), "  local-label 1000 allocate\n",
		"  local-label 900 allocate\n   forward\n    path 1 nexthop GigabitEthernet0/0/0/1 10.95.12.2 out-label pop\n   !\n  !\n  local-label 1000 allocate\n", 1))
	if got := fromNode(t, two, types.ActionEntry{Type: "mpls_remove_label_swap", Label: 1000}); got != "no "+xrdTestEntry+"1000" {
		t.Errorf("one of two out: %q", got)
	}
	for name, c := range map[string]struct {
		a    types.ActionEntry
		word string
	}{
		"a gateway on no link":                   {types.ActionEntry{Type: "mpls_add_label_swap", Label: 1001, Gateway: "10.77.0.1"}, "no link of this router"},
		"a label of segment routing's block":     {types.ActionEntry{Type: "mpls_add_label_swap", Label: 16005, Gateway: "10.95.12.2"}, "segment routing keeps"},
		"a label of the router's own block":      {types.ActionEntry{Type: "mpls_add_label_swap", Label: 15500, Gateway: "10.95.12.2"}, "for its own links"},
		"a label on a static route, never taken": {types.ActionEntry{Type: "add_static_route", DstCIDR: "10.95.2.0/24", Gateway: "10.95.12.2", Labels: []int{2000}}, "no label on a static route"},
		"nor a stack of them":                    {types.ActionEntry{Type: "add_static_route", DstCIDR: "10.95.2.0/24", Gateway: "10.95.12.2", Labels: []int{16002, 2000}}, "no label on a static route"},
	} {
		err := xrdRefusal(c.a)
		if err == nil {
			_, err = xrdFromConfig(cfg, c.a)
		}
		if err == nil || !strings.Contains(err.Error(), c.word) {
			t.Errorf("%s: %v", name, err)
		}
	}
	d := NewXRDRouterDriver()
	if !d.ReadsNode(types.ActionEntry{Type: "add_static_route", Labels: []int{2000}}) || d.ReadsNode(types.ActionEntry{Type: "add_static_route"}) {
		t.Error("only a route with labels waits for the node's turn, to be refused there")
	}
}

func TestXRdLabelTableAsItShowsIt(t *testing.T) {
	rows := xrdLabelRows(sample(t, "show-mpls-forwarding.txt"), xrdLabelOwners(sample(t, "show-mpls-label-table.txt")))
	got := map[string][]map[string]string{}
	for _, r := range rows {
		got[r["label"]] = append(got[r["label"]], r)
		if r["status"] != "installed" {
			t.Errorf("status of %s: %q", r["label"], r["status"])
		}
	}
	if len(got["16011"]) != 0 {
		t.Errorf("the router's own label is no entry: %v", got["16011"])
	}
	for name, c := range map[string]struct {
		label string
		n     int
		want  map[string]string
	}{
		"the entry by hand":                {"1000", 1, map[string]string{"out_label": "2000", "gateway": "10.95.12.2", "interface": "Gi0-0-0-1", "origin": "static"}},
		"segment routing's, taken off":     {"16001", 1, map[string]string{"out_label": "none", "gateway": "10.95.11.1", "interface": "Gi0-0-0-0", "origin": "sr (is-is)"}},
		"one with two ways out, the first": {"16002", 2, map[string]string{"out_label": "16002", "gateway": "10.95.11.1", "interface": "Gi0-0-0-0", "origin": "sr (is-is)"}},
		"LDP's":                            {"24004", 1, map[string]string{"out_label": "none", "gateway": "10.96.13.2", "interface": "Gi0-0-0-2", "origin": "ldp"}},
		"a link's own label":               {"24010", 1, map[string]string{"out_label": "none", "gateway": "10.95.12.2", "interface": "Gi0-0-0-1", "origin": "sr (is-is)"}},
	} {
		if len(got[c.label]) != c.n {
			t.Errorf("%s: %d rows for %s, want %d", name, len(got[c.label]), c.label, c.n)
			continue
		}
		for k, v := range c.want {
			if got[c.label][0][k] != v {
				t.Errorf("%s, %s: got %q, want %q", name, k, got[c.label][0][k], v)
			}
		}
	}
	// The second way out of a label is on a line with no label of its own.
	if second := got["24005"]; len(second) != 2 || second[1]["out_label"] != "24002" || second[1]["gateway"] != "10.95.12.2" || second[1]["origin"] != "ldp" {
		t.Errorf("the second way out of 24005: %v", second)
	}
	// A label of seven digits pushes the columns, and a path with no
	// interface leaves that one empty.
	wide := xrdLabelRows("1048575 2000        No ID              Gi0/0/0/1    10.95.12.2      0\n1003   2003        No ID                           10.95.12.2      0\n", nil)
	if len(wide) != 2 || wide[0]["label"] != "1048575" || wide[0]["interface"] != "Gi0-0-0-1" || wide[1]["interface"] != "" || wide[1]["gateway"] != "10.95.12.2" {
		t.Errorf("odd lines: %v", wide)
	}
}
