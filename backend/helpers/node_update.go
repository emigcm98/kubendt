package helpers

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"kubendt/applog"
	drivers_registry "kubendt/drivers/registry"
	"kubendt/types"

	appsv1 "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/util/retry"
)

// NodeUpdate is an entry of a modify's update.nodes: a node by its name and
// the fields to change. A field left out stays as it is, and one given
// replaces the whole of what it was, so an empty one clears it.
type NodeUpdate struct {
	types.NodeSpec
	given givenFields
}

func (u *NodeUpdate) UnmarshalJSON(data []byte) (err error) {
	u.given, err = decodeGiven(data, &u.NodeSpec)
	return err
}

func (u NodeUpdate) MarshalJSON() ([]byte, error) { return encodeGiven(u.NodeSpec, u.given) }

// NodeChange is a node a modify updates, as it is and as it is to be.
type NodeChange struct {
	Before, After types.NodeSpec
	// Changed is the fields that differ, as the node's JSON calls them.
	Changed []string
	// Recreate says its pods have to be made again. An icon or a port to
	// open is not in them.
	Recreate bool
	// Failure is why the node did not come up as updated and went back.
	Failure error
	Logs    []types.PodLogTail

	written  bool
	template v1.PodTemplateSpec
	notes    map[string]string
}

// NewDriver says whether the node has another driver after the update, which
// what was configured with the old one does not outlive.
func (c *NodeChange) NewDriver() bool {
	was, _ := drivers_registry.Canonical(c.Before.Driver)
	return was != c.After.Driver
}

// why says what makes the node's pods be made again.
func (c *NodeChange) why() string {
	if len(c.Changed) == 0 {
		return "a change of the node was left half done"
	}
	return "the node changes: " + strings.Join(c.Changed, ", ")
}

// Pods is the node's pods, nodes giving its replicas.
func (c *NodeChange) Pods(nodes []types.NodeSpec) []string {
	for _, n := range nodes {
		if n.Name == c.After.Name {
			return PodNamesForNodes([]types.NodeSpec{n})
		}
	}
	return nil
}

// PlanNodeUpdates checks a modify's update against the nodes of the namespace
// and says what it changes. A node that already is as asked is left out.
func PlanNodeUpdates(namespace string, updates []NodeUpdate, scale []types.ScaleSpec, deleted map[string]struct{}) ([]*NodeChange, []types.Warning, error) {
	if len(updates) == 0 {
		return nil, nil, nil
	}
	nodes, err := readNodes(namespace)
	if err != nil {
		return nil, nil, err
	}
	byName := make(map[string]types.NodeSpec, len(nodes))
	for _, n := range nodes {
		byName[n.Name] = n
	}
	replicas := map[string]int{}
	for _, s := range scale {
		replicas[strings.TrimSpace(s.Name)] = s.Replicas
	}

	var changes []*NodeChange
	after := make([]types.NodeSpec, 0, len(updates))
	seen := map[string]bool{}
	for i, u := range updates {
		before, ok := byName[u.Name]
		_, goes := deleted[u.Name]
		switch {
		case strings.TrimSpace(u.Name) == "":
			return nil, nil, fmt.Errorf("VALIDATION:update.nodes[%d]: missing 'name'", i)
		case !ok:
			return nil, nil, fmt.Errorf("VALIDATION:update.nodes: node '%s' does not exist in the namespace", u.Name)
		case seen[u.Name]:
			return nil, nil, fmt.Errorf("VALIDATION:update.nodes: duplicate entry for node '%s'", u.Name)
		case goes:
			return nil, nil, fmt.Errorf("VALIDATION:update.nodes: node '%s' is also in delete.nodes; use one or the other", u.Name)
		}
		seen[u.Name] = true

		node := overlay(before, u.NodeSpec, u.given)
		count := before.Replicas
		if n, scaled := replicas[u.Name]; scaled {
			count = n
		}
		if u.given.names("replicas") && u.Replicas != count {
			return nil, nil, fmt.Errorf("VALIDATION:update.nodes: node '%s' has %d replica(s); 'scale' changes how many", u.Name, before.Replicas)
		}
		node.Replicas = before.Replicas
		if u.given.names("driver") && !u.given.names("type") {
			node.Type = ""
		}
		if err := NormalizeTerminationGracePeriod(&node); err != nil {
			return nil, nil, fmt.Errorf("VALIDATION:%s", err.Error())
		}
		if node.Expose, err = NormalizeExpose(node.Expose); err != nil {
			return nil, nil, fmt.Errorf("VALIDATION:node '%s': %s", node.Name, err.Error())
		}
		after = append(after, node)
	}

	warnings, err := ResolveDriversForNodes(after)
	if err == nil {
		err = ValidateNodeInputs(namespace, after)
	}
	if err == nil {
		err = ValidateNodePlacement(after)
	}
	if err != nil {
		return nil, nil, fmt.Errorf("VALIDATION:%s", err.Error())
	}

	outdated, err := outdatedNodes(namespace)
	if err != nil {
		return nil, nil, err
	}
	for _, node := range after {
		c := &NodeChange{Before: byName[node.Name], After: node, Changed: changedFields(namespace, byName[node.Name], node)}
		c.Recreate = outdated[node.Name] || slices.ContainsFunc(c.Changed, func(field string) bool { return field != "icon" && field != "expose" })
		if c.Recreate || len(c.Changed) > 0 {
			changes = append(changes, c)
		}
	}
	return changes, warnings, nil
}

