package helpers

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"kubendt/types"

	appsv1 "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
	corev1client "k8s.io/client-go/kubernetes/typed/core/v1"
)

func nodeUpdates(t *testing.T, raw string) []NodeUpdate {
	t.Helper()
	var out []NodeUpdate
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// updateLab is a namespace with a router r1, its env in its ConfigMap, and a
// host h of two replicas, each with its pods on the last template.
func updateLab(t *testing.T) *fake.Clientset {
	t.Helper()
	cs := fake.NewClientset(&v1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "r1-env", Namespace: "lab"}, Data: map[string]string{"A": "1", "B": "2"}})
	readLab(t, cs, nil)
	prev := statePods
	statePods = func(ns string) corev1client.PodInterface { return cs.CoreV1().Pods(ns) }
	t.Cleanup(func() { statePods = prev })
	for _, n := range []types.NodeSpec{
		{Name: "r1", Image: "frr:1", Type: "router", Driver: "FRRRouterDriver", Replicas: 1, Icon: "firewall"},
		{Name: "h", Image: "alpine:1", Type: "host", Driver: "HostDriver", Replicas: 2, Commands: []string{"sleep", "9"}, Expose: []types.ExposeSpec{{Port: 80, Protocol: "tcp"}}},
	} {
		sts := networkStatefulSet("lab", n.Name+"-env", n, nil, nil)
		sts.Status.UpdateRevision = "last"
		if err := cs.Tracker().Add(sts); err != nil {
			t.Fatal(err)
		}
		for _, pod := range PodNamesForNodes([]types.NodeSpec{n}) {
			if err := cs.Tracker().Add(&v1.Pod{ObjectMeta: metav1.ObjectMeta{Name: pod, Namespace: "lab",
				Labels: map[string]string{"app": n.Name, appsv1.ControllerRevisionHashLabelKey: "last"}}}); err != nil {
				t.Fatal(err)
			}
		}
	}
	return cs
}

func TestNodeUpdateChangesOnlyWhatItGives(t *testing.T) {
	node := types.NodeSpec{Name: "r1", Image: "frr:1", Env: map[string]string{"A": "1", "B": "2"}, Commands: []string{"run", "it"}, Replicas: 3, Qemu: true}
	u := nodeUpdates(t, `[{"name":"r1","image":"frr:2","env":{"C":"3"},"commands":[]}]`)[0]
	got := overlay(node, u.NodeSpec, u.given)
	want := types.NodeSpec{Name: "r1", Image: "frr:2", Env: map[string]string{"C": "3"}, Commands: []string{}, Replicas: 3, Qemu: true}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
	if node.Env["C"] != "" || len(node.Commands) != 2 {
		t.Errorf("the node itself was changed: %+v", node)
	}
	if raw, err := json.Marshal(u); err != nil || string(raw) != `{"name":"r1","image":"frr:2","commands":[],"env":{"C":"3"}}` {
		t.Errorf("written back: %s, %v", raw, err)
	}
	if err := json.Unmarshal([]byte(`{"name":"r1","imagee":"x"}`), &u); err == nil || !strings.Contains(err.Error(), "imagee") {
		t.Errorf("an unknown field: %v", err)
	}
}

func TestPlanNodeUpdates(t *testing.T) {
	updateLab(t)
	for raw, want := range map[string]string{
		`[{"image":"x"}]`:                                    "missing 'name'",
		`[{"name":"r9","image":"x"}]`:                        "does not exist",
		`[{"name":"h","image":"x"},{"name":"h"}]`:            "duplicate",
		`[{"name":"gone","image":"x"}]`:                      "does not exist",
		`[{"name":"r1","image":""}]`:                         "image is required",
		`[{"name":"h","replicas":3}]`:                        "'scale' changes how many",
		`[{"name":"r1","driver":"NoSuchDriver"}]`:            "not registered",
		`[{"name":"r1","type":"host"}]`:                      "is for type",
		`[{"name":"r1","env":{"1BAD":"x"}}]`:                 "invalid environment variable name",
		`[{"name":"r1","expose":[{"port":0}]}]`:              "not between",
		`[{"name":"r1","terminationGracePeriodSeconds":-1}]`: "must be >= 1",
	} {
		if _, _, err := PlanNodeUpdates("lab", nodeUpdates(t, raw), nil, nil); err == nil || !strings.HasPrefix(err.Error(), "VALIDATION:") || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want a refusal saying %q", raw, err, want)
		}
	}
	if _, _, err := PlanNodeUpdates("lab", nodeUpdates(t, `[{"name":"h","image":"x"}]`), nil, map[string]struct{}{"h": {}}); err == nil || !strings.Contains(err.Error(), "delete.nodes") {
		t.Errorf("a node the request deletes: %v", err)
	}

	for raw, want := range map[string]struct{ changes, recreate, newDriver bool }{
		`[{"name":"r1"}]`: {},
		`[{"name":"r1","image":"frr:1","env":{"A":"1","B":"2"},"mounts":[]}]`:                  {},
		`[{"name":"h","terminationGracePeriodSeconds":0,"expose":[{"port":80}],"replicas":2}]`: {},
		// What the node gets anyway is no change.
		`[{"name":"r1","privileged":true,"shellMode":"sh"}]`: {},
		`[{"name":"r1","icon":""}]`:                          {changes: true},
		`[{"name":"h","expose":[]}]`:                         {changes: true},
		`[{"name":"r1","image":"frr:2"}]`:                    {changes: true, recreate: true},
		`[{"name":"r1","env":{"A":"1"}}]`:                    {changes: true, recreate: true},
		`[{"name":"h","commands":[]}]`:                       {changes: true, recreate: true},
		`[{"name":"h","driver":"LinuxRouterDriver"}]`:        {changes: true, recreate: true, newDriver: true},
	} {
		changes, _, err := PlanNodeUpdates("lab", nodeUpdates(t, raw), nil, nil)
		if err != nil {
			t.Errorf("%s: %v", raw, err)
			continue
		}
		if (len(changes) == 1) != want.changes {
			t.Errorf("%s: %d change(s)", raw, len(changes))
			continue
		}
		if want.changes && (changes[0].Recreate != want.recreate || changes[0].NewDriver() != want.newDriver) {
			t.Errorf("%s: recreate %v, new driver %v", raw, changes[0].Recreate, changes[0].NewDriver())
		}
	}

	// A driver brings its type, and the replicas a scale asks for may be said.
	changes, _, err := PlanNodeUpdates("lab", nodeUpdates(t, `[{"name":"h","driver":"LinuxRouterDriver","replicas":3}]`), []types.ScaleSpec{{Name: "h", Replicas: 3}}, nil)
	if err != nil || changes[0].After.Type != "router" || changes[0].After.Replicas != 2 {
		t.Errorf("got %+v, %v", changes, err)
	}
}

