package helpers

import (
	"context"
	"fmt"

	"kubendt/types"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// ModifyChange is what a modify asks for, its scale section already planned.
type ModifyChange struct {
	DeleteNodes []string
	DeleteLinks []types.LinkSpec
	Scale       []ScalePlan
	AddNodes    []types.NodeSpec
	AddLinks    []types.LinkSpec
}

// CheckModify runs every check of a modify before any of its phases writes.
// The add is checked against the lab as the delete and the scale leave it, so
// one request may free an interface and use it again. The added nodes come
// back with their type, driver and replicas filled in.
func CheckModify(namespace string, change ModifyChange, existing []types.NodeSpec) error {
	deleted, err := nodesToDelete(change.DeleteNodes, existing)
	if err != nil {
		return err
	}
	if err := ValidateLinksForModify(change.DeleteLinks, existing); err != nil {
		return fmt.Errorf("VALIDATION:%s", err.Error())
	}

	kept := make([]types.NodeSpec, 0, len(existing))
	for _, n := range ApplyEffectiveReplicasToNodes(existing, change.Scale) {
		if _, gone := deleted[n.Name]; !gone {
			kept = append(kept, n)
		}
	}
	if err := prepareAddedNodes(change.AddNodes, kept); err != nil {
		return err
	}
	after := append(kept, change.AddNodes...)
	if err := ValidateLinksForModify(change.AddLinks, after); err != nil {
		return fmt.Errorf("VALIDATION:%s", err.Error())
	}
	if err := ValidateLinkInterfaceNamesForDrivers(change.AddLinks, after); err != nil {
		return fmt.Errorf("VALIDATION:%s", err.Error())
	}
	if len(change.DeleteLinks) == 0 && len(change.AddLinks) == 0 {
		return nil
	}

	// Of the whole cluster, since a link's uid is unique across namespaces.
	list, err := allTopologies().List(context.TODO(), metav1.ListOptions{})
	if err != nil {
		return fmt.Errorf("could not list topologies to check the modify: %w", err)
	}
	var here, elsewhere []unstructured.Unstructured
	for _, item := range list.Items {
		if item.GetNamespace() == namespace {
			here = append(here, item)
		} else {
			elsewhere = append(elsewhere, item)
		}
	}
	if err := checkLinksDeclared(here, change.DeleteLinks, existing); err != nil {
		return fmt.Errorf("VALIDATION:%s", err.Error())
	}

	here = topologiesAfter(here, change.DeleteLinks, podsWithoutTopology(existing, deleted, change.Scale), existing)
	if err := checkExternalLabels(here, change.AddLinks); err != nil {
		return fmt.Errorf("VALIDATION:%s", err.Error())
	}
	pods := make(map[string]struct{}, len(here))
	for i := range here {
		pods[here[i].GetName()] = struct{}{}
	}
	claimed := claimedInterfaces(here, pods)
	for pod, intfs := range staleInterfaces(halfDeclaredIn(here, change.AddLinks, after)) {
		for intf := range intfs {
			delete(claimed[pod], intf)
		}
	}
	if err := checkInterfaceConflicts(change.AddLinks, after, claimed); err != nil {
		return fmt.Errorf("VALIDATION:%s", err.Error())
	}
	_, err = checkLinkUIDs(namespace, change.AddLinks, usedLinkUIDs(append(elsewhere, here...)))
	return err
}

// podsWithoutTopology is the pods whose Topology does not count for the add:
// the ones that go, and the replicas about to be made, where one could only be
// what a scale-up that stopped halfway left and the next writes again.
func podsWithoutTopology(existing []types.NodeSpec, deleted map[string]struct{}, scale []ScalePlan) map[string]struct{} {
	out := map[string]struct{}{}
	add := func(name string, from, to int) {
		for i := from; i < to; i++ {
			out[fmt.Sprintf("%s-%d", name, i)] = struct{}{}
		}
	}
	for _, n := range existing {
		if _, gone := deleted[n.Name]; gone {
			add(n.Name, 0, max(n.Replicas, 1))
		}
	}
	for _, p := range scale {
		add(p.Node.Name, min(p.CurrentReplicas, p.NewReplicas), max(p.CurrentReplicas, p.NewReplicas))
	}
	return out
}

// topologiesAfter is a copy of a namespace's Topologies without the deleted
// links, the pods in gone and every link to them.
func topologiesAfter(items []unstructured.Unstructured, deleteLinks []types.LinkSpec, gone map[string]struct{}, nodes []types.NodeSpec) []unstructured.Unstructured {
	removed := map[string]map[string]bool{}
	for pod, entries := range buildPerPodLinkEntries(deleteLinks, nodes) {
		removed[pod] = map[string]bool{}
		for _, entry := range entries {
			removed[pod][topologyLinkKeyForModify(entry)] = true
		}
	}
	out := make([]unstructured.Unstructured, 0, len(items))
	for i := range items {
		pod := items[i].GetName()
		if _, ok := gone[pod]; ok {
			continue
		}
		obj := items[i].DeepCopy()
		links, _, _ := unstructured.NestedSlice(obj.Object, "spec", "links")
		left := make([]interface{}, 0, len(links))
		for _, item := range links {
			if link, ok := item.(map[string]interface{}); ok {
				if _, toGone := gone[fmt.Sprintf("%v", link["peer_pod"])]; toGone || removed[pod][topologyLinkKeyForModify(link)] {
					continue
				}
			}
			left = append(left, item)
		}
		_ = unstructured.SetNestedSlice(obj.Object, left, "spec", "links")
		out = append(out, *obj)
	}
	return out
}
