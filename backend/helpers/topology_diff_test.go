package helpers

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"kubendt/types"

	appsv1 "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
	corev1client "k8s.io/client-go/kubernetes/typed/core/v1"
)

// diffLab is linkLab with its StatefulSets, the topology it was deployed from
// and the clientset, whose reads are the only thing a difference may do.
func diffLab(t *testing.T) (*fake.Clientset, types.DeployRequest, []types.NodeSpec) {
	t.Helper()
	nodes := linkLab(t)
	cs := fake.NewClientset()
	readLab(t, cs, nil)
	fakeLayoutStore(t)
	prev := statePods
	statePods = func(ns string) corev1client.PodInterface { return cs.CoreV1().Pods(ns) }
	t.Cleanup(func() { statePods = prev })
	if err := PutLayout("lab", types.Layout{Positions: map[string]types.NodePosition{"r1-0": {X: 1, Y: 2}},
		Annotations: []types.Annotation{{ID: "a", Type: "note", Text: "old"}, {ID: "b", Type: "note"}}}); err != nil {
		t.Fatal(err)
	}
	for i := range nodes {
		nodes[i].Image = "img:1"
		if err := cs.Tracker().Add(networkStatefulSet("lab", nodes[i].Name+"-env", nodes[i], nil, nil)); err != nil {
			t.Fatal(err)
		}
	}
	var asked types.DeployRequest
	// Not as the lab tells it: other order, links from their other end, a type
	// alone, addresses spelt another way.
	if err := json.Unmarshal([]byte(`{"nodes":[
		{"name":"s","type":"host","image":"img:1"},
		{"name":"r1","driver":"FRRRouterDriver","image":"img:1","replicas":1},
		{"name":"h","type":"host","image":"img:1","replicas":2,"terminationGracePeriodSeconds":2}],
	"links":[
		{"node":"r1","localIntf":"eth4","peerNode":"s-0","peerIntf":"eth1","mtu":1400},
		{"node":"h-1","localIntf":"eth1","localIp":["10.0.2.2/24","fd00:0::2/64"],"peerNode":"r1","peerIntf":"eth2","peerIp":["10.0.2.1/24","fd00::1/64"],"delay":"10ms"},
		{"node":"external","localIntf":"ens18","peerNode":"r1","peerIntf":"eth3","peerLabel":"Campus"},
		{"node":"r1","localIntf":"eth1","localIp":"10.0.1.1/24","peerNode":"h-0","peerIntf":"eth1","peerIp":"10.0.1.2/24","name":"LAN","delay":"10ms"}]}`), &asked); err != nil {
		t.Fatal(err)
	}
	return cs, asked, nodes
}

func diffJSON(t *testing.T, wanted types.DeployRequest) string {
	t.Helper()
	diff, _, err := DiffTopology("lab", wanted)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(diff)
	if err != nil {
		t.Fatal(err)
	}
	var back ModifyRequest
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatalf("a modify would not read it: %v in %s", err, raw)
	}
	if again, _ := json.Marshal(back); string(again) != string(raw) {
		t.Errorf("read back as another\n got %s\nwant %s", again, raw)
	}
	return string(raw)
}

func TestDiffOfTheSameTopologyIsEmpty(t *testing.T) {
	cs, asked, _ := diffLab(t)
	if got := diffJSON(t, asked); got != "{}" {
		t.Errorf("the topology it was deployed from: %s", got)
	}
	lab, err := ReadTopology("lab")
	if err != nil {
		t.Fatal(err)
	}
	if got := diffJSON(t, lab); got != "{}" {
		t.Errorf("the lab read back: %s", got)
	}
	for _, a := range cs.Actions() {
		if v := a.GetVerb(); v != "list" && v != "get" {
			t.Errorf("it writes: %s %s", v, a.GetResource().Resource)
		}
	}
}

