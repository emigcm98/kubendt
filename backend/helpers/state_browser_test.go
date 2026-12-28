package helpers

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"kubendt/types"

	appsv1 "k8s.io/api/apps/v1"
	coordinationv1 "k8s.io/api/coordination/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes/fake"
	appsv1client "k8s.io/client-go/kubernetes/typed/apps/v1"
	coordinationclient "k8s.io/client-go/kubernetes/typed/coordination/v1"
	corev1client "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/utils/ptr"
)

func fakeStateCluster(t *testing.T, objs ...runtime.Object) {
	t.Helper()
	fakeStateClusterWith(t, []runtime.Object{topologyCR("lab", "r1-0",
		map[string]interface{}{"uid": int64(1), "local_intf": "eth1", "peer_pod": "h1-0", "peer_intf": "eth1"},
		map[string]interface{}{"uid": int64(2), "local_intf": "eth2", "peer_pod": "h2-0", "peer_intf": "eth1"})}, objs...)
}

func fakeStateClusterWith(t *testing.T, topologies []runtime.Object, objs ...runtime.Object) *fake.Clientset {
	t.Helper()
	cs := fake.NewClientset(objs...)
	prevNS, prevSTS, prevPods, prevCM, prevSec, prevLease, prevTopo, prevLR := stateNamespaces, stateStatefulSets, statePods, stateConfigMaps, stateSecrets, stateLeases, stateTopologies, stateLimitRanges
	stateLimitRanges = func(ns string) corev1client.LimitRangeInterface { return cs.CoreV1().LimitRanges(ns) }
	prevSvc := exposeServices
	exposeServices = func(ns string) corev1client.ServiceInterface { return cs.CoreV1().Services(ns) }
	t.Cleanup(func() { exposeServices = prevSvc })
	stateNamespaces = func() corev1client.NamespaceInterface { return cs.CoreV1().Namespaces() }
	stateStatefulSets = func(ns string) appsv1client.StatefulSetInterface { return cs.AppsV1().StatefulSets(ns) }
	statePods = func(ns string) corev1client.PodInterface { return cs.CoreV1().Pods(ns) }
	stateConfigMaps = func(ns string) corev1client.ConfigMapInterface { return cs.CoreV1().ConfigMaps(ns) }
	stateSecrets = func(ns string) corev1client.SecretInterface { return cs.CoreV1().Secrets(ns) }
	stateLeases = func(ns string) coordinationclient.LeaseInterface { return cs.CoordinationV1().Leases(ns) }
	dyn := fakeTopologies(t, topologies...)
	stateTopologies = func(ns string) dynamic.ResourceInterface { return dyn.Resource(TopologyGVR).Namespace(ns) }
	t.Setenv(SystemNamespaceEnv, "")
	t.Cleanup(func() {
		stateNamespaces, stateStatefulSets, statePods, stateConfigMaps, stateSecrets, stateLeases, stateTopologies, stateLimitRanges = prevNS, prevSTS, prevPods, prevCM, prevSec, prevLease, prevTopo, prevLR
	})
	return cs
}

func labelled(kind string, more map[string]string) map[string]string {
	l := internalLabels(kind)
	for k, v := range more {
		l[k] = v
	}
	return l
}

