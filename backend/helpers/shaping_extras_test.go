package helpers

import (
	"reflect"
	"regexp"
	"testing"

	"kubendt/kubeclient"
	"kubendt/types"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	dynamicfake "k8s.io/client-go/dynamic/fake"
)

// takeShapingExtras sets what the CRD is taken to carry for one test.
func takeShapingExtras(t *testing.T, x shapingExtras) {
	t.Helper()
	prev := crdShapingExtras.Load()
	crdShapingExtras.Store(x)
	t.Cleanup(func() {
		if prev == nil {
			prev = shapingExtras{}
		}
		crdShapingExtras.Store(prev)
	})
}

func TestShapingExtrasOfTheCRDs(t *testing.T) {
	for name, want := range map[string]shapingExtras{
		"crd_stock_d7c306c.yaml": {},
		"crd_fork_ed50f63.yaml":  {},
		"crd_fork_abce092.yaml":  {},
		"crd_fork_7e04a2a.yaml":  {Distribution: true, Gemodel: true, Slot: true},
	} {
		if got := shapingExtrasOf(crdFixture(t, name).Object); got != want {
			t.Errorf("%s: got %+v, want %+v", name, got, want)
		}
	}
}

// checkNestedAgainstSchema is checkAgainstSchema for a shaping whose values
// may be objects, as a Gilbert-Elliott model and a slot are.
func checkNestedAgainstSchema(t *testing.T, where string, schema, declared map[string]interface{}) {
	t.Helper()
	for k, v := range declared {
		prop, ok := schema[k].(map[string]interface{})
		if !ok {
			t.Errorf("%s%s is not in the CRD", where, k)
			continue
		}
		switch prop["type"] {
		case "object":
			inner, _ := prop["properties"].(map[string]interface{})
			m, ok := v.(map[string]interface{})
			if !ok {
				t.Errorf("%s%s = %#v, the CRD wants an object", where, k, v)
				continue
			}
			checkNestedAgainstSchema(t, where+k+".", inner, m)
		case "string":
			s, ok := v.(string)
			if pat, _ := prop["pattern"].(string); !ok || (pat != "" && !regexp.MustCompile(pat).MatchString(s)) {
				t.Errorf("%s%s = %#v does not fit the CRD's %q", where, k, v, pat)
			}
		case "integer":
			n, ok := v.(int64)
			if lo, _ := linkUID(prop["minimum"]); !ok || n < lo {
				t.Errorf("%s%s = %#v, the CRD wants an integer of at least %d", where, k, v, lo)
			}
		}
	}
}

func TestDeclaredShapingWithTheExtras(t *testing.T) {
	takeShapingExtras(t, shapingExtras{Distribution: true, Gemodel: true, Slot: true})
	crd := crdFixture(t, "crd_fork_7e04a2a.yaml")
	versions, _, _ := unstructured.NestedSlice(crd.Object, "spec", "versions")
	schema, _, _ := unstructured.NestedMap(versions[0].(map[string]interface{}),
		"schema", "openAPIV3Schema", "properties", "spec", "properties", "links", "items", "properties", "shaping", "properties")
	cases := []struct {
		name string
		in   *types.TCParamEntry
		want map[string]interface{}
	}{
		{"a jitter distribution", &types.TCParamEntry{Delay: "20ms", Jitter: "5ms", Distribution: "Pareto"},
			map[string]interface{}{"qdisc": "netem", "delay": "20ms", "jitter": "5ms", "distribution": "pareto"}},
		{"uniform is still no distribution", &types.TCParamEntry{Delay: "20ms", Jitter: "5ms", Distribution: "uniform"},
			map[string]interface{}{"qdisc": "netem", "delay": "20ms", "jitter": "5ms"}},
		{"Gilbert-Elliott with p alone, tc gives the rest", &types.TCParamEntry{Gemodel: &types.GemodelSpec{P: "1"}},
			map[string]interface{}{"qdisc": "netem", "gemodel": map[string]interface{}{"p": "1%"}}},
		{"Gilbert-Elliott whole", &types.TCParamEntry{Gemodel: &types.GemodelSpec{P: "1%", R: "10%", H: "100%", K: "0.5"}},
			map[string]interface{}{"qdisc": "netem", "gemodel": map[string]interface{}{"p": "1%", "r": "10%", "1-h": "100%", "1-k": "0.5%"}}},
		{"a slot, its time in ms whatever the spelling", &types.TCParamEntry{Slot: &types.SlotSpec{MinDelay: "2secs"}},
			map[string]interface{}{"qdisc": "netem", "slot": map[string]interface{}{"min_delay": "2000ms"}}},
		{"a slot whole, with a rate", &types.TCParamEntry{Rate: "5mbit", Slot: &types.SlotSpec{MinDelay: "800us", MaxDelay: "20", Packets: intPtr(8), Bytes: intPtr(12000)}},
			map[string]interface{}{"qdisc": "netem", "rate": "5mbit", "slot": map[string]interface{}{"min_delay": "0.8ms", "max_delay": "20ms", "packets": int64(8), "bytes": int64(12000)}}},
		{"a max that is the min is left out", &types.TCParamEntry{Slot: &types.SlotSpec{MinDelay: "5ms", MaxDelay: "5ms"}},
			map[string]interface{}{"qdisc": "netem", "slot": map[string]interface{}{"min_delay": "5ms"}}},
	}
	for _, c := range cases {
		got, ok := declaredShaping(c.in)
		if !ok || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %v %v, want %v", c.name, got, ok, c.want)
		}
		checkNestedAgainstSchema(t, c.name+": ", schema, got)
	}
	// Each is declared only where the CRD has it.
	takeShapingExtras(t, shapingExtras{Gemodel: true})
	if _, ok := declaredShaping(&types.TCParamEntry{Slot: &types.SlotSpec{MinDelay: "5ms"}}); ok {
		t.Error("a slot declared on a CRD without it")
	}
	if _, ok := declaredShaping(&types.TCParamEntry{Gemodel: &types.GemodelSpec{P: "1%"}}); !ok {
		t.Error("Gilbert-Elliott not declared on a CRD that has it")
	}
}

