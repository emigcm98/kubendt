package helpers

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"kubendt/kubeclient"
	"kubendt/types"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func TestLinkKindsRegistry(t *testing.T) {
	kinds := LinkKinds()
	seen := map[string]bool{}
	for _, k := range kinds {
		if k.Name == "" || k.Label == "" || seen[k.Name] || k.Name != strings.ToLower(k.Name) {
			t.Errorf("a kind needs a lowercase name of its own and a label: %+v", k)
		}
		seen[k.Name] = true
		if (k.RateKbit > 0) != (k.Rate != "") {
			t.Errorf("%s: a rate in tc units goes with a speed, got %d and %q", k.Name, k.RateKbit, k.Rate)
		}
		if k.Stroke != "solid" && k.Stroke != "serial" && k.Stroke != "wireless" && k.Stroke != "wifi" {
			t.Errorf("%s: unknown stroke %q", k.Name, k.Stroke)
		}
	}
	for name, kbit := range map[string]int{"ethernet": 10_000, "fastethernet": 100_000, "gigabitethernet": 1_000_000, "tengigabitethernet": 10_000_000, "serial": 1544, "radio": 0, "wifi": 0} {
		k, ok := LinkKindOf(name)
		if !ok || k.RateKbit != kbit {
			t.Errorf("%s: got %+v, want %d kbit/s", name, k, kbit)
		}
	}
	if k, _ := LinkKindOf("serial"); k.Rate != "1544kbit" {
		t.Errorf("serial in tc units: %q", k.Rate)
	}
	if _, ok := LinkKindOf("coax"); ok {
		t.Error("an unknown kind is not one")
	}
	// The listing is a copy: changing it leaves the registry alone.
	kinds[0].Name = "changed"
	if _, ok := LinkKindOf("ethernet"); !ok {
		t.Error("the registry must not change through its listing")
	}
}

func TestValidateLinkKinds(t *testing.T) {
	link := func(node, peer, kind string) types.LinkSpec {
		return types.LinkSpec{Node: node, LocalIntf: "eth1", PeerNode: peer, PeerIntf: "eth1", Kind: kind}
	}
	if err := ValidateLinkKinds([]types.LinkSpec{link("a", "b", ""), link("a", "b", "serial"), link("a", "external", "")}); err != nil {
		t.Errorf("no kind, a known one and an uplink without one are fine: %v", err)
	}
	if err := ValidateLinkKinds([]types.LinkSpec{link("a", "b", "Serial")}); err == nil || !strings.Contains(err.Error(), "fastethernet") {
		t.Errorf("an unknown kind names the known ones: %v", err)
	}
	for _, l := range []types.LinkSpec{link("a", "external", "ethernet"), link("external", "b", "ethernet")} {
		if err := ValidateLinkKinds([]types.LinkSpec{l}); err == nil || !strings.Contains(err.Error(), "external network") {
			t.Errorf("an uplink takes no kind: %v", err)
		}
	}
	if got := LinksWithKinds([]types.LinkSpec{link("b", "c", "wifi"), link("a", "b", ""), link("a", "b", "serial")}); len(got) != 2 || got[0] != "a:eth1 (serial)" {
		t.Errorf("the links that ask for a kind, sorted: %v", got)
	}
}

func TestLinkKindKeptWithTheLink(t *testing.T) {
	l := types.LinkSpec{Node: "a-0", LocalIntf: "eth1", PeerNode: "b-0", PeerIntf: "eth1", Kind: "serial"}
	a := attrsOf(l)
	if a.Kind != "serial" || a.empty() {
		t.Fatalf("a kind alone is an attribute to keep: %+v", a)
	}
	e := entryOf(a, "b-0", "eth1")
	if e.attrs().Kind != "serial" || a.swapped().Kind != "serial" {
		t.Error("the kind survives the stored entry and reads the same from the other end")
	}
	back := types.LinkSpec{Node: "b-0", LocalIntf: "eth1", PeerNode: "a-0", PeerIntf: "eth1"}
	FillLinkAttributes(&back, "b-0", "a-0", map[string]LinkAttrs{"a-0/eth1": a})
	if back.Kind != "serial" {
		t.Errorf("the link read back from its other end carries the kind: %+v", back)
	}
}