// An update that died before it recreated the pods is finished when it is
// sent again, though the StatefulSet is already as asked.
func TestPlanNodeUpdatesFinishesAnother(t *testing.T) {
	cs := updateLab(t)
	pod, err := cs.CoreV1().Pods("lab").Get(context.TODO(), "h-1", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	pod.Labels[appsv1.ControllerRevisionHashLabelKey] = "older"
	if _, err := cs.CoreV1().Pods("lab").Update(context.TODO(), pod, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	changes, _, err := PlanNodeUpdates("lab", nodeUpdates(t, `[{"name":"h","image":"alpine:1"},{"name":"r1","image":"frr:1"}]`), nil, nil)
	if err != nil || len(changes) != 1 || changes[0].After.Name != "h" || !changes[0].Recreate {
		t.Errorf("got %+v, %v", changes, err)
	}
}

// What is written is the node as asked, and undoing it leaves the StatefulSet
// and the environment as they were.
func TestWriteAndUndoNodeUpdates(t *testing.T) {
	cs := updateLab(t)
	get := func(name string) *appsv1.StatefulSet {
		sts, err := cs.AppsV1().StatefulSets("lab").Get(context.TODO(), name, metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return sts
	}
	env := func() map[string]string {
		cm, err := cs.CoreV1().ConfigMaps("lab").Get(context.TODO(), "r1-env", metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return cm.Data
	}
	before := get("r1")
	changes, _, err := PlanNodeUpdates("lab", nodeUpdates(t, `[{"name":"r1","driver":"HostDriver","image":"alpine:2","env":{"C":"3"},"icon":"","commands":["sleep","1"]},{"name":"h","icon":"server"}]`), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := WriteNodeUpdates("lab", changes, nil); err != nil {
		t.Fatal(err)
	}
	r1 := get("r1")
	if got := nodeOfStatefulSet(r1); got.Image != "alpine:2" || got.Driver != "HostDriver" || got.Type != "host" || got.Icon != "" || !reflect.DeepEqual(got.Commands, []string{"sleep", "1"}) {
		t.Errorf("written: %+v", got)
	}
	if r1.Spec.UpdateStrategy.Type != appsv1.OnDeleteStatefulSetStrategyType || !reflect.DeepEqual(env(), map[string]string{"C": "3"}) {
		t.Errorf("strategy %q, env %v", r1.Spec.UpdateStrategy.Type, env())
	}
	if h := get("h"); h.Annotations[NodeIconAnnotation] != "server" || nodeOfStatefulSet(h).Image != "alpine:1" {
		t.Errorf("an icon alone: %+v", nodeOfStatefulSet(h))
	}

	if err := UndoNodeUpdates("lab", changes); err != nil {
		t.Fatal(err)
	}
	if after := get("r1"); !reflect.DeepEqual(after.Spec.Template, before.Spec.Template) || !reflect.DeepEqual(after.Annotations, before.Annotations) {
		t.Errorf("undone: %+v", nodeOfStatefulSet(after))
	}
	if !reflect.DeepEqual(env(), map[string]string{"A": "1", "B": "2"}) || get("h").Annotations[NodeIconAnnotation] != "" {
		t.Errorf("undone: env %v, icon %q", env(), get("h").Annotations[NodeIconAnnotation])
	}
}

// A guest is waited for as long as its driver says, also while the pod of the
// driver the node had before is still the one there.
func TestReadyTimeoutIsTheNodesDriver(t *testing.T) {
	cs := updateLab(t)
	if got := readyTimeoutFor("lab", []string{"h-0"}); got != podReadyTimeout {
		t.Errorf("a host gets %s", got)
	}
	vm := networkStatefulSet("lab", "vm-env", types.NodeSpec{Name: "vm", Image: "v", Type: "switch", Driver: "EXOSSwitchDriver", Replicas: 1}, nil, nil)
	if err := cs.Tracker().Add(vm); err != nil {
		t.Fatal(err)
	}
	if got := readyTimeoutFor("lab", []string{"h-0", "vm-0"}); got <= podReadyTimeout || got > time.Hour {
		t.Errorf("a guest gets %s", got)
	}
}
