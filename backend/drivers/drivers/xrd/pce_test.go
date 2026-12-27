package xrd

import (
	"strings"
	"testing"

	"kubendt/capabilities"
	"kubendt/types"
)

const (
	xrdTestTE     = "router isis kubendt address-family ipv4 unicast mpls traffic-eng "
	xrdTestSRTE   = "segment-routing traffic-eng "
	xrdTestPolicy = xrdTestSRTE + "policy kubendt-10-10.95.0.2 "
)

func TestXRdPathsPlanned(t *testing.T) {
	d := NewXRDRouterDriver()
	for name, c := range map[string]struct {
		rows [][]string
		want string
	}{
		"the links told in IS-IS":   {d.ISISSetTrafficEngineering("10.95.0.11"), xrdTestTE + "level-1-2 ; " + xrdTestTE + "router-id 10.95.0.11"},
		"a link's second metric":    {d.TESetLinkMetric("Gi0-0-0-1", 1000), xrdTestSRTE + "interface GigabitEthernet0/0/0/1 metric 1000"},
		"the metric off":            {d.TERemoveLinkMetric("Gi0-0-0-1"), "no " + xrdTestSRTE + "interface GigabitEthernet0/0/0/1"},
		"the router that computes":  {d.PCESetServer("10.95.0.12"), "pce address ipv4 10.95.0.12 ; router isis kubendt distribute link-state"},
		"it stops":                  {d.PCERemoveServer(), "no pce ; no router isis kubendt distribute link-state"},
		"an edge's PCE":             {d.SRTESetPCE("10.95.0.12", "10.95.0.11"), xrdTestSRTE + "pcc source-address ipv4 10.95.0.11 ; " + xrdTestSRTE + "pcc pce address ipv4 10.95.0.12"},
		"the edge with no PCE":      {d.SRTERemovePCE(), "no " + xrdTestSRTE + "pcc"},
		"a policy out, by its name": {d.SRTERemovePolicy(10, "10.95.0.2"), "no " + xrdTestSRTE + "policy kubendt-10-10.95.0.2"},
		"a policy that keeps the second metric least": {d.SRTEAddPolicy(capabilities.SRPolicy{Color: 10, Endpoint: "10.95.0.2", Minimize: "te"}),
			xrdTestPolicy + "color 10 end-point ipv4 10.95.0.2 ; " + xrdTestPolicy + "candidate-paths preference 100 dynamic pcep ; " + xrdTestPolicy + "candidate-paths preference 100 dynamic metric type te"},
	} {
		if got := joined(c.rows); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", name, got, c.want)
		}
	}
}

func TestXRdPathsAgainstTheNode(t *testing.T) {
	cfg := labelled(t)
	// The same router telling its links, with a second metric on one and
	// another PCE than the one asked for.
	told := parseXRDConfig(strings.NewReplacer(
		"  segment-routing mpls\n", "  mpls traffic-eng level-2-only\n  mpls traffic-eng router-id 10.95.0.11\n  segment-routing mpls\n",
		"segment-routing\n!\n", "segment-routing\n traffic-eng\n  interface GigabitEthernet0/0/0/1\n   metric 1000\n  !\n  pcc\n   source-address ipv4 10.95.0.11\n   pce address ipv4 10.95.0.99\n   !\n  !\n !\n!\n",
	).Replace(sample(t, "running-config-labels.txt")))
	for name, c := range map[string]struct {
		cfg  xrdConfig
		a    types.ActionEntry
		want string
	}{
		"the links told at the level the process runs": {cfg, types.ActionEntry{Type: "isis_set_traffic_engineering", RouterID: "10.95.0.11"}, xrdTestTE + "level-2-only ; " + xrdTestTE + "router-id 10.95.0.11"},
		"no longer told, the second metrics with it": {told, types.ActionEntry{Type: "isis_remove_traffic_engineering"},
			"no " + xrdTestTE + "level-2-only ; no " + xrdTestTE + "router-id ; no " + xrdTestSRTE + "interface GigabitEthernet0/0/0/1"},
		"on a router that told none":      {cfg, types.ActionEntry{Type: "isis_remove_traffic_engineering"}, ""},
		"the router that computes":        {cfg, types.ActionEntry{Type: "pce_set_server", Local: "10.95.0.11"}, "pce address ipv4 10.95.0.11 ; router isis kubendt distribute link-state"},
		"a first PCE for the edge":        {cfg, types.ActionEntry{Type: "srte_set_pce", PCE: "10.95.0.12", Local: "10.95.0.11"}, xrdTestSRTE + "pcc source-address ipv4 10.95.0.11 ; " + xrdTestSRTE + "pcc pce address ipv4 10.95.0.12"},
		"another in the place of the one": {told, types.ActionEntry{Type: "srte_set_pce", PCE: "10.95.0.12", Local: "10.95.0.11"}, "no " + xrdTestSRTE + "pcc pce address ipv4 10.95.0.99 ; " + xrdTestSRTE + "pcc source-address ipv4 10.95.0.11 ; " + xrdTestSRTE + "pcc pce address ipv4 10.95.0.12"},
	} {
		if got := fromNode(t, c.cfg, c.a); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", name, got, c.want)
		}
	}
	// Under a process that is not there, a line would make it.
	for _, a := range []types.ActionEntry{{Type: "isis_set_traffic_engineering", RouterID: "10.94.0.1"}, {Type: "pce_set_server", Local: "10.94.0.1"}} {
		if _, err := xrdFromConfig(held(t), a); err == nil || !strings.Contains(err.Error(), "IS-IS is not running") {
			t.Errorf("%s with no IS-IS: %v", a.Type, err)
		}
	}
	// IS-IS stops on a router that computes no path, and not under one that does.
	stop := types.ActionEntry{Type: "isis_remove_router"}
	if got := fromNode(t, cfg, stop); !strings.HasPrefix(got, "no router isis kubendt") {
		t.Errorf("stopping IS-IS: %q", got)
	}
	computes := parseXRDConfig(sample(t, "running-config-labels.txt") + "pce\n address ipv4 10.95.0.11\n!\n")
	if _, err := xrdFromConfig(computes, stop); err == nil || !strings.Contains(err.Error(), "pce_remove_server first") {
		t.Errorf("stopping IS-IS under a PCE: %v", err)
	}
	d := NewXRDRouterDriver()
	for a, reads := range map[string]bool{"isis_set_traffic_engineering": true, "isis_remove_traffic_engineering": true, "pce_set_server": true, "srte_set_pce": true,
		"te_set_link_metric": false, "te_remove_link_metric": false, "pce_remove_server": false, "srte_remove_pce": false, "srte_add_policy": false, "srte_remove_policy": false} {
		if d.ReadsNode(types.ActionEntry{Type: a}) != reads {
			t.Errorf("%s reads the router: want %v", a, reads)
		}
	}
}

