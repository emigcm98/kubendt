package helpers

import (
	"reflect"
	"testing"

	drivers_base "kubendt/drivers"
	drivers_registry "kubendt/drivers/registry"
	"kubendt/types"

	appsv1 "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes/fake"
	appsv1client "k8s.io/client-go/kubernetes/typed/apps/v1"
	corev1client "k8s.io/client-go/kubernetes/typed/core/v1"
)

// readLab points the readers at a namespace with these objects.
func readLab(t *testing.T, cs *fake.Clientset, dyn dynamic.Interface) {
	t.Helper()
	registerShapingDrivers.Do(drivers_base.RegisterAllDrivers)
	prevSTS, prevCM, prevSec, prevNS, prevTopo := nodeStatefulSets, stateConfigMaps, stateSecrets, placementNamespaces, stateTopologies
	nodeStatefulSets = func(ns string) appsv1client.StatefulSetInterface { return cs.AppsV1().StatefulSets(ns) }
	stateConfigMaps = func(ns string) corev1client.ConfigMapInterface { return cs.CoreV1().ConfigMaps(ns) }
	stateSecrets = func(ns string) corev1client.SecretInterface { return cs.CoreV1().Secrets(ns) }
	placementNamespaces = func() corev1client.NamespaceInterface { return cs.CoreV1().Namespaces() }
	if dyn != nil {
		stateTopologies = func(ns string) dynamic.ResourceInterface { return dyn.Resource(TopologyGVR).Namespace(ns) }
	}
	t.Cleanup(func() {
		nodeStatefulSets, stateConfigMaps, stateSecrets, placementNamespaces, stateTopologies = prevSTS, prevCM, prevSec, prevNS, prevTopo
	})
}

// A node read back is the node sent, for every driver: what the driver fills
// in is not told as the topology's.
func TestNodeReadsBackAsDeclared(t *testing.T) {
	readLab(t, fake.NewClientset(), nil)
	nodes := map[string]types.NodeSpec{}
	for _, name := range drivers_registry.ValidDrivers() {
		typ, _ := drivers_registry.TypeOf(name)
		nodes[name+" alone"] = types.NodeSpec{Driver: name, Type: typ}
		nodes[name+" with all of it"] = types.NodeSpec{Driver: name, Type: typ, Privileged: true, Replicas: 3, TerminationGracePeriodSeconds: 9,
			Commands: []string{"sh", "-c", "run"}, Readiness: []string{"true"}, Devices: []types.DeviceSpec{{Path: "/dev/ptp0"}},
			Icon: "firewall", NodeName: "w1", NodeSelector: map[string]string{"a": "b"}, Expose: []types.ExposeSpec{{Port: 80, Protocol: "tcp"}}}
	}
	nodes["a serial terminal"] = types.NodeSpec{Driver: "FRRRouterDriver", Type: "router", ShellMode: "serial"}
	nodes["sh, said"] = types.NodeSpec{Driver: "HostDriver", Type: "host", ShellMode: "sh"}
	nodes["no driver"] = types.NodeSpec{Type: "host"}

	for name, want := range nodes {
		want.Name, want.Image, want.Replicas = "n", "img:1", max(want.Replicas, 1)
		resolved := []types.NodeSpec{want}
		if _, err := ResolveDriversForNodes(resolved); err != nil {
			t.Fatal(name, err)
		}
		want.Driver, want.Qemu, want.GuestDataplane = resolved[0].Driver, resolved[0].Qemu, resolved[0].GuestDataplane
		sts := networkStatefulSet("lab", "n-env", resolved[0], nil, nil)
		if got := nodeOfStatefulSet(sts); !reflect.DeepEqual(got, want) {
			t.Errorf("%s\n got %+v\nwant %+v", name, got, want)
		}

		// One from before the annotation is told apart by what the driver gives.
		delete(sts.Annotations, DeclaredAnnotation)
		if got := nodeOfStatefulSet(sts); !reflect.DeepEqual(got.Commands, want.Commands) || !reflect.DeepEqual(got.Readiness, want.Readiness) || !reflect.DeepEqual(got.Devices, want.Devices) {
			t.Errorf("%s, with no annotation: %+v", name, got)
		}
	}
}