// A shaping the API returned compares with the one built here whatever its
// values are, a model or a slot included, and never panics on a map.
func TestSameShapingNested(t *testing.T) {
	want := map[string]interface{}{"qdisc": "netem", "limit": int64(259),
		"gemodel": map[string]interface{}{"p": "1%", "r": "10%"},
		"slot":    map[string]interface{}{"min_delay": "20ms", "packets": int64(8)}}
	have := map[string]interface{}{"qdisc": "netem", "limit": float64(259),
		"gemodel": map[string]interface{}{"p": "1%", "r": "10%"},
		"slot":    map[string]interface{}{"min_delay": "20ms", "packets": float64(8)}}
	if !sameShaping(have, want) {
		t.Error("the same shaping, the API's numbers as floats")
	}
	have["slot"] = map[string]interface{}{"min_delay": "20ms", "packets": float64(9)}
	if sameShaping(have, want) {
		t.Error("another count in the slot is another shaping")
	}
	have["slot"] = "20ms"
	if sameShaping(have, want) {
		t.Error("a slot that is no object is another shaping")
	}
}

func TestDeclaredLimitCountsTheSlot(t *testing.T) {
	slot := map[string]interface{}{"qdisc": "netem", "rate": "5mbit", "slot": map[string]interface{}{"min_delay": "500ms"}}
	if got := queueUnderLink(slot, "", 1450)["limit"]; got != int64(259) {
		t.Errorf("a rate with a slot: %v", got)
	}
	slot["slot"] = map[string]interface{}{"min_delay": "100ms", "max_delay": "500ms"}
	if got := queueUnderLink(slot, "", 1450)["limit"]; got != int64(259) {
		t.Errorf("by the slot's max when it has one: %v", got)
	}
	// The same number the pod's command gets.
	args, _, _ := netemShaping(&types.TCParamEntry{Rate: "5mbit", Slot: &types.SlotSpec{MinDelay: "100ms", MaxDelay: "500ms"}})
	if args[len(args)-1] != "259" {
		t.Errorf("the pod's: %v", args)
	}
}

// The readback of a declaration gives its loss model and its slot, or the
// panel would open a declared Gilbert-Elliott as no loss at all.
func TestQdiscStateOfADeclarationWithTheExtras(t *testing.T) {
	s := qdiscStateOfDeclaration(map[string]interface{}{"qdisc": "netem",
		"gemodel": map[string]interface{}{"p": "1%", "r": "10%"},
		"slot":    map[string]interface{}{"min_delay": "20ms", "max_delay": "40ms", "packets": int64(8)}})
	if s.LossModel != "gemodel" || !reflect.DeepEqual(s.Gemodel, map[string]string{"p": "1%", "r": "10%", "1-h": "100%", "1-k": "0%"}) {
		t.Errorf("the model: %q %v", s.LossModel, s.Gemodel)
	}
	// Declared with p alone, it reads as tc gives the rest.
	alone := qdiscStateOfDeclaration(map[string]interface{}{"qdisc": "netem", "gemodel": map[string]interface{}{"p": "1%"}})
	if !reflect.DeepEqual(alone.Gemodel, map[string]string{"p": "1%", "r": "99%", "1-h": "100%", "1-k": "0%"}) {
		t.Errorf("p alone: %v", alone.Gemodel)
	}
	if s.Slot == nil || s.Slot.MinDelay != "20ms" || s.Slot.MaxDelay != "40ms" || s.Slot.Packets == nil || *s.Slot.Packets != 8 || s.Slot.Bytes != nil {
		t.Errorf("the slot: %+v", s.Slot)
	}
	if plain := qdiscStateOfDeclaration(map[string]interface{}{"qdisc": "netem", "loss": "1%"}); plain.LossModel != "" || plain.Slot != nil {
		t.Errorf("a plain netem: %+v", plain)
	}
}