func TestDiffTopology(t *testing.T) {
	uid := 11
	for name, c := range map[string]struct {
		change func(*types.DeployRequest)
		want   string
	}{
		"a node's fields, one emptied": {func(d *types.DeployRequest) {
			d.Nodes[0].Image, d.Nodes[0].Commands = "img:2", []string{"sleep", "9"}
			d.Nodes[1].Driver, d.Nodes[1].Type = "LinuxRouterDriver", "router"
		}, `{"update":{"nodes":[{"name":"s","image":"img:2","commands":["sleep","9"]},{"name":"r1","driver":"LinuxRouterDriver"}]}}`},
		"what a running link can change": {func(d *types.DeployRequest) {
			d.Links[0].MTU, d.Links[1].Delay, d.Links[2].Loss, d.Links[3].Name = 0, "", "1%", "WAN"
		}, `{"update":{"links":[` +
			`{"localIntf":"eth4","node":"r1","peerNode":"s","peerIntf":"eth1","mtu":0},` +
			`{"localIntf":"eth1","node":"h-1","peerNode":"r1","peerIntf":"eth2","delay":""},` +
			`{"localIntf":"eth3","node":"r1","peerNode":"external","peerIntf":"ens18","loss":"1%"},` +
			`{"localIntf":"eth1","node":"r1","peerNode":"h-0","peerIntf":"eth1","name":"WAN"}]}}`},
		"another address is another link": {func(d *types.DeployRequest) {
			d.Links[3].LocalIP, d.Links[3].UID = types.Addrs{"10.0.1.9/24"}, &uid
		}, `{"add":{"links":[{"localIntf":"eth1","node":"r1","peerNode":"h-0","peerIntf":"eth1","uid":null,"localIp":"10.0.1.9/24","peerIp":"10.0.1.2/24","name":"LAN","delay":"10ms"}]},` +
			`"delete":{"links":[{"localIntf":"eth1","node":"h-0","peerNode":"r1","peerIntf":"eth1","uid":11,"localIp":"10.0.1.2/24","peerIp":"10.0.1.1/24","name":"LAN","delay":"10ms"}]}}`},
		"another label is another link": {func(d *types.DeployRequest) { d.Links[2].PeerLabel = "Lab"; d.Links = d.Links[:3] },
			`{"add":{"links":[{"localIntf":"ens18","node":"external","peerNode":"r1","peerIntf":"eth3","uid":null,"localIp":"","peerIp":"","peerLabel":"Lab"}]},` +
				`"delete":{"links":[{"localIntf":"eth1","node":"h-0","peerNode":"r1","peerIntf":"eth1","uid":11,"localIp":"10.0.1.2/24","peerIp":"10.0.1.1/24","name":"LAN","delay":"10ms"},` +
				`{"localIntf":"eth3","node":"r1","peerNode":"external","peerIntf":"ens18","uid":13,"localIp":"","peerIp":"","peerLabel":"Campus"}]}}`},
		"a node goes with its link, one comes": {func(d *types.DeployRequest) {
			d.Nodes[0] = types.NodeSpec{Name: "n", Type: "host", Image: "img:1"}
			d.Links[0] = hostLink("n", "eth1", "r1", "eth5")
		}, `{"add":{"nodes":[{"name":"n","image":"img:1","type":"host"}],"links":[{"localIntf":"eth1","node":"n","peerNode":"r1","peerIntf":"eth5","uid":null,"localIp":"","peerIp":""}]},"delete":{"nodes":["s"]}}`},
		"a replica goes with its link": {func(d *types.DeployRequest) {
			d.Nodes[2].Replicas = 1
			d.Links = append(d.Links[:1], d.Links[2:]...)
		}, `{"scale":[{"name":"h","replicas":1}]}`},
		// h keeps its first pod's link though the topology now names it whole.
		"a node of one replica more": {func(d *types.DeployRequest) { d.Nodes[2].Replicas = 3 }, `{"scale":[{"name":"h","replicas":3}]}`},
		"the picture": {func(d *types.DeployRequest) {
			d.Layout = &types.Layout{Positions: map[string]types.NodePosition{"r1-0": {X: 1, Y: 2}, "s-0": {X: 5, Y: 5}}, Annotations: []types.Annotation{{ID: "a", Type: "note", Text: "new"}, {ID: "c", Type: "rect"}}}
		}, `{"add":{"annotations":[{"id":"a","type":"note","x":0,"y":0,"text":"new"},{"id":"c","type":"rect","x":0,"y":0}]},"delete":{"annotations":["b"]},"positions":{"s-0":{"x":5,"y":5}}}`},
	} {
		t.Run(name, func(t *testing.T) {
			_, asked, _ := diffLab(t)
			c.change(&asked)
			if got := diffJSON(t, asked); got != c.want {
				t.Errorf("\n got %s\nwant %s", got, c.want)
			}
		})
	}
}

