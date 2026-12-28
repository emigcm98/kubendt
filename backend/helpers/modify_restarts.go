package helpers

import (
	"kubendt/applog"
	"kubendt/types"
)

// ModifyRestarts is what of a modify decides which of the pods that already
// run are made again.
type ModifyRestarts struct {
	// Nodes and AddLinks are the nodes the lab ends with and the links it gets.
	Nodes    []types.NodeSpec
	AddLinks []types.LinkSpec
	Updates  []*NodeChange
	// Unlinked lost a link and Linked got one, New are made by the modify and
	// Gone are the replicas it takes.
	Unlinked, Linked, New, Gone map[string]struct{}
	ForkPath                    bool
}

// Pods picks the pods to make again, each with why. A guest that takes links
// while it runs is asked for it, nothing else is read or written in a pod.
func (m ModifyRestarts) Pods(namespace string) map[string]string {
	guests, live := map[string]bool{}, map[string]bool{}
	for _, n := range m.Nodes {
		guests[n.Name] = n.IsGuest()
		live[n.Name] = DriverTakesLinksLive(n.Driver, n.IsGuest())
	}
	base := func(pod string) string {
		if node, _, ok := SplitIndexedPodName(pod); ok {
			return node
		}
		return pod
	}
	// On the fork's path the daemon redraws a running pod's links, so only a
	// node that binds its interfaces when it starts, as a guest does with
	// the ones it reads, is recreated. On the stock path a touched guest is.
	bindsAtStart := func(pod string) bool { return guests[base(pod)] }
	if m.ForkPath {
		// A guest takes links live only on an image that can, which is
		// asked of the pod itself, once.
		answers := map[string]bool{}
		bindsAtStart = func(pod string) bool {
			takes, known := live[base(pod)]
			if !known || !takes {
				return known
			}
			if !guests[base(pod)] {
				return false
			}
			if _, asked := answers[pod]; !asked {
				answers[pod] = PodNameTakesLinksLive(namespace, pod)
			}
			return !answers[pod]
		}
	}

	why := map[string]string{}
	for pod := range m.Unlinked {
		switch {
		case !m.ForkPath:
			why[pod] = "a link of it goes"
		case bindsAtStart(pod):
			why[pod] = "a link of it goes, and it only takes its interfaces when it starts"
		}
	}
	for pod := range m.Linked {
		if why[pod] == "" && bindsAtStart(pod) {
			why[pod] = "it gets a link, and it only takes its interfaces when it starts"
		}
	}
	// A new pod is already on its way with all of it.
	for pod := range m.New {
		delete(why, pod)
	}
	for pod := range m.Gone {
		delete(why, pod)
	}
	for _, u := range m.Updates {
		if !u.Recreate {
			continue
		}
		for _, pod := range u.Pods(m.Nodes) {
			if _, made := m.New[pod]; !made {
				why[pod] = u.why()
			}
		}
	}

	// Meshnet wires a link only on a CNI ADD, so on the stock path a link added
	// between two pods that already run never shows up by itself: one endpoint
	// of each is recreated.
	if len(m.AddLinks) > 0 {
		picked := make(map[string]struct{}, len(why))
		for pod := range why {
			picked[pod] = struct{}{}
		}
		var ends []string
		if m.ForkPath {
			ends = StartBoundEndpointsForNewLinks(m.AddLinks, m.Nodes, m.New, picked, bindsAtStart)
		} else {
			alive, err := MeshnetAlive(namespace)
			if err != nil {
				applog.Warnf("Modify: could not read which pods Meshnet holds as alive: %v", err)
			}
			ends = EndpointsToRestartForNewLinks(m.AddLinks, m.Nodes, m.New, picked, alive)
		}
		for _, pod := range ends {
			why[pod] = "one end of a new link starts again to get it"
		}
	}
	return why
}
