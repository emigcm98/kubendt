package freertr

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"kubendt/capabilities"
	"kubendt/types"
)

// A router with two links and a loopback, ethernet3 with no address. LDP and its
// label mode are put on by each case.
func freertrLDPSample(vrf string, ethernet1, ethernet2 []string, top ...string) freertrConfig {
	iface := func(name, address string, more []string) string {
		lines := []string{"interface " + name, " vrf forwarding v1"}
		if address != "" {
			lines = append(lines, " ipv4 address "+address)
		}
		for _, m := range more {
			lines = append(lines, " "+m)
		}
		return strings.Join(append(lines, " no shutdown", " exit", "!"), "\r\n") + "\r\n"
	}
	text := "hostname r1\r\n!\r\nvrf definition v1\r\n rd 1:1\r\n" + vrf + " exit\r\n!\r\n" +
		iface("loopback1", "10.86.0.2 255.255.255.255", nil) +
		iface("ethernet0", "10.244.2.50 255.255.255.0", nil) +
		iface("ethernet1", "10.86.1.2 255.255.255.252", ethernet1) +
		iface("ethernet2", "10.86.2.1 255.255.255.252", ethernet2) +
		iface("ethernet3", "", nil) +
		strings.Join(top, "\r\n") + "\r\n!\r\nend\r\n"
	return parseFreertrConfig(text)
}

