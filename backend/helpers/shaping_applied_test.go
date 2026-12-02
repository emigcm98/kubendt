package helpers

import (
	"strings"
	"testing"
	"time"

	"kubendt/kubeclient"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
)

// shapedEnd is one end of the link 1 between a-0 and b-0: what it declares
// and what its status row says the other end sends.
func shapedEnd(pod, peer string, declares, carries map[string]interface{}, state, errMsg string) *unstructured.Unstructured {
	spec := map[string]interface{}{"uid": int64(1), "local_intf": "eth1", "peer_pod": peer}
	if declares != nil {
		spec["shaping"] = declares
	}
	var status []map[string]interface{}
	if state != "" {
		row := shownLink(1, "eth1", state, errMsg)
		if carries != nil {
			row["peer_shaping"] = carries
		}
		status = append(status, row)
	}
	return topology(pod, []map[string]interface{}{spec}, status, "")
}

func TestShapingUnapplied(t *testing.T) {
	d30 := map[string]interface{}{"qdisc": "netem", "delay": "30ms"}
	d10 := map[string]interface{}{"qdisc": "netem", "delay": "10ms"}
	list := func(objs ...*unstructured.Unstructured) []unstructured.Unstructured {
		out := make([]unstructured.Unstructured, 0, len(objs))
		for _, o := range objs {
			out = append(out, *o)
		}
		return out
	}
	for name, tc := range map[string]struct {
		items   []unstructured.Unstructured
		senders map[string]bool
		want    []string // "pod iface" and a word of the reason, one per end left
	}{
		// What a-0 sends shows on b-0's row, and the other way round.
		"each direction on the other end's row": {list(shapedEnd("a-0", "b-0", d30, d10, "up", ""), shapedEnd("b-0", "a-0", d10, d30, "up", "")), nil, nil},
		"the two directions swapped":            {list(shapedEnd("a-0", "b-0", d30, d30, "up", ""), shapedEnd("b-0", "a-0", d10, d10, "up", "")), nil, []string{"a-0 eth1|", "b-0 eth1|"}},
		"only the senders asked for":            {list(shapedEnd("a-0", "b-0", d30, d30, "up", ""), shapedEnd("b-0", "a-0", d10, d10, "up", "")), map[string]bool{"b-0": true}, []string{"b-0 eth1|"}},
		"not shown yet":                         {list(shapedEnd("a-0", "b-0", d30, nil, "up", ""), shapedEnd("b-0", "a-0", nil, nil, "up", "")), nil, []string{"a-0 eth1|"}},
		"removed, still carried":                {list(shapedEnd("a-0", "b-0", nil, nil, "up", ""), shapedEnd("b-0", "a-0", nil, d30, "up", "")), nil, []string{"a-0 eth1|"}},
		"empty and zero fields do not count": {list(
			shapedEnd("a-0", "b-0", map[string]interface{}{"qdisc": "netem", "delay": "30ms", "loss": "", "limit": int64(0)}, map[string]interface{}{}, "up", ""),
			shapedEnd("b-0", "a-0", map[string]interface{}{}, map[string]interface{}{"qdisc": "netem", "delay": "30ms"}, "up", "")), nil, nil},
		"a limit read back as a float": {list(
			shapedEnd("a-0", "b-0", map[string]interface{}{"delay": "30ms", "limit": int64(2000)}, nil, "up", ""),
			shapedEnd("b-0", "a-0", nil, map[string]interface{}{"delay": "30ms", "limit": float64(2000)}, "up", "")), nil, nil},
		"the daemon's reason":              {list(shapedEnd("a-0", "b-0", d30, nil, "up", ""), shapedEnd("b-0", "a-0", nil, nil, "up", "shaping from a-0: a jitter needs a delay")), nil, []string{"a-0 eth1|jitter"}},
		"a reason about another pod":       {list(shapedEnd("a-0", "b-0", d30, nil, "up", ""), shapedEnd("b-0", "a-0", nil, nil, "up", "shaping from c-0: no")), nil, []string{"a-0 eth1|"}},
		"the other end has no row":         {list(shapedEnd("a-0", "b-0", d30, nil, "up", ""), shapedEnd("b-0", "a-0", nil, nil, "", "")), nil, nil},
		"the other end is off":             {list(shapedEnd("a-0", "b-0", d30, nil, "up", ""), shapedEnd("b-0", "a-0", nil, nil, "off", "")), nil, nil},
		"the link failed":                  {list(shapedEnd("a-0", "b-0", d30, nil, "up", ""), shapedEnd("b-0", "a-0", nil, nil, "failed", "no netns")), nil, []string{"a-0 eth1|no netns"}},
		"a failed link that declares none": {list(shapedEnd("a-0", "b-0", nil, nil, "up", ""), shapedEnd("b-0", "a-0", nil, nil, "failed", "no netns")), nil, nil},
		"an uplink, no Topology for it":    {list(shapedEnd("a-0", "localhost", d30, nil, "up", "")), nil, nil},
		"the other end's Topology is gone": {list(shapedEnd("a-0", "b-0", d30, nil, "up", "")), nil, nil},
	} {
		got := shapingUnapplied(tc.items, tc.senders)
		if len(got) != len(tc.want) {
			t.Errorf("%s: got %+v, want %v", name, got, tc.want)
			continue
		}
		for i, w := range tc.want {
			end, why, _ := strings.Cut(w, "|")
			if got[i].Pod+" "+got[i].Iface != end || !strings.Contains(got[i].Why, why) || (why == "" && got[i].Why != "") {
				t.Errorf("%s: got %+v, want %q", name, got[i], w)
			}
		}
	}
	failed := shapingUnapplied(list(shapedEnd("a-0", "b-0", d30, nil, "up", ""), shapedEnd("b-0", "a-0", nil, nil, "failed", "no netns")), nil)
	if !failed[0].Wiring {
		t.Errorf("a failed link is not marked as wiring: %+v", failed[0])
	}
}