func TestMeshnetCRDTakesLinkRate(t *testing.T) {
	crd := func(fields ...string) map[string]interface{} {
		props := map[string]interface{}{}
		for _, f := range fields {
			props[f] = map[string]interface{}{"type": "string"}
		}
		return map[string]interface{}{"spec": map[string]interface{}{"versions": []interface{}{
			map[string]interface{}{"name": "v0old", "schema": map[string]interface{}{}},
			map[string]interface{}{"name": TopologyGVR.Version, "schema": map[string]interface{}{"openAPIV3Schema": map[string]interface{}{"properties": map[string]interface{}{
				"spec": map[string]interface{}{"properties": map[string]interface{}{"links": map[string]interface{}{"items": map[string]interface{}{"properties": props}}}}}}}},
		}}}
	}
	if !meshnetCRDTakesLinkRate(crd("local_intf", "shaping", MeshnetLinkRateField)) {
		t.Error("a link end with the field takes a speed of its own")
	}
	if meshnetCRDTakesLinkRate(crd("local_intf", "shaping")) || meshnetCRDTakesLinkRate(map[string]interface{}{}) {
		t.Error("without the field in the schema it would be pruned: not supported")
	}
}

// An MTU set on a running link must leave its kind, and the other way round:
// both live in the one stored entry.
func TestLinkKindSurvivesAnMTUChange(t *testing.T) {
	entries := map[string]linkAttrEntry{"eth1": entryOf(LinkAttrs{Kind: "serial"}, "b-0", "eth1")}
	e := entries["eth1"]
	e.MTU = 1400
	if e.attrs().Kind != "serial" || e.attrs().empty() {
		t.Errorf("an MTU on a link with a kind keeps both: %+v", e)
	}
	e.MTU = 0
	if e.attrs().empty() {
		t.Error("an MTU taken away leaves the entry, the kind is still there")
	}
	// A kind alone is a change to write.
	plain := entryOf(LinkAttrs{}, "b-0", "eth1")
	if reflect.DeepEqual(plain, entryOf(LinkAttrs{Kind: "serial"}, "b-0", "eth1")) {
		t.Error("two entries that differ only in the kind must not compare equal")
	}
}