func TestFreeRtrLDPFromItsConfig(t *testing.T) {
	const mode = " label4mode host-route\r\n"
	on := []string{"mpls enable", "mpls ldp4"}
	for name, c := range map[string]struct {
		cfg  freertrConfig
		a    types.ActionEntry
		want string
		fail string
	}{
		"the first interface brings the label mode": {
			freertrLDPSample("", nil, nil), types.ActionEntry{Type: "ldp_add_interface", Iface: "ethernet1"},
			"vrf definition v1 / label4mode host-route ; interface ethernet1 / mpls enable / mpls ldp4", ""},
		"a second one, on a link that takes labels already": {
			freertrLDPSample(mode, on, []string{"mpls enable"}), types.ActionEntry{Type: "ldp_add_interface", Iface: "ethernet2"},
			"interface ethernet2 / mpls ldp4", ""},
		"one that is in already": {
			freertrLDPSample(mode, on, nil), types.ActionEntry{Type: "ldp_add_interface", Iface: "ethernet1"}, "", ""},
		"a source named by hand goes": {
			freertrLDPSample(mode, []string{"mpls enable", "mpls ldp4 loopback1"}, nil), types.ActionEntry{Type: "ldp_add_interface", Iface: "ethernet1"},
			"interface ethernet1 / mpls ldp4", ""},
		"an interface with no address": {
			freertrLDPSample("", nil, nil), types.ActionEntry{Type: "ldp_add_interface", Iface: "ethernet3"}, "", "ethernet3 has no IPv4 address, which LDP speaks from"},
		"an interface the router does not have": {
			freertrLDPSample("", nil, nil), types.ActionEntry{Type: "ldp_add_interface", Iface: "ethernet9"}, "", "the router has no interface ethernet9"},
		"one of two leaves, the label mode stays": {
			freertrLDPSample(mode, on, on), types.ActionEntry{Type: "ldp_remove_interface", Iface: "ethernet1"},
			"interface ethernet1 / no mpls ldp4 / no mpls enable", ""},
		"the last one takes the label mode": {
			freertrLDPSample(mode, on, []string{"mpls enable"}), types.ActionEntry{Type: "ldp_remove_interface", Iface: "ethernet1"},
			"interface ethernet1 / no mpls ldp4 / no mpls enable ; vrf definition v1 / no label4mode", ""},
		"a link goes on taking labels while one is written by hand": {
			freertrLDPSample(mode, on, nil, "mpls route 2003 ethernet1 10.86.1.1 2004"), types.ActionEntry{Type: "ldp_remove_interface", Iface: "ethernet1"},
			"interface ethernet1 / no mpls ldp4 ; vrf definition v1 / no label4mode", ""},
		"one that is not in": {
			freertrLDPSample(mode, on, []string{"mpls enable"}), types.ActionEntry{Type: "ldp_remove_interface", Iface: "ethernet2"}, "", ""},
		"stopping takes every interface out, and the label mode": {
			freertrLDPSample(mode, on, []string{"mpls enable", "mpls ldp4 loopback1"}), types.ActionEntry{Type: "ldp_remove_router"},
			"interface ethernet1 / no mpls ldp4 / no mpls enable ; interface ethernet2 / no mpls ldp4 / no mpls enable ; vrf definition v1 / no label4mode", ""},
		"stopping with a labelled route there": {
			freertrLDPSample(mode, on, nil, "ipv4 route v1 10.0.0.9 255.255.255.255 10.86.1.1 id 1 mplsval 4003"), types.ActionEntry{Type: "ldp_remove_router"},
			"interface ethernet1 / no mpls ldp4 ; vrf definition v1 / no label4mode", ""},
		"stopping what does not run": {
			freertrLDPSample("", []string{"mpls enable"}, nil), types.ActionEntry{Type: "ldp_remove_router"}, "", ""},
	} {
		got, err := freertrLabelLines(t, c.cfg, c.a)
		if c.fail != "" {
			if err == nil || !strings.Contains(err.Error(), c.fail) {
				t.Errorf("%s: got %v, want %q", name, err, c.fail)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Errorf("%s:\n got  %q %v\n want %q", name, got, err, c.want)
		}
	}
}

// The router has no id for LDP as a whole, and the three other actions are
// built from what it holds.
func TestFreeRtrLDPDeclinesTheRouterID(t *testing.T) {
	var d FreeRtrRouterDriver
	if why := d.DeclinesAction("ldp_set_router"); !strings.Contains(why, "by interface") || !strings.Contains(why, "ldp_add_interface") {
		t.Errorf("ldp_set_router: %q", why)
	}
	for _, typ := range []string{"ldp_add_interface", "ldp_remove_interface", "ldp_remove_router"} {
		if d.DeclinesAction(typ) != "" || !d.ReadsNode(types.ActionEntry{Type: typ, Iface: "ethernet1"}) {
			t.Errorf("%s: declined %q, reads the node %v", typ, d.DeclinesAction(typ), d.ReadsNode(types.ActionEntry{Type: typ}))
		}
	}
	want := [][]string{{"vrf definition v1 / label4mode host-route"}, {"interface ethernet1 / mpls enable / mpls ldp4"}}
	if got := d.LDPAddInterface("ethernet1"); !reflect.DeepEqual(got, want) {
		t.Errorf("planned without the node: %q", got)
	}
}

// What the router prints, taken from one between an FRR (10.86.0.1) on ethernet1
// and a VyOS (10.86.0.3) on ethernet2. 10.86.9.1 knocks on a link that runs no
// LDP here, and the session with the VyOS is still opening in the second
// summary.
const (
	freertrLDPSummaryUp = "prefix;layer2;p2mp;\r\nlearn;advert;learn;advert;learn;advert;neighbor;uptime\r\n" +
		"5;8;0;0;0;0;10.86.2.2;00:00:45\r\n5;8;0;0;0;0;10.86.1.1;00:00:46\r\n0;0;0;0;0;0;10.86.9.1;00:00:02\r\n"
	freertrLDPSummaryOpening = "prefix;layer2;p2mp;\r\nlearn;advert;learn;advert;learn;advert;neighbor;uptime\r\n" +
		"5;8;0;0;0;0;10.86.1.1;00:01:46\r\n0;0;0;0;0;0;10.86.2.2;00:00:00\r\n"
	freertrLDPDatabaseSample = "prefix;local;remote;hop\r\n" +
		"10.86.0.1/32;453659;3;10.86.1.1\r\n10.86.0.2/32;53483;;null\r\n10.86.0.3/32;846462;3;10.86.2.2\r\n" +
		"10.86.0.4/32;854100;18;10.86.2.2\r\n10.86.1.2/32;53483;;null\r\n"
)

func freertrLDPAnswers(summary string) func(string) (string, error) {
	status := func(peer, id string) string {
		return "category;value\r\npeer;" + peer + "\r\ntransport;" + id + "\r\nlsrid;" + id + "\r\nlocal;10.86.2.1\r\nuptime;00:00:48\r\nprefix learned;5\r\n"
	}
	answers := map[string]string{
		"show ipv4 ldp v1 summary":                    summary,
		"show ipv4 ldp v1 database":                   freertrLDPDatabaseSample,
		"show ipv4 ldp v1 neighbor 10.86.1.1 status":  status("10.86.1.1", "10.86.0.1"),
		"show ipv4 ldp v1 neighbor 10.86.2.2 status":  status("10.86.2.2", "10.86.0.3"),
		"show ipv4 ldp v1 neighbor 10.86.1.1 learned": "prefix;local;remote;hop\r\n10.86.0.1/32;null;3;10.86.1.1\r\n10.86.0.2/32;null;22;10.86.1.1\r\n10.86.0.4/32;null;24;10.86.1.1\r\n",
		"show ipv4 ldp v1 neighbor 10.86.2.2 learned": "prefix;local;remote;hop\r\n10.86.0.2/32;null;16;10.86.2.2\r\n10.86.0.3/32;null;3;10.86.2.2\r\n10.86.0.4/32;null;18;10.86.2.2\r\n",
	}
	return func(command string) (string, error) {
		if out, ok := answers[command]; ok {
			return out, nil
		}
		return "", fmt.Errorf("%% no such neighbor")
	}
}

func TestFreeRtrLDPNeighbors(t *testing.T) {
	on := []string{"mpls enable", "mpls ldp4"}
	cfg := freertrLDPSample(" label4mode host-route\r\n", on, on)
	peers, err := freertrLDPPeers(cfg, freertrLDPAnswers(freertrLDPSummaryUp))
	if err != nil {
		t.Fatal(err)
	}
	want := capabilities.Rows{
		{"neighbor": "10.86.0.1", "address": "10.86.0.1", "interface": "ethernet1", "state": "operational", "uptime": "00:00:46"},
		{"neighbor": "10.86.0.3", "address": "10.86.0.3", "interface": "ethernet2", "state": "operational", "uptime": "00:00:45"},
	}
	if got := freertrLDPNeighborRows(peers); !reflect.DeepEqual(got, want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}
	// One that has sent and taken nothing is still opening.
	peers, _ = freertrLDPPeers(cfg, freertrLDPAnswers(freertrLDPSummaryOpening))
	if got := freertrLDPNeighborRows(peers); len(got) != 2 || got[1]["state"] != "opening" || got[1]["uptime"] != "" || got[0]["state"] != "operational" {
		t.Errorf("one opening: %v", got)
	}
	// With LDP on no link the router lists who knocks, and the read nobody.
	peers, _ = freertrLDPPeers(freertrLDPSample("", []string{"mpls enable"}, nil), freertrLDPAnswers(freertrLDPSummaryUp))
	if len(peers) != 0 {
		t.Errorf("a router that runs no LDP: %v", peers)
	}
	// A session gone between the list and its status stays by its address.
	gone := func(command string) (string, error) {
		if command == "show ipv4 ldp v1 summary" {
			return freertrLDPSummaryOpening, nil
		}
		return "", fmt.Errorf("%% no such neighbor")
	}
	peers, _ = freertrLDPPeers(cfg, gone)
	if got := freertrLDPNeighborRows(peers); len(got) != 2 || got[0]["neighbor"] != "10.86.1.1" || got[0]["address"] != "" {
		t.Errorf("no status: %v", got)
	}
}

func TestFreeRtrLDPBindings(t *testing.T) {
	on := []string{"mpls enable", "mpls ldp4"}
	rows, err := freertrLDPBindingRows(freertrLDPSample(" label4mode host-route\r\n", on, on), freertrLDPAnswers(freertrLDPSummaryUp))
	if err != nil {
		t.Fatal(err)
	}
	want := capabilities.Rows{
		{"prefix": "10.86.0.1/32", "neighbor": "10.86.0.1", "local_label": "453659", "remote_label": "none", "in_use": "yes"},
		{"prefix": "10.86.0.2/32", "neighbor": "10.86.0.1", "local_label": "53483", "remote_label": "22", "in_use": ""},
		{"prefix": "10.86.0.2/32", "neighbor": "10.86.0.3", "local_label": "53483", "remote_label": "16", "in_use": ""},
		{"prefix": "10.86.0.3/32", "neighbor": "10.86.0.3", "local_label": "846462", "remote_label": "none", "in_use": "yes"},
		{"prefix": "10.86.0.4/32", "neighbor": "10.86.0.1", "local_label": "854100", "remote_label": "24", "in_use": ""},
		{"prefix": "10.86.0.4/32", "neighbor": "10.86.0.3", "local_label": "854100", "remote_label": "18", "in_use": "yes"},
		// The address of a link, which the router labels and no neighbour does.
		{"prefix": "10.86.1.2/32", "neighbor": "", "local_label": "53483", "remote_label": "", "in_use": ""},
	}
	if !reflect.DeepEqual(rows, want) {
		t.Errorf("got  %v\nwant %v", rows, want)
	}
}
