package xrd

import (
	"strings"
	"testing"

	"kubendt/types"
)

func TestXRdLDPRows(t *testing.T) {
	d := NewXRDRouterDriver()
	for name, c := range map[string]struct {
		rows [][]string
		want string
	}{
		"the router, speaking from its id and labelling host routes alone": {d.LDPSetRouter("10.95.0.11"),
			"mpls ldp router-id 10.95.0.11 ; mpls ldp address-family ipv4 discovery transport-address 10.95.0.11 ; mpls ldp address-family ipv4 label local allocate for host-routes"},
		"LDP stopped":      {d.LDPRemoveRouter(), "no mpls ldp"},
		"an interface":     {d.LDPAddInterface("Gi0-0-0-1"), "mpls ldp interface GigabitEthernet0/0/0/1"},
		"an interface out": {d.LDPRemoveInterface("Gi0-0-0-1"), "no mpls ldp interface GigabitEthernet0/0/0/1"},
	} {
		if got := joined(c.rows); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", name, got, c.want)
		}
	}
	for _, a := range []string{"ldp_set_router", "ldp_remove_router", "ldp_add_interface", "ldp_remove_interface"} {
		if d.ReadsNode(types.ActionEntry{Type: a}) {
			t.Errorf("%s is the same whatever the router holds", a)
		}
	}
}

func TestXRdLDPNeighboursAsItShowsThem(t *testing.T) {
	sessions, discovery := sample(t, "show-mpls-ldp-neighbor.txt"), sample(t, "show-mpls-ldp-discovery.txt")
	rows := xrdLDPNeighborRows(sessions, discovery)
	if len(rows) != 3 {
		t.Fatalf("neighbours: %v", rows)
	}
	// By id, as numbers.
	for i, want := range []map[string]string{
		{"neighbor": "10.95.0.1", "address": "10.95.0.1", "interface": "Gi0-0-0-0", "state": "operational"},
		{"neighbor": "10.95.0.3", "address": "10.95.0.3", "interface": "Gi0-0-0-2", "state": "operational"},
		{"neighbor": "10.95.0.12", "address": "10.95.0.12", "interface": "Gi0-0-0-1", "state": "operational", "uptime": "00:00:31"},
	} {
		for k, v := range want {
			if rows[i][k] != v {
				t.Errorf("row %d, %s: got %q, want %q", i, k, rows[i][k], v)
			}
		}
	}
	// One that says hello on a link and has no session: the same router
	// with its session cut out of what the neighbours' table showed.
	_, rest, _ := strings.Cut(sessions, "Peer LDP Identifier: 10.95.0.1:0")
	rows = xrdLDPNeighborRows("Peer LDP Identifier: 10.95.0.1:0"+rest, discovery)
	if len(rows) != 3 || rows[2]["neighbor"] != "10.95.0.12" || rows[2]["state"] != "found" || rows[2]["interface"] != "Gi0-0-0-1" || rows[2]["address"] != "" || rows[2]["uptime"] != "" {
		t.Errorf("found, no session: %v", rows)
	}
	if rows := xrdLDPNeighborRows("", ""); len(rows) != 0 {
		t.Errorf("no LDP: %v", rows)
	}
}

func TestXRdLDPBindingsAsItShowsThem(t *testing.T) {
	rows := xrdLDPBindingRows(sample(t, "show-mpls-ldp-bindings.txt"), sample(t, "show-mpls-ldp-forwarding.txt"), sample(t, "show-mpls-ldp-neighbor.txt"))
	// Five prefixes, each told by three neighbours.
	if len(rows) != 15 {
		t.Fatalf("%d rows: %v", len(rows), rows)
	}
	find := func(prefix, neighbor string) map[string]string {
		for _, r := range rows {
			if r["prefix"] == prefix && r["neighbor"] == neighbor {
				return r
			}
		}
		t.Fatalf("no row for %s from %s", prefix, neighbor)
		return nil
	}
	for name, c := range map[string]struct {
		prefix, neighbor, local, remote, used string
	}{
		"the neighbour's own loopback, in use":          {"10.95.0.1/32", "10.95.0.1", "24002", "none", "yes"},
		"another's label for it, not in use":            {"10.95.0.1/32", "10.95.0.12", "24002", "24001", ""},
		"a prefix with two ways, the first":             {"10.95.0.2/32", "10.95.0.1", "24005", "18", "yes"},
		"and the second":                                {"10.95.0.2/32", "10.95.0.12", "24005", "24002", "yes"},
		"the third neighbour's is not in use":           {"10.95.0.2/32", "10.95.0.3", "24005", "17", ""},
		"the router's own loopback, which has no label": {"10.95.0.11/32", "10.95.0.3", "none", "18", ""},
	} {
		r := find(c.prefix, c.neighbor)
		if r["local_label"] != c.local || r["remote_label"] != c.remote || r["in_use"] != c.used {
			t.Errorf("%s: %v", name, r)
		}
	}
	if rows[0]["prefix"] != "10.95.0.1/32" || rows[0]["neighbor"] != "10.95.0.1" || rows[14]["prefix"] != "10.95.0.12/32" || rows[14]["neighbor"] != "10.95.0.12" {
		t.Errorf("order: first %v, last %v", rows[0], rows[14])
	}
	// A label of the router's own that no neighbour has one for.
	alone := xrdLDPBindingRows("10.95.0.9/32, rev 3\n\tLocal binding: label: 24020\n\tNo remote bindings\n", "", "")
	if len(alone) != 1 || alone[0]["neighbor"] != "" || alone[0]["local_label"] != "24020" || alone[0]["remote_label"] != "" {
		t.Errorf("a label with no neighbour: %v", alone)
	}
}