func stateFixture(t *testing.T) {
	t.Helper()
	history, _ := encodeHistory([]PersistedDriverOperation{
		{ID: 1, DriverType: "frr", ActionType: "set_ip", Action: types.ActionEntry{Type: "set_ip", Iface: "eth1", CIDR: "10.0.0.1/24"}, ExecutedAt: "2026-11-20T07:00:00Z"},
		{ID: 2, DriverType: "frr", ActionType: "add_static_route", Action: types.ActionEntry{Type: "add_static_route", DstCIDR: "10.1.0.0/16", Gateway: "10.0.0.254"}, ExecutedAt: "2026-11-20T07:00:01Z"},
	})
	now := metav1.NewTime(time.Now())
	fakeStateCluster(t,
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "lab", Labels: map[string]string{"kubendt/enabled": "true"}}},
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "kubendt-system", Labels: map[string]string{"kubendt/system": "true"}}},
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "other"}},
		&appsv1.StatefulSet{ObjectMeta: metav1.ObjectMeta{Name: "r1", Namespace: "lab"}, Spec: appsv1.StatefulSetSpec{Replicas: ptr.To(int32(2)),
			Template: corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"kubendt/type": "router", "kubendt/driver": "FRRRouterDriver", "app": "r1"}}}}},
		&corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "r1-0", Namespace: "lab", Labels: map[string]string{"app": "r1", "kubendt/type": "router"}},
			Spec: corev1.PodSpec{NodeName: "worker1"}, Status: corev1.PodStatus{Phase: corev1.PodRunning}},
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "r1-env", Namespace: "lab"}, Data: map[string]string{"A": "1", "B": "2"}},
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "kube-root-ca.crt", Namespace: "lab"}, Data: map[string]string{"ca.crt": "x"}},
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "kubendt-internal-history-r1-0", Namespace: "lab", Labels: historyLabels("r1-0")}, Data: map[string]string{historyDataKey: history}},
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "kubendt-internal-layout", Namespace: "lab", Labels: internalLabels("layout")},
			Data: map[string]string{layoutKey: `{"positions":{"r1":{"x":1,"y":2},"h1":{"x":3,"y":4}},"annotations":[{"id":"a","type":"note"}]}`}},
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "kubendt-file-test-sh", Namespace: "lab",
			Labels: map[string]string{"kubendt/kind": "file", "kubendt/mount-file": "true"}, Annotations: map[string]string{MountFilePathAnnotation: "test.sh"}},
			Data: map[string]string{"test.sh": "echo hi"}},
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: IfaceCountsConfigMapName, Namespace: "lab", Labels: map[string]string{"kubendt/internal": "true"}}, Data: map[string]string{"r1": "2"}},
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "kubendt-secret-file-secret-env", Namespace: "lab",
			Labels: map[string]string{"kubendt/kind": "file", "kubendt/sensitive": "true"}, Annotations: map[string]string{MountFilePathAnnotation: "secret.env"}},
			Data: map[string][]byte{"secret.env": []byte("TOKEN=abc")}},
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "default-token", Namespace: "lab"}, Type: corev1.SecretTypeServiceAccountToken},
		&coordinationv1.Lease{ObjectMeta: metav1.ObjectMeta{Name: LockLeaseName, Namespace: "lab", Labels: internalLabels("lock"), Annotations: map[string]string{lockOperationAnnotation: "deploy"}},
			Spec: coordinationv1.LeaseSpec{HolderIdentity: ptr.To("backend-a"), RenewTime: &metav1.MicroTime{Time: now.Time}, LeaseDurationSeconds: ptr.To(int32(60))}},
		&coordinationv1.Lease{ObjectMeta: metav1.ObjectMeta{Name: EditLeaseName, Namespace: "lab", Labels: internalLabels("edit"), Annotations: map[string]string{editedByAnnotation: "ana"}},
			Spec: coordinationv1.LeaseSpec{HolderIdentity: ptr.To("an-id"), RenewTime: &metav1.MicroTime{Time: now.Add(-time.Hour)}, LeaseDurationSeconds: ptr.To(EditLeaseSeconds)}},
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "kubendt-user-admin", Namespace: "kubendt-system", Labels: labelled("user", map[string]string{"kubendt/user": "admin"})}, Data: map[string][]byte{"password_hash": []byte("$2a$10$hash")}},
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "kubendt-token-1", Namespace: "kubendt-system", Labels: internalLabels("token")}, Data: map[string][]byte{"name": []byte("ci"), "hash": []byte("h")}},
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "kubendt-internal-session-key", Namespace: "kubendt-system", Labels: internalLabels("session-key")}, Data: map[string][]byte{"key": []byte("0123456789abcdef0123456789abcdef")}},
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "kubendt-internal-layout-gone", Namespace: "kubendt-system", Labels: labelled("layout-attic", map[string]string{"kubendt/namespace": "gone"})}, Data: map[string]string{layoutKey: "{}"}},
	)
}

func rowsByName(rows []StateObject) map[string]StateObject {
	out := map[string]StateObject{}
	for _, r := range rows {
		out[r.Kind+"/"+r.Name] = r
	}
	return out
}