// changedFields names what differs between two versions of a node, as its JSON
// calls it. Two ways of saying the same are no difference, and the replicas
// are not looked at: they are scale's.
func changedFields(namespace string, a, b types.NodeSpec) []string {
	plain := func(n types.NodeSpec) types.NodeSpec {
		_ = NormalizeTerminationGracePeriod(&n)
		n.Driver, _ = drivers_registry.Canonical(n.Driver)
		// What a node gets anyway, whether its topology says so or not.
		n.ShellMode = nodeShellMode(n)
		n.Privileged = n.Privileged || runsPrivileged(n, len(ResolveEffectiveDevicesForNode(n)))
		n.Devices = slices.DeleteFunc(slices.Clone(n.Devices), func(d types.DeviceSpec) bool { return slices.Contains(DriverDevices(n.Driver), d.Path) })
		// The driver says the type.
		n.Type, n.Replicas = "", 0
		if expose, err := NormalizeExpose(n.Expose); err == nil {
			n.Expose = expose
		}
		// A file marked as sensitive stays so whoever mounts it.
		mounts := make([]types.MountSpec, 0, len(n.Mounts))
		for _, m := range n.Mounts {
			meta, _ := GetFileMeta(namespace, m.File)
			mounts = append(mounts, types.MountSpec{File: m.File, MountTo: m.MountTo, Sensitive: m.Sensitive || meta.Sensitive})
		}
		n.Mounts = mounts
		return n
	}
	x, y := reflect.ValueOf(plain(a)), reflect.ValueOf(plain(b))
	var changed []string
	for i := range x.NumField() {
		name, p, q := jsonName(x.Type().Field(i)), x.Field(i), y.Field(i)
		if name == "" || name == "name" {
			continue
		}
		// Empty and not given are the same.
		if (p.Kind() == reflect.Map || p.Kind() == reflect.Slice) && p.Len() == 0 && q.Len() == 0 {
			continue
		}
		if !reflect.DeepEqual(p.Interface(), q.Interface()) {
			changed = append(changed, name)
		}
	}
	return changed
}

// outdatedNodes names the nodes with a pod that is not of its StatefulSet's
// last template: an update that stopped before it recreated them, which the
// same request sent again has to finish.
func outdatedNodes(namespace string) (map[string]bool, error) {
	sets, err := nodeStatefulSets(namespace).List(context.TODO(), metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("could not list the StatefulSets: %w", err)
	}
	pods, err := statePods(namespace).List(context.TODO(), metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("could not list the pods: %w", err)
	}
	last := map[string]string{}
	for i := range sets.Items {
		last[sets.Items[i].Name] = sets.Items[i].Status.UpdateRevision
	}
	out := map[string]bool{}
	for i := range pods.Items {
		labels := pods.Items[i].Labels
		if want, got := last[labels["app"]], labels[appsv1.ControllerRevisionHashLabelKey]; want != "" && got != "" && want != got {
			out[labels["app"]] = true
		}
	}
	return out, nil
}

