package helpers

import (
	"fmt"
	"maps"
	"net/netip"
	"slices"
	"strings"

	"kubendt/types"
)

// DiffTopology is the modify that turns the lab of a namespace into the
// topology given, empty when it is that one already. What can change in place
// goes in its update. A link whose addresses, label or ends are others is
// deleted and added. The graph's layout is compared when the topology has one.
func DiffTopology(namespace string, wanted types.DeployRequest) (ModifyRequest, []types.Warning, error) {
	// The nodes as sent are what an add carries, checked what is compared.
	checked := wanted
	checked.Nodes = slices.Clone(wanted.Nodes)
	// What it warns of is told by the modify's own checks, for the nodes it has.
	if _, err := CheckTopology(namespace, &checked); err != nil {
		return ModifyRequest{}, nil, err
	}
	lab, err := ReadTopology(namespace)
	if err != nil {
		return ModifyRequest{}, nil, err
	}

	// A node a modify left half updated is asked for again, which finishes it.
	outdated, err := outdatedNodes(namespace)
	if err != nil {
		return ModifyRequest{}, nil, err
	}

	var diff ModifyRequest
	is := map[string]types.NodeSpec{}
	for _, n := range lab.Nodes {
		is[n.Name] = n
	}
	stays := map[string]bool{}
	for i, n := range checked.Nodes {
		was, there := is[n.Name]
		if !there {
			diff.Add.Nodes = append(diff.Add.Nodes, wanted.Nodes[i])
			continue
		}
		stays[n.Name] = true
		if changed := changedFields(namespace, was, n); len(changed) > 0 || outdated[n.Name] {
			diff.Update.Nodes = append(diff.Update.Nodes, NodeUpdate{NodeSpec: n, given: append(givenFields{"name"}, changed...)})
		}
		if n.Replicas != max(was.Replicas, 1) {
			diff.Scale = append(diff.Scale, types.ScaleSpec{Name: n.Name, Replicas: n.Replicas})
		}
	}
	for _, n := range lab.Nodes {
		if !stays[n.Name] {
			diff.Delete.Nodes = append(diff.Delete.Nodes, n.Name)
		}
	}
	diffLinks(&diff, lab, checked)

	if wanted.Layout != nil {
		layout, err := GetLayout(namespace)
		if err != nil {
			return ModifyRequest{}, nil, err
		}
		diffLayout(&diff, layout, *wanted.Layout)
	}

	asked, ok := placementWord(wanted.Placement)
	if !ok {
		return ModifyRequest{}, nil, fmt.Errorf("VALIDATION:placement %q is not one of %s or %s", wanted.Placement, PlacementPack, PlacementSpread)
	}
	var warnings []types.Warning
	if asked != "" && asked != lab.Placement {
		warnings = append(warnings, types.Warning{Kind: "placement_not_changed",
			Detail: fmt.Sprintf("the topology asks for placement %s and a lab keeps the one it was deployed with; clear it and deploy it again for another", asked)})
	}
	return diff, warnings, nil
}

