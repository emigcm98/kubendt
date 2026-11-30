package helpers

import (
	"reflect"
	"testing"

	"kubendt/types"
)

func TestEndpointsToRestartForNewLinks(t *testing.T) {
	nodes := []types.NodeSpec{
		{Name: "h", Type: "host", Replicas: 3},
		{Name: "r", Type: "router", Replicas: 1},
		{Name: "sw", Type: "switch", Replicas: 1},
	}
	link := func(a, ai, b, bi string) types.LinkSpec {
		return types.LinkSpec{Node: a, LocalIntf: ai, PeerNode: b, PeerIntf: bi}
	}
	none := map[string]struct{}{}

	cases := []struct {
		name       string
		links      []types.LinkSpec
		newPods    map[string]struct{}
		restarting map[string]struct{}
		want       []string
	}{
		{"two existing hosts: one of them", []types.LinkSpec{link("h-0", "eth1", "h-1", "eth1")}, none, none, []string{"h-0"}},
		{"host and router: the host", []types.LinkSpec{link("r-0", "eth2", "h-2", "eth1")}, none, none, []string{"h-2"}},
		{"switch endpoint preferred", []types.LinkSpec{link("h-0", "eth1", "sw-0", "eth3")}, none, none, []string{"sw-0"}},
		{"new pod on one side: nothing", []types.LinkSpec{link("h-2", "eth1", "r-0", "eth3")}, map[string]struct{}{"h-2": {}}, none, nil},
		{"endpoint already restarting covers it", []types.LinkSpec{link("h-0", "eth1", "r-0", "eth3")}, none, map[string]struct{}{"r-0": {}}, nil},
		{"external peer: the pod", []types.LinkSpec{link("r-0", "eth4", "external", "ens18")}, none, none, []string{"r-0"}},
		{"base name resolves to the first replica", []types.LinkSpec{link("r", "eth2", "sw", "eth1")}, none, none, []string{"sw-0"}},
		{"one restart shared by two links", []types.LinkSpec{link("h-0", "eth1", "h-1", "eth1"), link("h-0", "eth2", "h-2", "eth1")}, none, none, []string{"h-0"}},
	}
	for _, c := range cases {
		got := EndpointsToRestartForNewLinks(c.links, nodes, c.newPods, c.restarting, nil)
		if len(got) == 0 {
			got = nil
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestStartBoundEndpointsForNewLinks(t *testing.T) {
	nodes := []types.NodeSpec{
		{Name: "h", Type: "host", Replicas: 2},
		{Name: "vm", Type: "router", Replicas: 2, Qemu: true},
	}
	isGuest := func(pod string) bool { return pod == "vm-0" || pod == "vm-1" }
	link := func(a, b string) types.LinkSpec {
		return types.LinkSpec{Node: a, LocalIntf: "eth1", PeerNode: b, PeerIntf: "eth1"}
	}
	none := map[string]struct{}{}

	cases := []struct {
		name       string
		links      []types.LinkSpec
		newPods    map[string]struct{}
		restarting map[string]struct{}
		want       []string
	}{
		{"two containers: nothing", []types.LinkSpec{link("h-0", "h-1")}, none, none, nil},
		{"a container and a VM: the VM", []types.LinkSpec{link("h-0", "vm-0")}, none, none, []string{"vm-0"}},
		{"two VMs: both, each needs its NIC", []types.LinkSpec{link("vm-0", "vm-1")}, none, none, []string{"vm-0", "vm-1"}},
		{"a new pod on one side: left to the touched-peer rule", []types.LinkSpec{link("h-1", "vm-0")}, map[string]struct{}{"h-1": {}}, none, nil},
		{"a VM already restarting", []types.LinkSpec{link("h-0", "vm-0")}, none, map[string]struct{}{"vm-0": {}}, nil},
		{"an uplink on a VM", []types.LinkSpec{link("vm-1", "external")}, none, none, []string{"vm-1"}},
		{"an uplink on a container", []types.LinkSpec{link("h-0", "external")}, none, none, nil},
	}
	for _, c := range cases {
		got := StartBoundEndpointsForNewLinks(c.links, nodes, c.newPods, c.restarting, isGuest)
		if len(got) == 0 {
			got = nil
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

// A pod that had no link is not alive for the stock Meshnet, and only its own
// recreation wires its first one: it is recreated whatever the other end is,
// also when that other end is restarting anyway.
func TestEndpointsToRestartForNewLinksNotAlive(t *testing.T) {
	nodes := []types.NodeSpec{{Name: "r", Type: "router", Replicas: 1}, {Name: "s", Type: "switch", Replicas: 1}, {Name: "h", Type: "host", Replicas: 2}}
	link := func(a, b string) types.LinkSpec {
		return types.LinkSpec{Node: a, LocalIntf: "eth9", PeerNode: b, PeerIntf: "eth9"}
	}
	cases := []struct {
		name       string
		links      []types.LinkSpec
		restarting map[string]struct{}
		alive      map[string]bool
		want       []string
	}{
		{"the unlinked host, not the switch the rule would pick", []types.LinkSpec{link("h-0", "s-0")}, nil, map[string]bool{"s-0": true}, []string{"h-0"}},
		{"both unlinked: both", []types.LinkSpec{link("h-0", "h-1")}, nil, map[string]bool{}, []string{"h-0", "h-1"}},
		{"the other end restarting does not cover it", []types.LinkSpec{link("h-0", "r-0")}, map[string]struct{}{"r-0": {}}, map[string]bool{"r-0": true}, []string{"h-0"}},
		{"both alive: the rule's choice, as before", []types.LinkSpec{link("h-0", "r-0")}, nil, map[string]bool{"h-0": true, "r-0": true}, []string{"h-0"}},
	}
	for _, c := range cases {
		got := EndpointsToRestartForNewLinks(c.links, nodes, map[string]struct{}{}, c.restarting, c.alive)
		if len(got) != len(c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
			continue
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("%s: got %v, want %v", c.name, got, c.want)
			}
		}
	}
	// Towards a new pod: the unlinked end is recreated, the new pod and an
	// end that is alive are left.
	newPods := map[string]struct{}{"r-0": {}}
	if got := EndpointsToRestartForNewLinks([]types.LinkSpec{link("h-0", "r-0"), link("h-1", "r-0")}, nodes, newPods, nil, map[string]bool{"h-1": true}); len(got) != 1 || got[0] != "h-0" {
		t.Errorf("a new pod's link to an unlinked pod: got %v, want [h-0]", got)
	}
}