// NodesAfterUpdates is the nodes with the updates on them.
func NodesAfterUpdates(nodes []types.NodeSpec, changes []*NodeChange) []types.NodeSpec {
	out := slices.Clone(nodes)
	for i := range out {
		for _, c := range changes {
			if c.After.Name == out[i].Name {
				replicas := out[i].Replicas
				out[i] = c.After
				out[i].Replicas = replicas
			}
		}
	}
	return out
}

// WriteNodeUpdates writes the updated nodes on their StatefulSets. No pod is
// recreated: that is the modify's, once with the ones its links ask for.
// links are the ones the nodes end with.
func WriteNodeUpdates(namespace string, changes []*NodeChange, links []types.LinkSpec) ([]types.Warning, error) {
	var nodes []types.NodeSpec
	for _, c := range changes {
		if c.Recreate {
			nodes = append(nodes, c.After)
		}
	}
	mounts, warnings, err := PrepareMounts(namespace, nodes)
	if err != nil {
		return nil, err
	}
	for _, c := range changes {
		name := c.After.Name
		want := networkStatefulSet(namespace, name+"-env", c.After, mounts[name], links)
		if c.Recreate {
			if err := CreateEnvConfigMapFromNode(namespace, c.After); err != nil {
				return nil, err
			}
			c.written = true
		}
		err := rewriteStatefulSet(namespace, name, func(sts *appsv1.StatefulSet) {
			c.template, c.notes = *sts.Spec.Template.DeepCopy(), nodeNotes(sts.Annotations)
			setNodeNotes(sts, nodeNotes(want.Annotations))
			if c.Recreate {
				sts.Spec.Template = want.Spec.Template
			}
		})
		if err != nil {
			return nil, fmt.Errorf("could not update node %s: %w", name, err)
		}
	}
	return warnings, nil
}

// nodeNotes is what a StatefulSet's annotations say of the node.
func nodeNotes(annotations map[string]string) map[string]string {
	out := map[string]string{}
	for _, key := range []string{DeclaredAnnotation, NodeIconAnnotation, ExposeAnnotation} {
		if v, ok := annotations[key]; ok {
			out[key] = v
		}
	}
	return out
}

func setNodeNotes(sts *appsv1.StatefulSet, notes map[string]string) {
	if sts.Annotations == nil {
		sts.Annotations = map[string]string{}
	}
	for _, key := range []string{DeclaredAnnotation, NodeIconAnnotation, ExposeAnnotation} {
		if v, ok := notes[key]; ok {
			sts.Annotations[key] = v
		} else {
			delete(sts.Annotations, key)
		}
	}
}

// templateSeenTimeout is how long the StatefulSet controller gets to read a
// new template. A pod deleted before it has comes back from the old one.
const templateSeenTimeout = 15 * time.Second

// rewriteStatefulSet changes a node's StatefulSet and waits for the controller
// to have read it. Its pods are left to whoever asked: the default strategy
// recreates them one by one, and never one that broke with the last template.
func rewriteStatefulSet(namespace, name string, change func(*appsv1.StatefulSet)) error {
	var generation int64
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		sts, err := nodeStatefulSets(namespace).Get(context.TODO(), name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		change(sts)
		sts.Spec.UpdateStrategy = appsv1.StatefulSetUpdateStrategy{Type: appsv1.OnDeleteStatefulSetStrategyType}
		if sts, err = nodeStatefulSets(namespace).Update(context.TODO(), sts, metav1.UpdateOptions{}); err == nil {
			generation = sts.Generation
		}
		return err
	})
	if err != nil {
		return err
	}
	for deadline := time.Now().Add(templateSeenTimeout); ; time.Sleep(100 * time.Millisecond) {
		sts, err := nodeStatefulSets(namespace).Get(context.TODO(), name, metav1.GetOptions{})
		if err == nil && sts.Status.ObservedGeneration >= generation {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the StatefulSet controller did not read the change in %s", templateSeenTimeout)
		}
	}
}