// A modify that died before it made a node's pods again left it as asked in its
// StatefulSet alone, and sending the difference finishes it.
func TestDiffFinishesAHalfDoneUpdate(t *testing.T) {
	cs, asked, _ := diffLab(t)
	sts, err := cs.AppsV1().StatefulSets("lab").Get(context.Background(), "r1", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	sts.Status.UpdateRevision = "last"
	if err := cs.Tracker().Update(appsv1.SchemeGroupVersion.WithResource("statefulsets"), sts, "lab"); err != nil {
		t.Fatal(err)
	}
	if err := cs.Tracker().Add(&v1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "r1-0", Namespace: "lab",
		Labels: map[string]string{"app": "r1", appsv1.ControllerRevisionHashLabelKey: "older"}}}); err != nil {
		t.Fatal(err)
	}
	if got := diffJSON(t, asked); got != `{"update":{"nodes":[{"name":"r1"}]}}` {
		t.Errorf("got %s", got)
	}
}

// So did one that wrote a link before its new node.
func TestDiffAsksAgainForALinkToANodeNeverMade(t *testing.T) {
	_, asked, _ := diffLab(t)
	if _, err := upsertAppendLinksInTopologies("lab", []types.LinkSpec{hostLink("n", "eth1", "r1", "eth5")}, asked.Nodes); err != nil {
		t.Fatal(err)
	}
	if got := diffJSON(t, asked); got != "{}" {
		t.Errorf("without the node: %s", got)
	}
	asked.Nodes = append(asked.Nodes, types.NodeSpec{Name: "n", Type: "host", Image: "img:1"})
	asked.Links = append(asked.Links, hostLink("n", "eth1", "r1", "eth5"))
	if got := diffJSON(t, asked); !strings.Contains(got, `"add":{"nodes":[{"name":"n"`) || !strings.Contains(got, `"links":[{"localIntf":"eth1","node":"n"`) {
		t.Errorf("with it: %s", got)
	}
}

func TestDiffTopologyRefusesWhatADeployWould(t *testing.T) {
	for want, change := range map[string]func(*types.DeployRequest){
		"at least 1 entry":        func(d *types.DeployRequest) { d.Nodes, d.Links = nil, nil },
		"duplicate node name 'h'": func(d *types.DeployRequest) { d.Nodes[0].Name = "h" },
		"name is required":        func(d *types.DeployRequest) { d.Nodes[0].Name = " " },
		"does not exist":          func(d *types.DeployRequest) { d.Nodes = d.Nodes[1:] },
		"already in use on pod":   func(d *types.DeployRequest) { d.Links[0].LocalIntf = "eth1" },
		"image is required":       func(d *types.DeployRequest) { d.Nodes[0].Image = "" },
		"placement \"near\"":      func(d *types.DeployRequest) { d.Placement = "near" },
		"cannot reuse it": func(d *types.DeployRequest) {
			d.Links = append(d.Links, types.LinkSpec{Node: "s", LocalIntf: "eth2", PeerNode: "external", PeerIntf: "ens19", PeerLabel: "Campus"})
		},
	} {
		_, asked, _ := diffLab(t)
		change(&asked)
		if _, _, err := DiffTopology("lab", asked); err == nil || !strings.HasPrefix(err.Error(), "VALIDATION:") || !strings.Contains(err.Error(), want) {
			t.Errorf("got %v, want a refusal saying %q", err, want)
		}
	}

	_, asked, _ := diffLab(t)
	asked.Placement = "spread"
	diff, warnings, err := DiffTopology("lab", asked)
	if err != nil || !diff.Empty() || len(warnings) != 1 || warnings[0].Kind != "placement_not_changed" {
		t.Errorf("another placement: %+v, %+v, %v", diff, warnings, err)
	}
}

