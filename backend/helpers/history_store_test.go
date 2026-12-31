package helpers

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"kubendt/kubeclient"
	"kubendt/types"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"
	corev1client "k8s.io/client-go/kubernetes/typed/core/v1"
	k8stesting "k8s.io/client-go/testing"
)

func fakeHistoryStore(t *testing.T, objs ...runtime.Object) *fake.Clientset {
	t.Helper()
	cs := fake.NewClientset(objs...)
	prev := historyConfigMaps
	historyConfigMaps = func(ns string) corev1client.ConfigMapInterface { return cs.CoreV1().ConfigMaps(ns) }
	prevDB := DB
	DB = nil
	kubeclient.SetClusterIDForTest("c1")
	migratedHistory.Range(func(k, _ any) bool { migratedHistory.Delete(k); return true })
	t.Cleanup(func() {
		historyConfigMaps = prev
		DB = prevDB
		kubeclient.SetClusterIDForTest("")
	})
	return cs
}

func setIP(cidr string) types.ActionEntry {
	return types.ActionEntry{Type: "set_ip", Iface: "eth1", CIDR: cidr}
}

func TestHistorySaveWritesOneObjectPerPod(t *testing.T) {
	cs := fakeHistoryStore(t)
	h, err := OpenPodHistory("lab", "r1-0")
	if err != nil {
		t.Fatal(err)
	}
	h.Save("frr", setIP("10.0.0.1/24"))
	h.Save("frr", types.ActionEntry{Type: "add_static_route", DstCIDR: "10.1.0.0/16", Gateway: "10.0.0.254"})
	if len(h.Operations()) != 2 {
		t.Fatalf("the batch should see its own saves, got %d", len(h.Operations()))
	}
	if len(cs.Actions()) != 1 {
		t.Fatalf("nothing is written before the commit, got %d actions", len(cs.Actions()))
	}
	if err := h.Commit(); err != nil {
		t.Fatal(err)
	}
	cm, err := cs.CoreV1().ConfigMaps("lab").Get(context.TODO(), "kubendt-internal-history-r1-0", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if cm.Labels["kubendt/kind"] != "history" || cm.Labels["kubendt/pod"] != "r1-0" || cm.Labels["kubendt/internal"] != "true" {
		t.Errorf("labels: %v", cm.Labels)
	}
	ops, err := ListDriverOperationsForPod("lab", "r1-0")
	if err != nil || len(ops) != 2 {
		t.Fatalf("ops %v err %v", ops, err)
	}
	if ops[0].ID >= ops[1].ID || ops[1].ID >= 1<<53 {
		t.Errorf("ids are ascending moments that fit a JavaScript number: %d %d", ops[0].ID, ops[1].ID)
	}
	if ops[0].ActionType != "set_ip" || ops[1].Action.DstCIDR != "10.1.0.0/16" || ops[0].PodName != "r1-0" || ops[0].Namespace != "lab" {
		t.Errorf("entries: %+v", ops)
	}
}

func TestHistoryKeepsTheLastWordOnAState(t *testing.T) {
	cs := fakeHistoryStore(t)
	h, _ := OpenPodHistory("lab", "r1-0")
	h.Save("frr", setIP("10.0.0.1/24"))
	h.Save("frr", types.ActionEntry{Type: "add_static_route", DstCIDR: "10.1.0.0/16", Gateway: "10.0.0.254"})
	if err := h.Commit(); err != nil {
		t.Fatal(err)
	}
	// The undo of an address stays (the link would put it back), the set goes.
	h, _ = OpenPodHistory("lab", "r1-0")
	h.Save("frr", types.ActionEntry{Type: "remove_ip", Iface: "eth1", CIDR: "10.0.0.1/24"})
	// A route removed cancels the route and is not kept.
	h.Save("frr", types.ActionEntry{Type: "remove_static_route", DstCIDR: "10.1.0.0/16", Gateway: "10.0.0.254"})
	if err := h.Commit(); err != nil {
		t.Fatal(err)
	}
	ops, _ := ListDriverOperationsForPod("lab", "r1-0")
	if len(ops) != 1 || ops[0].ActionType != "remove_ip" {
		t.Fatalf("want the remove_ip alone, got %+v", ops)
	}
	// The same set again replaces the undo; the same payload applied twice
	// is one entry at the end with a fresh stamp.
	h, _ = OpenPodHistory("lab", "r1-0")
	h.Save("frr", setIP("10.0.0.1/24"))
	h.Save("frr", types.ActionEntry{Type: "add_dns_search", DNSDomain: "lab"})
	_ = h.Commit()
	first, _ := ListDriverOperationsForPod("lab", "r1-0")
	time.Sleep(2 * time.Millisecond)
	h, _ = OpenPodHistory("lab", "r1-0")
	h.Save("frr", setIP("10.0.0.1/24"))
	_ = h.Commit()
	ops, _ = ListDriverOperationsForPod("lab", "r1-0")
	if len(ops) != 2 || ops[0].ActionType != "add_dns_search" || ops[1].ActionType != "set_ip" || ops[1].ExecutedAt == first[0].ExecutedAt {
		t.Fatalf("want the set moved to the end with a new stamp, got %+v", ops)
	}
	// Everything undone leaves no object behind.
	h, _ = OpenPodHistory("lab", "r1-0")
	h.Save("frr", types.ActionEntry{Type: "remove_dns_search", DNSDomain: "lab"})
	h.Delete(ops[1].ID)
	_ = h.Commit()
	if _, err := cs.CoreV1().ConfigMaps("lab").Get(context.TODO(), "kubendt-internal-history-r1-0", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Errorf("an empty history has no object, got %v", err)
	}
}

// A loopback removed takes the rows on it, as a removed link does: replaying
// one would fail on a node that no longer has the interface. What only
// mentions it, a neighbour's update source, stays.
func TestHistoryForgetsARemovedLoopback(t *testing.T) {
	fakeHistoryStore(t)
	h, _ := OpenPodHistory("lab", "r1-0")
	h.Save("frr", types.ActionEntry{Type: "add_loopback", Iface: "dum0", CIDR: "10.0.50.1/24"})
	h.Save("frr", types.ActionEntry{Type: "set_ip", Iface: "dum0", CIDR: "fd00:50::1/64"})
	h.Save("frr", types.ActionEntry{Type: "ospf_set_cost", Iface: "dum0", Cost: 5})
	h.Save("frr", types.ActionEntry{Type: "rip_passive_interface", Iface: "dum0"})
	h.Save("frr", types.ActionEntry{Type: "setup_bridge", Bridge: "br0", Ifaces: []string{"dum0", "eth2"}})
	h.Save("frr", types.ActionEntry{Type: "bgp_add_neighbor", Neighbor: "10.0.0.2", RemoteAS: 65002, UpdateSource: "dum0"})
	h.Save("frr", types.ActionEntry{Type: "add_loopback", Iface: "dum1"})
	h.Save("frr", setIP("10.0.0.1/24"))
	h.Save("frr", types.ActionEntry{Type: "remove_loopback", Iface: "dum0"})
	if err := h.Commit(); err != nil {
		t.Fatal(err)
	}
	ops, _ := ListDriverOperationsForPod("lab", "r1-0")
	var got []string
	for _, op := range ops {
		got = append(got, op.ActionType+" "+op.Action.Iface+strings.Join(op.Action.Ifaces, ","))
	}
	want := []string{"setup_bridge eth2", "bgp_add_neighbor ", "add_loopback dum1", "set_ip eth1"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// A subinterface removed takes the rows on it and leaves its parent's and
// the other subinterfaces', VLAN 1 not taking VLAN 10 with it.
func TestHistoryForgetsARemovedSubinterface(t *testing.T) {
	fakeHistoryStore(t)
	sub := func(vlan int) types.ActionEntry {
		return types.ActionEntry{Type: "add_vlan_subinterface", Iface: "eth1", VLAN: vlan}
	}
	h, _ := OpenPodHistory("lab", "r1-0")
	h.Save("vyos", sub(1))
	h.Save("vyos", sub(10))
	h.Save("vyos", types.ActionEntry{Type: "set_ip", Iface: "eth1.1", CIDR: "10.0.1.1/24"})
	h.Save("vyos", types.ActionEntry{Type: "ospf_set_cost", Iface: "eth1.1", Cost: 5})
	h.Save("vyos", types.ActionEntry{Type: "set_ip", Iface: "eth1.10", CIDR: "10.0.10.1/24"})
	h.Save("vyos", setIP("10.0.0.1/24"))
	h.Save("vyos", types.ActionEntry{Type: "remove_vlan_subinterface", Iface: "eth1", VLAN: 1})
	list := func() []string {
		var got []string
		for _, op := range h.Operations() {
			got = append(got, op.ActionType+" "+keySubinterfaceOrIface(op.Action))
		}
		return got
	}
	if got, want := list(), []string{"add_vlan_subinterface eth1.10", "set_ip eth1.10", "set_ip eth1"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("after VLAN 1 went: got %q, want %q", got, want)
	}
	h.Save("vyos", types.ActionEntry{Type: "remove_vlan_subinterface", Iface: "eth1", VLAN: 10})
	if got, want := list(), []string{"set_ip eth1"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("after VLAN 10 went: got %q, want %q", got, want)
	}
}

// A VRRP group is one row per interface and number, the last word on it, and
// it goes with its interface as everything set on one does.
func TestHistoryKeepsAVRRPGroupPerInterfaceAndNumber(t *testing.T) {
	fakeHistoryStore(t)
	prio := func(n int) *int { return &n }
	group := func(iface string, vrid int, priority *int) types.ActionEntry {
		return types.ActionEntry{Type: "vrrp_add_group", Iface: iface, VRID: vrid, Addresses: []string{"10.0.1.254"}, Priority: priority}
	}
	h, _ := OpenPodHistory("lab", "r1-0")
	h.Save("frr", types.ActionEntry{Type: "add_vlan_subinterface", Iface: "eth1", VLAN: 10})
	h.Save("frr", group("eth1", 1, nil))
	h.Save("frr", group("eth1", 2, nil))
	h.Save("frr", group("eth1.10", 1, nil))
	h.Save("frr", group("eth2", 1, nil))
	h.Save("frr", group("eth1", 1, prio(200)))
	h.Save("frr", types.ActionEntry{Type: "vrrp_remove_group", Iface: "eth1", VRID: 2})
	list := func() []string {
		var got []string
		for _, op := range h.Operations() {
			row := fmt.Sprintf("%s %s/%d", op.ActionType, op.Action.Iface, op.Action.VRID)
			if op.Action.Priority != nil {
				row += fmt.Sprintf(" priority %d", *op.Action.Priority)
			}
			got = append(got, row)
		}
		return got
	}
	if got, want := list(), []string{"add_vlan_subinterface eth1/0", "vrrp_add_group eth1.10/1", "vrrp_add_group eth2/1", "vrrp_add_group eth1/1 priority 200"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	h.Save("frr", types.ActionEntry{Type: "remove_vlan_subinterface", Iface: "eth1", VLAN: 10})
	if got, want := list(), []string{"vrrp_add_group eth2/1", "vrrp_add_group eth1/1 priority 200"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("after the subinterface went: got %q, want %q", got, want)
	}
	h.ForgetRemoved(&RemovedEnds{Ifaces: map[string]bool{"eth1": true}}, nil)
	if got, want := list(), []string{"vrrp_add_group eth2/1"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("after eth1's link went: got %q, want %q", got, want)
	}
}

func keySubinterfaceOrIface(a types.ActionEntry) string {
	if a.VLAN != 0 {
		return a.Iface + "." + strconv.Itoa(a.VLAN)
	}
	return a.Iface
}

// What creates an interface keeps its place when it is sent again, with the
// same address or another: the node adds the address to what is there, and
// a replay must still find the interface before the rows on it.
func TestHistoryKeepsWhatCreatesAnInterfaceInPlace(t *testing.T) {
	fakeHistoryStore(t)
	add := func(cidr string) types.ActionEntry {
		return types.ActionEntry{Type: "add_loopback", Iface: "dum0", CIDR: cidr}
	}
	h, _ := OpenPodHistory("lab", "r1-0")
	h.Save("linux", add("10.0.0.1/24"))
	h.Save("linux", types.ActionEntry{Type: "set_ip", Iface: "dum0", CIDR: "10.0.1.1/24"})
	h.Save("linux", types.ActionEntry{Type: "replace_ip", Iface: "dum0", CIDR: "10.0.2.1/24"})
	h.Save("linux", add("10.0.3.1/24"))
	list := func() []string {
		var got []string
		for _, op := range h.Operations() {
			got = append(got, op.ActionType+" "+op.Action.CIDR)
		}
		return got
	}
	want := []string{"add_loopback 10.0.0.1/24", "set_ip 10.0.1.1/24", "replace_ip 10.0.2.1/24", "add_loopback 10.0.3.1/24"}
	if got := list(); !reflect.DeepEqual(got, want) {
		t.Fatalf("another address: got %q, want %q", got, want)
	}
	first := h.Operations()[0]
	time.Sleep(2 * time.Millisecond)
	h.Save("linux", add("10.0.0.1/24"))
	if got := list(); !reflect.DeepEqual(got, want) {
		t.Fatalf("the same one again: got %q, want %q", got, want)
	}
	if again := h.Operations()[0]; again.ID != first.ID || again.ExecutedAt == first.ExecutedAt {
		t.Errorf("want the first row restamped in place, got %+v after %+v", again, first)
	}
	for _, cidr := range []string{"10.0.0.1/24", "10.0.3.1/24"} {
		if !h.AppliedSince("linux", add(cidr), time.Now().Add(-time.Minute)) {
			t.Errorf("add_loopback with %s stands next to the other", cidr)
		}
	}
	h.Save("linux", types.ActionEntry{Type: "remove_loopback", Iface: "dum0"})
	if got := list(); len(got) != 0 {
		t.Errorf("the removal takes every row of the loopback, left %q", got)
	}

	sub := func(cidr string) types.ActionEntry {
		return types.ActionEntry{Type: "add_vlan_subinterface", Iface: "eth1", VLAN: 10, CIDR: cidr}
	}
	h.Save("linux", sub("10.0.10.1/24"))
	h.Save("linux", types.ActionEntry{Type: "set_ip", Iface: "eth1.10", CIDR: "10.0.11.1/24"})
	h.Save("linux", sub("10.0.12.1/24"))
	if got, want := list(), []string{"add_vlan_subinterface 10.0.10.1/24", "set_ip 10.0.11.1/24", "add_vlan_subinterface 10.0.12.1/24"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("a subinterface: got %q, want %q", got, want)
	}
	h.Save("linux", types.ActionEntry{Type: "remove_vlan_subinterface", Iface: "eth1", VLAN: 10})
	if got := list(); len(got) != 0 {
		t.Errorf("the removal takes every row of the subinterface, left %q", got)
	}
}

func TestHistoryAppliedSince(t *testing.T) {
	fakeHistoryStore(t)
	h, _ := OpenPodHistory("lab", "r1-0")
	h.Save("frr", setIP("10.0.0.1/24"))
	_ = h.Commit()
	h, _ = OpenPodHistory("lab", "r1-0")
	if !h.AppliedSince("frr", setIP("10.0.0.1/24"), time.Now().Add(-time.Minute)) {
		t.Error("applied after the pod was created")
	}
	if h.AppliedSince("frr", setIP("10.0.0.1/24"), time.Now().Add(time.Minute)) {
		t.Error("an entry older than the pod says nothing about it")
	}
	if h.AppliedSince("frr", setIP("10.0.0.2/24"), time.Time{}) || h.AppliedSince("vyos", setIP("10.0.0.1/24"), time.Time{}) {
		t.Error("another payload or driver is another operation")
	}
	h.Save("frr", types.ActionEntry{Type: "remove_ip", Iface: "eth1", CIDR: "10.0.0.1/24"})
	if h.AppliedSince("frr", setIP("10.0.0.1/24"), time.Time{}) {
		t.Error("the undo took the set out of the batch's view")
	}
}

func seedHistory(t *testing.T, namespace, pod string, ops ...PersistedDriverOperation) {
	t.Helper()
	if _, err := writePodHistory(namespace, pod, func([]PersistedDriverOperation) []PersistedDriverOperation { return ops }); err != nil {
		t.Fatal(err)
	}
}

func TestHistoryPurgeBeforeAndDeleteByID(t *testing.T) {
	cs := fakeHistoryStore(t)
	old := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339Nano)
	fresh := time.Now().UTC().Format(time.RFC3339Nano)
	seedHistory(t, "lab", "r1-0",
		PersistedDriverOperation{ID: 10, DriverType: "frr", ActionType: "set_ip", Action: setIP("10.0.0.1/24"), ExecutedAt: old},
		PersistedDriverOperation{ID: 30, DriverType: "frr", ActionType: "set_ip", Action: setIP("10.0.0.2/24"), ExecutedAt: fresh},
	)
	seedHistory(t, "lab", "r2-0", PersistedDriverOperation{ID: 20, DriverType: "frr", ActionType: "set_ip", Action: setIP("10.0.1.1/24"), ExecutedAt: old})
	seedHistory(t, "other", "r1-0", PersistedDriverOperation{ID: 40, DriverType: "frr", ActionType: "set_ip", Action: setIP("10.0.2.1/24"), ExecutedAt: fresh})

	ops, err := ListDriverOperationsForNamespace("lab")
	if err != nil || len(ops) != 3 || ops[0].ID != 10 || ops[1].ID != 20 || ops[2].ID != 30 {
		t.Fatalf("the namespace list is ordered by id across pods: %+v %v", ops, err)
	}
	purged, err := PurgeDriverOperationsBefore("lab", time.Now().Add(-time.Minute))
	if err != nil || purged != 2 {
		t.Fatalf("purged %d err %v", purged, err)
	}
	if _, err := cs.CoreV1().ConfigMaps("lab").Get(context.TODO(), "kubendt-internal-history-r2-0", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Error("r2-0 lost its only entry, its object should go")
	}
	if err := DeleteDriverOperationHistoryByID(40); err != nil {
		t.Fatal(err)
	}
	if err := DeleteDriverOperationHistoryByID(40); !errors.Is(err, ErrOperationNotFound) {
		t.Errorf("deleting twice: %v", err)
	}
	if ops, _ := ListDriverOperationsForNamespace("other"); len(ops) != 0 {
		t.Errorf("other still has %+v", ops)
	}
	if ops, _ := ListDriverOperationsForNamespace("lab"); len(ops) != 1 || ops[0].ID != 30 {
		t.Errorf("lab keeps the fresh entry: %+v", ops)
	}
	if err := DeleteNamespaceDriverOperationHistory("lab"); err != nil {
		t.Fatal(err)
	}
	if list, _ := cs.CoreV1().ConfigMaps("lab").List(context.TODO(), metav1.ListOptions{}); len(list.Items) != 0 {
		t.Errorf("objects left: %d", len(list.Items))
	}
}

func TestHistoryCommitReplaysItsChangesOnConflict(t *testing.T) {
	cs := fakeHistoryStore(t)
	seedHistory(t, "lab", "r1-0", PersistedDriverOperation{ID: 10, DriverType: "frr", ActionType: "set_ip", Action: setIP("10.0.0.1/24"), ExecutedAt: time.Now().UTC().Format(time.RFC3339Nano)})
	conflicts := 0
	cs.PrependReactor("update", "configmaps", func(k8stesting.Action) (bool, runtime.Object, error) {
		if conflicts > 0 {
			return false, nil, nil
		}
		conflicts++
		// Another writer added a route in between. The reactor runs under
		// the clientset's lock, so the tracker is written directly.
		raw, _ := encodeHistory([]PersistedDriverOperation{
			{ID: 10, DriverType: "frr", ActionType: "set_ip", Action: setIP("10.0.0.1/24"), ExecutedAt: time.Now().UTC().Format(time.RFC3339Nano)},
			{ID: 11, DriverType: "frr", ActionType: "add_static_route", Action: types.ActionEntry{Type: "add_static_route", DstCIDR: "10.1.0.0/16", Gateway: "10.0.0.254"}, ExecutedAt: time.Now().UTC().Format(time.RFC3339Nano)},
		})
		cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "kubendt-internal-history-r1-0", Namespace: "lab", Labels: historyLabels("r1-0")}, Data: map[string]string{historyDataKey: raw}}
		if err := cs.Tracker().Update(schema.GroupVersionResource{Version: "v1", Resource: "configmaps"}, cm, "lab"); err != nil {
			t.Error(err)
		}
		return true, nil, apierrors.NewConflict(schema.GroupResource{Resource: "configmaps"}, cm.Name, errors.New("the object has been modified"))
	})
	h, _ := OpenPodHistory("lab", "r1-0")
	h.Save("frr", types.ActionEntry{Type: "add_dns_search", DNSDomain: "lab"})
	if err := h.Commit(); err != nil {
		t.Fatal(err)
	}
	ops, _ := ListDriverOperationsForPod("lab", "r1-0")
	if conflicts != 1 || len(ops) != 3 || ops[1].ActionType != "add_static_route" || ops[2].ActionType != "add_dns_search" {
		t.Fatalf("the change was replayed on what the other writer left: conflicts=%d ops=%+v", conflicts, ops)
	}
}

func TestHistoryMigratesTheRowsOfAnOlderBackend(t *testing.T) {
	fakeHistoryStore(t)
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Skip("sqlite driver not available")
	}
	defer func() { _ = db.Close() }()
	if _, err := db.Exec(`CREATE TABLE driver_operation_history (id INTEGER PRIMARY KEY AUTOINCREMENT, cluster_id TEXT NOT NULL DEFAULT '', namespace TEXT NOT NULL, pod_name TEXT NOT NULL, driver_type TEXT NOT NULL, action_type TEXT NOT NULL, action_json TEXT NOT NULL, executed_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP)`); err != nil {
		t.Fatal(err)
	}
	rows := []struct{ ns, pod, typ, json, at string }{
		{"lab", "r1-0", "set_ip", `{"type":"set_ip","iface":"eth1","cidr":"10.0.0.1/24"}`, "2026-11-19T10:00:00.5Z"},
		{"lab", "r1-0", "add_static_route", `{"type":"add_static_route","dst_cidr":"10.1.0.0/16","gateway":"10.0.0.254"}`, "2026-11-19 10:00:01"},
		{"lab", "r2-0", "set_ip", `{"type":"set_ip","iface":"eth1","cidr":"10.0.1.1/24"}`, "2026-11-19T10:00:02Z"},
		{"other", "r1-0", "set_ip", `{"type":"set_ip","iface":"eth1","cidr":"10.9.0.1/24"}`, "2026-11-19T10:00:03Z"},
	}
	for _, r := range rows {
		if _, err := db.Exec(`INSERT INTO driver_operation_history (cluster_id, namespace, pod_name, driver_type, action_type, action_json, executed_at) VALUES ('c1', ?, ?, 'frr', ?, ?, ?)`, r.ns, r.pod, r.typ, r.json, r.at); err != nil {
			t.Fatal(err)
		}
	}
	DB = db
	// r2-0 already has an object, which wins over its rows.
	seedHistory(t, "lab", "r2-0", PersistedDriverOperation{ID: 5, DriverType: "frr", ActionType: "set_ip", Action: setIP("10.0.1.9/24"), ExecutedAt: "2026-11-19T11:00:00Z"})

	ops, err := ListDriverOperationsForNamespace("lab")
	if err != nil {
		t.Fatal(err)
	}
	if len(ops) != 3 || ops[0].ID != 5 || ops[1].ActionType != "set_ip" || ops[1].Action.CIDR != "10.0.0.1/24" || ops[2].ActionType != "add_static_route" {
		t.Fatalf("migrated: %+v", ops)
	}
	if want := time.Date(2026, 11, 19, 10, 0, 0, 500000000, time.UTC).UnixMicro(); ops[1].ID != want || ops[2].ID <= ops[1].ID {
		t.Errorf("ids are the moments the rows were applied: %d %d, want %d first", ops[1].ID, ops[2].ID, want)
	}
	var left int
	_ = db.QueryRow(`SELECT COUNT(*) FROM driver_operation_history WHERE namespace = 'lab'`).Scan(&left)
	if left != 0 {
		t.Errorf("rows left for lab: %d", left)
	}
	_ = db.QueryRow(`SELECT COUNT(*) FROM driver_operation_history WHERE namespace = 'other'`).Scan(&left)
	if left != 1 {
		t.Errorf("other is untouched until used, rows: %d", left)
	}
	// A namespace delete drops the rows with the objects, with no migration.
	if err := DeleteNamespaceDriverOperationHistory("other"); err != nil {
		t.Fatal(err)
	}
	_ = db.QueryRow(`SELECT COUNT(*) FROM driver_operation_history`).Scan(&left)
	if left != 0 {
		t.Errorf("rows left: %d", left)
	}
}