// UndoNodeUpdates puts back what the nodes were, on their StatefulSets alone.
func UndoNodeUpdates(namespace string, changes []*NodeChange) error {
	var errs []error
	for _, c := range changes {
		if !c.written && c.notes == nil {
			continue
		}
		var err error
		if c.written {
			err = CreateEnvConfigMapFromNode(namespace, c.Before)
		}
		if c.notes != nil {
			err = errors.Join(err, rewriteStatefulSet(namespace, c.After.Name, func(sts *appsv1.StatefulSet) {
				sts.Spec.Template = c.template
				setNodeNotes(sts, c.notes)
			}))
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("could not put node %s back as it was: %w", c.After.Name, err))
			continue
		}
		c.written, c.notes = false, nil
	}
	return errors.Join(errs...)
}

// WaitForModify waits for the pods a modify made or recreated. An updated node
// whose pods do not come up goes back to what it was once every other wait is
// over, and says why in its Failure. The error is for a pod with no way back.
func WaitForModify(namespace string, pods []string, changes []*NodeChange, nodes []types.NodeSpec, since time.Time, forkPath bool) (map[string]*types.PodTimeline, error) {
	timelines := map[string]*types.PodTimeline{}
	var mu sync.Mutex
	wait := func(names []string) error {
		if len(names) == 0 {
			return nil
		}
		seen, err := WaitForPodsReadyTimeline(namespace, names, since)
		mu.Lock()
		defer mu.Unlock()
		for pod, tl := range seen {
			timelines[pod] = tl
		}
		return err
	}
	each := func(changes []*NodeChange, do func(*NodeChange)) {
		var wg sync.WaitGroup
		for _, c := range changes {
			wg.Go(func() { do(c) })
		}
		wg.Wait()
	}

	rest := slices.Clone(pods)
	var updated []*NodeChange
	for _, c := range changes {
		if c.Recreate {
			updated = append(updated, c)
			own := c.Pods(nodes)
			rest = slices.DeleteFunc(rest, func(p string) bool { return slices.Contains(own, p) })
		}
	}
	var restErr error
	var wg sync.WaitGroup
	wg.Go(func() { restErr = wait(rest) })
	each(updated, func(c *NodeChange) {
		own := c.Pods(nodes)
		if c.Failure = wait(own); c.Failure == nil {
			if finished, _ := ExitedPods(namespace, own, since); len(finished) > 0 {
				c.Failure = ExitedPodsError(finished)
			}
		}
		if c.Failure != nil {
			c.Logs = UnreadyPodLogs(namespace, own)
		}
	})
	wg.Wait()

	failed := slices.DeleteFunc(slices.Clone(updated), func(c *NodeChange) bool { return c.Failure == nil })
	if len(failed) == 0 {
		return timelines, restErr
	}
	for _, c := range failed {
		applog.Errorf("Modify: node %s/%s did not come up as updated, putting it back as it was: %v", namespace, c.After.Name, c.Failure)
	}
	err := canGoBack(namespace, failed)
	if err == nil {
		err = UndoNodeUpdates(namespace, failed)
	}
	if err != nil {
		return timelines, errors.Join(FailedUpdatesError(changes), err, restErr)
	}
	if back, err := GetExistingNodes(namespace); err != nil {
		applog.Warnf("Modify: could not read the nodes of %s back: %v", namespace, err)
	} else if err := UpdateIfaceCountsConfigMap(namespace, back); err != nil {
		applog.Warnf("Modify: could not update the interface counts of %s: %v", namespace, err)
	}
	for _, c := range failed {
		for _, pod := range c.Pods(nodes) {
			if err := RestartPod(namespace, pod, forkPath); err != nil && !errors.Is(err, ErrPodNotFound) {
				return timelines, errors.Join(FailedUpdatesError(changes), err, restErr)
			}
		}
	}
	back := make([]error, len(failed))
	each(failed, func(c *NodeChange) {
		if err := wait(c.Pods(nodes)); err != nil {
			back[slices.Index(failed, c)] = fmt.Errorf("node '%s' did not come back as it was either: %w", c.After.Name, err)
		}
	})
	if err := errors.Join(back...); err != nil {
		return timelines, errors.Join(FailedUpdatesError(changes), err, restErr)
	}
	return timelines, restErr
}

