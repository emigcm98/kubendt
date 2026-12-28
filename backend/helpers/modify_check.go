package helpers

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"kubendt/applog"
	"kubendt/kubeclient"
	"kubendt/types"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// ModifyChange is what a modify asks for, its scale section already planned.
type ModifyChange struct {
	DeleteNodes []string
	DeleteLinks []types.LinkSpec
	Update      []*NodeChange
	Scale       []ScalePlan
	AddNodes    []types.NodeSpec
	AddLinks    []types.LinkSpec
}

// CheckModify runs every check of a modify before any of its phases writes.
// The add is checked against the lab as the delete, the update and the scale
// leave it, so one request may free an interface and use it again. The added
// nodes come back with their type, driver and replicas filled in.
func CheckModify(namespace string, change ModifyChange, existing []types.NodeSpec) error {
	deleted, err := nodesToDelete(change.DeleteNodes, existing)
	if err != nil {
		return err
	}
	if err := ValidateLinksForModify(change.DeleteLinks, existing); err != nil {
		return fmt.Errorf("VALIDATION:%s", err.Error())
	}

	kept := change.keptNodes(existing, deleted)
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
	renames := slices.ContainsFunc(change.Update, (*NodeChange).NewDriver)
	if len(change.DeleteLinks) == 0 && len(change.AddLinks) == 0 && !renames {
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

	here = topologiesAfter(here, change.DeleteLinks, podsWithoutTopology(existing, deleted, change), existing)
	for _, c := range change.Update {
		if err := linksFitDriver(here, c.After); err != nil && c.NewDriver() {
			return fmt.Errorf("VALIDATION:%w; delete the link and add it with a name of %s in the same request", err, c.After.Driver)
		}
	}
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

// linksFitDriver checks the names of the link ends a node keeps against the
// rules of its driver.
func linksFitDriver(items []unstructured.Unstructured, node types.NodeSpec) error {
	for i := range items {
		if base, _, ok := SplitIndexedPodName(items[i].GetName()); !ok || base != node.Name {
			continue
		}
		links, _, _ := unstructured.NestedSlice(items[i].Object, "spec", "links")
		for _, item := range links {
			link, ok := item.(map[string]interface{})
			if !ok {
				continue
			}
			if err := ValidateInterfaceNameForDriver(fmt.Sprintf("%v", link["local_intf"]), node.Driver); err != nil {
				return fmt.Errorf("a link of '%s' does not fit its driver: %w", items[i].GetName(), err)
			}
		}
	}
	return nil
}

// keptNodes is the nodes the lab had as the delete, the update and the scale
// leave them.
func (m ModifyChange) keptNodes(existing []types.NodeSpec, deleted map[string]struct{}) []types.NodeSpec {
	kept := make([]types.NodeSpec, 0, len(existing))
	for _, n := range ApplyEffectiveReplicasToNodes(NodesAfterUpdates(existing, m.Update), m.Scale) {
		if _, gone := deleted[n.Name]; !gone {
			kept = append(kept, n)
		}
	}
	return kept
}

// podsWithoutTopology is the pods whose Topology does not count for the add:
// the ones that go, and the ones about to be made, where one could only be
// what a modify that stopped halfway left (see DropLeftovers).
func podsWithoutTopology(existing []types.NodeSpec, deleted map[string]struct{}, change ModifyChange) map[string]struct{} {
	out := podsGoing(existing, deleted, change.Scale)
	maps.Copy(out, podsToMake(change.Scale, change.AddNodes))
	return out
}

// podsToMake is the replicas a scale brings and the pods of the added nodes.
func podsToMake(scale []ScalePlan, added []types.NodeSpec) map[string]struct{} {
	out := map[string]struct{}{}
	for _, p := range scale {
		addPods(out, p.Node.Name, p.CurrentReplicas, p.NewReplicas)
	}
	for _, n := range added {
		addPods(out, n.Name, 0, max(n.Replicas, 1))
	}
	return out
}

// DropLeftovers takes away what a modify that stopped halfway left of the pods
// this one makes: their Topologies and the other end of their links, whose uid
// is not the one they get now.
func DropLeftovers(namespace string, scale []ScalePlan, added []types.NodeSpec) error {
	pods := podsToMake(scale, added)
	if len(pods) == 0 {
		return nil
	}
	if _, err := RemoveLinksReferencingDeletedPods(namespace, pods); err != nil {
		return err
	}
	topologies := kubeclient.DynamicClient.Resource(TopologyGVR).Namespace(namespace)
	list, err := topologies.List(context.TODO(), metav1.ListOptions{})
	if err != nil {
		return fmt.Errorf("error listing topologies: %w", err)
	}
	for i := range list.Items {
		name := list.Items[i].GetName()
		if _, stale := pods[name]; !stale {
			continue
		}
		applog.Infof("Modify in %s: the Topology of %s was left by a modify that did not finish", namespace, name)
		if err := topologies.Delete(context.TODO(), name, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("error deleting the Topology of %s: %w", name, err)
		}
	}
	return nil
}

// podsGoing is the pods of the deleted nodes and the replicas a scale takes.
func podsGoing(existing []types.NodeSpec, deleted map[string]struct{}, scale []ScalePlan) map[string]struct{} {
	out := map[string]struct{}{}
	for _, n := range existing {
		if _, gone := deleted[n.Name]; gone {
			addPods(out, n.Name, 0, max(n.Replicas, 1))
		}
	}
	for _, p := range scale {
		addPods(out, p.Node.Name, p.NewReplicas, p.CurrentReplicas)
	}
	return out
}

// addPods puts in the set the pods of a node from one ordinal to before another.
func addPods(set map[string]struct{}, node string, from, to int) {
	for i := from; i < to; i++ {
		set[fmt.Sprintf("%s-%d", node, i)] = struct{}{}
	}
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
