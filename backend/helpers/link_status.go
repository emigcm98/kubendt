package helpers

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"sort"
	"strconv"
	"strings"

	"kubendt/kubeclient"
	"kubendt/types"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// Link realizations as Meshnet wires them. The CNI compares the worker IPs
// recorded on both Topology CRDs: same worker gives a veth pair, different
// workers a VXLAN tunnel.
const (
	LinkRealizationVeth     = "veth"
	LinkRealizationVxlan    = "vxlan"
	LinkRealizationExternal = "external"
	LinkRealizationPending  = "pending"
)

// BuildLinkStatus returns every link in the namespace with the worker each
// endpoint runs on and how Meshnet realized it. Links come from the Topology
// CRDs, workers from the pods, names from the kubendt/linknames annotation.
func BuildLinkStatus(namespace string) ([]types.LinkStatus, error) {
	links, err := BuildLinksFromTopologyCRDs(namespace)
	if err != nil {
		return nil, err
	}

	podList, err := kubeclient.Clientset.CoreV1().Pods(namespace).List(context.TODO(), metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("error listing pods: %w", err)
	}
	workerOf := make(map[string]string, len(podList.Items))
	for _, pod := range podList.Items {
		workerOf[pod.Name] = pod.Spec.NodeName
	}

	names := linkNamesFromTopologyCRDs(namespace)

	out := make([]types.LinkStatus, 0, len(links))
	for _, l := range links {
		external := l.Node == externalNodeName || l.PeerNode == externalNodeName
		st := types.LinkStatus{
			UID:        l.UID,
			Node:       l.Node,
			LocalIntf:  l.LocalIntf,
			LocalIP:    l.LocalIP.First(),
			PeerNode:   l.PeerNode,
			PeerIntf:   l.PeerIntf,
			PeerIP:     l.PeerIP.First(),
			NodeWorker: workerOf[l.Node],
			PeerWorker: workerOf[l.PeerNode],
		}
		if l.UID != nil {
			st.Name = names[*l.UID]
		}
		st.Realization = linkRealization(st.NodeWorker, st.PeerWorker, external)
		if st.Realization == LinkRealizationVxlan {
			st.NodeMaxMTU = knownCeiling(st.NodeWorker)
			st.PeerMaxMTU = knownCeiling(st.PeerWorker)
		}
		out = append(out, st)
	}
	addDaemonStatus(namespace, out)
	sort.Slice(out, func(i, j int) bool {
		if out[i].Node != out[j].Node {
			return out[i].Node < out[j].Node
		}
		return out[i].LocalIntf < out[j].LocalIntf
	})
	return out, nil
}

// knownCeiling is the worker's VXLAN ceiling as a pointer, nil while unknown.
func knownCeiling(worker string) *int {
	if c := WorkerVXLANCeiling(worker); c > 0 {
		return &c
	}
	return nil
}

// linkRealization derives how Meshnet wired a link from where its ends run.
func linkRealization(nodeWorker, peerWorker string, external bool) string {
	switch {
	case external:
		return LinkRealizationExternal
	case nodeWorker == "" || peerWorker == "":
		return LinkRealizationPending
	case nodeWorker == peerWorker:
		return LinkRealizationVeth
	default:
		return LinkRealizationVxlan
	}
}

// linkNamesFromTopologyCRDs collects the optional per-link names, keyed by
// link UID, from the kubendt/linknames annotation of every Topology CRD.
func linkNamesFromTopologyCRDs(namespace string) map[int]string {
	names := map[int]string{}
	list, err := kubeclient.DynamicClient.Resource(TopologyGVR).Namespace(namespace).List(context.TODO(), metav1.ListOptions{})
	if err != nil {
		log.Printf("⚠️ link status: could not list Topology CRDs for link names: %v", err)
		return names
	}
	for _, item := range list.Items {
		raw := item.GetAnnotations()["kubendt/linknames"]
		if raw == "" {
			continue
		}
		var byUID map[string]string
		if err := json.Unmarshal([]byte(raw), &byUID); err != nil {
			log.Printf("⚠️ link status: could not parse kubendt/linknames on %s: %v", item.GetName(), err)
			continue
		}
		for k, v := range byUID {
			if uid, err := strconv.Atoi(k); err == nil && v != "" {
				names[uid] = v
			}
		}
	}
	return names
}

// addDaemonStatus fills in what KubeNDT Meshnet's daemon reports of each end
// of the links, from the status of the Topologies. With the stock Meshnet
// there is none and the links stay as they are.
func addDaemonStatus(namespace string, links []types.LinkStatus) {
	if kubeclient.DynamicClient == nil {
		return
	}
	list, err := kubeclient.DynamicClient.Resource(TopologyGVR).Namespace(namespace).List(context.TODO(), metav1.ListOptions{})
	if err != nil {
		return
	}
	byName := make(map[string]*unstructured.Unstructured, len(list.Items))
	for i := range list.Items {
		byName[list.Items[i].GetName()] = &list.Items[i]
	}
	for i := range links {
		if links[i].UID == nil {
			continue
		}
		links[i].NodeState, links[i].NodeError, links[i].NodeShaping = endDaemonStatus(byName, links[i].Node, links[i].PeerNode, int64(*links[i].UID))
		links[i].PeerState, links[i].PeerError, links[i].PeerShaping = endDaemonStatus(byName, links[i].PeerNode, links[i].Node, int64(*links[i].UID))
	}
}

// endDaemonStatus reads one end of a link. Its state is on its own row. The
// shaping of what it sends, and the daemon's reason when it could not apply
// it, are on the other end's row, whose node end carries it.
func endDaemonStatus(byName map[string]*unstructured.Unstructured, pod, other string, uid int64) (state, reason string, shaping *types.QdiscState) {
	if obj := byName[pod]; obj != nil {
		if row := statusRow(obj, uid); row != nil {
			state, _ = row["state"].(string)
			if msg, _ := row["error"].(string); !strings.HasPrefix(msg, "shaping from ") {
				reason = msg
			}
		}
	}
	if obj := byName[other]; obj != nil {
		if row := statusRow(obj, uid); row != nil {
			if msg, _ := row["error"].(string); reason == "" && strings.HasPrefix(msg, "shaping from "+pod+":") {
				reason = msg
			}
			if carried := shapingSet(row["peer_shaping"]); len(carried) > 0 {
				shaping = qdiscStateOfDeclaration(carried)
				shaping.Applied = true
			}
		}
	}
	return state, reason, shaping
}
