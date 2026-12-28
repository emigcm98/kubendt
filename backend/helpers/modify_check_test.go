package helpers

import (
	"strings"
	"testing"

	drivers_base "kubendt/drivers"
	"kubendt/types"

	dynamicfake "k8s.io/client-go/dynamic/fake"
)

func crLink(uid int, intf, peer, peerIntf string) map[string]interface{} {
	return map[string]interface{}{"uid": int64(uid), "local_intf": intf, "peer_pod": peer, "peer_intf": peerIntf}
}

func hostLink(a, ai, b, bi string) types.LinkSpec {
	return types.LinkSpec{Node: a, LocalIntf: ai, PeerNode: b, PeerIntf: bi}
}

// The lab of these tests: h1 and h2 on r1, an uplink of r1, and sw with two
// replicas, the second one on r1 too. Another namespace holds uid 1000009.
func modifyLab(t *testing.T) (*dynamicfake.FakeDynamicClient, []types.NodeSpec) {
	t.Helper()
	registerShapingDrivers.Do(drivers_base.RegisterAllDrivers)
	r1 := topologyCR("lab", "r1-0",
		crLink(1000001, "eth1", "h1-0", "eth1"), crLink(1000002, "eth2", "h2-0", "eth1"),
		crLink(1000003, "eth3", "sw-1", "eth1"), crLink(1000004, "eth4", "localhost", "ens19"))
	r1.SetAnnotations(map[string]string{"kubendt/peerlabel": "Campus"})
	dyn := fakeTopologies(t, r1,
		topologyCR("lab", "h1-0", crLink(1000001, "eth1", "r1-0", "eth1")),
		topologyCR("lab", "h2-0", crLink(1000002, "eth1", "r1-0", "eth2")),
		topologyCR("lab", "sw-0"),
		topologyCR("lab", "sw-1", crLink(1000003, "eth1", "r1-0", "eth3")),
		topologyCR("other", "x-0", crLink(1000009, "eth1", "y-0", "eth1")))
	nodes := []types.NodeSpec{
		{Name: "h1", Type: "host", Driver: "HostDriver", Replicas: 1}, {Name: "h2", Type: "host", Driver: "HostDriver", Replicas: 1},
		{Name: "r1", Type: "router", Driver: "FRRRouterDriver", Replicas: 1}, {Name: "sw", Type: "host", Driver: "HostDriver", Replicas: 2},
	}
	return dyn.(*dynamicfake.FakeDynamicClient), nodes
}