// The speed of a link's kind is waited for like a shaping, on the peer's row,
// and reported apart from it.
func TestLineRateUnapplied(t *testing.T) {
	d30 := map[string]interface{}{"qdisc": "netem", "delay": "30ms"}
	end := func(pod, peer string, declares map[string]interface{}, rate string, carries map[string]interface{}, carriedRate, state, errMsg string) unstructured.Unstructured {
		obj := shapedEnd(pod, peer, declares, carries, state, errMsg)
		links, _, _ := unstructured.NestedSlice(obj.Object, "spec", "links")
		if rate != "" {
			links[0].(map[string]interface{})[MeshnetLinkRateField] = rate
		}
		_ = unstructured.SetNestedSlice(obj.Object, links, "spec", "links")
		if rows, _, _ := unstructured.NestedSlice(obj.Object, "status", "links"); len(rows) > 0 && carriedRate != "" {
			rows[0].(map[string]interface{})["peer_"+MeshnetLinkRateField] = carriedRate
			_ = unstructured.SetNestedSlice(obj.Object, rows, "status", "links")
		}
		return *obj
	}
	for name, tc := range map[string]struct {
		items []unstructured.Unstructured
		want  []string // "pod iface", rate or shaping, a word of the reason
	}{
		"carried both ways": {[]unstructured.Unstructured{end("a-0", "b-0", nil, "1544kbit", nil, "1544kbit", "up", ""), end("b-0", "a-0", nil, "1544kbit", nil, "1544kbit", "up", "")}, nil},
		"not carried yet":   {[]unstructured.Unstructured{end("a-0", "b-0", nil, "1544kbit", nil, "1544kbit", "up", ""), end("b-0", "a-0", nil, "1544kbit", nil, "", "up", "")}, []string{"a-0 eth1|rate|"}},
		"a kind taken away": {[]unstructured.Unstructured{end("a-0", "b-0", nil, "", nil, "", "up", ""), end("b-0", "a-0", nil, "", nil, "100mbit", "up", "")}, []string{"a-0 eth1|rate|"}},
		"both refused": {[]unstructured.Unstructured{end("a-0", "b-0", d30, "1bit", nil, "", "up", ""), end("b-0", "a-0", nil, "", nil, "", "up", "shaping from a-0: a jitter needs a delay; line rate from a-0: \"1bit\" is too low a rate")},
			[]string{"a-0 eth1|shaping|jitter", "a-0 eth1|rate|too low"}},
		"a failed link a speed waits on": {[]unstructured.Unstructured{end("a-0", "b-0", nil, "100mbit", nil, "", "up", ""), end("b-0", "a-0", nil, "", nil, "", "failed", "the interface is not in the pod")}, []string{"a-0 eth1|rate|not in the pod"}},
	} {
		got := shapingUnapplied(tc.items, map[string]bool{"a-0": true})
		if len(got) != len(tc.want) {
			t.Errorf("%s: got %+v, want %v", name, got, tc.want)
			continue
		}
		for i, w := range tc.want {
			parts := strings.SplitN(w, "|", 3)
			if got[i].Pod+" "+got[i].Iface != parts[0] || got[i].LineRate != (parts[1] == "rate") || !strings.Contains(got[i].Why, parts[2]) || (parts[2] == "" && got[i].Why != "") {
				t.Errorf("%s: got %+v, want %q", name, got[i], w)
			}
		}
	}
	w := ShapingWarnings([]ShapingUnapplied{{Pod: "a-0", Iface: "eth1", LineRate: true}})
	if len(w) != 1 || w[0].Kind != "link_kind_not_applied" || !strings.Contains(w[0].Detail, "speed of its link's kind") {
		t.Errorf("warning: %+v", w)
	}
}