// A lab outlives a version of its driver: the start command and the probe it
// was made with are still the driver's, not its own.
func TestNodeOfAnOlderDriverReadsBackPlain(t *testing.T) {
	readLab(t, fake.NewClientset(), nil)
	sts := networkStatefulSet("lab", "r-env", types.NodeSpec{Name: "r", Image: "frr", Type: "router", Driver: "FRRRouterDriver", Replicas: 1}, nil, nil)
	c := &sts.Spec.Template.Spec.Containers[0]
	c.Command, c.ReadinessProbe.Exec.Command = []string{"sh", "-c", "an older start"}, []string{"an older probe"}
	if got := nodeOfStatefulSet(sts); got.Commands != nil || got.Readiness != nil || got.Privileged || got.ShellMode != "" {
		t.Errorf("got %+v", got)
	}
}

func TestReadTopology(t *testing.T) {
	r1 := topologyCR("lab", "r1-0",
		crLink(11, "eth1", "h-0", "eth1"), crLink(12, "eth2", "h-1", "eth1"),
		crLink(13, "eth3", "localhost", "ens18"), crLink(14, "eth4", "localhost", "ens19"), crLink(15, "eth5", "localhost", "ens20"))
	r1.SetAnnotations(map[string]string{linkNamesAnnotation: `{"11":"LAN"}`, uplinkLabelsAnnotation: `{"13":"Campus","14":"Lab"}`})
	old := topologyCR("lab", "z-0", crLink(21, "eth1", "localhost", "ens21"))
	old.SetAnnotations(map[string]string{podUplinkLabelAnnotation: "Old"})
	dyn := fakeTopologies(t, r1, old,
		topologyCR("lab", "h-0", crLink(11, "eth1", "r1-0", "eth1")), topologyCR("lab", "h-1", crLink(12, "eth1", "r1-0", "eth2")))

	ns := &v1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "lab", Annotations: map[string]string{PlacementAnnotation: "spread"}}}
	env := &v1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "h-env", Namespace: "lab"}, Data: map[string]string{"ROLE": "client"}}
	file := &v1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: SanitizeMountConfigMapName("conf/a.txt"), Namespace: "lab", Annotations: map[string]string{MountFilePathAnnotation: "conf/a.txt"}}}
	cs := fake.NewClientset(ns, env, file)
	readLab(t, cs, dyn)
	mounts := []types.MountSpec{{File: "conf/a.txt", MountTo: "/etc/a.txt"}}
	for _, sts := range []*appsv1.StatefulSet{
		networkStatefulSet("lab", "h-env", types.NodeSpec{Name: "h", Image: "alpine", Type: "host", Driver: "HostDriver", Replicas: 2}, mounts, nil),
		networkStatefulSet("lab", "r1-env", types.NodeSpec{Name: "r1", Image: "frr", Type: "router", Driver: "FRRRouterDriver", Replicas: 1}, nil, nil),
	} {
		if err := cs.Tracker().Add(sts); err != nil {
			t.Fatal(err)
		}
	}

	got, err := ReadTopology("lab")
	if err != nil {
		t.Fatal(err)
	}
	if got.Placement != "spread" || len(got.Nodes) != 2 {
		t.Fatalf("got %+v", got)
	}
	h := got.Nodes[0]
	if h.Env["ROLE"] != "client" || len(h.Mounts) != 1 || h.Mounts[0].File != "conf/a.txt" || h.Mounts[0].MountTo != "/etc/a.txt" || h.Mounts[0].Sensitive {
		t.Errorf("the host: %+v", h)
	}
	type row struct{ node, intf, peer, peerIntf, name, label string }
	rows := map[int]row{}
	for _, l := range got.Links {
		rows[*l.UID] = row{l.Node, l.LocalIntf, l.PeerNode, l.PeerIntf, l.Name, l.PeerLabel}
	}
	want := map[int]row{
		// h has two replicas, so its pods are named, and r1 one.
		11: {"h-0", "eth1", "r1", "eth1", "LAN", ""}, 12: {"h-1", "eth1", "r1", "eth2", "", ""},
		13: {"r1", "eth3", "external", "ens18", "", "Campus"}, 14: {"r1", "eth4", "external", "ens19", "", "Lab"}, 15: {"r1", "eth5", "external", "ens20", "", ""},
		21: {"z-0", "eth1", "external", "ens21", "", "Old"},
	}
	if !reflect.DeepEqual(rows, want) {
		t.Errorf("links\n got %+v\nwant %+v", rows, want)
	}
}