func TestModifyEffects(t *testing.T) {
	type effect = types.PodEffect
	update := func(driver string) []*NodeChange {
		was := types.NodeSpec{Name: "r1", Type: "router", Driver: "FRRRouterDriver", Replicas: 1}
		is := was
		is.Driver = driver
		return []*NodeChange{{Before: was, After: is, Changed: []string{"driver"}, Recreate: true}}
	}
	lan := hostLink("r1", "eth1", "h-0", "eth1")
	lost := []string{"add_qdisc on eth1", "add_static_route 10.9.0.0/24 via 10.0.1.2"}
	for name, c := range map[string]struct {
		change ModifyChange
		scale  int
		stock  bool
		want   []effect
	}{
		"nothing for a pod": {want: []effect{}},
		"a link goes": {change: ModifyChange{DeleteLinks: []types.LinkSpec{lan}},
			want: []effect{{Pod: "h-0", Change: PodKept, Forgets: lost[:1]}, {Pod: "r1-0", Change: PodKept, Forgets: lost}}},
		"a link goes on the stock path": {stock: true, change: ModifyChange{DeleteLinks: []types.LinkSpec{lan}},
			want: []effect{{Pod: "h-0", Change: PodRecreated, Why: "a link of it goes", Forgets: lost[:1]}, {Pod: "r1-0", Change: PodRecreated, Why: "a link of it goes", Forgets: lost}}},
		"a link redone": {change: ModifyChange{DeleteLinks: []types.LinkSpec{lan}, AddLinks: []types.LinkSpec{lan}},
			want: []effect{{Pod: "h-0", Change: PodKept, Forgets: lost[:1]}, {Pod: "r1-0", Change: PodKept, Forgets: lost}}},
		"a node goes and one comes": {change: ModifyChange{DeleteNodes: []string{"h"}, AddNodes: []types.NodeSpec{{Name: "n", Driver: "HostDriver", Replicas: 1}}, AddLinks: []types.LinkSpec{hostLink("n", "eth1", "r1", "eth5")}},
			want: []effect{{Pod: "h-0", Change: PodDeleted}, {Pod: "h-1", Change: PodDeleted}, {Pod: "n-0", Change: PodCreated},
				{Pod: "r1-0", Change: PodKept, Forgets: []string{"add_qdisc on eth1", "add_qdisc on eth2", lost[1]}}}},
		"a replica goes":  {scale: 1, want: []effect{{Pod: "h-1", Change: PodDeleted}, {Pod: "r1-0", Change: PodKept, Forgets: []string{"add_qdisc on eth2"}}}},
		"a replica comes": {scale: 3, want: []effect{{Pod: "h-2", Change: PodCreated}}},
		"another driver, the shaping of the links stays": {change: ModifyChange{Update: update("LinuxRouterDriver")},
			want: []effect{{Pod: "r1-0", Change: PodRecreated, Why: "the node changes: driver", Forgets: lost[1:]}}},
		"a guest gets a link": {change: ModifyChange{Update: update("EXOSSwitchDriver")[:0], AddNodes: []types.NodeSpec{{Name: "vm", Driver: "EXOSSwitchDriver", Qemu: true, Replicas: 1}}},
			want: []effect{{Pod: "vm-0", Change: PodCreated}}},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, nodes := diffLab(t)
			if c.scale > 0 {
				plans, err := BuildScalePlans([]types.ScaleSpec{{Name: "h", Replicas: c.scale}}, nodes, nil, nil)
				if err != nil {
					t.Fatal(err)
				}
				c.change.Scale = plans
			}
			got, err := ModifyEffects("lab", c.change, nodes, !c.stock)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("\n got %+v\nwant %+v", got, c.want)
			}
			ops, err := readPodHistory("lab", "r1-0")
			if err != nil || len(ops) != 3 {
				t.Errorf("the history was written: %+v, %v", ops, err)
			}
		})
	}
}