// A BGP process and a neighbour are what the rows after them hang from: sent
// again with other values they stay where they were, so a replay makes them
// before their neighbours and their policy. A neighbour removed takes its
// policies, in both directions.
func TestHistoryKeepsAProcessAndANeighbourInPlace(t *testing.T) {
	fakeHistoryStore(t)
	h, _ := OpenPodHistory("lab", "r1-0")
	router := func(id string) types.ActionEntry {
		return types.ActionEntry{Type: "bgp_set_router", AS: 65001, RouterID: id}
	}
	neighbor := func(addr string, nextHopSelf bool) types.ActionEntry {
		return types.ActionEntry{Type: "bgp_add_neighbor", Neighbor: addr, RemoteAS: 65001, NextHopSelf: nextHopSelf}
	}
	policy := func(kind, addr string, pref int) types.ActionEntry {
		return types.ActionEntry{Type: "bgp_set_" + kind + "_policy", Neighbor: addr, LocalPreference: &pref}
	}
	list := func() []string {
		var got []string
		for _, op := range h.Operations() {
			got = append(got, strings.TrimSpace(op.ActionType+" "+op.Action.Neighbor+op.Action.RouterID))
		}
		return got
	}
	h.Save("frr", router("10.0.0.1"))
	h.Save("frr", neighbor("10.0.0.2", false))
	h.Save("frr", policy("import", "10.0.0.2", 200))
	h.Save("frr", policy("export", "10.0.0.2", 50))
	h.Save("frr", neighbor("10.0.0.3", false))
	h.Save("frr", policy("import", "10.0.0.3", 300))
	first := h.Operations()[1]

	h.Save("frr", neighbor("10.0.0.2", true))
	h.Save("frr", router("10.0.0.9"))
	want := []string{"bgp_set_router 10.0.0.9", "bgp_add_neighbor 10.0.0.2", "bgp_set_import_policy 10.0.0.2", "bgp_set_export_policy 10.0.0.2", "bgp_add_neighbor 10.0.0.3", "bgp_set_import_policy 10.0.0.3"}
	if got := list(); !reflect.DeepEqual(got, want) {
		t.Fatalf("sent again: got %q, want %q", got, want)
	}
	if again := h.Operations()[1]; again.ID != first.ID || !again.Action.NextHopSelf {
		t.Errorf("want the neighbour's row replaced where it stood, got %+v after %+v", again, first)
	}
	if h.AppliedSince("frr", neighbor("10.0.0.2", false), time.Now().Add(-time.Minute)) {
		t.Error("the neighbour without the option no longer stands")
	}

	// A policy sent again is an attribute: the last word, at the end.
	h.Save("frr", policy("import", "10.0.0.2", 250))
	if got := list(); got[len(got)-1] != "bgp_set_import_policy 10.0.0.2" || len(got) != len(want) {
		t.Errorf("a policy sent again: %q", got)
	}

	h.Save("frr", types.ActionEntry{Type: "bgp_remove_neighbor", Neighbor: "10.0.0.2"})
	want = []string{"bgp_set_router 10.0.0.9", "bgp_add_neighbor 10.0.0.3", "bgp_set_import_policy 10.0.0.3"}
	if got := list(); !reflect.DeepEqual(got, want) {
		t.Fatalf("a neighbour removed: got %q, want %q", got, want)
	}
	h.Save("frr", types.ActionEntry{Type: "bgp_set_timers", Keepalive: 3, Holdtime: 9})
	h.Save("frr", types.ActionEntry{Type: "bgp_remove_router"})
	if got := list(); len(got) != 0 {
		t.Errorf("stopping BGP takes its neighbours, policies and timers, left %q", got)
	}
}

