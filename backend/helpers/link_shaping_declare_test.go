package helpers

import (
	"context"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"

	drivers_base "kubendt/drivers"
	drivers_registry "kubendt/drivers/registry"
	"kubendt/executor"
	"kubendt/kubeclient"
	"kubendt/types"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// The shaping properties of the fork's CRD, to check what we declare against
// what the API server would accept.
func forkShapingSchema(t *testing.T) map[string]interface{} {
	t.Helper()
	crd := crdFixture(t, "crd_fork_ed50f63.yaml")
	versions, _, _ := unstructured.NestedSlice(crd.Object, "spec", "versions")
	props, found, _ := unstructured.NestedMap(versions[0].(map[string]interface{}),
		"schema", "openAPIV3Schema", "properties", "spec", "properties", "links", "items", "properties", "shaping", "properties")
	if !found {
		t.Fatal("the fixture has no shaping")
	}
	return props
}

func checkAgainstSchema(t *testing.T, schema, declared map[string]interface{}) {
	t.Helper()
	for k, v := range declared {
		prop, ok := schema[k].(map[string]interface{})
		if !ok {
			t.Errorf("%s is not a shaping property of the CRD", k)
			continue
		}
		switch prop["type"] {
		case "string":
			s, ok := v.(string)
			if !ok {
				t.Errorf("%s = %#v, the CRD wants a string", k, v)
				continue
			}
			if pat, _ := prop["pattern"].(string); pat != "" && !regexp.MustCompile(pat).MatchString(s) {
				t.Errorf("%s = %q does not match the CRD's %s", k, s, pat)
			}
			if enum, _ := prop["enum"].([]interface{}); enum != nil && !reflect.DeepEqual(enum, []interface{}{"netem", "tbf"}) {
				t.Errorf("the qdisc enum changed: %v", enum)
			}
		case "integer":
			if _, ok := v.(int64); !ok {
				t.Errorf("%s = %#v, the CRD wants an integer", k, v)
			}
		}
	}
}

func TestDeclaredShaping(t *testing.T) {
	schema := forkShapingSchema(t)
	cases := []struct {
		name string
		in   *types.TCParamEntry
		want map[string]interface{}
	}{
		{"every netem field, spelled as tc reads them", &types.TCParamEntry{Qdisc: "netem", Delay: "1.5s", Jitter: "200us", DelayCorrelation: "25",
			Loss: "0.5", LossCorrelation: "10%", Duplicate: "1%", Corrupt: "0.1%", Reorder: "25%", ReorderCorrelation: "50%", Rate: "1Mbps", Limit: intp(500)},
			map[string]interface{}{"qdisc": "netem", "delay": "1500ms", "jitter": "0.2ms", "delay_correlation": "25%", "loss": "0.5%", "loss_correlation": "10%",
				"duplicate": "1%", "corrupt": "0.1%", "reorder": "25%", "reorder_correlation": "50%", "rate": "8mbit", "limit": int64(500)}},
		{"tc's long units and the default qdisc", &types.TCParamEntry{Delay: "30msecs", Jitter: "2secs", Rate: "1500kbit"},
			map[string]interface{}{"qdisc": "netem", "delay": "30ms", "jitter": "2000ms", "rate": "1500kbit"}},
		{"a uniform jitter is tc's default", &types.TCParamEntry{Delay: "10ms", Jitter: "1ms", Distribution: "uniform"},
			map[string]interface{}{"qdisc": "netem", "delay": "10ms", "jitter": "1ms"}},
		{"zeros are no impairment", &types.TCParamEntry{Delay: "0ms", Loss: "0%"}, map[string]interface{}{"qdisc": "netem"}},
		{"example 4's step 13", &types.TCParamEntry{Qdisc: "netem", Delay: "30ms", Rate: "1mbit"},
			map[string]interface{}{"qdisc": "netem", "delay": "30ms", "rate": "1mbit"}},
		{"tbf with its defaults", &types.TCParamEntry{Qdisc: "tbf", Rate: "5mbit"},
			map[string]interface{}{"qdisc": "tbf", "rate": "5mbit", "burst": "32kbit", "latency": "50ms"}},
		{"tbf as given", &types.TCParamEntry{Qdisc: "tbf", Rate: "2Gbit", Burst: "64kb", Latency: "0.1s"},
			map[string]interface{}{"qdisc": "tbf", "rate": "2gbit", "burst": "64kb", "latency": "100ms"}},
	}
	for _, c := range cases {
		got, ok := declaredShaping(c.in)
		if !ok || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %v %v, want %v", c.name, got, ok, c.want)
		}
		checkAgainstSchema(t, schema, got)
	}
	for name, in := range map[string]*types.TCParamEntry{
		"a jitter distribution": {Delay: "10ms", Jitter: "1ms", Distribution: "normal"},
		"Gilbert-Elliott":       {Gemodel: &types.GemodelSpec{P: "1%"}},
		"a slot":                {Delay: "10ms", Slot: &types.SlotSpec{MinDelay: "5ms"}},
		"htb":                   {Qdisc: "htb", Rate: "10mbit", Classes: []types.TCClassEntry{{Rate: "5mbit"}}},
		"invalid":               {Jitter: "1ms"},
		"none":                  nil,
	} {
		if got, ok := declaredShaping(in); ok {
			t.Errorf("%s declares %v", name, got)
		}
	}
}