func TestStateBrowserTellsEveryObjectForWhatItIs(t *testing.T) {
	stateFixture(t)
	namespaces, err := ListStateNamespaces()
	if err != nil {
		t.Fatal(err)
	}
	if len(namespaces) != 2 || namespaces[0].Name != "lab" || namespaces[0].Role != "lab" || namespaces[1].Name != "kubendt-system" || namespaces[1].Role != "system" {
		t.Fatalf("namespaces: %+v", namespaces)
	}
	lab := namespaces[0].Objects
	order := make([]string, 0, len(lab))
	for _, r := range lab {
		order = append(order, r.Role+":"+r.Name)
	}
	want := []string{"namespace:lab", "node:r1", "pod:r1-0", "topology:r1-0", "env:r1-env", "file:kubendt-file-test-sh", "file:kubendt-secret-file-secret-env",
		"history:kubendt-internal-history-r1-0", "layout:kubendt-internal-layout", "edit:" + EditLeaseName, "lock:" + LockLeaseName, "iface-counts:" + IfaceCountsConfigMapName}
	if strings.Join(order, " ") != strings.Join(want, " ") {
		t.Fatalf("lab rows:\n got %v\nwant %v", order, want)
	}
	rows := rowsByName(lab)
	checks := map[string]string{
		"StatefulSet/r1":                          "router FRRRouterDriver, 2 replicas",
		"Pod/r1-0":                                "Running on worker1",
		"Topology/r1-0":                           "2 links",
		"Lease/" + EditLeaseName:                  "expired, was held by ana",
		"ConfigMap/r1-env":                        "2 variables",
		"ConfigMap/kubendt-file-test-sh":          "test.sh, 7 bytes",
		"Secret/kubendt-secret-file-secret-env":   "secret.env, 9 bytes, sensitive",
		"ConfigMap/kubendt-internal-history-r1-0": "r1-0, 2 operations",
		"ConfigMap/kubendt-internal-layout":       "2 positions, 1 annotation",
		"Lease/" + LockLeaseName:                  "held by backend-a for deploy",
		"ConfigMap/" + IfaceCountsConfigMapName:   "1 node",
	}
	for key, detail := range checks {
		if rows[key].Detail != detail {
			t.Errorf("%s: detail %q, want %q", key, rows[key].Detail, detail)
		}
	}
	if rows["StatefulSet/r1"].Node != "r1" || rows["Pod/r1-0"].Node != "r1" || rows["ConfigMap/kubendt-internal-history-r1-0"].Node != "r1" || rows["ConfigMap/r1-env"].Node != "r1" {
		t.Error("the node of each object is the StatefulSet it belongs to")
	}
	if rows["StatefulSet/r1"].Size == 0 || rows["Namespace/lab"].Role != "namespace" {
		t.Error("size and the namespace row")
	}

	system := rowsByName(namespaces[1].Objects)
	for key, detail := range map[string]string{
		"Secret/kubendt-user-admin":              "admin, password hash",
		"Secret/kubendt-token-1":                 "ci",
		"Secret/kubendt-internal-session-key":    "what the sessions are signed with",
		"ConfigMap/kubendt-internal-layout-gone": "layout of the deleted namespace gone",
	} {
		if system[key].Detail != detail {
			t.Errorf("%s: detail %q, want %q", key, system[key].Detail, detail)
		}
	}
	if len(namespaces[1].Objects) != 5 {
		t.Errorf("system rows: %d, want the namespace and four objects", len(namespaces[1].Objects))
	}
}

func TestStateObjectIsReadableAndRedacted(t *testing.T) {
	stateFixture(t)
	doc, text, err := GetStateObject("lab", "secret", "kubendt-secret-file-secret-env")
	if err != nil {
		t.Fatal(err)
	}
	if doc["kind"] != "Secret" || doc["apiVersion"] != "v1" {
		t.Errorf("type: %v %v", doc["kind"], doc["apiVersion"])
	}
	data := doc["data"].(map[string]any)
	if data["secret.env"] != "<9 bytes>" || strings.Contains(text, "TOKEN") || !strings.Contains(text, "kind: Secret") {
		t.Errorf("the secret's values are replaced by their sizes: %v\n%s", data, text)
	}
	if _, _, err := GetStateObject("lab", "topology", "r1-0"); err != nil {
		t.Errorf("topology: %v", err)
	}
	if doc, _, err := GetStateObject("lab", "statefulset", "r1"); err != nil || doc["kind"] != "StatefulSet" || doc["apiVersion"] != "apps/v1" {
		t.Errorf("statefulset: %v %v", doc, err)
	}
	if _, _, err := GetStateObject("lab", "deployment", "x"); err == nil || !strings.HasPrefix(err.Error(), "unknown kind") {
		t.Errorf("an unknown kind is refused: %v", err)
	}
	if _, _, err := GetStateObject("lab", "pod", "nope"); err == nil {
		t.Error("a missing object is an error")
	}
}