// A backend that has just started must read the CRD before it declares: one
// that took "none" for granted would move a declared model out of the
// Topology, and nothing puts it back in the pod.
func TestDeclareLinksReadsTheCRDFirst(t *testing.T) {
	model := &types.TCParamEntry{Gemodel: &types.GemodelSpec{P: "1%", R: "10%"}}
	all := &types.TCParamEntry{Delay: "20ms", Jitter: "5ms", Distribution: "normal", Rate: "5mbit",
		Gemodel: &types.GemodelSpec{P: "1%", R: "10%", H: "100%", K: "0%"}, Slot: &types.SlotSpec{MinDelay: "20ms", MaxDelay: "40ms", Packets: intPtr(8), Bytes: intPtr(12000)}}
	lab := func(t *testing.T, crd string) {
		t.Helper()
		fakeHistoryStore(t)
		a := topologyCR("lab", "a-0", map[string]interface{}{"uid": int64(1), "local_intf": "eth1", "peer_pod": "b-0", "peer_intf": "eth1", "mtu": int64(1450),
			"shaping": map[string]interface{}{"qdisc": "netem", "gemodel": map[string]interface{}{"p": "1%", "r": "10%"}}})
		b := topologyCR("lab", "b-0", map[string]interface{}{"uid": int64(1), "local_intf": "eth1", "peer_pod": "a-0", "peer_intf": "eth1"})
		dyn := fakeTopologies(t, a, b, crdFixture(t, crd)).(*dynamicfake.FakeDynamicClient)
		prev := kubeclient.DynamicClient
		kubeclient.DynamicClient = dyn
		t.Cleanup(func() { kubeclient.DynamicClient = prev })
		t.Setenv(LinkMTUEnv, "")
		// As a process that has read nothing yet.
		takeShapingExtras(t, shapingExtras{})
		saveOps(t, "a-0", types.ActionEntry{Type: "add_qdisc", Iface: "eth1", TCParams: model})
		saveOps(t, "b-0", types.ActionEntry{Type: "add_qdisc", Iface: "eth1", TCParams: all})
	}

	lab(t, "crd_fork_7e04a2a.yaml")
	if _, err := DeclareLinks("lab", nil, map[string]bool{}); err != nil {
		t.Fatal(err)
	}
	if got := declaredShapingOf(t, "a-0")["eth1"]; !reflect.DeepEqual(got, map[string]interface{}{"qdisc": "netem", "gemodel": map[string]interface{}{"p": "1%", "r": "10%"}}) {
		t.Errorf("the declared model did not survive the first pass: %v", got)
	}
	whole, _ := declaredShapingOf(t, "b-0")["eth1"].(map[string]interface{})
	if whole["distribution"] != "normal" || !reflect.DeepEqual(whole["gemodel"], map[string]interface{}{"p": "1%", "r": "10%", "1-h": "100%", "1-k": "0%"}) ||
		!reflect.DeepEqual(whole["slot"], map[string]interface{}{"min_delay": "20ms", "max_delay": "40ms", "packets": int64(8), "bytes": int64(12000)}) {
		t.Errorf("the three declared at once: %v", whole)
	}
	if n, _ := linkUID(whole["limit"]); n != 73 {
		t.Errorf("its queue sized to the rate, the delay and the slot: %v", whole["limit"])
	}
	// Declared again, nothing is written: the comparison holds on maps.
	if written, err := DeclareLinks("lab", nil, map[string]bool{}); err != nil || len(written) != 0 {
		t.Errorf("written again: %v %v", written, err)
	}

	// On a CRD from before them the same histories declare none of the three.
	lab(t, "crd_fork_ed50f63.yaml")
	if _, err := DeclareLinks("lab", nil, map[string]bool{}); err != nil {
		t.Fatal(err)
	}
	if got := declaredShapingOf(t, "a-0"); len(got) != 0 {
		t.Errorf("an older CRD: a-0 declares %v", got)
	}
	if got := declaredShapingOf(t, "b-0"); len(got) != 0 {
		t.Errorf("an older CRD: b-0 declares %v", got)
	}
}
