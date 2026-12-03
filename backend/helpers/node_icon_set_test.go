package helpers

import (
	"context"
	"errors"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
	appsv1client "k8s.io/client-go/kubernetes/typed/apps/v1"
)

func TestSetNodeIcon(t *testing.T) {
	node := func(name string, labels map[string]string) *appsv1.StatefulSet {
		return &appsv1.StatefulSet{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "lab"},
			Spec: appsv1.StatefulSetSpec{Template: v1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: labels}}}}
	}
	cs := fake.NewClientset(node("r1", map[string]string{"kubendt/driver": "FRRRouterDriver"}), node("other", nil))
	prev := statefulSets
	statefulSets = func(ns string) appsv1client.StatefulSetInterface { return cs.AppsV1().StatefulSets(ns) }
	t.Cleanup(func() { statefulSets = prev })
	icon := func() (string, bool) {
		sts, err := cs.AppsV1().StatefulSets("lab").Get(context.TODO(), "r1", metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		v, ok := sts.Annotations[NodeIconAnnotation]
		return v, ok
	}

	if err := SetNodeIcon("lab", "r1", "firewall"); err != nil {
		t.Fatal(err)
	}
	if v, _ := icon(); v != "firewall" {
		t.Errorf("the node's icon: %q", v)
	}
	// Empty takes the annotation away: the node is drawn by its type again.
	if err := SetNodeIcon("lab", "r1", ""); err != nil {
		t.Fatal(err)
	}
	if v, ok := icon(); ok {
		t.Errorf("the annotation stayed: %q", v)
	}
	if err := SetNodeIcon("lab", "r1", "teapot"); !errors.Is(err, ErrUnknownIcon) {
		t.Errorf("an icon out of the catalogue: %v", err)
	}
	if err := SetNodeIcon("lab", "gone", "router"); !errors.Is(err, ErrNoSuchNode) {
		t.Errorf("a node the namespace lacks: %v", err)
	}
	if err := SetNodeIcon("lab", "other", "router"); !errors.Is(err, ErrNoSuchNode) {
		t.Errorf("a StatefulSet that is no node of the lab: %v", err)
	}
}