func TestXRdPCEAsItShowsItsClientsAndPaths(t *testing.T) {
	clients := xrdPCEClientRows(sample(t, "show-pce-ipv4-peer.txt"))
	if len(clients) != 2 || clients[0]["client"] != "10.95.0.3" || clients[0]["state"] != "up" || clients[1]["client"] != "10.95.0.11" || clients[1]["state"] != "up" {
		t.Errorf("clients: %v", clients)
	}
	paths := xrdPCEPathRows(sample(t, "show-pce-lsp-detail.txt"))
	if len(paths) != 3 {
		t.Fatalf("paths: %v", paths)
	}
	for i, want := range []map[string]string{
		{"client": "10.95.0.3", "name": "kubendt-10-10.95.0.2-dynamic", "endpoint": "10.95.0.2", "state": "active", "minimize": "te", "metric": "40", "labels": "16001/16002"},
		{"client": "10.95.0.3", "name": "kubendt-20-10.95.0.1-dynamic", "endpoint": "10.95.0.1", "state": "active", "minimize": "igp", "metric": "20", "labels": "16001"},
		{"client": "10.95.0.11", "name": "cfg_kubendt-10-10.95.0.2_discr_100", "endpoint": "10.95.0.2", "state": "active", "minimize": "te", "metric": "30", "labels": "16001/16002"},
	} {
		if len(paths[i]) != len(want) {
			t.Errorf("path %d has other columns: %v", i, paths[i])
		}
		for k, v := range want {
			if paths[i][k] != v {
				t.Errorf("path %d, %s: got %q, want %q", i, k, paths[i][k], v)
			}
		}
	}
	if rows := xrdPCEPathRows(""); len(rows) != 0 {
		t.Errorf("no path: %v", rows)
	}
}

func TestXRdEdgeAsItShowsItsPCEAndPolicies(t *testing.T) {
	pce := xrdSRTEPCERows(sample(t, "show-srte-pcc-peer.txt"))
	if len(pce) != 1 || pce[0]["pce"] != "10.95.0.12" || pce[0]["state"] != "up" {
		t.Errorf("its PCE: %v", pce)
	}
	policies := xrdSRTEPolicyRows(sample(t, "show-srte-policy.txt"))
	if len(policies) != 1 {
		t.Fatalf("policies: %v", policies)
	}
	for k, v := range map[string]string{"color": "10", "endpoint": "10.95.0.2", "state": "up", "minimize": "te", "labels": "16001/16002", "binding_label": "24007"} {
		if policies[0][k] != v {
			t.Errorf("%s: got %q, want %q", k, policies[0][k], v)
		}
	}
	// One the PCE has given no path yet.
	waiting := xrdSRTEPolicyRows("Color: 20, End-point: 10.95.0.9\n  Status:\n    Admin: up  Operational: down for 00:00:05 (since Dec 25 23:42:56.489)\n")
	if len(waiting) != 1 || waiting[0]["state"] != "down" || waiting[0]["labels"] != "" || waiting[0]["binding_label"] != "" {
		t.Errorf("a policy with no path: %v", waiting)
	}
}
