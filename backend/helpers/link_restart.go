package helpers

import (
	"sort"

	"kubendt/types"
)

// EndpointsToRestartForNewLinks picks the pods to recreate so that Meshnet wires
// links added between pods that already exist. Meshnet only creates a link on a
// CNI ADD, so a link between two running pods never appears on its own; one of
// the two has to be recreated. A link with a new pod on either side needs
// nothing more, that pod's first CNI ADD creates both ends, and a link whose endpoint
// is already going to be restarted is covered by that restart. When both ends
// are candidates, the heal pass's rule picks the cheaper one, and one restart is
// reused for every link it touches. An end Meshnet does not hold as alive, a
// pod that had no link until now, is always recreated: its neighbour's
// recreation alone would wire nothing. alive is nil where that is not known.
func EndpointsToRestartForNewLinks(links []types.LinkSpec, nodes []types.NodeSpec, newPods, restarting map[string]struct{}, alive map[string]bool) []string {
	podType := buildPodTypeMap(nodes)
	chosen := make(map[string]struct{})
	covered := func(pod string) bool {
		_, r := restarting[pod]
		_, c := chosen[pod]
		return r || c
	}
	for _, l := range links {
		a := ResolvePodNameFromLink(l.Node, nodes)
		b := ResolvePodNameFromLink(l.PeerNode, nodes)
		if a == "" || b == "" {
			continue
		}
		_, aNew := newPods[a]
		_, bNew := newPods[b]
		// Also towards a new pod, whose plugin would take it for one to come.
		if alive != nil {
			for _, pod := range []string{a, b} {
				if _, isNew := newPods[pod]; !isNew && pod != "external" && !alive[pod] && !covered(pod) {
					chosen[pod] = struct{}{}
				}
			}
		}
		if aNew || bNew || covered(a) || covered(b) {
			continue
		}
		switch {
		case a == "external" && b == "external":
			continue
		case a == "external":
			chosen[b] = struct{}{}
		case b == "external":
			chosen[a] = struct{}{}
		default:
			chosen[chooseRestartEndpoint(a, b, []string{l.LocalIntf}, []string{l.PeerIntf}, nil, podType)] = struct{}{}
		}
	}
	out := make([]string, 0, len(chosen))
	for p := range chosen {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// StartBoundEndpointsForNewLinks is the same choice on the fork's path, where
// the daemon wires a link between two running pods by itself: only a pod that
// binds its interfaces at start, a guest VM with its fixed NIC list for one,
// has to be recreated to get the new one. A link with a new pod on either side
// leaves the existing end to the touched-peer rule, as on the stock path.
func StartBoundEndpointsForNewLinks(links []types.LinkSpec, nodes []types.NodeSpec, newPods, restarting map[string]struct{}, bindsAtStart func(pod string) bool) []string {
	chosen := make(map[string]struct{})
	for _, l := range links {
		a := ResolvePodNameFromLink(l.Node, nodes)
		b := ResolvePodNameFromLink(l.PeerNode, nodes)
		if a == "" || b == "" {
			continue
		}
		if _, isNew := newPods[a]; isNew {
			continue
		}
		if _, isNew := newPods[b]; isNew {
			continue
		}
		for _, pod := range []string{a, b} {
			if _, r := restarting[pod]; pod != "external" && !r && bindsAtStart(pod) {
				chosen[pod] = struct{}{}
			}
		}
	}
	out := make([]string, 0, len(chosen))
	for p := range chosen {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}