// A lab with what the platform's operations never leave: objects of pods no
// node has, and Leases whose holder died.
func orphanFixture(t *testing.T) *fake.Clientset {
	t.Helper()
	old := &metav1.MicroTime{Time: time.Now().Add(-time.Hour)}
	fresh := &metav1.MicroTime{Time: time.Now()}
	lease := func(name, kind string, renewed *metav1.MicroTime) *coordinationv1.Lease {
		return &coordinationv1.Lease{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "lab", Labels: internalLabels(kind)},
			Spec: coordinationv1.LeaseSpec{HolderIdentity: ptr.To("backend-dead"), RenewTime: renewed, LeaseDurationSeconds: ptr.To(int32(60))}}
	}
	history := func(pod string) *corev1.ConfigMap {
		return &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: historyObjectName(pod), Namespace: "lab", Labels: historyLabels(pod)}, Data: map[string]string{historyDataKey: "[]"}}
	}
	attic := func(namespace string) *corev1.ConfigMap {
		return &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: layoutAtticName(namespace), Namespace: "kubendt-system",
			Labels: labelled("layout-attic", map[string]string{"kubendt/namespace": namespace})}, Data: map[string]string{layoutKey: "{}"}}
	}
	cs := fakeStateClusterWith(t,
		[]runtime.Object{topologyCR("lab", "r1-0"), topologyCR("lab", "r1-1"), topologyCR("lab", "r1-2"), topologyCR("lab", "old-0"), topologyCR("lab", "probe"),
			topologyCR("kne", "dut-0")},
		// Another tool's namespace, with Topologies that are none of ours.
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "kne"}},
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "leaving", Labels: map[string]string{"kubendt/enabled": "true"}, DeletionTimestamp: &metav1.Time{Time: time.Now()}, Finalizers: []string{"kubernetes"}}},
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "lab", Labels: map[string]string{"kubendt/enabled": "true"}}},
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "kubendt-system", Labels: map[string]string{"kubendt/system": "true"}}},
		&appsv1.StatefulSet{ObjectMeta: metav1.ObjectMeta{Name: "r1", Namespace: "lab"}, Spec: appsv1.StatefulSetSpec{Replicas: ptr.To(int32(2))}},
		&corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "r1-0", Namespace: "lab", Labels: map[string]string{"app": "r1"}}},
		// A pod by another hand keeps the Topology it was given.
		&corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "probe", Namespace: "lab"}},
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "r1-env", Namespace: "lab"}},
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "old-env", Namespace: "lab"}},
		history("r1-1"), history("old-0"),
		lease(LockLeaseName, "lock", old),
		lease(podClaimPrefix+"r1-0", "claim", old),
		lease(podClaimPrefix+"r1-1", "claim", fresh),
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "kubendt-user-admin", Namespace: "kubendt-system", Labels: labelled("user", map[string]string{"kubendt/user": "admin"})}},
		attic("gone"), attic("lab"), attic("leaving"),
	)
	prevLeases, prevHolder := leases, lockHolder
	leases = func(ns string) coordinationclient.LeaseInterface { return cs.CoordinationV1().Leases(ns) }
	lockHolder = "backend-a"
	t.Cleanup(func() {
		leases, lockHolder = prevLeases, prevHolder
		stopRenewer("lab", LockLeaseName)
	})
	return cs
}

func orphansOf(t *testing.T, namespace string) map[string]string {
	t.Helper()
	rows, err := ListStateObjects(namespace)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, r := range rows {
		if r.Orphan != "" {
			out[r.Kind+"/"+r.Name] = r.Orphan
		}
	}
	return out
}