// What is set on an IS-IS interface is refused by FRR until the interface is
// in IS-IS, so the interface sent again stays ahead of it, and leaving IS-IS
// takes all of it.
func TestHistoryKeepsAnISISInterfaceInPlace(t *testing.T) {
	fakeHistoryStore(t)
	h, _ := OpenPodHistory("lab", "r1-0")
	list := func() []string {
		var got []string
		for _, op := range h.Operations() {
			got = append(got, strings.TrimSpace(op.ActionType+" "+op.Action.Iface+" "+op.Action.Level))
		}
		return got
	}
	h.Save("frr", types.ActionEntry{Type: "isis_set_router", NET: "49.0001.0000.0000.0001.00"})
	h.Save("frr", types.ActionEntry{Type: "isis_add_interface", Iface: "eth1"})
	h.Save("frr", types.ActionEntry{Type: "isis_set_metric", Iface: "eth1", Cost: 50})
	h.Save("frr", types.ActionEntry{Type: "isis_set_timers", Iface: "eth1", HelloInterval: 1, HelloMultiplier: 3})
	h.Save("frr", types.ActionEntry{Type: "isis_set_authentication", Iface: "eth1", AuthType: "md5", AuthKey: "k"})
	h.Save("frr", types.ActionEntry{Type: "isis_add_interface", Iface: "eth2"})
	h.Save("frr", types.ActionEntry{Type: "isis_set_timers", Iface: "eth2", HelloInterval: 2, HelloMultiplier: 4})
	h.Save("frr", types.ActionEntry{Type: "isis_originate_default"})

	h.Save("frr", types.ActionEntry{Type: "isis_add_interface", Iface: "eth1", Level: "level-2"})
	h.Save("frr", types.ActionEntry{Type: "isis_set_router", NET: "49.0001.0000.0000.0001.00", Level: "level-2"})
	want := []string{"isis_set_router  level-2", "isis_add_interface eth1 level-2", "isis_set_metric eth1", "isis_set_timers eth1", "isis_set_authentication eth1",
		"isis_add_interface eth2", "isis_set_timers eth2", "isis_originate_default"}
	if got := list(); !reflect.DeepEqual(got, want) {
		t.Fatalf("sent again: got %q, want %q", got, want)
	}

	h.Save("frr", types.ActionEntry{Type: "isis_remove_interface", Iface: "eth1"})
	want = []string{"isis_set_router  level-2", "isis_add_interface eth2", "isis_set_timers eth2", "isis_originate_default"}
	if got := list(); !reflect.DeepEqual(got, want) {
		t.Fatalf("an interface out of IS-IS: got %q, want %q", got, want)
	}
	h.Save("frr", types.ActionEntry{Type: "isis_set_overload_bit"})
	h.Save("frr", types.ActionEntry{Type: "isis_set_area_authentication", AuthType: "md5", AuthKey: "k"})
	// What the process tells of its links goes with it, a link's second
	// metric stays on the router.
	h.Save("frr", types.ActionEntry{Type: "isis_set_traffic_engineering", RouterID: "10.255.0.1"})
	h.Save("frr", types.ActionEntry{Type: "te_set_link_metric", Iface: "eth2", Cost: 50})
	h.Save("frr", types.ActionEntry{Type: "isis_remove_router"})
	if got := list(); !reflect.DeepEqual(got, []string{"te_set_link_metric eth2"}) {
		t.Errorf("stopping IS-IS takes everything under it, left %q", got)
	}
}

