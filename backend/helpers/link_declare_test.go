package helpers

import (
	"context"
	"reflect"
	"testing"

	"kubendt/kubeclient"
	"kubendt/types"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	dynamicfake "k8s.io/client-go/dynamic/fake"
)

// a-0 is linked to b-0, to the VM v-0 and to the outside; the attributes
// sit on a-0's side.
func fakeDeclareLab(t *testing.T) *dynamicfake.FakeDynamicClient {
	t.Helper()
	fakeHistoryStore(t)
	a := topologyCR("lab", "a-0",
		map[string]interface{}{"uid": int64(1), "local_intf": "eth1", "peer_pod": "b-0", "peer_intf": "eth1"},
		map[string]interface{}{"uid": int64(2), "local_intf": "eth2", "peer_pod": "localhost", "peer_intf": "ens18"},
		map[string]interface{}{"uid": int64(3), "local_intf": "eth3", "peer_pod": "v-0", "peer_intf": "eth1"})
	a.SetAnnotations(map[string]string{LinkAttrsAnnotation: `{"eth1":{"peer":"b-0","peer_intf":"eth1","addrs":["fd00::1/64"],"peer_addrs":["fd00::2/64"]},` +
		`"eth3":{"peer":"v-0","peer_intf":"eth1","mtu":9000,"peer_addrs":["10.9.9.2/24"]}}`})
	b := topologyCR("lab", "b-0", map[string]interface{}{"uid": int64(1), "local_intf": "eth1", "peer_pod": "a-0", "peer_intf": "eth1"})
	v := topologyCR("lab", "v-0", map[string]interface{}{"uid": int64(3), "local_intf": "eth1", "peer_pod": "a-0", "peer_intf": "eth3"})
	dyn := fakeTopologies(t, a, b, v).(*dynamicfake.FakeDynamicClient)
	prev := kubeclient.DynamicClient
	kubeclient.DynamicClient = dyn
	t.Cleanup(func() { kubeclient.DynamicClient = prev })
	t.Setenv(LinkMTUEnv, "")
	return dyn
}

// declared reads back what a Topology declares, by interface.
func declared(t *testing.T, pod string) map[string]endDeclaration {
	t.Helper()
	obj, err := kubeclient.DynamicClient.Resource(TopologyGVR).Namespace("lab").Get(context.TODO(), pod, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]endDeclaration{}
	links, _, _ := unstructured.NestedSlice(obj.Object, "spec", "links")
	for _, raw := range links {
		l := raw.(map[string]interface{})
		mtu, _ := linkUID(l["mtu"])
		out[l["local_intf"].(string)] = endDeclaration{MTU: int(mtu), Addresses: stringsOf(l["addresses"])}
	}
	return out
}

func TestDeclareLinks(t *testing.T) {
	dyn := fakeDeclareLab(t)
	guests := map[string]bool{"v-0": true}

	written, err := DeclareLinks("lab", nil, guests)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(written, []string{"a-0", "b-0", "v-0"}) {
		t.Errorf("written %v", written)
	}
	want := map[string]map[string]endDeclaration{
		"a-0": {"eth1": {MTU: 1450, Addresses: []string{"fd00::1/64"}}, "eth2": {}, "eth3": {MTU: 9000}},
		"b-0": {"eth1": {MTU: 1450, Addresses: []string{"fd00::2/64"}}},
		// The guest owns its addresses.
		"v-0": {"eth1": {MTU: 9000}},
	}
	for pod, w := range want {
		if got := declared(t, pod); !reflect.DeepEqual(got, w) {
			t.Errorf("%s declares %+v, want %+v", pod, got, w)
		}
	}

	// Nothing to write a second time, and nothing is.
	before := len(dyn.Actions())
	if written, _ = DeclareLinks("lab", nil, guests); len(written) != 0 {
		t.Errorf("written again: %v", written)
	}
	for _, a := range dyn.Actions()[before:] {
		if a.GetVerb() == "update" {
			t.Errorf("an update with nothing to change: %v", a)
		}
	}

	// An address the history took off is no longer declared.
	h, err := OpenPodHistory("lab", "a-0")
	if err != nil {
		t.Fatal(err)
	}
	h.Save("linux", types.ActionEntry{Type: "remove_ip", Iface: "eth1", CIDR: "fd00::1/64"})
	if err := h.Commit(); err != nil {
		t.Fatal(err)
	}
	if written, _ = DeclareLinks("lab", nil, guests); !reflect.DeepEqual(written, []string{"a-0"}) {
		t.Errorf("after the remove_ip, written %v", written)
	}
	if got := declared(t, "a-0")["eth1"]; got.Addresses != nil || got.MTU != 1450 {
		t.Errorf("a-0:eth1 declares %+v after the remove_ip", got)
	}

	// With only set, the other Topologies are left as they are.
	t.Setenv(LinkMTUEnv, "1400")
	if written, _ = DeclareLinks("lab", map[string]bool{"b-0": true}, guests); !reflect.DeepEqual(written, []string{"b-0"}) {
		t.Errorf("with only b-0, written %v", written)
	}
	if declared(t, "a-0")["eth1"].MTU != 1450 || declared(t, "b-0")["eth1"].MTU != 1400 {
		t.Errorf("only b-0 should follow the new value: a-0 %+v, b-0 %+v", declared(t, "a-0"), declared(t, "b-0"))
	}
}

func TestGuestPods(t *testing.T) {
	got := GuestPods([]types.NodeSpec{{Name: "r", Replicas: 2, Qemu: true}, {Name: "h", Replicas: 3}, {Name: "g", Replicas: 1, GuestDataplane: true}})
	if !reflect.DeepEqual(got, map[string]bool{"r-0": true, "r-1": true, "g-0": true}) {
		t.Errorf("got %v", got)
	}
}