func qdiscOp(id int64, typ, iface string, p *types.TCParamEntry) PersistedDriverOperation {
	return PersistedDriverOperation{ID: id, ActionType: typ, Action: types.ActionEntry{Type: typ, Iface: iface, TCParams: p}}
}

var (
	netem30 = &types.TCParamEntry{Qdisc: "netem", Delay: "30ms"}
	htb10   = &types.TCParamEntry{Qdisc: "htb", Rate: "10mbit", Classes: []types.TCClassEntry{{Rate: "5mbit"}}}
)

func TestShapingOfHistory(t *testing.T) {
	declared, inPod := shapingOfHistory([]PersistedDriverOperation{
		qdiscOp(1, "add_qdisc", "eth1", netem30),
		qdiscOp(2, "add_qdisc", "eth2", htb10),
		qdiscOp(3, "set_ip", "eth3", nil),
	})
	if !reflect.DeepEqual(declared, map[string]map[string]interface{}{"eth1": {"qdisc": "netem", "delay": "30ms"}}) {
		t.Errorf("declared %v", declared)
	}
	if !reflect.DeepEqual(inPod, map[string]bool{"eth2": true}) {
		t.Errorf("in the pod %v", inPod)
	}
}

func TestGateDeclaredShaping(t *testing.T) {
	plan := func(typ, iface string, p *types.TCParamEntry) PlannedAction {
		return PlannedAction{Action: types.ActionEntry{Type: typ, Iface: iface, TCParams: p}, Flags: types.ActionFlags{Persist: true},
			Executor: executor.TCUniversalExecutorName, Commands: [][]string{{"tc", "original"}}}
	}
	unkept := func(typ, iface string, p *types.TCParamEntry) PlannedAction {
		a := plan(typ, iface, p)
		a.Flags.Persist = false
		return a
	}
	reset := [][]string{tcResetCommand("eth1")}
	original := [][]string{{"tc", "original"}}
	type outcome struct {
		declared bool
		commands [][]string
	}
	check := func(t *testing.T, plans []PlannedAction, want []outcome) {
		t.Helper()
		for i, w := range want {
			if plans[i].Declared != w.declared || !reflect.DeepEqual(plans[i].Commands, w.commands) {
				t.Errorf("plan %d (%s %s): declared %v commands %v, want %v %v", i, plans[i].Action.Type, plans[i].Action.Iface, plans[i].Declared, plans[i].Commands, w.declared, w.commands)
			}
		}
	}
	ends := map[string]bool{"eth1": true}

	plans := []PlannedAction{
		plan("add_qdisc", "eth1", netem30), // the history left an htb in the pod: reset it
		plan("del_qdisc", "eth1", nil),     // a del always clears the pod as well
		plan("add_qdisc", "eth1", htb10),   // the fork cannot express it, it runs in the pod
		plan("add_qdisc", "eth1", netem30), // so this one resets it
		plan("add_qdisc", "eth2", netem30), // not a declared end
		plan("set_ip", "eth1", nil),
		plan("add_qdisc", "eth1", netem30),
		plan("add_qdisc", "eth1", netem30),
	}
	plans[6].Skip = "duplicate"
	over := GateDeclaredShaping(plans, ends, []PersistedDriverOperation{qdiscOp(1, "add_qdisc", "eth1", htb10)})
	check(t, plans, []outcome{{false, reset}, {false, original}, {false, original}, {false, reset}, {false, original}, {false, original}, {false, original}, {true, nil}})
	if len(over) != 0 {
		t.Errorf("nothing ran over a declared shaping: %v", over)
	}

	// A del of what the history never held, a qdisc set by hand or an add
	// that was not persisted, still runs in the pod.
	plans = []PlannedAction{plan("del_qdisc", "eth1", nil)}
	GateDeclaredShaping(plans, ends, nil)
	check(t, plans, []outcome{{false, original}})

	// What is not persisted cannot be declared: it runs in the pod as
	// written, and a kept add after it clears the pod first.
	plans = []PlannedAction{unkept("add_qdisc", "eth1", netem30), plan("add_qdisc", "eth1", netem30)}
	over = GateDeclaredShaping(plans, ends, nil)
	check(t, plans, []outcome{{false, original}, {false, reset}})
	if len(over) != 0 {
		t.Errorf("no shaping was declared under it: %v", over)
	}

	// Over a declared shaping it acts beside it, add or del, and the end is
	// named once. A kept del then takes the declaration away.
	plans = []PlannedAction{unkept("add_qdisc", "eth1", htb10), unkept("del_qdisc", "eth1", nil), plan("del_qdisc", "eth1", nil), unkept("add_qdisc", "eth1", netem30)}
	over = GateDeclaredShaping(plans, ends, []PersistedDriverOperation{qdiscOp(1, "add_qdisc", "eth1", netem30)})
	check(t, plans, []outcome{{false, original}, {false, original}, {false, original}, {false, original}})
	if !reflect.DeepEqual(over, []string{"eth1"}) {
		t.Errorf("the ends that keep a declared shaping: %v", over)
	}
	if w := ShapingStillDeclared("ra-0", over); len(w) != 1 || w[0].Kind != "shaping_still_declared" || w[0].Node != "ra-0" || !strings.Contains(w[0].Detail, "ra-0:eth1") {
		t.Errorf("the warning: %+v", w)
	}

	// No declared ends, nothing changes.
	p := []PlannedAction{plan("add_qdisc", "eth1", netem30)}
	GateDeclaredShaping(p, nil, nil)
	if p[0].Declared || !reflect.DeepEqual(p[0].Commands, original) {
		t.Errorf("without declared ends: %+v", p[0])
	}
}

