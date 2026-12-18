package helpers

import (
	"context"
	"sort"
	"sync"

	"kubendt/applog"
	"kubendt/executor"
	"kubendt/kubeclient"
	"kubendt/types"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// PeerReplayStats summarizes the re-apply of neighbour state after pods were
// recreated. QemuRewired counts guest-VM neighbours whose TC redirect between
// the recreated interface and its tap was refreshed instead of replayed, their
// configuration lives inside the guest.
type PeerReplayStats struct {
	Peers       int `json:"peers"`
	Reapplied   int `json:"reapplied"`
	Failed      int `json:"failed"`
	QemuRewired int `json:"qemu_rewired"`
}

// routeActions are re-applied on a neighbour even though they name no
// interface: the kernel drops every route through an interface when that
// interface disappears, and Meshnet only restores the CRD addresses.
var routeActions = map[string]bool{
	"set_default_route": true,
	"add_static_route":  true,
}

// ReapplyPeerInterfaceState re-runs, on every neighbour of the recreated pods,
// the persisted operations that touch the interface facing a recreated pod.
//
// Meshnet recreates that interface together with the pod: a veth dies with the
// old netns and the VXLAN device is removed and re-added on the next CNI ADD.
// Whatever a driver had put on it is gone, bridge membership, VLANs, qdiscs,
// addresses not declared in the Topology CRD, while the neighbour's own history
// still lists those operations as applied. Replaying the recreated pod alone
// leaves the link half configured, which is what a switch losing a bridge port
// after a router restart looks like.
//
// Only operations naming one of the recreated interfaces are re-run, in their
// original order, and nothing is pruned from history on failure: "File exists"
// is the expected outcome when Meshnet already restored an address from the CRD.
// declared is DeclaredEndsOnPath: a shaping their Topology declares runs nothing.
func ReapplyPeerInterfaceState(namespace string, recreated []string, declared map[string]map[string]bool) PeerReplayStats {
	var stats PeerReplayStats
	if len(recreated) == 0 {
		return stats
	}
	recreatedSet := make(map[string]struct{}, len(recreated))
	for _, p := range recreated {
		recreatedSet[p] = struct{}{}
	}

	links, err := BuildLinksFromTopologyCRDs(namespace)
	if err != nil {
		applog.Warnf("Peer replay: could not read links in %s: %v", namespace, err)
		return stats
	}
	ifacesByPeer := map[string]map[string]bool{}
	// Every link end of each pod, to tell a subinterface of a recreated
	// interface from a link end with a dot in its name.
	ends := map[string]map[string]bool{}
	for _, l := range links {
		for pod, iface := range map[string]string{l.Node: l.LocalIntf, l.PeerNode: l.PeerIntf} {
			if ends[pod] == nil {
				ends[pod] = map[string]bool{}
			}
			ends[pod][iface] = true
		}
	}
	note := func(peer, iface string) {
		if peer == "" || peer == externalNodeName || iface == "" {
			return
		}
		if _, ok := recreatedSet[peer]; ok {
			return // gets a full replay of its own
		}
		if ifacesByPeer[peer] == nil {
			ifacesByPeer[peer] = map[string]bool{}
		}
		ifacesByPeer[peer][iface] = true
	}
	for _, l := range links {
		if _, ok := recreatedSet[l.Node]; ok {
			note(l.PeerNode, l.PeerIntf)
		}
		if _, ok := recreatedSet[l.PeerNode]; ok {
			note(l.Node, l.LocalIntf)
		}
	}
	if len(ifacesByPeer) == 0 {
		return stats
	}

	guestPods := map[string]bool{}
	if podList, err := kubeclient.Clientset.CoreV1().Pods(namespace).List(context.TODO(), metav1.ListOptions{}); err == nil {
		for _, p := range podList.Items {
			if IsGuest(p.Labels) {
				guestPods[p.Name] = true
			}
		}
	}

	peers := make([]string, 0, len(ifacesByPeer))
	for p := range ifacesByPeer {
		peers = append(peers, p)
	}
	sort.Strings(peers)

	// Each peer is its own exec, so they go in parallel, a bounded number
	// in flight, as the heal and MTU passes do.
	qemuPeers := 0
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 16)
	for _, peer := range peers {
		if guestPods[peer] {
			qemuPeers++
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(peer string) {
			defer wg.Done()
			defer func() { <-sem }()
			reapplied, failed := reapplyOpsOnIfaces(namespace, peer, &RemovedEnds{Ifaces: ifacesByPeer[peer], Kept: ends[peer]}, declared[peer])
			mu.Lock()
			if reapplied+failed > 0 {
				stats.Peers++
			}
			stats.Reapplied += reapplied
			stats.Failed += failed
			mu.Unlock()
		}(peer)
	}
	wg.Wait()

	// A guest VM keeps its configuration inside the guest, but the TC
	// redirect between the recreated pod interface and the guest's tap still
	// points at the dead ifindex until it is rewired.
	if qemuPeers > 0 {
		nodes, err := GetExistingNodes(namespace)
		if err != nil {
			applog.Warnf("Peer replay: could not list nodes for the QEMU rewire: %v", err)
		} else if err := RewireQemuPeersAfterRestart(namespace, recreated, nodes); err != nil {
			applog.Warnf("Peer replay: QEMU rewire: %v", err)
		} else {
			stats.QemuRewired = qemuPeers
		}
	}
	// The neighbours' ends facing the recreated pods are others now, by
	// KubeNDT's own doing and with their operations back on them.
	RefreshLinksOf(namespace, ifacesByPeer)
	if stats.Peers > 0 || qemuPeers > 0 {
		applog.Infof("Peer replay after recreating %v: %d peer(s), %d op(s) re-applied, %d failed, %d QEMU peer(s) rewired", recreated, stats.Peers, stats.Reapplied, stats.Failed, stats.QemuRewired)
	}
	return stats
}

// reapplyOpsOnIfaces re-executes the persisted operations of podName that
// reference any of the interfaces made again. Failures are logged, never
// pruned.
func reapplyOpsOnIfaces(namespace, podName string, remade *RemovedEnds, declared map[string]bool) (reapplied, failed int) {
	ops, err := ListDriverOperationsForPod(namespace, podName)
	if err != nil || len(ops) == 0 {
		return 0, 0
	}
	driver, err := GetDriverForPod(namespace, podName)
	if err != nil {
		applog.Warnf("Peer replay: cannot resolve driver for %s/%s: %v", namespace, podName, err)
		return 0, 0
	}

	plans, opIDs := peerReplayPlans(namespace, podName, driver, ops, remade, declared)
	outcomes, _ := RunPlannedActions(namespace, podName, plans, RunOptions{})
	for i, o := range outcomes {
		switch {
		case plans[i].Skip != "":
		case o.Err != nil:
			applog.Warnf("Peer replay: op id=%d (%s) on %s/%s not re-applied (kept in history): %v", opIDs[i], plans[i].Action.Type, namespace, podName, o.Err)
			failed++
		default:
			reapplied++
			applog.Debugf("Peer replay: re-applied op id=%d (%s) on %s/%s", opIDs[i], plans[i].Action.Type, namespace, podName)
		}
	}
	return reapplied, failed
}

// peerReplayPlans plans the operations of a pod's history that live on the
// interfaces made again, with the ids they have there.
func peerReplayPlans(namespace, podName string, driver any, ops []PersistedDriverOperation, remade *RemovedEnds, declared map[string]bool) ([]PlannedAction, []int64) {
	var acts []types.ActionEntry
	var opIDs []int64
	for _, op := range ops {
		action := op.Action
		if action.Type == "" {
			action.Type = op.ActionType
		}
		if !actionTouchesIface(action, remade) || !ResolveActionFlags(action).Persist {
			continue
		}
		acts = append(acts, action)
		opIDs = append(opIDs, op.ID)
	}
	plans := PlanActions(namespace, podName, driver, nil, acts)
	GateDeclaredShaping(plans, declared, ops)
	for i := range plans {
		// Guest-VM transports keep their own config inside the guest.
		if plans[i].Err == nil && executor.BatchableExecutors[plans[i].Executor] {
			plans[i].Skip = "guest keeps its own config"
		}
	}
	return plans, opIDs
}

// actionTouchesIface says whether an action's effect lives on one of the
// interfaces made again: it names it or a subinterface of it, which died
// with it (iface), lists it as a member (ifaces, e.g. setup_bridge), or
// installs a route the kernel drops with the interface.
func actionTouchesIface(action types.ActionEntry, remade *RemovedEnds) bool {
	if remade.has(action.Iface) || routeActions[action.Type] {
		return true
	}
	for _, i := range action.Ifaces {
		if remade.has(i) {
			return true
		}
	}
	return false
}