// diffLinks compares the links by their two ends, whichever way each side
// tells them. Their uids are the platform's and say nothing.
func diffLinks(diff *ModifyRequest, lab, wanted types.DeployRequest) {
	type end struct{ pod, iface string }
	ends := func(l types.LinkSpec, nodes []types.NodeSpec) [2]end {
		a := end{ResolvePodNameFromLink(l.Node, nodes), l.LocalIntf}
		b := end{ResolvePodNameFromLink(l.PeerNode, nodes), l.PeerIntf}
		if a.pod == externalNodeName || (b.pod != externalNodeName && a.pod+"/"+a.iface > b.pod+"/"+b.iface) {
			a, b = b, a
		}
		return [2]end{a, b}
	}
	// A link to a pod no node has is of a modify that stopped before it made
	// the node, and it is not there.
	pods := map[string]bool{externalNodeName: true}
	for _, pod := range PodNamesForNodes(lab.Nodes) {
		pods[pod] = true
	}
	have, uids := map[[2]end]types.LinkSpec{}, map[int]bool{}
	for _, l := range lab.Links {
		if key := ends(l, lab.Nodes); pods[key[0].pod] && pods[key[1].pod] {
			have[key] = l
		}
		if l.UID != nil {
			uids[*l.UID] = true
		}
	}

	stay := map[[2]end]bool{}
	for _, l := range wanted.Links {
		key := ends(l, wanted.Nodes)
		if was, there := have[key]; there {
			as := l
			if as.Node == externalNodeName {
				as = fromOtherEnd(as)
			}
			if ResolvePodNameFromLink(as.Node, wanted.Nodes) != ResolvePodNameFromLink(was.Node, lab.Nodes) || as.LocalIntf != was.LocalIntf {
				was = fromOtherEnd(was)
			}
			if sameAddrs(as.LocalIP, was.LocalIP) && sameAddrs(as.PeerIP, was.PeerIP) && strings.TrimSpace(as.PeerLabel) == was.PeerLabel {
				stay[key] = true
				if given := changedLinkFields(was, as); len(given) > 0 {
					// By the names the modify finds, a replica more or less aside.
					as.Node, as.PeerNode = was.Node, was.PeerNode
					diff.Update.Links = append(diff.Update.Links, LinkUpdate{LinkSpec: as, given: append(givenFields{"node", "localIntf", "peerNode", "peerIntf"}, given...)})
				}
				continue
			}
		}
		// Under the uid of a link that goes it would be taken for that one.
		if l.UID != nil && uids[*l.UID] {
			l.UID = nil
		}
		diff.Add.Links = append(diff.Add.Links, l)
	}

	// A link goes with its pod, only the others are named.
	deleted := map[string]struct{}{}
	for _, name := range diff.Delete.Nodes {
		deleted[name] = struct{}{}
	}
	gone := podsGoing(lab.Nodes, deleted, nil)
	for _, s := range diff.Scale {
		for _, n := range lab.Nodes {
			if n.Name == s.Name {
				addPods(gone, n.Name, s.Replicas, n.Replicas)
			}
		}
	}
	for _, l := range lab.Links {
		key := ends(l, lab.Nodes)
		_, a := gone[key[0].pod]
		_, b := gone[key[1].pod]
		if _, there := have[key]; there && !stay[key] && !a && !b {
			diff.Delete.Links = append(diff.Delete.Links, l)
		}
	}
}

// changedLinkFields names what a link in place has to change to be another
// with the same ends and addresses.
func changedLinkFields(was, is types.LinkSpec) givenFields {
	var out givenFields
	for _, f := range []struct {
		name string
		same bool
	}{
		{"name", was.Name == is.Name}, {"delay", was.Delay == is.Delay}, {"jitter", was.Jitter == is.Jitter}, {"loss", was.Loss == is.Loss},
		{"bandwidth", was.Bandwidth == is.Bandwidth}, {"mtu", was.MTU == is.MTU}, {"kind", was.Kind == is.Kind},
	} {
		if !f.same {
			out = append(out, f.name)
		}
	}
	return out
}

// sameAddrs compares the addresses of an end, however each is written.
func sameAddrs(a, b types.Addrs) bool {
	return slices.EqualFunc(a, b, func(x, y string) bool {
		p, errX := netip.ParsePrefix(strings.TrimSpace(x))
		q, errY := netip.ParsePrefix(strings.TrimSpace(y))
		return x == y || (errX == nil && errY == nil && p == q)
	})
}

func diffLayout(diff *ModifyRequest, was, is types.Layout) {
	for id, p := range is.Positions {
		if old, there := was.Positions[id]; !there || old != p {
			if diff.Positions == nil {
				diff.Positions = map[string]types.NodePosition{}
			}
			diff.Positions[id] = p
		}
	}
	old, drawn := map[string]types.Annotation{}, map[string]bool{}
	for _, a := range was.Annotations {
		old[a.ID] = a
	}
	for _, a := range is.Annotations {
		drawn[a.ID] = true
		if had, there := old[a.ID]; !there || had != a {
			diff.Add.Annotations = append(diff.Add.Annotations, a)
		}
	}
	for _, a := range was.Annotations {
		if !drawn[a.ID] {
			diff.Delete.Annotations = append(diff.Delete.Annotations, a.ID)
		}
	}
}