func TestRunPlannedActionsDeclared(t *testing.T) {
	prev := executor.RunTCBatchHook
	executor.RunTCBatchHook = func(string, string, []string) (string, string, error) {
		t.Fatal("a declared qdisc ran tc")
		return "", "", nil
	}
	t.Cleanup(func() { executor.RunTCBatchHook = prev })
	exec, _ := executor.Get(executor.TCUniversalExecutorName)
	plans := []PlannedAction{{Action: types.ActionEntry{Type: "add_qdisc", Iface: "eth1"}, Executor: executor.TCUniversalExecutorName, Exec: exec, Declared: true}}
	outcomes, err := RunPlannedActions("lab", "a-0", plans, RunOptions{})
	if err != nil || !outcomes[0].Ran || outcomes[0].Err != nil || outcomes[0].Output != declaredShapingOutput {
		t.Errorf("outcome %+v, %v", outcomes[0], err)
	}
	if c := plans[0].CommandStrings(); c != nil {
		t.Errorf("a declared qdisc reports commands %q", c)
	}
}

func declaredShapingOf(t *testing.T, pod string) map[string]interface{} {
	t.Helper()
	obj, err := kubeclient.DynamicClient.Resource(TopologyGVR).Namespace("lab").Get(context.TODO(), pod, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]interface{}{}
	links, _, _ := unstructured.NestedSlice(obj.Object, "spec", "links")
	for _, raw := range links {
		l := raw.(map[string]interface{})
		if s, ok := l["shaping"]; ok {
			out[l["local_intf"].(string)] = s
		}
	}
	return out
}

func saveOps(t *testing.T, pod string, actions ...types.ActionEntry) {
	t.Helper()
	h, err := OpenPodHistory("lab", pod)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range actions {
		h.Save("linux", a)
	}
	if err := h.Commit(); err != nil {
		t.Fatal(err)
	}
}

