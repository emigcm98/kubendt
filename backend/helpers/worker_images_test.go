package helpers

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	drivers_base "kubendt/drivers"
	"kubendt/types"

	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// workersOf is a cluster whose nodes hold these images, each by its names.
func workersOf(t *testing.T, nodes ...v1.Node) {
	t.Helper()
	registerShapingDrivers.Do(drivers_base.RegisterAllDrivers)
	prev := clusterNodes
	clusterNodes = func(context.Context) ([]v1.Node, error) { return nodes, nil }
	forgetWorkers()
	t.Cleanup(func() { clusterNodes = prev; forgetWorkers() })
}

func holding(name string, images ...string) v1.Node {
	n := v1.Node{ObjectMeta: metav1.ObjectMeta{Name: name, Labels: map[string]string{"zone": name}}}
	for _, image := range images {
		n.Status.Images = append(n.Status.Images, v1.ContainerImage{Names: strings.Split(image, " ")})
	}
	return n
}

func TestWhichWorkersReportAnImage(t *testing.T) {
	master := holding("master", "localhost/vyos-router:dev")
	master.Spec.Taints = []v1.Taint{{Key: "node-role.kubernetes.io/control-plane", Effect: v1.TaintEffectNoSchedule}}
	cordoned := holding("w3")
	cordoned.Spec.Unschedulable = true
	workersOf(t, master, cordoned,
		// One image has every name it was given, the registry's too.
		holding("w1", "reg.lab.example/net/vyos-router@sha256:abc reg.lab.example/net/vyos-router:dev localhost/vyos-router:dev", "localhost/xrd-router:24.4.2-4", "alpine:3.24.2"),
		holding("w2", "localhost/vyos-router:before", "localhost/exos-switch:latest"))

	for name, tc := range map[string]struct {
		image      string
		placed     *types.NodeSpec
		have, lack []string
	}{
		"on one of two":                       {"localhost/vyos-router:dev", nil, []string{"w1"}, []string{"w2"}},
		"another tag is another image":        {"localhost/vyos-router:before", nil, []string{"w2"}, []string{"w1"}},
		"no tag reads as latest":              {"localhost/exos-switch", nil, []string{"w2"}, []string{"w1"}},
		"on none":                             {"localhost/nothing:1", nil, []string{}, []string{"w1", "w2"}},
		"a node pinned asks its worker alone": {"localhost/vyos-router:dev", &types.NodeSpec{NodeName: "w2"}, []string{}, []string{"w2"}},
		"and the control plane when it is it": {"localhost/vyos-router:dev", &types.NodeSpec{NodeName: "master"}, []string{"master"}, []string{}},
		"a selector asks the ones it matches": {"localhost/vyos-router:dev", &types.NodeSpec{NodeSelector: map[string]string{"zone": "w1"}}, []string{"w1"}, []string{}},
		"a name as Docker Hub has it":         {"docker.io/library/alpine:3.24.2", nil, []string{"w1"}, []string{"w2"}},
	} {
		have, lack, ok := WorkersWith(t.Context(), tc.image, tc.placed)
		if !ok || !slices.Equal(have, tc.have) || !slices.Equal(lack, tc.lack) {
			t.Errorf("%s: have %v lack %v (%v), want %v and %v", name, have, lack, ok, tc.have, tc.lack)
		}
	}
}

func TestANodeOnAnImageNoWorkerReports(t *testing.T) {
	workersOf(t, holding("w1", "localhost/vyos-router:dev", "localhost/exos-switch:dev"), holding("w2", "localhost/exos-switch:dev"))
	warn := func(n types.NodeSpec) string {
		nodes := []types.NodeSpec{n}
		warnings, err := ResolveDriversForNodes(nodes)
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range warnings {
			if w.Kind == "image_not_on_workers" && w.Node == n.Name {
				return w.Detail
			}
		}
		return ""
	}
	for name, tc := range map[string]struct {
		node types.NodeSpec
		says string
	}{
		"on every worker":     {types.NodeSpec{Name: "sw", Image: "localhost/exos-switch:dev", Driver: "EXOSSwitchDriver"}, ""},
		"from a registry":     {types.NodeSpec{Name: "r", Image: "quay.io/frrouting/frr:10.7.1", Driver: "FRRRouterDriver"}, ""},
		"the site's registry": {types.NodeSpec{Name: "x", Image: "reg.lab.example/net/xrd-router:24.4.2-4", Driver: "XRDRouterDriver"}, ""},
		"on one worker":       {types.NodeSpec{Name: "v", Image: "localhost/vyos-router:dev", Driver: "VyOSRouterDriver"}, `image "localhost/vyos-router:dev" is built on site and only w1 reports having it. A pod placed on w2 does not start`},
		"pinned where it is":  {types.NodeSpec{Name: "v", Image: "localhost/vyos-router:dev", Driver: "VyOSRouterDriver", NodeName: "w1"}, ""},
		"on none, with where it is built": {types.NodeSpec{Name: "x", Image: "localhost/xrd-router:24.4.2-4", Driver: "XRDRouterDriver"},
			`image "localhost/xrd-router:24.4.2-4" is built on site and no worker reports having it. Build it from deploy/custom_images/xrd and import it on each worker, or push it to a private registry`},
		"somebody's own, with no folder to name": {types.NodeSpec{Name: "h", Image: "localhost/mine:1", Type: "host"},
			`image "localhost/mine:1" is built on site and no worker reports having it. Import it on each worker, or push it to a private registry`},
	} {
		if said := warn(tc.node); said != tc.says {
			t.Errorf("%s:\n got %q\nwant %q", name, said, tc.says)
		}
	}
}

// A cluster that cannot be asked warns of nothing: the deploy says it if so.
func TestNoWarningWithoutTheWorkersWord(t *testing.T) {
	workersOf(t)
	clusterNodes = func(context.Context) ([]v1.Node, error) { return nil, errors.New("forbidden") }
	if _, _, ok := WorkersWith(t.Context(), "localhost/vyos-router:dev", nil); ok {
		t.Error("an answer with no cluster to ask")
	}
	if w := missingImage(types.NodeSpec{Name: "v", Image: "localhost/vyos-router:dev", Driver: "VyOSRouterDriver"}); w != nil {
		t.Errorf("warned with nothing read: %+v", w)
	}
}

func TestAPodThatCannotGetItsSiteImageIsToldWhere(t *testing.T) {
	registerShapingDrivers.Do(drivers_base.RegisterAllDrivers)
	pod := func(image, driver string) *v1.Pod {
		return &v1.Pod{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"kubendt/driver": driver}},
			Spec: v1.PodSpec{Containers: []v1.Container{{Image: image}}}}
	}
	if said := siteImageHint(pod("localhost/vyos-router:dev", "VyOSRouterDriver")); said != `. "localhost/vyos-router:dev" is built on site and has to be on the worker the pod runs on. Build it from deploy/custom_images/vyos and import it on each worker, or push it to a private registry` {
		t.Errorf("a VyOS: %q", said)
	}
	if said := siteImageHint(pod("quay.io/frrouting/frr:10.7.1", "FRRRouterDriver")); said != "" {
		t.Errorf("an image of a registry: %q", said)
	}
	if said := siteImageHint(&v1.Pod{}); said != "" {
		t.Errorf("a pod with no container: %q", said)
	}
}