func TestCheckModify(t *testing.T) {
	uid := func(l types.LinkSpec, n int) types.LinkSpec { l.UID = &n; return l }
	labelled := func(label string) types.LinkSpec {
		return types.LinkSpec{Node: "h1", LocalIntf: "eth5", PeerNode: "external", PeerIntf: "ens19", PeerLabel: label}
	}
	router := func(driver string) []*NodeChange {
		was := types.NodeSpec{Name: "r1", Type: "router", Driver: "FRRRouterDriver", Replicas: 1}
		is := was
		is.Driver = driver
		return []*NodeChange{{Before: was, After: is, Recreate: true}}
	}
	host := func(name string) types.NodeSpec {
		return types.NodeSpec{Name: name, Image: "alpine", Driver: "HostDriver"}
	}
	scale := func(nodes []types.NodeSpec, name string, to int) []ScalePlan {
		plans, err := BuildScalePlans([]types.ScaleSpec{{Name: name, Replicas: to}}, nodes, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		return plans
	}

	cases := []struct {
		name   string
		change ModifyChange
		scale  int // replicas of sw, 0 leaves them
		want   string
	}{
		{name: "a link changed keeping its uid", change: ModifyChange{
			DeleteLinks: []types.LinkSpec{hostLink("h2", "eth1", "r1", "eth2")}, AddLinks: []types.LinkSpec{uid(hostLink("h2", "eth1", "r1", "eth2"), 1000002)}}},
		{name: "a node replaced under its name", change: ModifyChange{
			DeleteNodes: []string{"h2"}, AddNodes: []types.NodeSpec{host("h2")}, AddLinks: []types.LinkSpec{hostLink("h2", "eth1", "r1", "eth2")}}},
		{name: "the interface a deleted node leaves", change: ModifyChange{
			DeleteNodes: []string{"h2"}, AddLinks: []types.LinkSpec{hostLink("h1", "eth2", "r1", "eth2")}}},
		{name: "the interface a replica that goes leaves", scale: 1, change: ModifyChange{AddLinks: []types.LinkSpec{hostLink("h1", "eth2", "r1", "eth3")}}},
		{name: "a link to a replica about to be made", scale: 3, change: ModifyChange{AddLinks: []types.LinkSpec{hostLink("sw-2", "eth1", "r1", "eth5")}}},
		{name: "an uplink relabelled once the old one goes", change: ModifyChange{
			DeleteLinks: []types.LinkSpec{hostLink("r1", "eth4", "external", "ens19")}, AddLinks: []types.LinkSpec{labelled("Lab")}}},
		{name: "another driver that takes the links' names", change: ModifyChange{Update: router("VyOSRouterDriver")}},
		{name: "a node whose links are renamed for its new driver", change: ModifyChange{Update: router("FreeRtrRouterDriver"),
			DeleteLinks: []types.LinkSpec{hostLink("h1", "eth1", "r1", "eth1"), hostLink("h2", "eth1", "r1", "eth2"), hostLink("sw-1", "eth1", "r1", "eth3"), hostLink("r1", "eth4", "external", "ens19")},
			AddLinks:    []types.LinkSpec{hostLink("h1", "eth1", "r1", "ethernet1")}}},

		{name: "a driver that names its interfaces another way", want: "in the same request", change: ModifyChange{Update: router("FreeRtrRouterDriver")}},
		{name: "a link named as the old driver did", want: "eth5", change: ModifyChange{Update: router("FreeRtrRouterDriver"),
			DeleteNodes: []string{"h1", "h2", "sw"}, DeleteLinks: []types.LinkSpec{hostLink("r1", "eth4", "external", "ens19")},
			AddNodes: []types.NodeSpec{host("h4")}, AddLinks: []types.LinkSpec{hostLink("h4", "eth1", "r1", "eth5")}}},
		{name: "an interface in use", want: "interface 'eth1' is already in use on pod 'r1-0'", change: ModifyChange{
			DeleteNodes: []string{"h2"}, AddNodes: []types.NodeSpec{host("h4")}, AddLinks: []types.LinkSpec{hostLink("h4", "eth1", "r1", "eth1")}}},
		{name: "an interface in use, from a replica about to be made", scale: 3, want: "interface 'eth1' is already in use on pod 'r1-0'",
			change: ModifyChange{AddLinks: []types.LinkSpec{hostLink("sw-2", "eth1", "r1", "eth1")}}},
		{name: "a link to a node the request deletes", want: "node 'h2' does not exist", change: ModifyChange{
			DeleteNodes: []string{"h2"}, AddLinks: []types.LinkSpec{hostLink("h1", "eth2", "h2", "eth2")}}},
		{name: "a link to a replica that goes", scale: 1, want: "out of replicas range", change: ModifyChange{AddLinks: []types.LinkSpec{hostLink("h1", "eth2", "sw-1", "eth2")}}},
		{name: "a node that is there", want: "already exists", change: ModifyChange{DeleteNodes: []string{"h2"}, AddNodes: []types.NodeSpec{host("h1")}}},
		{name: "a node that is not there", want: "cannot be deleted", change: ModifyChange{DeleteNodes: []string{"h9"}}},
		{name: "a link that is not there", want: "does not exist in pod", change: ModifyChange{DeleteLinks: []types.LinkSpec{hostLink("h1", "eth7", "h2", "eth7")}}},
		{name: "a uid of another namespace", want: "already in use", change: ModifyChange{AddLinks: []types.LinkSpec{uid(hostLink("h1", "eth2", "h2", "eth2"), 1000009)}}},
		{name: "an uplink relabelled", want: "already labelled", change: ModifyChange{AddLinks: []types.LinkSpec{labelled("Lab")}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dyn, nodes := modifyLab(t)
			if c.scale > 0 {
				c.change.Scale = scale(nodes, "sw", c.scale)
			}
			err := CheckModify("lab", c.change, nodes)
			switch {
			case c.want == "" && err != nil:
				t.Fatalf("refused: %v", err)
			case c.want != "" && (err == nil || !strings.HasPrefix(err.Error(), "VALIDATION:") || !strings.Contains(err.Error(), c.want)):
				t.Fatalf("got %v, want a refusal saying %q", err, c.want)
			}
			for _, a := range dyn.Actions() {
				if a.GetVerb() != "list" {
					t.Fatalf("the check writes: %s %s", a.GetVerb(), a.GetResource().Resource)
				}
			}
		})
	}
}

// A modify that stopped halfway has to be sent again as it was.
func TestCheckModifyTakesARetry(t *testing.T) {
	nodes := []types.NodeSpec{{Name: "h1", Driver: "HostDriver", Replicas: 1}, {Name: "sw", Driver: "HostDriver", Replicas: 1}}
	link := []types.LinkSpec{hostLink("h1", "eth1", "sw-1", "eth1")}
	plans, err := BuildScalePlans([]types.ScaleSpec{{Name: "sw", Replicas: 2}}, nodes, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	fakeTopologies(t, topologyCR("lab", "h1-0", crLink(1000001, "eth1", "sw-1", "eth1")), topologyCR("lab", "sw-0"),
		topologyCR("lab", "sw-1", crLink(1000001, "eth1", "h1-0", "eth1")))
	if err := CheckModify("lab", ModifyChange{Scale: plans, AddLinks: link}, nodes); err != nil {
		t.Errorf("a scale-up that left both ends: %v", err)
	}

	fakeTopologies(t, topologyCR("lab", "h1-0", crLink(1000001, "eth1", "sw-0", "eth1")), topologyCR("lab", "sw-0"))
	if err := CheckModify("lab", ModifyChange{AddLinks: []types.LinkSpec{hostLink("h1", "eth1", "sw", "eth1")}}, nodes); err != nil {
		t.Errorf("a link left at one end: %v", err)
	}
}
