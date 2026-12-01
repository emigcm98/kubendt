package helpers

import (
	"reflect"
	"strings"
	"testing"

	"kubendt/types"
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
		if k.Stroke != "solid" && k.Stroke != "serial" && k.Stroke != "wireless" {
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
