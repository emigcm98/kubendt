package helpers

import (
	"context"
	"reflect"
	"testing"

	"kubendt/types"

	v1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	corev1client "k8s.io/client-go/kubernetes/typed/core/v1"
)

// fakeIfaceCounts points the counts at a fake clientset and returns a reader
// of what the namespace holds, nil when the object is not there.
func fakeIfaceCounts(t *testing.T, objs ...runtime.Object) func() map[string]string {
	t.Helper()
	cs := fake.NewClientset(objs...)
	prev := ifaceCountsConfigMaps
	ifaceCountsConfigMaps = func(ns string) corev1client.ConfigMapInterface { return cs.CoreV1().ConfigMaps(ns) }
	t.Cleanup(func() { ifaceCountsConfigMaps = prev })
	return func() map[string]string {
		t.Helper()
		cm, err := cs.CoreV1().ConfigMaps("lab").Get(context.TODO(), IfaceCountsConfigMapName, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return nil
		}
		if err != nil {
			t.Fatal(err)
		}
		if cm.Data == nil {
			return map[string]string{}
		}
		return cm.Data
	}
}

func ifaceCountsObject(data map[string]string) *v1.ConfigMap {
	return &v1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: IfaceCountsConfigMapName, Namespace: "lab"}, Data: data}
}

func TestIfaceCountsOnlyWithAVM(t *testing.T) {
	host := types.NodeSpec{Name: "h", Replicas: 1}
	vm := types.NodeSpec{Name: "vm", Replicas: 1, Qemu: true}
	link := declares("vm-0", "eth1", "h-0", "eth1")

	for name, tc := range map[string]struct {
		before     map[string]string // nil for no object
		nodes      []types.NodeSpec
		topologies []runtime.Object
		want       map[string]string
	}{
		"a lab with no VM gets none": {
			nodes:      []types.NodeSpec{host},
			topologies: []runtime.Object{topologyWith("h-0")},
		},
		"the empty one an older backend left goes": {
			before:     map[string]string{},
			nodes:      []types.NodeSpec{host},
			topologies: []runtime.Object{topologyWith("h-0")},
		},
		"a VM gets its row, the other pods none": {
			nodes:      []types.NodeSpec{host, vm},
			topologies: []runtime.Object{topologyWith("h-0", link), topologyWith("vm-0", link)},
			want:       map[string]string{"vm-0": "1"},
		},
		"a container with its own dataplane waits for its interfaces too": {
			nodes:      []types.NodeSpec{host, {Name: "vm", Replicas: 1, GuestDataplane: true}},
			topologies: []runtime.Object{topologyWith("h-0", link), topologyWith("vm-0", link)},
			want:       map[string]string{"vm-0": "1"},
		},
		"a VM with no links keeps a 0": {
			before:     map[string]string{"vm-0": "1"},
			nodes:      []types.NodeSpec{host, vm},
			topologies: []runtime.Object{topologyWith("h-0"), topologyWith("vm-0")},
			want:       map[string]string{"vm-0": "0"},
		},
		"it goes with the last VM": {
			before:     map[string]string{"vm-0": "1"},
			nodes:      []types.NodeSpec{host},
			topologies: []runtime.Object{topologyWith("h-0")},
		},
		"and with a VM whose pods are gone": {
			before:     map[string]string{"vm-0": "1"},
			nodes:      []types.NodeSpec{host, vm},
			topologies: []runtime.Object{topologyWith("h-0")},
		},
	} {
		t.Run(name, func(t *testing.T) {
			var objs []runtime.Object
			if tc.before != nil {
				objs = append(objs, ifaceCountsObject(tc.before))
			}
			read := fakeIfaceCounts(t, objs...)
			withTopologies(t, tc.topologies...)

			if err := UpdateIfaceCountsConfigMap("lab", tc.nodes); err != nil {
				t.Fatal(err)
			}
			if got := read(); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}