func TestStateBrowserMarksWhatIsLeftOver(t *testing.T) {
	cs := orphanFixture(t)
	got := orphansOf(t, "lab")
	want := []string{"Topology/r1-2", "Topology/old-0", "ConfigMap/" + historyObjectName("old-0"), "Lease/" + LockLeaseName, "Lease/" + podClaimPrefix + "r1-0"}
	for _, key := range want {
		if got[key] == "" {
			t.Errorf("%s is left over and not marked", key)
		}
	}
	if len(got) != len(want) {
		t.Errorf("marked %v, want only %v", got, want)
	}
	if !strings.Contains(got["Topology/old-0"], "old-0") {
		t.Errorf("the reason names the pod: %q", got["Topology/old-0"])
	}

	// A namespace on its way out is gone for the layout it has just left.
	system := orphansOf(t, "kubendt-system")
	if len(system) != 3 || !strings.HasPrefix(system["ConfigMap/"+layoutAtticName("gone")], "kept for the deleted namespace gone") ||
		!strings.HasPrefix(system["ConfigMap/"+layoutAtticName("leaving")], "kept for the deleted namespace leaving") ||
		!strings.Contains(system["ConfigMap/"+layoutAtticName("lab")], "exists again") {
		t.Errorf("the attic's layouts: %v", system)
	}
	if got := orphansOf(t, "kne"); len(got) != 0 {
		t.Errorf("marked in a namespace that is not KubeNDT's: %v", got)
	}

	// With an operation in the namespace nothing is judged.
	ctx := context.TODO()
	lock, _ := cs.CoordinationV1().Leases("lab").Get(ctx, LockLeaseName, metav1.GetOptions{})
	lock.Spec.RenewTime = &metav1.MicroTime{Time: time.Now()}
	if _, err := cs.CoordinationV1().Leases("lab").Update(ctx, lock, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if got := orphansOf(t, "lab"); len(got) != 0 {
		t.Errorf("marked during an operation: %v", got)
	}

	// Nor in a namespace on its way out.
	if err := cs.CoordinationV1().Leases("lab").Delete(ctx, LockLeaseName, metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	if got := orphansOf(t, "lab"); len(got) != 4 {
		t.Errorf("without the lock: %v", got)
	}
	ns, _ := cs.CoreV1().Namespaces().Get(ctx, "lab", metav1.GetOptions{})
	ns.DeletionTimestamp = &metav1.Time{Time: time.Now()}
	if _, err := cs.CoreV1().Namespaces().Update(ctx, ns, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if got := orphansOf(t, "lab"); len(got) != 0 {
		t.Errorf("marked in a terminating namespace: %v", got)
	}
}

func TestDeleteStateOrphanJudgesAgain(t *testing.T) {
	cs := orphanFixture(t)
	ctx := context.TODO()
	has := func(kind, name string) bool {
		_, _, err := GetStateObject("lab", kind, name)
		return err == nil
	}

	// What belongs stays, whatever the caller saw.
	for _, o := range [][2]string{{"topology", "r1-0"}, {"topology", "r1-1"}, {"topology", "probe"}, {"configmap", "r1-env"},
		{"configmap", "old-env"}, {"configmap", historyObjectName("r1-1")}, {"lease", podClaimPrefix + "r1-1"}, {"statefulset", "r1"}, {"pod", "r1-0"}} {
		if _, err := DeleteStateOrphan("lab", o[0], o[1]); !errors.Is(err, ErrNotOrphan) || !has(o[0], o[1]) {
			t.Errorf("%s %s: %v, want it refused and still there", o[0], o[1], err)
		}
	}
	if _, err := DeleteStateOrphan("lab", "topology", "nope-0"); !apierrors.IsNotFound(err) {
		t.Errorf("a missing object: %v", err)
	}

	for _, o := range [][2]string{{"topology", "r1-2"}, {"Topology", "old-0"}, {"configmap", historyObjectName("old-0")}, {"lease", podClaimPrefix + "r1-0"}} {
		row, err := DeleteStateOrphan("lab", o[0], o[1])
		if err != nil || row.Orphan == "" || has(o[0], o[1]) {
			t.Errorf("%s %s: %v, want it gone with its reason (%q)", o[0], o[1], err, row.Orphan)
		}
	}
	// The lock taken for each delete is released, the dead backend's with it.
	if _, err := cs.CoordinationV1().Leases("lab").Get(ctx, LockLeaseName, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Errorf("the lock after the deletes: %v", err)
	}

	// An operation in the namespace: nothing is deleted, not even its lock.
	held := &coordinationv1.Lease{ObjectMeta: metav1.ObjectMeta{Name: LockLeaseName, Namespace: "lab", Labels: internalLabels("lock")},
		Spec: coordinationv1.LeaseSpec{HolderIdentity: ptr.To("backend-b"), RenewTime: &metav1.MicroTime{Time: time.Now()}, LeaseDurationSeconds: ptr.To(int32(60))}}
	if _, err := cs.CoordinationV1().Leases("lab").Create(ctx, held, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	for _, o := range [][2]string{{"topology", "r1-0"}, {"lease", LockLeaseName}} {
		if _, err := DeleteStateOrphan("lab", o[0], o[1]); !errors.Is(err, ErrNamespaceLocked) || !has(o[0], o[1]) {
			t.Errorf("%s %s during an operation: %v", o[0], o[1], err)
		}
	}

	// The lock a dead backend left goes on its own.
	held, _ = cs.CoordinationV1().Leases("lab").Get(ctx, LockLeaseName, metav1.GetOptions{})
	held.Spec.RenewTime = &metav1.MicroTime{Time: time.Now().Add(-time.Hour)}
	if _, err := cs.CoordinationV1().Leases("lab").Update(ctx, held, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := DeleteStateOrphan("lab", "lease", LockLeaseName); err != nil || has("lease", LockLeaseName) {
		t.Errorf("the expired lock: %v", err)
	}

	// Another tool's namespace is not written to, its lock included.
	if _, err := DeleteStateOrphan("kne", "topology", "dut-0"); !errors.Is(err, ErrNotManaged) {
		t.Errorf("a Topology of another tool: %v", err)
	}
	if l, _ := cs.CoordinationV1().Leases("kne").List(ctx, metav1.ListOptions{}); len(l.Items) != 0 {
		t.Errorf("a Lease left in a namespace that is not ours: %v", l.Items)
	}

	// The system namespace has no lock to take.
	if _, err := DeleteStateOrphan("kubendt-system", "secret", "kubendt-user-admin"); !errors.Is(err, ErrNotOrphan) {
		t.Errorf("a user's Secret: %v", err)
	}
	if _, err := DeleteStateOrphan("kubendt-system", "configmap", layoutAtticName("gone")); err != nil {
		t.Errorf("the layout kept for a deleted namespace: %v", err)
	}
	if _, err := cs.CoreV1().ConfigMaps("kubendt-system").Get(ctx, layoutAtticName("gone"), metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Errorf("the attic after the delete: %v", err)
	}
	if _, err := cs.CoordinationV1().Leases("kubendt-system").Get(ctx, LockLeaseName, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Errorf("a lock in the system namespace: %v", err)
	}
}

func TestStateBrowserListsExposedPorts(t *testing.T) {
	cs := orphanFixture(t)
	ctx := context.TODO()
	port := func(name, pod string, nodePort int32) {
		svc := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "lab"},
			Spec: corev1.ServiceSpec{Type: corev1.ServiceTypeNodePort, Ports: []corev1.ServicePort{{Port: 80, Protocol: corev1.ProtocolTCP, NodePort: nodePort}}}}
		if pod != "" {
			svc.Labels = map[string]string{exposedPodLabel: pod}
		}
		if _, err := cs.CoreV1().Services("lab").Create(ctx, svc, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	port("expose-r1-0-80-tcp", "r1-0", 31080)
	port("expose-r1-2-80-tcp", "r1-2", 31082)
	// A Service by another hand is none of the browser's.
	port("someone-else", "", 31099)

	rows, err := ListStateObjects("lab")
	if err != nil {
		t.Fatal(err)
	}
	byName := rowsByName(rows)
	live, left := byName["Service/expose-r1-0-80-tcp"], byName["Service/expose-r1-2-80-tcp"]
	if live.Role != "exposed-port" || live.Node != "r1" || live.Detail != "80/tcp of r1-0 on the workers' 31080" || live.Orphan != "" {
		t.Errorf("the open port's row: %+v", live)
	}
	if !strings.Contains(left.Orphan, "r1-2") {
		t.Errorf("the port of a pod that went is not marked: %+v", left)
	}
	if _, ok := byName["Service/someone-else"]; ok {
		t.Error("a Service that is not an exposed port is listed")
	}

	doc, _, err := GetStateObject("lab", "service", "expose-r1-0-80-tcp")
	if err != nil || doc["kind"] != "Service" {
		t.Errorf("reading the Service: %v, %v", doc["kind"], err)
	}
	if _, err := DeleteStateOrphan("lab", "service", "expose-r1-0-80-tcp"); !errors.Is(err, ErrNotOrphan) {
		t.Errorf("an open port deleted as left over: %v", err)
	}
	if _, err := DeleteStateOrphan("lab", "service", "expose-r1-2-80-tcp"); err != nil {
		t.Errorf("the left-over port: %v", err)
	}
	if _, err := cs.CoreV1().Services("lab").Get(ctx, "expose-r1-2-80-tcp", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Errorf("the left-over port is still there: %v", err)
	}
}