func TestAwaitShapingApplied(t *testing.T) {
	oldClient, oldTimeout, oldPoll := kubeclient.DynamicClient, shapingAppliedTimeout, shapingAppliedPoll
	t.Cleanup(func() {
		kubeclient.DynamicClient, shapingAppliedTimeout, shapingAppliedPoll = oldClient, oldTimeout, oldPoll
	})
	shapingAppliedTimeout, shapingAppliedPoll = 300*time.Millisecond, 10*time.Millisecond
	kinds := map[schema.GroupVersionResource]string{TopologyGVR: "TopologyList"}
	d30 := map[string]interface{}{"qdisc": "netem", "delay": "30ms"}
	stale := "shaping from a-0: a jitter needs a delay"

	// The daemon says nothing, as one older than the CRD: bounded, one end
	// left with no reason, and nothing for a pod that was not asked for.
	client := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), kinds,
		shapedEnd("a-0", "b-0", d30, nil, "up", ""), shapedEnd("b-0", "a-0", d30, nil, "up", stale))
	kubeclient.DynamicClient = client
	if got := AwaitShapingApplied("lab", nil); got != nil {
		t.Errorf("no senders: got %+v", got)
	}
	start := time.Now()
	got := AwaitShapingApplied("lab", []string{"a-0"})
	if len(got) != 1 || got[0].Pod != "a-0" || got[0].Why != stale || time.Since(start) < 300*time.Millisecond || time.Since(start) > 2*time.Second {
		t.Errorf("a silent daemon: got %+v after %s", got, time.Since(start))
	}
	if w := ShapingWarnings(got); len(w) != 1 || w[0].Kind != "shaping_not_applied" || w[0].Node != "a-0" {
		t.Errorf("warnings: %+v", w)
	}

	// The row still carries the error of the declaration before this one and
	// the daemon then shows the new one: no error comes back.
	go func() {
		time.Sleep(60 * time.Millisecond)
		fixed := shapedEnd("b-0", "a-0", d30, d30, "up", "")
		_, _ = client.Resource(TopologyGVR).Namespace("lab").Update(t.Context(), fixed, metav1.UpdateOptions{})
	}()
	shapingAppliedTimeout = 2 * time.Second
	start = time.Now()
	if got := AwaitShapingApplied("lab", []string{"a-0"}); len(got) != 0 || time.Since(start) > time.Second {
		t.Errorf("applied while waiting: got %+v after %s", got, time.Since(start))
	}

	// A link that failed is said at once, no wait changes it.
	kubeclient.DynamicClient = dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), kinds,
		shapedEnd("a-0", "b-0", d30, nil, "up", ""), shapedEnd("b-0", "a-0", nil, nil, "failed", "no netns"))
	start = time.Now()
	got = AwaitShapingApplied("lab", []string{"a-0"})
	if len(got) != 1 || !got[0].Wiring || time.Since(start) > time.Second {
		t.Errorf("a failed link: got %+v after %s", got, time.Since(start))
	}
	if d := got[0].Detail(); !strings.Contains(d, "a-0 eth1") || !strings.Contains(d, "no netns") {
		t.Errorf("detail: %q", d)
	}
}
