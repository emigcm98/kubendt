package helpers

import (
	"context"
	"sort"

	"kubendt/kubeclient"
	"kubendt/types"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// TraceLeg is one cable of the way from the previous hop to this one, with
// the interface at each end. Estimated says no hop answered for it: the way
// crosses a node that stayed silent, or other cables join the same two nodes
// and nothing tells which one carried the probe.
type TraceLeg struct {
	From      string `json:"from"`
	To        string `json:"to"`
	FromIface string `json:"fromIface,omitempty"`
	ToIface   string `json:"toIface,omitempty"`
	Estimated bool   `json:"estimated,omitempty"`
}

// traceCable is a link seen from one of its ends.
type traceCable struct {
	near, nearIface, far, farIface string
}

// TraceTopology is what a trace is laid on: the cables between pods and which
// pods answer a probe. The rest, the switches, only carry it.
type TraceTopology struct {
	adj     map[string][]string
	cables  map[string][]traceCable // by pod, each seen from it
	answers map[string]bool
}

// NewTraceTopology builds the topology from the links and the pods that
// answer a probe. External ends are left out.
func NewTraceTopology(links []types.LinkSpec, answers map[string]bool) *TraceTopology {
	t := &TraceTopology{adj: map[string][]string{}, cables: map[string][]traceCable{}, answers: answers}
	for _, l := range links {
		a, b := l.Node, l.PeerNode
		if a == "" || b == "" || a == "external" || b == "external" {
			continue
		}
		t.adj[a] = append(t.adj[a], b)
		t.adj[b] = append(t.adj[b], a)
		t.cables[a] = append(t.cables[a], traceCable{a, l.LocalIntf, b, l.PeerIntf})
		t.cables[b] = append(t.cables[b], traceCable{b, l.PeerIntf, a, l.LocalIntf})
	}
	for pod := range t.cables {
		sort.Slice(t.cables[pod], func(i, j int) bool { return t.cables[pod][i].nearIface < t.cables[pod][j].nearIface })
	}
	return t
}

// BuildTraceTopology reads the namespace's links and its pods. A switch
// carries a probe and every other node would answer it, whatever its driver
// can do: a Linux switch takes addresses and still bridges.
func BuildTraceTopology(namespace string) *TraceTopology {
	links, _ := BuildLinksFromTopologyCRDs(namespace)
	answers := map[string]bool{}
	if pods, err := kubeclient.Clientset.CoreV1().Pods(namespace).List(context.TODO(), metav1.ListOptions{}); err == nil {
		for _, p := range pods.Items {
			answers[p.Name] = p.Labels["kubendt/type"] != "switch"
		}
	}
	return NewTraceTopology(links, answers)
}

// between lists the cables that join two pods, seen from the first.
func (t *TraceTopology) between(from, to string) []traceCable {
	var out []traceCable
	for _, c := range t.cables[from] {
		if c.far == to {
			out = append(out, c)
		}
	}
	return out
}

// way is the path from the previous hop to the node that answered and its
// legs. The cable of the answering interface counts only when it lies on a
// shortest way: the last hop answers from the address that was probed, and a
// loopback or a tunnel device names no cable at all.
func (t *TraceTopology) way(prev, node, iface string) ([]string, []TraceLeg) {
	if t == nil {
		return nil, nil
	}
	path := BFSPath(t.adj, prev, node)
	if len(path) < 2 {
		return path, nil
	}
	var named *traceCable
	for _, c := range t.cables[node] {
		if c.nearIface != iface {
			continue
		}
		if alt := BFSPath(t.adj, prev, c.far); alt != nil && len(alt)+1 == len(path) {
			path, named = append(alt, node), &c
		}
		break
	}
	// A node on the way that would have answered and did not: the way runs
	// under a tunnel or past a router that timed out, and all of it is a guess.
	silent := false
	for _, pod := range path[1 : len(path)-1] {
		silent = silent || t.answers[pod]
	}
	legs := make([]TraceLeg, 0, len(path)-1)
	for i := 1; i < len(path); i++ {
		from, to := path[i-1], path[i]
		leg := TraceLeg{From: from, To: to}
		cables := t.between(from, to)
		switch {
		case i == len(path)-1 && named != nil:
			leg.FromIface, leg.ToIface = named.farIface, named.nearIface
		case len(cables) == 1:
			leg.FromIface, leg.ToIface, leg.Estimated = cables[0].nearIface, cables[0].farIface, silent
		default:
			leg.Estimated = true
		}
		legs = append(legs, leg)
	}
	return path, legs
}

type cableKey struct{ a, aIface, b, bIface string }

// keyOf names a cable the same way from either end.
func keyOf(from, fromIface, to, toIface string) cableKey {
	if from < to || (from == to && fromIface <= toIface) {
		return cableKey{from, fromIface, to, toIface}
	}
	return cableKey{to, toIface, from, fromIface}
}

// settleLegs picks the cable of the legs nothing named, by elimination: of
// the cables that join the two nodes, the first that no hop next to this one
// is known to use. In by one cable and out by another is the usual case, a
// node that takes traffic out of a tunnel. It says whether hop i changed.
func (t *TraceTopology) settleLegs(hops []*TraceHop, i int) bool {
	if t == nil || i < 0 || i >= len(hops) {
		return false
	}
	known := map[cableKey]bool{}
	for j := i - 1; j <= i+1; j++ {
		if j < 0 || j >= len(hops) {
			continue
		}
		for _, l := range hops[j].Legs {
			if !l.Estimated {
				known[keyOf(l.From, l.FromIface, l.To, l.ToIface)] = true
			}
		}
	}
	changed := false
	for k := range hops[i].Legs {
		leg := &hops[i].Legs[k]
		cables := t.between(leg.From, leg.To)
		if !leg.Estimated || len(cables) < 2 {
			continue
		}
		pick := cables[0]
		for _, c := range cables {
			if !known[keyOf(c.near, c.nearIface, c.far, c.farIface)] {
				pick = c
				break
			}
		}
		if leg.FromIface != pick.nearIface || leg.ToIface != pick.farIface {
			leg.FromIface, leg.ToIface, changed = pick.nearIface, pick.farIface, true
		}
	}
	return changed
}

// traceWalk follows a trace hop by hop: it lays each resolved hop on the
// topology and, when a new hop settles a leg of the one before, hands that
// one back to be sent again.
type traceWalk struct {
	topo    *TraceTopology
	index   map[string]TraceIPNode
	cluster *TraceClusterInfo
	prev    string
	hops    []*TraceHop
}

// add annotates hop from the address that answered. amended is the earlier
// hop whose legs this one changed, nil when none.
func (w *traceWalk) add(hop *TraceHop, ip string) (amended *TraceHop) {
	hop.Kind, hop.Node, hop.Iface, hop.Segment, hop.Path, hop.Legs = AnnotateTraceHop(ip, w.prev, w.index, w.topo, w.cluster)
	if hop.Kind != "l3" {
		return nil
	}
	w.prev = hop.Node
	w.hops = append(w.hops, hop)
	n := len(w.hops)
	w.topo.settleLegs(w.hops, n-1)
	if n > 1 && w.topo.settleLegs(w.hops, n-2) {
		copied := *w.hops[n-2]
		copied.Legs = append([]TraceLeg(nil), copied.Legs...)
		return &copied
	}
	return nil
}

// PutTraceHop adds a hop to the list, or takes the place of the one with its
// TTL when a later hop made the trace send it again.
func PutTraceHop(hops []TraceHop, hop TraceHop) []TraceHop {
	for i := range hops {
		if hops[i].TTL == hop.TTL {
			hops[i] = hop
			return hops
		}
	}
	return append(hops, hop)
}
