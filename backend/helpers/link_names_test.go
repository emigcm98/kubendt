package helpers

import (
	"encoding/json"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func TestAddLinkNamesKeepsTheDeployedOnes(t *testing.T) {
	obj := &unstructured.Unstructured{Object: map[string]interface{}{}}
	obj.SetAnnotations(map[string]string{"kubendt/linknames": `{"11":"WAN"}`, "other": "x"})

	if err := addLinkNames(obj, map[string]string{"22": "LAN"}); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	if err := json.Unmarshal([]byte(obj.GetAnnotations()["kubendt/linknames"]), &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got["11"] != "WAN" || got["22"] != "LAN" || obj.GetAnnotations()["other"] != "x" {
		t.Fatalf("names %v, annotations %v", got, obj.GetAnnotations())
	}
}

func TestAddLinkNamesOverABrokenAnnotation(t *testing.T) {
	obj := &unstructured.Unstructured{Object: map[string]interface{}{}}
	obj.SetAnnotations(map[string]string{"kubendt/linknames": `{"11":`})
	if err := addLinkNames(obj, map[string]string{"22": "LAN"}); err != nil {
		t.Fatalf("a broken annotation must not fail the modify: %v", err)
	}
	if got := obj.GetAnnotations()["kubendt/linknames"]; got != `{"22":"LAN"}` {
		t.Fatalf("got %q", got)
	}
}

func TestAddLinkNamesOnATopologyWithoutAnnotations(t *testing.T) {
	obj := &unstructured.Unstructured{Object: map[string]interface{}{}}
	if err := addLinkNames(obj, nil); err != nil || obj.GetAnnotations() != nil {
		t.Fatalf("no names should leave it alone: %v %v", err, obj.GetAnnotations())
	}
	if err := addLinkNames(obj, map[string]string{"7": "LAN"}); err != nil {
		t.Fatal(err)
	}
	if got := obj.GetAnnotations()["kubendt/linknames"]; got != `{"7":"LAN"}` {
		t.Fatalf("got %q", got)
	}
}