// What the choice of pods to recreate rests on, on each path.
func TestModifyRestarts(t *testing.T) {
	pods := func(names ...string) map[string]struct{} {
		out := map[string]struct{}{}
		for _, n := range names {
			out[n] = struct{}{}
		}
		return out
	}
	nodes := []types.NodeSpec{{Name: "h", Driver: "HostDriver", Replicas: 3}, {Name: "vm", Driver: "EXOSSwitchDriver", Qemu: true, Replicas: 1}}
	for name, c := range map[string]struct {
		m    ModifyRestarts
		want []string
	}{
		"links go, fork":  {ModifyRestarts{ForkPath: true, Unlinked: pods("h-0", "vm-0")}, []string{"vm-0"}},
		"links go, stock": {ModifyRestarts{Unlinked: pods("h-0", "vm-0", "h-9"), Gone: pods("h-9")}, []string{"h-0", "vm-0"}},
		"links come":      {ModifyRestarts{ForkPath: true, Linked: pods("h-0", "vm-0", "h-2"), New: pods("h-2")}, []string{"vm-0"}},
		"an updated node, but for its new replica": {ModifyRestarts{ForkPath: true, New: pods("h-2"),
			Updates: []*NodeChange{{After: nodes[0], Recreate: true}, {After: nodes[1]}}}, []string{"h-0", "h-1"}},
		"a guest given a link to a pod that runs": {ModifyRestarts{ForkPath: true, AddLinks: []types.LinkSpec{hostLink("h-0", "eth5", "vm", "port2")}}, []string{"vm-0"}},
	} {
		c.m.Nodes = nodes
		got := c.m.Pods("lab")
		if !reflect.DeepEqual(pods(c.want...), func() map[string]struct{} {
			out := map[string]struct{}{}
			for pod, why := range got {
				if why == "" {
					t.Errorf("%s: %s with no reason", name, pod)
				}
				out[pod] = struct{}{}
			}
			return out
		}()) {
			t.Errorf("%s: got %v, want %v", name, got, c.want)
		}
	}
}

// A node may be called as a pod would be.
func TestModifyTakesANodeNamedLikeAPod(t *testing.T) {
	nodes := []types.NodeSpec{{Name: "pe-1", Driver: "HostDriver", Replicas: 1}, {Name: "pe", Driver: "HostDriver", Replicas: 1}}
	if err := ValidateLinksForModify([]types.LinkSpec{hostLink("pe-1", "eth1", "pe", "eth1"), hostLink("pe-1-0", "eth2", "pe-0", "eth2")}, nodes); err != nil {
		t.Error(err)
	}
	if gone, err := nodesToDelete([]string{"pe-1"}, nodes); err != nil || len(gone) != 1 {
		t.Errorf("got %v, %v", gone, err)
	}
	if plans, err := BuildScalePlans([]types.ScaleSpec{{Name: "pe-1", Replicas: 2}}, nodes, nil, nil); err != nil || len(plans) != 1 {
		t.Errorf("got %v, %v", plans, err)
	}
	if _, err := nodesToDelete([]string{"pe-0"}, nodes); err == nil {
		t.Error("a pod was taken for a node")
	}
}