// What a modify does to a pod.
const (
	PodCreated   = "created"
	PodRecreated = "recreated"
	PodDeleted   = "deleted"
	PodKept      = "kept"
)

// ModifyEffects says what a modify that passed its checks does to each pod it
// touches, before it is sent: the ones it makes, makes again and takes away,
// and the configuration the rest lose with their links. nodes are the ones the
// request finds.
func ModifyEffects(namespace string, change ModifyChange, nodes []types.NodeSpec, forkPath bool) ([]types.PodEffect, error) {
	before, err := readLinks(namespace, nil)
	if err != nil {
		return nil, err
	}
	histories, _, err := namespaceHistories(namespace)
	if err != nil {
		return nil, err
	}
	deleted, err := nodesToDelete(change.DeleteNodes, nodes)
	if err != nil {
		return nil, err
	}
	after := append(change.keptNodes(nodes, deleted), change.AddNodes...)
	gone, made := podsGoing(nodes, deleted, change.Scale), podsToMake(change.Scale, change.AddNodes)

	unlinked, linked := map[string]struct{}{}, map[string]struct{}{}
	touch := func(set map[string]struct{}, l types.LinkSpec) {
		for _, pod := range []string{l.Node, l.PeerNode} {
			if pod != externalNodeName {
				set[pod] = struct{}{}
			}
		}
	}
	removed := LinkEnds(change.DeleteLinks, nodes)
	var links []types.LinkSpec
	for _, l := range before {
		_, a := gone[l.Node]
		_, b := gone[l.PeerNode]
		if a || b || removed[l.Node+"/"+l.LocalIntf] {
			touch(unlinked, l)
		} else {
			links = append(links, l)
		}
	}
	for _, l := range change.AddLinks {
		l.Node, l.PeerNode = ResolvePodNameFromLink(l.Node, after), ResolvePodNameFromLink(l.PeerNode, after)
		touch(linked, l)
		links = append(links, l)
	}
	again := ModifyRestarts{Nodes: after, AddLinks: change.AddLinks, Updates: change.Update,
		Unlinked: unlinked, Linked: linked, New: made, Gone: gone, ForkPath: forkPath}.Pods(namespace)

	effects := map[string]*types.PodEffect{}
	effect := func(pod string) *types.PodEffect {
		if effects[pod] == nil {
			effects[pod] = &types.PodEffect{Pod: pod, Change: PodKept}
		}
		return effects[pod]
	}
	for pod := range gone {
		effect(pod).Change = PodDeleted
	}
	for pod := range made {
		effect(pod).Change = PodCreated
	}
	for pod, why := range again {
		e := effect(pod)
		e.Change, e.Why = PodRecreated, why
	}

	forget := func(pod string, text string) { effect(pod).Forgets = append(effect(pod).Forgets, text) }
	drops := map[string]bool{}
	ends := LinkEnds(links, after)
	for _, u := range change.Update {
		if !u.NewDriver() {
			continue
		}
		for _, pod := range u.Pods(after) {
			drops[pod] = true
			its := map[string]bool{}
			for end := range ends {
				if name, iface, _ := strings.Cut(end, "/"); name == pod {
					its[iface] = true
				}
			}
			for _, op := range configurationOf(histories[pod], its) {
				forget(pod, Forgotten{Action: opAction(op)}.String())
			}
		}
	}
	remaining := KeptSubnetsByPod(before, links)
	for pod, lost := range RemovedLinkEnds(before, links) {
		if _, goes := gone[pod]; goes || drops[pod] {
			continue
		}
		h := &PodHistory{Namespace: namespace, Pod: pod, ops: histories[pod]}
		for _, f := range h.ForgetRemoved(lost, remaining[pod]) {
			forget(pod, f.String())
		}
	}

	out := make([]types.PodEffect, 0, len(effects))
	for _, pod := range slices.Sorted(maps.Keys(effects)) {
		out = append(out, *effects[pod])
	}
	return out, nil
}
