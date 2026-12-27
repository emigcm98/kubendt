package helpers

import (
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func TestAddLinkTexts(t *testing.T) {
	for _, tt := range []struct {
		name, before string
		add          map[string]string
		want         string
	}{
		{"kept beside the deployed ones", `{"11":"WAN"}`, map[string]string{"22": "LAN"}, `{"11":"WAN","22":"LAN"}`},
		{"over one that does not parse", `{"11":`, map[string]string{"22": "LAN"}, `{"22":"LAN"}`},
		{"on a Topology with none", "", map[string]string{"7": "LAN"}, `{"7":"LAN"}`},
		{"none to add", `{"11":"WAN"}`, nil, `{"11":"WAN"}`},
	} {
		obj := &unstructured.Unstructured{Object: map[string]interface{}{}}
		obj.SetAnnotations(map[string]string{"other": "x"})
		if tt.before != "" {
			obj.SetAnnotations(map[string]string{linkNamesAnnotation: tt.before, "other": "x"})
		}
		addLinkTexts(obj, linkNamesAnnotation, tt.add)
		if got := obj.GetAnnotations(); got[linkNamesAnnotation] != tt.want || got["other"] != "x" {
			t.Errorf("%s: %v", tt.name, got)
		}
	}
	bare := &unstructured.Unstructured{Object: map[string]interface{}{}}
	if addLinkTexts(bare, linkNamesAnnotation, nil); bare.GetAnnotations() != nil {
		t.Errorf("nothing to add left annotations: %v", bare.GetAnnotations())
	}
}

func TestDropStaleLinkTexts(t *testing.T) {
	obj := topologyCR("lab", "r1-0", crLink(11, "eth1", "h1-0", "eth1"), crLink(12, "eth2", "localhost", "ens18"))
	obj.SetAnnotations(map[string]string{linkNamesAnnotation: `{"11":"WAN","99":"gone"}`, uplinkLabelsAnnotation: `{"98":"Campus"}`})
	dropStaleLinkTexts(obj)
	a := obj.GetAnnotations()
	if _, there := a[uplinkLabelsAnnotation]; there || a[linkNamesAnnotation] != `{"11":"WAN"}` {
		t.Errorf("annotations %v", a)
	}
}