// rowsOf is the history as short lines, in its order.
func rowsOf(h *PodHistory) []string {
	var out []string
	for _, op := range h.Operations() {
		a := op.Action
		line := op.ActionType
		for _, part := range []string{a.Bridge, a.Iface, strings.Join(a.Ifaces, ","), a.DstCIDR, a.Gateway} {
			if part != "" {
				line += " " + part
			}
		}
		if a.VLAN != 0 {
			line += " vlan " + strconv.Itoa(a.VLAN)
		}
		out = append(out, line)
	}
	return out
}

// A bridge set up again adds its ports on the node, so the history keeps
// each call, the first where it was: a replay makes the bridge before what
// was set on it.
func TestHistoryKeepsEveryCallOfABridge(t *testing.T) {
	fakeHistoryStore(t)
	h, _ := OpenPodHistory("lab", "sw-0")
	h.Save("linux", types.ActionEntry{Type: "setup_bridge", Bridge: "br0", Ifaces: []string{"eth1", "eth2"}})
	h.Save("linux", types.ActionEntry{Type: "stp_enable", Bridge: "br0", Mode: "stp"})
	h.Save("linux", types.ActionEntry{Type: "setup_bridge", Bridge: "br0", Ifaces: []string{"eth3"}})
	h.Save("linux", types.ActionEntry{Type: "setup_bridge", Bridge: "br0", Ifaces: []string{"eth1", "eth2"}})
	want := []string{"setup_bridge br0 eth1,eth2", "stp_enable br0", "setup_bridge br0 eth3"}
	if got := rowsOf(h); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// Tearing a bridge down takes what hung from it: what names it, what sits on
// it and on its VLAN interfaces, the routes through their subnets, and what
// its ports held as ports. A port stays an interface, and another bridge is
// not touched.
func TestHistoryForgetsWhatHungFromABridge(t *testing.T) {
	fakeHistoryStore(t)
	h, _ := OpenPodHistory("lab", "sw-0")
	for _, a := range []types.ActionEntry{
		{Type: "set_ip", Iface: "eth1", CIDR: "10.0.1.1/24"},
		{Type: "setup_bridge", Bridge: "br0", Ifaces: []string{"eth1", "eth2"}},
		{Type: "setup_bridge", Bridge: "br1", Ifaces: []string{"eth4"}},
		{Type: "stp_enable", Bridge: "br0", Mode: "stp"},
		{Type: "stp_set_bridge_priority", Bridge: "br0", Priority: intPtr(4096)},
		{Type: "stp_set_port", Iface: "eth1", Cost: 50},
		{Type: "vlan_set_access", Iface: "eth2", VLAN: 10},
		{Type: "add_interface_to_bridge", Iface: "eth3", Bridge: "br0"},
		{Type: "vlan_set_access", Iface: "eth3", VLAN: 20},
		{Type: "vlan_set_trunk", Iface: "br0", VLANs: []int{10, 20}},
		{Type: "add_vlan_subinterface", Iface: "br0", VLAN: 10, CIDR: "10.80.10.254/24"},
		{Type: "set_ip", Iface: "br0", CIDR: "10.80.1.254/24"},
		{Type: "add_flow", Bridge: "br0", Flow: "priority=100,in_port=1,actions=normal"},
		{Type: "set_fail_mode", Bridge: "br0", Mode: "standalone"},
		{Type: "add_static_route", DstCIDR: "10.9.0.0/16", Gateway: "10.80.10.1"},
		{Type: "add_static_route", DstCIDR: "10.8.0.0/16", Gateway: "192.0.2.1", Device: "br0"},
		{Type: "add_static_route", DstCIDR: "10.7.0.0/16", Gateway: "10.0.1.254"},
		{Type: "stp_enable", Bridge: "br1", Mode: "stp"},
		{Type: "vlan_set_access", Iface: "eth4", VLAN: 30},
	} {
		h.Save("linux", a)
	}
	h.Save("linux", types.ActionEntry{Type: "teardown_bridge", Bridge: "br0"})
	want := []string{"set_ip eth1", "setup_bridge br1 eth4", "add_static_route 10.7.0.0/16 10.0.1.254", "stp_enable br1", "vlan_set_access eth4 vlan 30"}
	if got := rowsOf(h); !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}

// A port taken out of its bridge leaves the bridge's lists and loses what it
// held as a port. It stays an interface, and a bridge with no port left
// stays a bridge.
func TestHistoryTakesAPortOutOfItsBridge(t *testing.T) {
	fakeHistoryStore(t)
	h, _ := OpenPodHistory("lab", "sw-0")
	for _, a := range []types.ActionEntry{
		{Type: "setup_bridge", Bridge: "br0", Ifaces: []string{"eth1", "eth2"}},
		{Type: "setup_bridge", Bridge: "br0", Ifaces: []string{"eth1"}},
		{Type: "setup_bridge", Bridge: "br1", Ifaces: []string{"eth5"}},
		{Type: "stp_set_port", Iface: "eth1", Cost: 50},
		{Type: "vlan_set_access", Iface: "eth1", VLAN: 10},
		{Type: "vlan_set_access", Iface: "eth2", VLAN: 10},
		{Type: "set_ip", Iface: "eth1", CIDR: "10.0.1.1/24"},
		{Type: "add_interface_to_bridge", Iface: "eth3", Bridge: "br0"},
	} {
		h.Save("linux", a)
	}
	h.Save("linux", types.ActionEntry{Type: "remove_interface_from_bridge", Iface: "eth1", Bridge: "br0"})
	h.Save("linux", types.ActionEntry{Type: "remove_interface_from_bridge", Iface: "eth3", Bridge: "br0"})
	h.Save("linux", types.ActionEntry{Type: "remove_interface_from_bridge", Iface: "eth5", Bridge: "br1"})
	want := []string{"setup_bridge br0 eth2", "setup_bridge br0", "setup_bridge br1", "vlan_set_access eth2 vlan 10", "set_ip eth1"}
	if got := rowsOf(h); !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}

// Where a port's VLANs and cost are its own, they outlive the bridge.
func TestHistoryKeepsWhatAPortHoldsOnItsOwn(t *testing.T) {
	fakeHistoryStore(t)
	h, _ := OpenPodHistory("lab", "sw-0")
	h.Of(portKeeper{})
	for _, a := range []types.ActionEntry{
		{Type: "setup_bridge", Bridge: "br0", Ifaces: []string{"eth1", "eth2"}},
		{Type: "vlan_set_access", Iface: "eth1", VLAN: 10},
		{Type: "stp_set_port", Iface: "eth2", Cost: 50},
	} {
		h.Save("exos", a)
	}
	h.Save("exos", types.ActionEntry{Type: "remove_interface_from_bridge", Iface: "eth1", Bridge: "br0"})
	want := []string{"setup_bridge br0 eth2", "vlan_set_access eth1 vlan 10", "stp_set_port eth2"}
	if got := rowsOf(h); !reflect.DeepEqual(got, want) {
		t.Fatalf("after the port left\ngot  %q\nwant %q", got, want)
	}
	h.Save("exos", types.ActionEntry{Type: "teardown_bridge", Bridge: "br0"})
	if got, want := rowsOf(h), want[1:]; !reflect.DeepEqual(got, want) {
		t.Fatalf("after the bridge went\ngot  %q\nwant %q", got, want)
	}
}

type portKeeper struct{}

func (portKeeper) KeepsPortSettings() bool { return true }

// A subinterface or a loopback an action deletes takes the routes through
// the subnets of its addresses, whatever put them on it, and not one whose
// gateway another interface still reaches.
func TestHistoryForgetsRoutesThroughARemovedInterface(t *testing.T) {
	fakeHistoryStore(t)
	h, _ := OpenPodHistory("lab", "r1-0")
	route := func(dst, gw string) types.ActionEntry {
		return types.ActionEntry{Type: "add_static_route", DstCIDR: dst, Gateway: gw}
	}
	for _, a := range []types.ActionEntry{
		{Type: "add_vlan_subinterface", Iface: "eth1", VLAN: 30, CIDR: "10.80.30.1/29"},
		{Type: "set_ip", Iface: "eth1.30", CIDR: "fd00:80:30::1/64"},
		{Type: "set_ip", Iface: "eth2", CIDR: "10.80.40.1/29"},
		{Type: "add_loopback", Iface: "dum0", CIDR: "10.80.50.1/24"},
		{Type: "set_ip", Iface: "eth3", CIDR: "10.80.50.9/24"},
		route("10.1.0.0/16", "10.80.30.2"),
		route("fd00:1::/64", "fd00:80:30::2"),
		route("10.2.0.0/16", "10.80.40.2"),
		route("10.3.0.0/16", "10.80.50.2"),
		{Type: "set_default_route", Gateway: "10.80.30.2"},
	} {
		h.Save("linux", a)
	}
	h.Save("linux", types.ActionEntry{Type: "remove_vlan_subinterface", Iface: "eth1", VLAN: 30})
	want := []string{"set_ip eth2", "add_loopback dum0", "set_ip eth3", "add_static_route 10.2.0.0/16 10.80.40.2", "add_static_route 10.3.0.0/16 10.80.50.2"}
	if got := rowsOf(h); !reflect.DeepEqual(got, want) {
		t.Fatalf("after the subinterface went:\n got  %q\n want %q", got, want)
	}
	// eth3 still has the loopback's subnet, so the route through it stands.
	h.Save("linux", types.ActionEntry{Type: "remove_loopback", Iface: "dum0"})
	want = []string{"set_ip eth2", "set_ip eth3", "add_static_route 10.2.0.0/16 10.80.40.2", "add_static_route 10.3.0.0/16 10.80.50.2"}
	if got := rowsOf(h); !reflect.DeepEqual(got, want) {
		t.Fatalf("after the loopback went:\n got  %q\n want %q", got, want)
	}
}

// The undo of an address stays in the history only when the pod's link
// declares that address: the platform would put it back. An address an
// action put is gone with its undo, and nothing is left to say so.
func TestAnAddressRemovedStaysOnlyWhenTheLinkDeclaresIt(t *testing.T) {
	fakeHistoryStore(t)
	old := linkAddresses
	t.Cleanup(func() { linkAddresses = old })
	asked := 0
	linkAddresses = func(namespace, pod, iface string) (string, []string, bool) {
		asked++
		switch iface {
		case "eth1":
			return "10.0.0.1/24", []string{"fd00::1/64"}, true
		case "eth9":
			return "", nil, false
		}
		return "", nil, true
	}
	remove := func(iface, cidr string) types.ActionEntry {
		return types.ActionEntry{Type: "remove_ip", Iface: iface, CIDR: cidr}
	}
	set := func(iface, cidr string) types.ActionEntry {
		return types.ActionEntry{Type: "set_ip", Iface: iface, CIDR: cidr}
	}
	h, _ := OpenPodHistory("lab", "r1-0")
	h.Save("frr", set("eth1", "10.0.5.1/24"))
	h.Save("frr", set("eth2", "10.0.6.1/24"))
	h.Save("frr", set("eth9", "10.0.9.1/24"))
	h.Save("frr", remove("eth1", "10.0.5.1/24")) // an action put it: both go
	h.Save("frr", remove("eth1", "10.0.0.1/24")) // the link's first address: the undo stays
	h.Save("frr", remove("eth1", "fd00::1/64"))  // and its second
	h.Save("frr", remove("eth2", "10.0.6.1/24")) // an interface with no address of the link
	h.Save("frr", remove("eth9", "10.0.9.1/24")) // links not read: kept, as it always was
	var got []string
	for _, op := range h.Operations() {
		got = append(got, op.ActionType+" "+op.Action.Iface+" "+op.Action.CIDR)
	}
	want := []string{"remove_ip eth1 10.0.0.1/24", "remove_ip eth1 fd00::1/64", "remove_ip eth9 10.0.9.1/24"}
	if !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if asked != 3 {
		t.Errorf("the links are read once per interface, read %d times", asked)
	}
	// What a dry copy does stays out of the history it came from.
	dry := h.Dry()
	dry.Save("frr", set("eth3", "10.0.7.1/24"))
	dry.Delete(h.Operations()[0].ID)
	if len(h.Operations()) != 3 || len(dry.Operations()) != 3 {
		t.Errorf("a dry copy: %d rows in the history, %d in the copy", len(h.Operations()), len(dry.Operations()))
	}
}

// Pods saved side by side never get rows with the same id: a row is told
// from any other by it.
func TestRowIDsAreNoTwoPods(t *testing.T) {
	const pods, rows = 16, 40
	ids := make(chan int64, pods*rows)
	var wg sync.WaitGroup
	for p := 0; p < pods; p++ {
		wg.Add(1)
		go func(p int) {
			defer wg.Done()
			var ops []PersistedDriverOperation
			for i := 0; i < rows; i++ {
				ops = saveOperation(ops, "lab", fmt.Sprintf("r%d-0", p), "frr", types.ActionEntry{Type: "add_static_route", DstCIDR: fmt.Sprintf("10.%d.%d.0/24", p, i), Gateway: "10.0.0.1"}, time.Now().UTC(), false, false)
			}
			last := int64(0)
			for _, op := range ops {
				if op.ID <= last {
					t.Errorf("the ids of a pod go up: %d after %d", op.ID, last)
				}
				last = op.ID
				ids <- op.ID
			}
		}(p)
	}
	wg.Wait()
	close(ids)
	seen := map[int64]bool{}
	for id := range ids {
		if seen[id] {
			t.Fatalf("two rows with the id %d", id)
		}
		seen[id] = true
	}
	if len(seen) != pods*rows {
		t.Errorf("%d rows, want %d", len(seen), pods*rows)
	}
}

// A row is deleted by its pod and its id. By its id alone it is too, unless
// two pods hold that id: nothing is guessed, and neither row goes.
func TestARowIsDeletedByItsPod(t *testing.T) {
	fakeHistoryStore(t)
	save := func(namespace, pod, cidr string) int64 {
		h, _ := OpenPodHistory(namespace, pod)
		h.Save("frr", setIP(cidr))
		if err := h.Commit(); err != nil {
			t.Fatal(err)
		}
		return h.Operations()[len(h.Operations())-1].ID
	}
	first, second, third := save("lab", "r1-0", "10.0.1.1/24"), save("lab", "r1-0", "10.0.2.1/24"), save("other", "r9-0", "10.0.9.1/24")
	if err := DeletePodDriverOperation("lab", "r1-0", first); err != nil {
		t.Fatal(err)
	}
	if err := DeletePodDriverOperation("lab", "r1-0", first); !errors.Is(err, ErrOperationNotFound) {
		t.Errorf("a row that is gone: %v", err)
	}
	if err := DeletePodDriverOperation("lab", "r2-0", second); !errors.Is(err, ErrOperationNotFound) {
		t.Errorf("a row asked of another pod: %v", err)
	}
	if ops, _ := ListDriverOperationsForPod("lab", "r1-0"); len(ops) != 1 || ops[0].ID != second {
		t.Errorf("the other row stays: %+v", ops)
	}
	if ns, ok := HistoryEntryNamespace(third); !ok || ns != "other" {
		t.Errorf("the namespace of an id: %q %v", ns, ok)
	}

	// The same id in two pods, as an older backend could leave it.
	if _, err := writePodHistory("other", "r9-0", func(ops []PersistedDriverOperation) []PersistedDriverOperation {
		ops[0].ID = second
		return ops
	}); err != nil {
		t.Fatal(err)
	}
	if err := DeleteDriverOperationHistoryByID(second); !errors.Is(err, ErrOperationAmbiguous) || !strings.Contains(err.Error(), "lab/r1-0") || !strings.Contains(err.Error(), "other/r9-0") {
		t.Errorf("an id two pods hold: %v", err)
	}
	if _, ok := HistoryEntryNamespace(second); ok {
		t.Error("an id in two namespaces belongs to neither")
	}
	a, _ := ListDriverOperationsForPod("lab", "r1-0")
	b, _ := ListDriverOperationsForPod("other", "r9-0")
	if len(a) != 1 || len(b) != 1 {
		t.Errorf("neither row goes: %d and %d", len(a), len(b))
	}
	if err := DeletePodDriverOperation("other", "r9-0", second); err != nil {
		t.Fatal(err)
	}
	if err := DeleteDriverOperationHistoryByID(second); err != nil {
		t.Errorf("an id one pod holds again: %v", err)
	}
}