// canGoBack says whether the nodes' links still fit the drivers they had: the
// same modify may have renamed them for the new ones.
func canGoBack(namespace string, changes []*NodeChange) error {
	if !slices.ContainsFunc(changes, (*NodeChange).NewDriver) {
		return nil
	}
	list, err := stateTopologies(namespace).List(context.TODO(), metav1.ListOptions{})
	if err != nil {
		return fmt.Errorf("could not list the Topologies of %s: %w", namespace, err)
	}
	for _, c := range changes {
		if err := linksFitDriver(list.Items, c.Before); err != nil && c.NewDriver() {
			return fmt.Errorf("node '%s' cannot go back to %s: %w", c.After.Name, c.Before.Driver, err)
		}
	}
	return nil
}

// FailedUpdatesError says which nodes did not come up as updated and why, nil
// when every update holds.
func FailedUpdatesError(changes []*NodeChange) error {
	var errs []error
	for _, c := range changes {
		if c.Failure != nil {
			errs = append(errs, fmt.Errorf("node '%s' did not come up as updated: %w", c.After.Name, c.Failure))
		}
	}
	return errors.Join(errs...)
}

// DropOldConfiguration empties the history of the pods of each node that has
// another driver now. The shaping of its links stays, it is the links' own.
func DropOldConfiguration(namespace string, changes []*NodeChange, nodes []types.NodeSpec) []types.Warning {
	var warnings []types.Warning
	for _, c := range changes {
		if c.Failure != nil || !c.NewDriver() {
			continue
		}
		for _, pod := range c.Pods(nodes) {
			dropped, err := dropConfiguration(namespace, pod)
			switch {
			case err != nil:
				applog.Warnf("Modify: could not drop the configuration of %s/%s: %v", namespace, pod, err)
				warnings = append(warnings, types.Warning{Node: pod, Kind: "configuration_not_dropped",
					Detail: fmt.Sprintf("what was configured with %s is still in its history: %v", c.Before.Driver, err)})
			case dropped > 0:
				warnings = append(warnings, types.Warning{Node: pod, Kind: "configuration_dropped",
					Detail: fmt.Sprintf("%d operation(s) configured with %s went with it, %s starts with none", dropped, c.Before.Driver, c.After.Driver)})
			}
		}
	}
	return warnings
}

func dropConfiguration(namespace, pod string) (int, error) {
	h, err := OpenPodHistory(namespace, pod)
	if err != nil || len(h.Operations()) == 0 {
		return 0, err
	}
	ends, err := GetTopologyInterfaceSetForPod(namespace, pod)
	if err != nil {
		return 0, err
	}
	dropped := configurationOf(h.Operations(), ends)
	for _, op := range dropped {
		h.Delete(op.ID)
	}
	return len(dropped), h.Commit()
}

// configurationOf is the operations of a history that are of the node and its
// driver: all but the shaping of its links, whose interfaces are ends.
func configurationOf(ops []PersistedDriverOperation, ends map[string]bool) []PersistedDriverOperation {
	var out []PersistedDriverOperation
	for _, op := range ops {
		if a := opAction(op); !isQdiscAction(a.Type) || !ends[a.Iface] {
			out = append(out, op)
		}
	}
	return out
}

// SettleNodeUpdates finishes the updates that hold: the ports they add are
// opened on every pod of their nodes, the ones they take away closed, and the
// mounts they leave collected.
func SettleNodeUpdates(namespace string, changes []*NodeChange, nodes []types.NodeSpec) error {
	var errs []error
	for _, c := range changes {
		if c.Failure != nil {
			continue
		}
		for _, pod := range c.Pods(nodes) {
			for _, e := range portsBeyond(c.Before.Expose, c.After.Expose) {
				errs = append(errs, UnexposePort(namespace, pod, e.Port, e.Protocol))
			}
			for _, e := range c.OpenedPorts() {
				_, err := ExposePort(namespace, pod, e.Port, e.Protocol)
				errs = append(errs, err)
			}
		}
		if c.Recreate {
			dropLeftMounts(namespace, c.template.Spec)
		}
	}
	return errors.Join(errs...)
}

// OpenedPorts is the ports the node declares after the update and not before.
func (c *NodeChange) OpenedPorts() []types.ExposeSpec {
	return portsBeyond(c.After.Expose, c.Before.Expose)
}

func portsBeyond(ports, others []types.ExposeSpec) []types.ExposeSpec {
	return slices.DeleteFunc(slices.Clone(ports), func(e types.ExposeSpec) bool { return slices.Contains(others, e) })
}