// A link's kind is declared as its speed on both ends, a netem on it gets a
// queue sized to that speed, and the readback shows the shaping as asked.
func TestDeclareLinkKind(t *testing.T) {
	fakeDeclareLab(t)
	if err := SetLinkKind("lab", "a-0", "eth1", "b-0", "eth1", "serial"); err != nil {
		t.Fatal(err)
	}
	h, err := OpenPodHistory("lab", "a-0")
	if err != nil {
		t.Fatal(err)
	}
	h.Save("linux", types.ActionEntry{Type: "add_qdisc", Iface: "eth1", TCParams: &types.TCParamEntry{Qdisc: "netem", Delay: "100ms"}})
	if err := h.Commit(); err != nil {
		t.Fatal(err)
	}
	if _, err := DeclareLinks("lab", nil, map[string]bool{"v-0": true}); err != nil {
		t.Fatal(err)
	}
	end := func(pod, intf string) map[string]interface{} {
		obj, err := kubeclient.DynamicClient.Resource(TopologyGVR).Namespace("lab").Get(context.TODO(), pod, metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		links, _, _ := unstructured.NestedSlice(obj.Object, "spec", "links")
		for _, raw := range links {
			if l := raw.(map[string]interface{}); l["local_intf"] == intf {
				return l
			}
		}
		return nil
	}
	a, b := end("a-0", "eth1"), end("b-0", "eth1")
	if a[MeshnetLinkRateField] != "1544kbit" || b[MeshnetLinkRateField] != "1544kbit" || end("a-0", "eth3")[MeshnetLinkRateField] != nil {
		t.Errorf("the speed on both ends and on no other link: a %v, b %v", a, b)
	}
	// 100 ms of 1544 kbit/s held by the delay on top of the cable's own queue.
	shaping := a["shaping"].(map[string]interface{})
	if limit, _ := linkUID(shaping["limit"]); limit != 32 {
		t.Errorf("the netem's queue: %v", shaping)
	}
	if asked := asAsked(a, shaping); asked["limit"] != nil || asked["delay"] != "100ms" {
		t.Errorf("the shaping as asked: %v", asked)
	}
	if s := declaredQdiscs("lab", "a-0")["eth1"]; s == nil || s.Limit != nil || s.Delay != "100ms" {
		t.Errorf("the readback: %+v", s)
	}

	// The kind taken away takes the speed and the queue with it.
	if err := SetLinkKind("lab", "b-0", "eth1", "a-0", "eth1", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := DeclareLinks("lab", nil, map[string]bool{"v-0": true}); err != nil {
		t.Fatal(err)
	}
	a, b = end("a-0", "eth1"), end("b-0", "eth1")
	if a[MeshnetLinkRateField] != nil || b[MeshnetLinkRateField] != nil || a["shaping"].(map[string]interface{})["limit"] != nil {
		t.Errorf("after the kind went: a %v, b %v", a, b)
	}
}

func TestNetemLimitUnder(t *testing.T) {
	for _, tc := range []struct {
		rate    string
		shaping map[string]interface{}
		mtu     int
		want    int
	}{
		// The fork's own figure for a serial: 27160 bytes, 19 frames.
		{"1544kbit", map[string]interface{}{"qdisc": "netem", "loss": "1%"}, 1450, 19},
		{"1544kbit", map[string]interface{}{"qdisc": "netem", "delay": "100ms"}, 1450, 32},
		{"1544kbit", map[string]interface{}{"qdisc": "netem", "delay": "80ms", "jitter": "20ms"}, 1450, 32},
		// The slower of the two rates sizes it.
		{"100mbit", map[string]interface{}{"qdisc": "netem", "rate": "1544kbit"}, 1450, 19},
		{"100mbit", map[string]interface{}{"qdisc": "netem"}, 1450, 863},
	} {
		if got := netemLimitUnder(tc.rate, tc.shaping, tc.mtu); got != tc.want {
			t.Errorf("%s %v: got %d, want %d", tc.rate, tc.shaping, got, tc.want)
		}
	}
	// Under a fast cable a long delay holds more than netem's own 1000.
	netem := map[string]interface{}{"qdisc": "netem", "delay": "150ms"}
	if got := queueUnderLink(netem, "100mbit", 1450); got["limit"] != int64(2144) {
		t.Errorf("a long delay under a fastethernet: %v", got)
	}
	if got := netemLimitUnder("10gbit", map[string]interface{}{"delay": "60000ms"}, 1450); got != tcMaxLimit {
		t.Errorf("bounded by what a limit may be: %d", got)
	}
	if got := queueUnderLink(map[string]interface{}{"qdisc": "netem", "limit": int64(5)}, "1544kbit", 1450); got["limit"] != int64(5) {
		t.Errorf("a limit asked for is kept: %v", got)
	}
	if got := queueUnderLink(map[string]interface{}{"qdisc": "tbf", "rate": "1mbit"}, "1544kbit", 1450); got["limit"] != nil {
		t.Errorf("a tbf has its latency: %v", got)
	}
	if netem["limit"] != nil {
		t.Error("the declaration from the history must not change")
	}
	// A limit the user gave that differs from the computed one is shown.
	link := map[string]interface{}{MeshnetLinkRateField: "1544kbit", "mtu": int64(1450)}
	if got := asAsked(link, map[string]interface{}{"qdisc": "netem", "limit": int64(50)}); got["limit"] != int64(50) {
		t.Errorf("the user's limit: %v", got)
	}
}

// A netem with a rate of its own is sized to it with no kind on the link,
// and reads back as asked.
func TestNetemLimitByItsOwnRate(t *testing.T) {
	slow := map[string]interface{}{"qdisc": "netem", "delay": "4ms", "rate": "50kbit"}
	got := queueUnderLink(slow, "", 1450)
	if got["limit"] != int64(19) || slow["limit"] != nil {
		t.Errorf("a slow rate: %v, the declaration %v", got, slow)
	}
	if got := queueUnderLink(map[string]interface{}{"qdisc": "netem", "delay": "100ms", "rate": "100mbit"}, "", 1450); got["limit"] != int64(1717) {
		t.Errorf("a fast rate and a long delay: %v", got)
	}
	for name, s := range map[string]map[string]interface{}{
		"no rate and no kind":   {"qdisc": "netem", "delay": "30ms"},
		"a limit asked for":     {"qdisc": "netem", "rate": "1mbit", "limit": int64(700)},
		"a tbf has its latency": {"qdisc": "tbf", "rate": "1mbit"},
	} {
		if out := queueUnderLink(s, "", 1450); !reflect.DeepEqual(out, s) {
			t.Errorf("%s: left as it is, got %v", name, out)
		}
	}
	link := map[string]interface{}{"mtu": int64(1450)}
	if back := asAsked(link, got); back["limit"] != nil || back["rate"] != "50kbit" {
		t.Errorf("the limit KubeNDT gave is not shown: %v", back)
	}
	if back := asAsked(link, map[string]interface{}{"qdisc": "netem", "rate": "50kbit", "limit": int64(50)}); back["limit"] != int64(50) {
		t.Errorf("the user's own is: %v", back)
	}
	// The pod's command and the declaration size alike.
	args, _, err := netemShaping(&types.TCParamEntry{Delay: "4ms", Rate: "50kbit"})
	if err != nil || args[len(args)-1] != "19" {
		t.Errorf("the pod's netem: %v %v", args, err)
	}
}

func TestShapingAboveLinks(t *testing.T) {
	op := func(typ, iface, rate string) PersistedDriverOperation {
		a := types.ActionEntry{Type: typ, Iface: iface}
		if typ == "add_qdisc" {
			a.TCParams = &types.TCParamEntry{Qdisc: "tbf", Rate: rate}
		}
		return PersistedDriverOperation{ActionType: typ, Action: a}
	}
	attrs := map[string]LinkAttrs{"a-0/eth1": {Kind: "fastethernet"}, "b-0/eth1": {Kind: "fastethernet"}, "a-0/eth2": {Kind: "radio"}, "c-0/eth1": {}}
	histories := map[string][]PersistedDriverOperation{
		"a-0": {op("add_qdisc", "eth1", "500Mbit"), op("add_qdisc", "eth2", "1gbit")},
		"b-0": {op("add_qdisc", "eth1", "50mbit")},
		"c-0": {op("add_qdisc", "eth1", "1gbit")},
		"d-0": {op("add_qdisc", "eth1", "1gbit"), op("del_qdisc", "eth1", "")},
	}
	attrs["d-0/eth1"] = LinkAttrs{Kind: "ethernet"}
	got := shapingAboveLinks(attrs, histories, nil)
	if len(got) != 1 || got[0].Node != "a-0" || got[0].Kind != "shaping_above_link" || !strings.Contains(got[0].Detail, "a-0:eth1 asks 500mbit, the link is fastethernet and carries 100mbit") {
		t.Errorf("got %+v", got)
	}
	if got := shapingAboveLinks(attrs, histories, map[string]bool{"b-0/eth1": true}); len(got) != 0 {
		t.Errorf("an end not asked about: %+v", got)
	}
}