func TestDeclareLinksShaping(t *testing.T) {
	fakeDeclareLab(t)
	guests := map[string]bool{"v-0": true}
	saveOps(t, "a-0",
		types.ActionEntry{Type: "add_qdisc", Iface: "eth1", TCParams: netem30},
		types.ActionEntry{Type: "add_qdisc", Iface: "eth2", TCParams: netem30}, // the uplink keeps it in the pod
		types.ActionEntry{Type: "add_qdisc", Iface: "eth3", TCParams: htb10})
	saveOps(t, "v-0", types.ActionEntry{Type: "add_qdisc", Iface: "eth1", TCParams: &types.TCParamEntry{Qdisc: "tbf", Rate: "1mbit"}})
	if _, err := DeclareLinks("lab", nil, guests); err != nil {
		t.Fatal(err)
	}
	if got := declaredShapingOf(t, "a-0"); !reflect.DeepEqual(got, map[string]interface{}{"eth1": map[string]interface{}{"qdisc": "netem", "delay": "30ms"}}) {
		t.Errorf("a-0 declares %v", got)
	}
	if got := declaredShapingOf(t, "v-0"); !reflect.DeepEqual(got, map[string]interface{}{"eth1": map[string]interface{}{"qdisc": "tbf", "rate": "1mbit", "burst": "32kbit", "latency": "50ms"}}) {
		t.Errorf("v-0 declares %v", got)
	}
	if got := declaredShapingOf(t, "b-0"); len(got) != 0 {
		t.Errorf("b-0 declares %v", got)
	}
	if written, _ := DeclareLinks("lab", nil, guests); len(written) != 0 {
		t.Errorf("written again: %v", written)
	}

	ends, err := DeclaredEnds("lab")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(ends, map[string]map[string]bool{"a-0": {"eth1": true, "eth3": true}, "b-0": {"eth1": true}, "v-0": {"eth1": true}}) {
		t.Errorf("declared ends %v", ends)
	}

	// The readback answers with the declaration and the daemon's error, which
	// sits on the peer's status.
	b, _ := kubeclient.DynamicClient.Resource(TopologyGVR).Namespace("lab").Get(context.TODO(), "b-0", metav1.GetOptions{})
	_ = unstructured.SetNestedSlice(b.Object, []interface{}{map[string]interface{}{"local_intf": "eth1", "error": "shaping from a-0: node end mn1: a jitter needs a delay"}}, "status", "links")
	if _, err := kubeclient.DynamicClient.Resource(TopologyGVR).Namespace("lab").Update(context.TODO(), b, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	q, err := ReadQdisc("lab", "a-0", "eth1")
	if err != nil || !q.Declared || !q.Shaped || q.Applied || q.Delay != "30ms" || q.Error != "shaping from a-0: node end mn1: a jitter needs a delay" {
		t.Errorf("readback %+v %v", q, err)
	}
	// Once the daemon reports it on the peer's row, the readback says applied.
	b, _ = kubeclient.DynamicClient.Resource(TopologyGVR).Namespace("lab").Get(context.TODO(), "b-0", metav1.GetOptions{})
	_ = unstructured.SetNestedSlice(b.Object, []interface{}{map[string]interface{}{"uid": int64(1), "local_intf": "eth1", "state": "up", "peer_shaping": declaredShapingOf(t, "a-0")["eth1"]}}, "status", "links")
	if _, err := kubeclient.DynamicClient.Resource(TopologyGVR).Namespace("lab").Update(context.TODO(), b, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if q, err := ReadQdisc("lab", "a-0", "eth1"); err != nil || !q.Applied || q.Error != "" {
		t.Errorf("readback once applied %+v %v", q, err)
	}

	// A del_qdisc takes the declaration away.
	saveOps(t, "a-0", types.ActionEntry{Type: "del_qdisc", Iface: "eth1"})
	if _, err := DeclareLinks("lab", nil, guests); err != nil {
		t.Fatal(err)
	}
	if got := declaredShapingOf(t, "a-0"); len(got) != 0 {
		t.Errorf("a-0 declares %v after the del_qdisc", got)
	}

	// The stock path forced: the shaping leaves the Topologies. v-0 is left
	// out of the run in the pod, so nothing execs here.
	if err := ReturnShapingToPods("lab", map[string]bool{"v-0": true}); err != nil {
		t.Fatal(err)
	}
	if got := declaredShapingOf(t, "v-0"); len(got) != 0 {
		t.Errorf("v-0 still declares %v", got)
	}
	if mtu := declared(t, "v-0")["eth1"].MTU; mtu != 9000 {
		t.Errorf("the MTU went with the shaping: %d", mtu)
	}
}

var registerShapingDrivers sync.Once

// The peer replay of a heal restart on KubeNDT Meshnet's path leaves a
// neighbour's declared shaping to the Topology, nothing runs in its pod.
func TestPeerReplayDeclaredShaping(t *testing.T) {
	registerShapingDrivers.Do(drivers_base.RegisterAllDrivers)
	driver, err := drivers_registry.NewByName("HostDriver")
	if err != nil {
		t.Fatal(err)
	}
	ops := []PersistedDriverOperation{
		qdiscOp(1, "add_qdisc", "eth1", netem30),
		{ID: 2, ActionType: "set_ip", Action: types.ActionEntry{Type: "set_ip", Iface: "eth1", CIDR: "10.0.0.1/24"}},
	}
	ifaces := &RemovedEnds{Ifaces: map[string]bool{"eth1": true}}
	plans, ids := peerReplayPlans("lab", "b-0", driver, ops, ifaces, map[string]bool{"eth1": true})
	if len(plans) != 2 || !reflect.DeepEqual(ids, []int64{1, 2}) || !plans[0].Declared || plans[1].Declared {
		t.Errorf("declared: %d plans %v, qdisc declared %v, address declared %v", len(plans), ids, plans[0].Declared, plans[1].Declared)
	}
	if plans, _ = peerReplayPlans("lab", "b-0", driver, ops, ifaces, nil); plans[0].Declared || len(plans[0].Commands) == 0 {
		t.Errorf("on the stock path the qdisc runs in the pod: %+v", plans[0])
	}
}
